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
		"paymentMode": "simulation",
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
	if key == "" {
		customerError(c, http.StatusNotFound, "not_found", "Photo unavailable")
		return
	}
	photoURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), key)
	if err != nil || !safeCustomerPhotoURL(photoURL) {
		customerError(c, http.StatusServiceUnavailable, "unavailable", "Photo delivery is not configured")
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": photoURL, "expiresInSeconds": 60})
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
	now := time.Now()
	expiresAt := now.Add(10 * time.Minute)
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
	return &association, nil
}

func (h *CustomerHandler) loadCustomerOrder(tenantID, orderID string) (*models.PrintOrder, error) {
	var order models.PrintOrder
	err := h.db.Where("id = ? AND tenant_id = ?", orderID, tenantID).
		Preload("Album").Preload("Items").Preload("Items.Image").Preload("Payment").Preload("PrinterDevice").First(&order).Error
	return &order, err
}

func (h *CustomerHandler) customerAlbum(association models.CustomerAlbum) (gin.H, error) {
	order, err := h.loadCustomerOrder(association.TenantID, association.OrderID)
	if err != nil {
		return nil, err
	}
	photoIndices := make([]int, 0, len(order.Items))
	for index, item := range order.Items {
		if strings.TrimSpace(item.Image.StorageKey) != "" {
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
	copies := 1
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
		"ready":           paid && len(photoIndices) == len(order.Items) && order.Status != "cancelled",
		"mode":            "immediate",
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
