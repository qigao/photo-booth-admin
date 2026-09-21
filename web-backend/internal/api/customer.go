package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var customerTokenPattern = regexp.MustCompile(`^Bearer ([A-Za-z0-9_-]{43})$`)

type VerifiedCustomerIdentity struct {
	Provider string
	AppID    string
	Subject  string
}

type CustomerAuthenticator interface {
	Configured(provider string) bool
	Exchange(ctx context.Context, provider, code string) (VerifiedCustomerIdentity, error)
}

type CustomerHandler struct {
	identities *customeridentity.Service
	auth       CustomerAuthenticator
	storage    storage.Storage
	db         *gorm.DB
}

type customerLoginRequest struct {
	Provider string `json:"provider"`
	Code     string `json:"code"`
}

func NewCustomerHandler(identities *customeridentity.Service, auth CustomerAuthenticator, mediaStorage ...storage.Storage) *CustomerHandler {
	var configuredStorage storage.Storage
	if len(mediaStorage) > 0 {
		configuredStorage = mediaStorage[0]
	}
	return &CustomerHandler{identities: identities, auth: auth, storage: configuredStorage, db: identities.Database()}
}

func (h *CustomerHandler) Config(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"providers": gin.H{
			customeridentity.ProviderWechat: h.auth.Configured(customeridentity.ProviderWechat),
			customeridentity.ProviderAlipay: h.auth.Configured(customeridentity.ProviderAlipay),
		},
		// Customers may complete payment at the station before opening the
		// mini-program. Provider webhooks carry the verified payer subject and
		// settleSuccessfulOrderPayment binds that subject to the paid album.
		// The subsequent mini-program login therefore only needs to use the
		// same provider account; it must never accept an order/payment id as a
		// substitute for authentication.
		"paymentMode":        "provider_qr",
		"paymentBeforeLogin": true,
		"paymentBinding":     "verified_webhook",
	})
}

func (h *CustomerHandler) Login(c *gin.Context) {
	var request customerLoginRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&request); err != nil || decoder.Decode(&trailing) != io.EOF || strings.TrimSpace(request.Provider) != request.Provider || strings.TrimSpace(request.Code) != request.Code {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login request")
		return
	}
	if request.Provider != customeridentity.ProviderWechat && request.Provider != customeridentity.ProviderAlipay {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login provider")
		return
	}
	if len(request.Code) == 0 || len(request.Code) > 2048 || strings.ContainsAny(request.Code, "\x00\r\n") {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid login code")
		return
	}
	if !h.auth.Configured(request.Provider) {
		customerError(c, http.StatusServiceUnavailable, "login_unconfigured", "Platform login is not configured")
		return
	}

	verified, err := h.auth.Exchange(c.Request.Context(), request.Provider, request.Code)
	if err != nil || verified.Provider != request.Provider {
		customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		return
	}
	session, err := h.identities.Login(verified.Provider, verified.AppID, verified.Subject)
	if err != nil {
		switch {
		case errors.Is(err, customeridentity.ErrInvalidIdentity):
			customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		case errors.Is(err, customeridentity.ErrSessionCapacity):
			customerError(c, http.StatusTooManyRequests, "rate_limited", "Please try again later")
		default:
			customerError(c, http.StatusServiceUnavailable, "login_unavailable", "Platform login is unavailable")
		}
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"token":      session.Token,
		"customerId": session.CustomerID,
		"expiresAt":  session.ExpiresAt,
		"provider":   session.Provider,
	})
}

func (h *CustomerHandler) Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		match := customerTokenPattern.FindStringSubmatch(strings.TrimSpace(c.GetHeader("Authorization")))
		if len(match) != 2 {
			customerError(c, http.StatusUnauthorized, "authentication_required", "Customer authentication required")
			c.Abort()
			return
		}
		session, err := h.identities.Session(match[1])
		if err != nil {
			customerError(c, http.StatusUnauthorized, "authentication_required", "Customer session expired")
			c.Abort()
			return
		}
		c.Set("customer_token", match[1])
		c.Set("customer_session", session)
		c.Next()
	}
}

func (h *CustomerHandler) Me(c *gin.Context) {
	session := customerSession(c)
	c.JSON(http.StatusOK, gin.H{"customerId": session.CustomerID, "provider": session.Provider})
}

func (h *CustomerHandler) Logout(c *gin.Context) {
	if err := h.identities.Revoke(c.GetString("customer_token")); err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to end customer session")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *CustomerHandler) Claim(c *gin.Context) {
	var input struct {
		Token string `json:"token"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || !customeridentity.ValidToken(input.Token) {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid album code")
		return
	}
	session := customerSession(c)
	var orderID string
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var claim models.CustomerAlbumClaim
		if err := tx.Where("token_hash = ? AND expires_at > ?", customeridentity.HashToken(input.Token), time.Now()).First(&claim).Error; err != nil {
			return gorm.ErrRecordNotFound
		}
		var order models.PrintOrder
		if err := tx.Where("id = ? AND tenant_id = ?", claim.OrderID, claim.TenantID).First(&order).Error; err != nil {
			return err
		}
		blocked, err := photoDeliveryCollectionBlocked(tx, order.TenantID, order.ID)
		if err != nil {
			return err
		}
		if blocked {
			return gorm.ErrRecordNotFound
		}
		var existing models.CustomerAlbum
		existingErr := tx.Where("order_id = ?", order.ID).First(&existing).Error
		if existingErr == nil {
			if existing.CustomerID == session.CustomerID {
				orderID = order.ID
				return nil
			}
			return gorm.ErrDuplicatedKey
		}
		if !errors.Is(existingErr, gorm.ErrRecordNotFound) {
			return existingErr
		}
		if claim.ConsumedBy != nil && *claim.ConsumedBy != session.CustomerID {
			return gorm.ErrDuplicatedKey
		}
		now := time.Now()
		association := models.CustomerAlbum{TenantID: order.TenantID, OrderID: order.ID, CustomerID: session.CustomerID, OperatorID: claim.IssuerID}
		if err := tx.Create(&association).Error; err != nil {
			return err
		}
		if err := tx.Model(&claim).Updates(map[string]any{"consumed_by": session.CustomerID, "consumed_at": now}).Error; err != nil {
			return err
		}
		orderID = order.ID
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			customerError(c, http.StatusNotFound, "not_found", "Album code unavailable")
		} else if errors.Is(err, gorm.ErrDuplicatedKey) {
			customerError(c, http.StatusConflict, "conflict", "Album is already claimed")
		} else {
			customerError(c, http.StatusInternalServerError, "unavailable", "Unable to claim album")
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"orderId": orderID})
}

func (h *CustomerHandler) Albums(c *gin.Context) {
	session := customerSession(c)
	var associations []models.CustomerAlbum
	if err := h.db.Where("customer_id = ?", session.CustomerID).Order("created_at DESC").Limit(200).Find(&associations).Error; err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to load albums")
		return
	}
	result := make([]gin.H, 0, len(associations))
	for _, association := range associations {
		album, err := h.customerAlbum(association)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			customerError(c, http.StatusInternalServerError, "unavailable", "Unable to load albums")
			return
		}
		result = append(result, album)
	}
	c.JSON(http.StatusOK, gin.H{"albums": result})
}

func (h *CustomerHandler) Album(c *gin.Context) {
	association, err := h.findCustomerAlbum(customerSession(c).CustomerID, c.Param("id"))
	if err != nil {
		customerNotFound(c, err, "Album unavailable")
		return
	}
	album, err := h.customerAlbum(*association)
	if err != nil {
		customerNotFound(c, err, "Album unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"album": album})
}

func (h *CustomerHandler) Payment(c *gin.Context) {
	var input struct {
		RequestKey string `json:"requestKey"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || !validCustomerRequestKey(input.RequestKey) {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid payment request")
		return
	}
	customerID := customerSession(c).CustomerID
	association, err := h.findCustomerAlbum(customerID, c.Param("id"))
	if err != nil {
		customerNotFound(c, err, "Album unavailable")
		return
	}
	provider := customerSession(c).Provider
	if provider != customeridentity.ProviderWechat && provider != customeridentity.ProviderAlipay {
		customerError(c, http.StatusConflict, "conflict", "Customer payment provider is unavailable")
		return
	}

	var request models.CustomerPaymentRequest
	var paymentRec models.Payment
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("customer_id = ? AND request_key = ?", customerID, input.RequestKey).First(&request).Error; err == nil {
			if request.OrderID != association.OrderID || request.Provider != provider {
				return gorm.ErrDuplicatedKey
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var order models.PrintOrder
		if err := tx.Where("id = ? AND tenant_id = ?", association.OrderID, association.TenantID).Preload("Payment").First(&order).Error; err != nil {
			return err
		}
		if order.Payment != nil && order.Payment.Status == "success" {
			return gorm.ErrDuplicatedKey
		}
		currency := "CNY"
		if order.Payment != nil {
			paymentRec = *order.Payment
			if strings.TrimSpace(order.Payment.Currency) != "" {
				currency = order.Payment.Currency
			}
			if order.Payment.Provider != "" && order.Payment.Provider != provider {
				return gorm.ErrDuplicatedKey
			}
		}
		if paymentRec.ID == "" {
			paymentRec = models.Payment{
				OrderID: order.ID, TenantID: order.TenantID, Provider: provider,
				Amount: order.TotalAmount, Currency: currency, Status: "pending",
			}
			if err := tx.Create(&paymentRec).Error; err != nil {
				return err
			}
		}
		now := time.Now()
		request = models.CustomerPaymentRequest{
			TenantID: association.TenantID, OrderID: association.OrderID, CustomerID: customerID,
			RequestKey: input.RequestKey, Provider: provider, AmountMinor: int64(order.TotalAmount*100 + 0.5),
			Currency: currency, Status: "pending", ExpiresAt: now.Add(10 * time.Minute),
		}
		if err := tx.Create(&request).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			customerError(c, http.StatusConflict, "conflict", "Order is already paid or payment request conflicts")
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			customerError(c, http.StatusNotFound, "not_found", "Album unavailable")
		} else {
			customerError(c, http.StatusInternalServerError, "unavailable", "Unable to create payment request")
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": request.ID, "status": request.Status})
}

// ProcessPendingPayments is the trusted backend phase for customer payment
// simulation. The HTTP/miniapp request only creates a durable pending record;
// this processor rechecks ownership and immutable order money before applying
// the same payment_update MQTT event used by provider callbacks.
func (h *CustomerHandler) ProcessPendingPayments(limit int) error {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var requests []models.CustomerPaymentRequest
	if err := h.db.Where("status = ?", "pending").Order("created_at ASC, id ASC").Limit(limit).Find(&requests).Error; err != nil {
		return err
	}
	for index := range requests {
		requestID := requests[index].ID
		var paymentRec models.Payment
		var realtimePayload map[string]interface{}
		shouldNotify := false
		err := h.db.Transaction(func(tx *gorm.DB) error {
			var request models.CustomerPaymentRequest
			if err := tx.Where("id = ?", requestID).First(&request).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return nil
				}
				return err
			}
			if request.Status != "pending" {
				return nil
			}
			now := time.Now()
			if !request.ExpiresAt.After(now) {
				return tx.Model(&request).Updates(map[string]any{"status": "expired", "updated_at": now}).Error
			}
			var association models.CustomerAlbum
			if err := tx.Where("tenant_id = ? AND order_id = ? AND customer_id = ?", request.TenantID, request.OrderID, request.CustomerID).First(&association).Error; err != nil {
				return tx.Model(&request).Updates(map[string]any{"status": "failed", "updated_at": now}).Error
			}
			var order models.PrintOrder
			if err := tx.Where("id = ? AND tenant_id = ?", request.OrderID, request.TenantID).First(&order).Error; err != nil {
				return tx.Model(&request).Updates(map[string]any{"status": "failed", "updated_at": now}).Error
			}
			if request.AmountMinor != int64(order.TotalAmount*100+0.5) {
				return tx.Model(&request).Updates(map[string]any{"status": "failed", "updated_at": now}).Error
			}
			var payment models.Payment
			if err := tx.Where("order_id = ? AND tenant_id = ? AND provider = ?", order.ID, order.TenantID, request.Provider).Order("created_at ASC, id ASC").First(&payment).Error; err != nil {
				return tx.Model(&request).Updates(map[string]any{"status": "failed", "updated_at": now}).Error
			}
			if payment.Status == "success" {
				return tx.Model(&request).Updates(map[string]any{"status": "confirmed", "updated_at": now}).Error
			}
			externalID := "CUSTOMER_SIMULATED_" + request.ID
			if err := tx.Create(&models.PaymentLog{PaymentID: payment.ID, Provider: payment.Provider, SourceID: request.ID, RawData: `{"simulated":true,"source":"customer"}`, Status: "customer_simulated_success"}).Error; err != nil {
				return err
			}
			if err := tx.Model(&models.Payment{}).Where("id = ? AND tenant_id = ? AND status = ?", payment.ID, payment.TenantID, "pending").Updates(map[string]any{"status": "success", "confirmed_at": now, "external_id": externalID, "raw_callback": `{"simulated":true,"source":"customer"}`, "updated_at": now}).Error; err != nil {
				return err
			}
			payment.Status, payment.ExternalID = "success", externalID
			paymentRec = payment
			notify, settleErr := settleSuccessfulOrderPayment(tx, &paymentRec, order.ID, order.TenantID, "", now)
			shouldNotify = notify
			if settleErr != nil {
				return settleErr
			}
			if shouldNotify {
				payload, enqueueErr := enqueuePaymentStatusUpdate(tx, &paymentRec, payment.Provider, "success", externalID, order.ID, order.TenantID, request.ID)
				realtimePayload = payload
				if enqueueErr != nil {
					return enqueueErr
				}
			}
			return tx.Model(&request).Updates(map[string]any{"status": "confirmed", "updated_at": now}).Error
		})
		if err != nil {
			return err
		}
		if shouldNotify {
			requestDeviceCommandFlush()
			broadcastPaymentStatusUpdate(paymentRec.TenantID, realtimePayload)
		}
	}
	return nil
}

func (h *CustomerHandler) IssuePrinterCode(c *gin.Context) {
	var input struct {
		DeviceID string `json:"deviceId"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || strings.TrimSpace(input.DeviceID) == "" {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid printer")
		return
	}
	role, userID, tenantID := c.GetString("user_role"), c.GetString("user_id"), GetTenantID(c)
	if userID == "" || (role != "admin" && role != "super_admin") {
		customerError(c, http.StatusForbidden, "forbidden", "Access denied")
		return
	}
	var device models.PrinterDevice
	query := h.db.Where("id = ?", input.DeviceID)
	if role != "super_admin" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&device).Error; err != nil {
		customerError(c, http.StatusNotFound, "not_found", "Printer not found")
		return
	}
	if device.Status == "disabled" {
		customerError(c, http.StatusConflict, "conflict", "Printer is disabled")
		return
	}
	settings, err := loadDevicePrintSetting(h.db, device.ID, device.TenantID)
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to load printer settings")
		return
	}
	if !settings.EnabledPrinter {
		customerError(c, http.StatusConflict, "conflict", "Printer is not enabled for customer printing")
		return
	}
	token, err := customerClaimToken()
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue printer code")
		return
	}
	now := time.Now()
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.CustomerPrinterCode{}).
			Where("tenant_id = ? AND device_id = ? AND revoked_at IS NULL", device.TenantID, device.ID).
			Update("revoked_at", now).Error; err != nil {
			return err
		}
		return tx.Create(&models.CustomerPrinterCode{TokenHash: customeridentity.HashToken(token), TenantID: device.TenantID, DeviceID: device.ID}).Error
	})
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue printer code")
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token})
}

func (h *CustomerHandler) Printer(c *gin.Context) {
	device, err := h.customerPrinter(c.Param("token"))
	if err != nil {
		customerError(c, http.StatusNotFound, "not_found", "Printer unavailable")
		return
	}
	settings, err := loadDevicePrintSetting(h.db, device.ID, device.TenantID)
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to load printer settings")
		return
	}
	if settings.Mode != "deferred" {
		customerError(c, http.StatusConflict, "conflict", "Order does not use customer-selected printing")
		return
	}
	locationName := strings.TrimSpace(device.Store.Address)
	if locationName == "" {
		locationName = strings.TrimSpace(device.Store.ContactName)
	}
	c.JSON(http.StatusOK, gin.H{"printer": gin.H{
		"deviceId": device.ID, "workspaceId": device.TenantID, "name": device.Name, "locationName": locationName,
	}})
}

// ResolvePrinter turns the tenant-scoped field printer QR into the same
// short-lived customer printer token used by the legacy printer-code flow.
// The order id is mandatory so a paid album is always checked before a token
// is issued.
func (h *CustomerHandler) ResolvePrinter(c *gin.Context) {
	operatorID := strings.TrimSpace(c.Query("operator_id"))
	printerID := strings.TrimSpace(c.Query("printer_id"))
	orderID := strings.TrimSpace(c.Query("order_id"))
	if operatorID == "" || printerID == "" || orderID == "" {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid printer QR")
		return
	}
	association, err := h.findCustomerAlbum(customerSession(c).CustomerID, orderID)
	if err != nil || association.TenantID != operatorID {
		customerError(c, http.StatusNotFound, "not_found", "Album unavailable")
		return
	}
	var device models.PrinterDevice
	if err := h.db.Preload("Store").Where("id = ? AND tenant_id = ? AND status <> ?", printerID, operatorID, "disabled").First(&device).Error; err != nil {
		customerError(c, http.StatusNotFound, "not_found", "Printer unavailable")
		return
	}
	settings, err := loadDevicePrintSetting(h.db, device.ID, device.TenantID)
	if err != nil || !settings.EnabledPrinter || settings.Mode != "deferred" {
		customerError(c, http.StatusConflict, "conflict", "Printer is not enabled for customer printing")
		return
	}
	token, err := customerClaimToken()
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue printer code")
		return
	}
	now := time.Now()
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.CustomerPrinterCode{}).Where("tenant_id = ? AND device_id = ? AND revoked_at IS NULL", device.TenantID, device.ID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		return tx.Create(&models.CustomerPrinterCode{TokenHash: customeridentity.HashToken(token), TenantID: device.TenantID, DeviceID: device.ID}).Error
	}); err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue printer code")
		return
	}
	locationName := strings.TrimSpace(device.Store.Address)
	if locationName == "" {
		locationName = strings.TrimSpace(device.Store.ContactName)
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "printer": gin.H{"deviceId": device.ID, "workspaceId": device.TenantID, "name": device.Name, "locationName": locationName}})
}

func (h *CustomerHandler) Print(c *gin.Context) {
	var input struct {
		OrderID    string `json:"orderId"`
		PhotoIndex *int   `json:"photoIndex"`
		RequestKey string `json:"requestKey"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || strings.TrimSpace(input.OrderID) == "" || !validCustomerRequestKey(input.RequestKey) {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid print request")
		return
	}
	device, err := h.customerPrinter(c.Param("token"))
	if err != nil {
		customerError(c, http.StatusNotFound, "not_found", "Printer unavailable")
		return
	}
	customerID := customerSession(c).CustomerID
	association, err := h.findCustomerAlbum(customerID, input.OrderID)
	if err != nil || association.TenantID != device.TenantID {
		customerError(c, http.StatusNotFound, "not_found", "Album unavailable")
		return
	}
	var request models.CustomerPrintRequest
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("customer_id = ? AND request_key = ?", customerID, input.RequestKey).First(&request).Error; err == nil {
			if request.OrderID != input.OrderID || request.PrinterDeviceID != device.ID || !sameOptionalInt(request.PhotoIndex, input.PhotoIndex) {
				return gorm.ErrDuplicatedKey
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var order models.PrintOrder
		if err := tx.Where("id = ? AND tenant_id = ?", input.OrderID, device.TenantID).Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("created_at ASC, id ASC") }).Preload("Items.Image").Preload("Payment").First(&order).Error; err != nil {
			return err
		}
		if order.Payment == nil || order.Payment.Status != "success" || len(order.Items) == 0 {
			return gorm.ErrDuplicatedKey
		}
		printMode := order.PrintMode
		if printMode != "immediate" && printMode != "deferred" {
			printSettings, settingsErr := loadDevicePrintSetting(tx, device.ID, device.TenantID)
			if settingsErr != nil {
				return settingsErr
			}
			printMode = printSettings.Mode
		}
		if printMode != "deferred" {
			return gorm.ErrDuplicatedKey
		}
		if input.PhotoIndex != nil && (*input.PhotoIndex < 0 || *input.PhotoIndex >= len(order.Items)) {
			return gorm.ErrDuplicatedKey
		}
		for index, item := range order.Items {
			if input.PhotoIndex != nil && index != *input.PhotoIndex {
				continue
			}
			if strings.TrimSpace(item.Image.StorageKey) == "" {
				return gorm.ErrDuplicatedKey
			}
		}
		request = models.CustomerPrintRequest{TenantID: device.TenantID, OrderID: order.ID, CustomerID: customerID, PrinterDeviceID: device.ID, PhotoIndex: input.PhotoIndex, RequestKey: input.RequestKey, Status: "queued"}
		if err := tx.Create(&request).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.PrintOrder{}).Where("id = ? AND tenant_id = ?", order.ID, device.TenantID).Update("printer_device_id", device.ID).Error; err != nil {
			return err
		}
		jobs := tx.Model(&models.PrintJob{}).Where("order_id = ? AND status = ?", order.ID, "queued")
		if input.PhotoIndex != nil {
			selectedItem := order.Items[*input.PhotoIndex]
			var selectedJob models.PrintJob
			if err := tx.Where("order_id = ? AND print_order_item_id = ? AND status = ?", order.ID, selectedItem.ID, "queued").First(&selectedJob).Error; err != nil {
				return gorm.ErrDuplicatedKey
			}
			if err := tx.Model(&models.PrintJob{}).Where("order_id = ? AND status = ? AND id <> ?", order.ID, "queued", selectedJob.ID).Updates(map[string]any{"status": "cancelled", "completed_at": time.Now()}).Error; err != nil {
				return err
			}
			jobs = tx.Model(&models.PrintJob{}).Where("id = ?", selectedJob.ID)
		}
		result := jobs.Updates(map[string]any{"printer_device_id": device.ID})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrDuplicatedKey
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			customerError(c, http.StatusConflict, "conflict", "Order is not ready for printing or request conflicts")
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			customerError(c, http.StatusNotFound, "not_found", "Album unavailable")
		} else {
			customerError(c, http.StatusInternalServerError, "unavailable", "Unable to submit print request")
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"attemptId": request.ID, "state": request.Status})
}

func sameOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func (h *CustomerHandler) customerPrinter(token string) (*models.PrinterDevice, error) {
	if !customeridentity.ValidToken(token) {
		return nil, gorm.ErrRecordNotFound
	}
	var code models.CustomerPrinterCode
	if err := h.db.Where("token_hash = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", customeridentity.HashToken(token), time.Now()).First(&code).Error; err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	var device models.PrinterDevice
	if err := h.db.Preload("Store").Where("id = ? AND tenant_id = ? AND status <> ?", code.DeviceID, code.TenantID, "disabled").First(&device).Error; err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	settings, err := loadDevicePrintSetting(h.db, device.ID, device.TenantID)
	if err != nil || !settings.EnabledPrinter {
		return nil, gorm.ErrRecordNotFound
	}
	return &device, nil
}

func (h *CustomerHandler) Photo(c *gin.Context) {
	if h.storage == nil {
		customerError(c, http.StatusServiceUnavailable, "unavailable", "Photo delivery is not configured")
		return
	}
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || index < 0 {
		customerError(c, http.StatusNotFound, "not_found", "Photo unavailable")
		return
	}
	association, err := h.findCustomerAlbum(customerSession(c).CustomerID, c.Param("id"))
	if err != nil {
		customerNotFound(c, err, "Photo unavailable")
		return
	}
	order, err := h.loadCustomerOrder(association.TenantID, association.OrderID)
	if err != nil || index >= len(order.Items) {
		customerError(c, http.StatusNotFound, "not_found", "Photo unavailable")
		return
	}
	key := strings.TrimSpace(order.Items[index].Image.StorageKey)
	variant := c.DefaultQuery("variant", "pic")
	if variant != "pic" && variant != "thumbnail" {
		customerError(c, http.StatusBadRequest, "invalid_variant", "Invalid photo variant")
		return
	}
	if variant == "thumbnail" && order.Items[index].Image.ThumbnailStorageKey != "" {
		key = order.Items[index].Image.ThumbnailStorageKey
	}
	if key == "" {
		customerError(c, http.StatusNotFound, "not_found", "Photo unavailable")
		return
	}
	policy, err := loadPhotoRetentionPolicy(h.db, association.TenantID)
	if err != nil {
		customerError(c, http.StatusServiceUnavailable, "unavailable", "Photo delivery is not configured")
		return
	}
	photoURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), key)
	if err != nil || !safeCustomerPhotoURL(photoURL) {
		customerError(c, http.StatusServiceUnavailable, "unavailable", "Photo delivery is not configured")
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": photoURL, "expiresInSeconds": policy.SignedTTLSeconds})
}

// IssueClaim creates the short-lived QR payload an operator can show to a
// customer. It is kept under the customer API namespace so the miniapp and
// operator UI share one migration contract, but it requires operator JWT auth
// at route registration time.
func (h *CustomerHandler) IssueClaim(c *gin.Context) {
	var input struct {
		OrderID string `json:"orderId"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || strings.TrimSpace(input.OrderID) == "" {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid order")
		return
	}
	userID := strings.TrimSpace(c.GetString("user_id"))
	role := c.GetString("user_role")
	if userID == "" || (role != "user" && role != "admin" && role != "super_admin") {
		customerError(c, http.StatusForbidden, "forbidden", "Access denied")
		return
	}
	var order models.PrintOrder
	if err := h.db.Where("id = ?", input.OrderID).First(&order).Error; err != nil {
		customerError(c, http.StatusNotFound, "not_found", "Order not found")
		return
	}
	if role != "super_admin" && order.TenantID != GetTenantID(c) {
		customerError(c, http.StatusForbidden, "forbidden", "Access denied")
		return
	}
	if role == "user" && order.UserID != userID {
		customerError(c, http.StatusForbidden, "forbidden", "Access denied")
		return
	}
	token, err := customerClaimToken()
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue album code")
		return
	}
	policy, err := loadPhotoRetentionPolicy(h.db, order.TenantID)
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to load photo retention policy")
		return
	}
	now := time.Now()
	expiresAt := now.Add(time.Duration(policy.ClaimTTLSeconds) * time.Second)
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL", order.TenantID, order.ID).Delete(&models.CustomerAlbumClaim{}).Error; err != nil {
			return err
		}
		return tx.Create(&models.CustomerAlbumClaim{
			TokenHash: customeridentity.HashToken(token),
			TenantID:  order.TenantID,
			OrderID:   order.ID,
			IssuerID:  userID,
			ExpiresAt: expiresAt,
		}).Error
	})
	if err != nil {
		customerError(c, http.StatusInternalServerError, "unavailable", "Unable to issue album code")
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": token, "expiresAt": expiresAt})
}

func (h *CustomerHandler) CreateAccountLink(c *gin.Context) {
	if !emptyCustomerObject(c) {
		return
	}
	link, err := h.identities.CreateLink(customerSession(c).CustomerID)
	if err != nil {
		customerLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": link.ID, "token": link.Token, "expiresAt": link.ExpiresAt})
}

func (h *CustomerHandler) JoinAccountLink(c *gin.Context) {
	var input struct {
		Token string `json:"token"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF || !customeridentity.ValidToken(input.Token) {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid account link")
		return
	}
	link, err := h.identities.JoinLink(customerSession(c).CustomerID, input.Token)
	if err != nil {
		customerLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": link.ID, "status": link.Status})
}

func (h *CustomerHandler) GetAccountLink(c *gin.Context) {
	link, err := h.identities.Link(customerSession(c).CustomerID, c.Param("id"))
	if err != nil {
		customerLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": link.ID, "status": link.Status, "expiresAt": link.ExpiresAt, "otherProviders": link.OtherProviders})
}

func (h *CustomerHandler) ConfirmAccountLink(c *gin.Context) {
	if !emptyCustomerObject(c) {
		return
	}
	link, err := h.identities.ConfirmLink(customerSession(c).CustomerID, c.Param("id"))
	if err != nil {
		customerLinkError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": link.ID, "status": link.Status})
}

func (h *CustomerHandler) findCustomerAlbum(customerID, orderID string) (*models.CustomerAlbum, error) {
	var association models.CustomerAlbum
	if err := h.db.Where("customer_id = ? AND order_id = ?", customerID, strings.TrimSpace(orderID)).First(&association).Error; err != nil {
		return nil, err
	}
	blocked, err := photoDeliveryCollectionBlocked(h.db, association.TenantID, association.OrderID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, gorm.ErrRecordNotFound
	}
	return &association, nil
}

func (h *CustomerHandler) loadCustomerOrder(tenantID, orderID string) (*models.PrintOrder, error) {
	var order models.PrintOrder
	err := h.db.Where("id = ? AND tenant_id = ?", orderID, tenantID).
		Preload("Album").Preload("Items", func(db *gorm.DB) *gorm.DB { return db.Order("created_at ASC, id ASC") }).Preload("Items.Image").Preload("Payment").Preload("PrinterDevice").First(&order).Error
	return &order, err
}

func (h *CustomerHandler) customerAlbum(association models.CustomerAlbum) (gin.H, error) {
	blocked, err := photoDeliveryCollectionBlocked(h.db, association.TenantID, association.OrderID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, gorm.ErrRecordNotFound
	}
	order, err := h.loadCustomerOrder(association.TenantID, association.OrderID)
	if err != nil {
		return nil, err
	}
	photoIndices := make([]int, 0, len(order.Items))
	originalsReady := len(order.Items) > 0
	for index, item := range order.Items {
		if strings.TrimSpace(item.Image.StorageKey) == "" {
			originalsReady = false
		}
		if strings.TrimSpace(item.Image.StorageKey) != "" || item.Image.ThumbnailStorageKey != "" {
			photoIndices = append(photoIndices, index)
		}
	}
	amountMinor := int64(order.TotalAmount*100 + 0.5)
	currency, paymentStatus := "CNY", "unpaid"
	if order.Payment != nil {
		if strings.TrimSpace(order.Payment.Currency) != "" {
			currency = order.Payment.Currency
		}
		paymentStatus = order.Payment.Status
	}
	paid := paymentStatus == "success"
	deviceName := order.Album.Name
	if order.PrinterDevice != nil && strings.TrimSpace(order.PrinterDevice.Name) != "" {
		deviceName = order.PrinterDevice.Name
	}
	mode := order.PrintMode
	if mode != "immediate" && mode != "deferred" {
		mode = "immediate"
		if order.PrinterDeviceID != nil && strings.TrimSpace(*order.PrinterDeviceID) != "" {
			if setting, settingErr := loadDevicePrintSetting(h.db, strings.TrimSpace(*order.PrinterDeviceID), order.TenantID); settingErr == nil {
				mode = setting.Mode
			}
		}
	}
	copies := order.PrintCopies
	if copies < 1 {
		copies = 1
	}
	for _, item := range order.Items {
		if item.Quantity > copies {
			copies = item.Quantity
		}
	}
	return gin.H{
		"orderId":         order.ID,
		"deviceName":      deviceName,
		"amountMinor":     amountMinor,
		"currency":        currency,
		"photoIndices":    photoIndices,
		"availablePhotos": len(photoIndices),
		"photoCount":      len(order.Items),
		"paid":            paid,
		"ready":           paid && originalsReady && order.Status != "cancelled",
		"mode":            mode,
		"copies":          copies,
		"paymentStatus":   paymentStatus,
		"printState":      order.Status,
	}, nil
}

func customerNotFound(c *gin.Context, err error, message string) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		customerError(c, http.StatusNotFound, "not_found", message)
		return
	}
	customerError(c, http.StatusInternalServerError, "unavailable", message)
}

func emptyCustomerObject(c *gin.Context) bool {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var value map[string]any
	var trailing any
	if err := decoder.Decode(&value); err != nil || decoder.Decode(&trailing) != io.EOF || value == nil || len(value) != 0 {
		customerError(c, http.StatusUnprocessableEntity, "invalid_request", "Invalid request")
		return false
	}
	return true
}

func customerLinkError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, customeridentity.ErrLinkUnavailable):
		customerError(c, http.StatusNotFound, "not_found", "Account link is unavailable")
	case errors.Is(err, customeridentity.ErrLinkConflict):
		customerError(c, http.StatusConflict, "conflict", "Account link conflicts")
	case errors.Is(err, customeridentity.ErrLinkNotReady):
		customerError(c, http.StatusConflict, "conflict", "Account link is not ready")
	default:
		customerError(c, http.StatusServiceUnavailable, "unavailable", "Account link is unavailable")
	}
}

func validCustomerRequestKey(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || trimmed != value || len(value) > 256 {
		return false
	}
	for _, char := range value {
		if char < 0x21 || char > 0x7e {
			return false
		}
	}
	return true
}

func safeCustomerPhotoURL(value string) bool {
	parsed, err := url.Parse(strings.TrimSpace(value))
	return err == nil && parsed.Scheme == "https" && parsed.User == nil && parsed.Host != ""
}

func customerClaimToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func customerSession(c *gin.Context) customeridentity.ActiveSession {
	value, exists := c.Get("customer_session")
	if !exists {
		return customeridentity.ActiveSession{}
	}
	session, _ := value.(customeridentity.ActiveSession)
	return session
}

func customerError(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": gin.H{"code": code, "message": message}})
}
