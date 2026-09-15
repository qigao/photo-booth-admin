package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	paymentsvc "github.com/besscroft/picimpact/backend/internal/services/payment"
	"github.com/besscroft/picimpact/backend/internal/services/secretbox"
	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupPaymentTestRouter() (*gin.Engine, *PaymentHandler, func()) {
	os.Setenv("JWT_SECRET", "test-secret")
	os.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	originalConfigDB := database.ConfigDB
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.OpenIDAccount{},
		&models.CustomerAccount{},
		&models.CustomerPlatformIdentity{},
		&models.CustomerAlbum{},
		&models.PrinterDevice{},
		&models.PrintOrder{},
		&models.Payment{},
		&models.PaymentLog{},
		&models.PaymentSplit{},
		&models.PaymentConfig{},
		&models.PaymentPartner{},
		&models.PaymentRefundRequest{},
		&models.PrintCompensation{},
		&models.AuditLog{},
		&models.Station{},
		&models.PrintFulfillment{},
		&models.PrintJob{},
		&models.SystemConfig{},
		&models.MQTTPrincipal{},
		&models.DeviceCommandOutbox{},
	)
	_ = deviceoutbox.Configure(db, func(context.Context, string, []byte) error { return nil }, deviceoutbox.Options{
		MaxPendingCommands: 100,
		TTL:                time.Hour,
	})

	cleanup := func() {
		database.DB = originalDB
		database.ConfigDB = originalConfigDB
	}

	return r, &PaymentHandler{}, cleanup
}

func createTestDeviceMQTTPrincipal(t *testing.T, tenantID, ownerType, deviceID string) {
	t.Helper()
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: deviceID, TenantID: tenantID, OwnerType: ownerType, OwnerID: deviceID,
		Username: deviceID, Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
}

func createEncryptedWechatPaymentConfig(t *testing.T, tenantID string) {
	t.Helper()
	configData, err := (&models.WeChatConfig{
		MchID:       "1900000109",
		APIV3Key:    "0123456789abcdef0123456789abcdef",
		SerialNo:    "serial-1",
		PublicKeyID: "PUB_KEY_ID_TEST",
		PublicKey:   "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----",
	}).ToJSON()
	assert.NoError(t, err)
	config := models.PaymentConfig{
		TenantID:    tenantID,
		GatewayType: "wechat",
		AppID:       "wx-app-id",
		IsEnabled:   true,
		PrivateKey:  "wechat-private-key",
		ConfigData:  configData,
	}
	assert.NoError(t, encryptPaymentConfigForStorage(&config))
	assert.NoError(t, database.DB.Create(&config).Error)
}

type stubPaymentService struct {
	createAlipayWeb       func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	createPaypalNative    func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	createPaypalWeb       func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	capturePaypalOrder    func(ctx context.Context, config *models.PaymentConfig, orderID string) (*paymentsvc.PaypalCaptureResult, error)
	createWechatWeb       func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	closeOrder            func(ctx context.Context, config *models.PaymentConfig, paymentID string) error
	refundOrder           func(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error
	queryOrder            func(ctx context.Context, config *models.PaymentConfig, paymentID string) (string, error)
	queryRefund           func(ctx context.Context, config *models.PaymentConfig, paymentID string) (*paymentsvc.RefundQueryResult, error)
	queryPayoutStatus     func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.PayoutStatusRequest) (map[string]any, error)
	registerSplitPartner  func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error)
	unregisterPartner     func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error)
	querySplitPartners    func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerQueryRequest) (map[string]any, error)
	querySplitPartnerRate func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRateQueryRequest) (map[string]any, error)
	executeProfitShare    func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareRequest) (*paymentsvc.ProfitShareExecutionResult, error)
	queryProfitShare      func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareQueryRequest) (map[string]any, error)
	returnProfitShare     func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareReturnRequest) (map[string]any, error)
	queryProfitReturn     func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareReturnQueryRequest) (map[string]any, error)
	unfreezeProfitShare   func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareUnfreezeRequest) (map[string]any, error)
	queryUnsplitAmount    func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareUnsplitAmountRequest) (map[string]any, error)
}

func (s *stubPaymentService) CreateAlipayNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	return "", nil
}

func (s *stubPaymentService) CreateAlipayWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	if s.createAlipayWeb != nil {
		return s.createAlipayWeb(ctx, config, orderID, amount, title)
	}
	return "", nil
}

func (s *stubPaymentService) CreatePaypalNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	if s.createPaypalNative != nil {
		return s.createPaypalNative(ctx, config, orderID, amount, title)
	}
	return "", nil
}

func (s *stubPaymentService) CreatePaypalWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	if s.createPaypalWeb != nil {
		return s.createPaypalWeb(ctx, config, orderID, amount, title)
	}
	return "", nil
}

func (s *stubPaymentService) CapturePaypalOrder(ctx context.Context, config *models.PaymentConfig, orderID string) (*paymentsvc.PaypalCaptureResult, error) {
	if s.capturePaypalOrder != nil {
		return s.capturePaypalOrder(ctx, config, orderID)
	}
	return &paymentsvc.PaypalCaptureResult{}, nil
}

func (s *stubPaymentService) CreateWechatNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	return "", nil
}

func (s *stubPaymentService) CreateWechatWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	if s.createWechatWeb != nil {
		return s.createWechatWeb(ctx, config, orderID, amount, title)
	}
	return "", nil
}

func (s *stubPaymentService) RefundOrder(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error {
	if s.refundOrder != nil {
		return s.refundOrder(ctx, config, paymentID, totalAmount, refundAmount, reason)
	}
	return nil
}

func (s *stubPaymentService) QueryOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) (string, error) {
	if s.queryOrder != nil {
		return s.queryOrder(ctx, config, paymentID)
	}
	return "", nil
}

func (s *stubPaymentService) QueryRefund(ctx context.Context, config *models.PaymentConfig, paymentID string) (*paymentsvc.RefundQueryResult, error) {
	if s.queryRefund != nil {
		return s.queryRefund(ctx, config, paymentID)
	}
	return &paymentsvc.RefundQueryResult{}, nil
}

func (s *stubPaymentService) CloseOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) error {
	if s.closeOrder != nil {
		return s.closeOrder(ctx, config, paymentID)
	}
	return nil
}

func (s *stubPaymentService) GetBillDownloadURL(ctx context.Context, config *models.PaymentConfig, req paymentsvc.BillRequest) (map[string]any, error) {
	return nil, nil
}

func (s *stubPaymentService) CreatePayout(ctx context.Context, config *models.PaymentConfig, req paymentsvc.PayoutRequest) (map[string]any, error) {
	return nil, nil
}

func (s *stubPaymentService) QueryPayoutStatus(ctx context.Context, config *models.PaymentConfig, req paymentsvc.PayoutStatusRequest) (map[string]any, error) {
	if s.queryPayoutStatus != nil {
		return s.queryPayoutStatus(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) RegisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error) {
	if s.registerSplitPartner != nil {
		return s.registerSplitPartner(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) UnregisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error) {
	if s.unregisterPartner != nil {
		return s.unregisterPartner(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) QuerySplitPartners(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerQueryRequest) (map[string]any, error) {
	if s.querySplitPartners != nil {
		return s.querySplitPartners(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) QuerySplitPartnerRate(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRateQueryRequest) (map[string]any, error) {
	if s.querySplitPartnerRate != nil {
		return s.querySplitPartnerRate(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) ExecuteProfitShare(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareRequest) (*paymentsvc.ProfitShareExecutionResult, error) {
	if s.executeProfitShare != nil {
		return s.executeProfitShare(ctx, config, req)
	}
	return &paymentsvc.ProfitShareExecutionResult{}, nil
}

func (s *stubPaymentService) QueryProfitShare(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareQueryRequest) (map[string]any, error) {
	if s.queryProfitShare != nil {
		return s.queryProfitShare(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) ReturnProfitShare(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareReturnRequest) (map[string]any, error) {
	if s.returnProfitShare != nil {
		return s.returnProfitShare(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) QueryProfitShareReturn(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareReturnQueryRequest) (map[string]any, error) {
	if s.queryProfitReturn != nil {
		return s.queryProfitReturn(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) UnfreezeProfitShare(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareUnfreezeRequest) (map[string]any, error) {
	if s.unfreezeProfitShare != nil {
		return s.unfreezeProfitShare(ctx, config, req)
	}
	return map[string]any{}, nil
}

func (s *stubPaymentService) QueryProfitShareUnsplitAmount(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareUnsplitAmountRequest) (map[string]any, error) {
	if s.queryUnsplitAmount != nil {
		return s.queryUnsplitAmount(ctx, config, req)
	}
	return map[string]any{}, nil
}

func TestCapturePaypalPaymentStoresCaptureIDAndMarksPaid(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		capturePaypalOrder: func(ctx context.Context, config *models.PaymentConfig, orderID string) (*paymentsvc.PaypalCaptureResult, error) {
			assert.Equal(t, "paypal", config.GatewayType)
			assert.Equal(t, "PAYPAL_ORDER:PAYPAL-ORDER-1", orderID)
			return &paymentsvc.PaypalCaptureResult{
				OrderID:   "PAYPAL-ORDER-1",
				CaptureID: "PAYPAL-CAPTURE-1",
				Status:    "COMPLETED",
				Raw:       map[string]any{"status": "COMPLETED"},
			}, nil
		},
	}
	r.POST("/api/payments/:id/paypal/capture", handler.CapturePaypalPayment)

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:          "order-paypal-capture",
		TenantID:    "tenant-a",
		Status:      "created",
		TotalAmount: 9.9,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:         "pay-paypal-1",
		OrderID:    "order-paypal-capture",
		TenantID:   "tenant-a",
		Provider:   "paypal",
		Amount:     9.9,
		Status:     "pending",
		ExternalID: "PAYPAL_ORDER:PAYPAL-ORDER-1",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.PrintOrder{}).Where("id = ?", "order-paypal-capture").Update("payment_id", "pay-paypal-1").Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "paypal",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/pay-paypal-1/paypal/capture", strings.NewReader(`{"token":"PAYPAL-ORDER-1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "pay-paypal-1").Error)
	assert.Equal(t, "success", paymentRec.Status)
	assert.Equal(t, "PAYPAL_CAPTURE:PAYPAL-CAPTURE-1", paymentRec.ExternalID)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-paypal-capture").Error)
	assert.Equal(t, "paid", order.Status)
}

func TestCheckPaymentStatusRequiresAuthorizedAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/:id/status", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.CheckPaymentStatus(c)
	})

	database.DB.Create(&models.PrintOrder{ID: "order-1", UserID: "owner-1", TenantID: "tenant-a", StoreID: "store-a", Status: "created"})
	database.DB.Create(&models.Payment{ID: "payment-1", OrderID: "order-1", TenantID: "tenant-a", Status: "pending"})

	t.Run("Owner can read payment status", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/payments/payment-1/status?user_id=owner-1", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("Different user is rejected", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/payments/payment-1/status?user_id=intruder", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestRefundPaymentRequiresOperatorAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/:id/refund", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.RefundPayment(c)
	})

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-refund-1",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-refund-1",
		OrderID:  "order-refund-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "success",
		Amount:   20,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-1/refund?user_id=owner-1&role=user", strings.NewReader(`{"amount":20}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRefundPaymentUsesDecryptedGatewayConfig(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	called := false
	handler.paymentSvc = &stubPaymentService{
		refundOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error {
			called = true
			assert.Equal(t, "payment-refund-ok", paymentID)
			assert.Equal(t, "wechat", config.GatewayType)
			assert.Equal(t, "wechat-private-key", config.PrivateKey)
			var wc models.WeChatConfig
			assert.NoError(t, json.Unmarshal(config.ConfigData, &wc))
			assert.Equal(t, "0123456789abcdef0123456789abcdef", wc.APIV3Key)
			assert.Equal(t, 20.0, totalAmount)
			assert.Equal(t, 12.5, refundAmount)
			assert.Equal(t, "customer request", reason)
			return nil
		},
	}

	r.POST("/api/payments/:id/refund", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.RefundPayment(c)
	})

	createEncryptedWechatPaymentConfig(t, "tenant-a")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-refund-ok",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-refund-ok",
		OrderID:  "order-refund-ok",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "success",
		Amount:   20,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-ok/refund", strings.NewReader(`{"amount":12.5,"reason":"customer request"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-refund-ok").Error)
	assert.Equal(t, "refunded", paymentRec.Status)

	var refundRequest models.PaymentRefundRequest
	require.NoError(t, database.DB.First(&refundRequest, "payment_id = ?", "payment-refund-ok").Error)
	assert.Equal(t, "processed", refundRequest.Status)
	assert.Equal(t, "admin-1", refundRequest.RequestedBy)
	assert.Equal(t, "admin-1", refundRequest.ApprovedBy)
	assert.Equal(t, 12.5, refundRequest.Amount)
	assert.Equal(t, "customer request", refundRequest.Reason)
	assert.NotNil(t, refundRequest.ProcessedAt)
}

func TestClosePaymentAllowsOrderOwner(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		closeOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string) error {
			assert.Equal(t, "payment-close-owner-1", paymentID)
			assert.Equal(t, "wechat", config.GatewayType)
			return nil
		},
	}

	r.POST("/api/payments/:id/close", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.ClosePayment(c)
	})

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-close-owner-1",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		Status:   "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-close-owner-1",
		OrderID:  "order-close-owner-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "pending",
		Amount:   12,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-close-owner-1/close?user_id=owner-1&role=user", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-close-owner-1").Error)
	assert.Equal(t, "closed", paymentRec.Status)
	assert.Equal(t, "MANUAL_CLOSE", paymentRec.RawCallback)
}

func TestClosePublicGalleryPaymentClosesPendingPayment(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		closeOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string) error {
			assert.Equal(t, "payment-close-public-1", paymentID)
			assert.Equal(t, "alipay", config.GatewayType)
			return nil
		},
	}

	r.POST("/api/tenant/gallery/:slug/cancel-payment/:id", handler.ClosePublicGalleryPayment)

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID:   "tenant-public-close",
		Slug: "demo-tenant",
		Name: "Demo Tenant",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-close-public-1",
		TenantID:  "tenant-public-close",
		AlbumID:   "album-close-public-1",
		PaymentID: "payment-close-public-1",
		Status:    "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-close-public-1",
		OrderID:  "order-close-public-1",
		TenantID: "tenant-public-close",
		Provider: "alipay",
		Status:   "pending",
		Amount:   18,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-public-close",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/tenant/gallery/demo-tenant/cancel-payment/payment-close-public-1",
		strings.NewReader(`{"album_id":"album-close-public-1"}`),
	)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-close-public-1").Error)
	assert.Equal(t, "closed", paymentRec.Status)
	assert.Equal(t, "PUBLIC_RETURN_CLOSE", paymentRec.RawCallback)
}

func TestRefundPaymentRejectsPrinterStoreAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/:id/refund", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "printer_store"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.RefundPayment(c)
	})

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-refund-2",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-refund-2",
		OrderID:  "order-refund-2",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "success",
		Amount:   20,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-2/refund?user_id=store-a&role=printer_store", strings.NewReader(`{"amount":20}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCheckRefundStatusRequiresAuthorizedAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/:id/refund-status", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.CheckRefundStatus(c)
	})

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-refund-status-1",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-refund-status-1",
		OrderID:  "order-refund-status-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "refunded",
	}).Error)

	t.Run("Owner can query refund status", func(t *testing.T) {
		handler.paymentSvc = &stubPaymentService{
			queryRefund: func(ctx context.Context, config *models.PaymentConfig, paymentID string) (*paymentsvc.RefundQueryResult, error) {
				return &paymentsvc.RefundQueryResult{
					MerchantRefundNo: "R_payment-refund-status-1",
					GatewayRefundID:  "wx-refund-1",
					Status:           "SUCCESS",
					SuccessTime:      "2026-04-20T08:00:00+08:00",
					RefundAmount:     12.5,
					Raw:              map[string]any{"status": "SUCCESS"},
				}, nil
			},
		}
		assert.NoError(t, database.DB.Create(&models.PaymentConfig{
			TenantID:    "tenant-a",
			GatewayType: "wechat",
			IsEnabled:   true,
		}).Error)

		req := httptest.NewRequest(http.MethodGet, "/api/payments/payment-refund-status-1/refund-status?user_id=owner-1", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp map[string]any
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "R_payment-refund-status-1", resp["merchant_refund_no"])
		assert.Equal(t, "wx-refund-1", resp["gateway_refund_id"])
		assert.Equal(t, "SUCCESS", resp["refund_status"])
	})

	t.Run("Different user is rejected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/payments/payment-refund-status-1/refund-status?user_id=intruder", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestCreateRefundRequestLeavesRefundPendingForIndependentReview(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		refundOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error {
			assert.Equal(t, "payment-refund-request-1", paymentID)
			assert.Equal(t, 30.0, totalAmount)
			assert.Equal(t, 12.5, refundAmount)
			assert.Equal(t, "Customer changed order", reason)
			return nil
		},
	}

	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", c.Query("user_id"))
		c.Set("user_role", c.DefaultQuery("role", "user"))
		c.Set("tenant_id", c.DefaultQuery("tenant_id", "tenant-a"))
		handler.CreateRefundRequest(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "camera-refund-request", TenantID: "tenant-a", Name: "Refund Camera",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerStation, "camera-refund-request")
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "config-refund-request-1", TenantID: "tenant-a", GatewayType: "alipay", IsEnabled: true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-refund-request-1",
		UserID:   "owner-1",
		DeviceID: "camera-refund-request",
		TenantID: "tenant-a",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-refund-request-1", OrderID: "order-refund-request-1", TenantID: "tenant-a",
		Provider: "alipay", PaymentConfigID: "config-refund-request-1", Status: "success", Amount: 30,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-request-1/refund-requests?user_id=owner-1&role=user", strings.NewReader(`{"amount":12.5,"reason":"Customer changed order"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusCreated, w.Code)

	var refundRequest models.PaymentRefundRequest
	assert.NoError(t, database.DB.First(&refundRequest, "payment_id = ?", "payment-refund-request-1").Error)
	assert.Equal(t, "pending", refundRequest.Status)
	assert.Empty(t, refundRequest.ApprovedBy)
	assert.Nil(t, refundRequest.ProcessedAt)
	assert.Equal(t, 12.5, refundRequest.Amount)
	assert.Equal(t, "Customer changed order", refundRequest.Reason)

	var paymentRec models.Payment
	require.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-refund-request-1").Error)
	assert.Equal(t, "success", paymentRec.Status)

	var outbox models.DeviceCommandOutbox
	assert.Error(t, database.DB.First(&outbox, "message_id = ?", "payment:payment-refund-request-1:refunded").Error)
}

func TestSuperAdminRefundRequestHonorsSelectedTenant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	handler.paymentSvc = &stubPaymentService{}
	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		handler.CreateRefundRequest(c)
	})
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-super-scope", TenantID: "tenant-b", Provider: "dummy", Status: "success", Amount: 10,
	}).Error)

	body := strings.NewReader(`{"amount":5,"reason":"Selected tenant refund"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-super-scope/refund-requests?tenant_id=tenant-a", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body = strings.NewReader(`{"amount":5,"reason":"Selected tenant refund"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/payments/payment-super-scope/refund-requests?tenant_id=tenant-b", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestCreateRefundRequestDoesNotCallGatewayBeforeReview(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		refundOrder: func(context.Context, *models.PaymentConfig, string, float64, float64, string) error {
			return context.DeadlineExceeded
		},
	}
	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", "owner-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		handler.CreateRefundRequest(c)
	})

	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "config-refund-failure-1", TenantID: "tenant-a", GatewayType: "alipay", IsEnabled: true,
	}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-refund-failure-1", UserID: "owner-1", TenantID: "tenant-a", Status: "paid",
	}).Error)
	require.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-refund-failure-1", OrderID: "order-refund-failure-1", TenantID: "tenant-a",
		Provider: "alipay", PaymentConfigID: "config-refund-failure-1", Status: "success", Amount: 30,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-failure-1/refund-requests", strings.NewReader(`{"amount":12.5,"reason":"Customer changed order"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	var refundRequest models.PaymentRefundRequest
	require.NoError(t, database.DB.First(&refundRequest, "payment_id = ?", "payment-refund-failure-1").Error)
	assert.Equal(t, "pending", refundRequest.Status)
	assert.Empty(t, refundRequest.ApprovedBy)
	assert.Nil(t, refundRequest.ProcessedAt)
	var paymentRec models.Payment
	require.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-refund-failure-1").Error)
	assert.Equal(t, "success", paymentRec.Status)
}

func TestReviewRefundRequestApprovesAndRefundsPayment(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		refundOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error {
			assert.Equal(t, "payment-review-refund-1", paymentID)
			assert.Equal(t, 18.0, refundAmount)
			assert.Equal(t, "Requested by customer", reason)
			return nil
		},
	}

	r.POST("/api/payments/refund-requests/:id/review", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.ReviewRefundRequest(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-review-refund-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "success",
		Amount:   18,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentRefundRequest{
		ID:          "refund-review-1",
		PaymentID:   "payment-review-refund-1",
		TenantID:    "tenant-a",
		Provider:    "wechat",
		RequestedBy: "owner-1",
		Amount:      18,
		Reason:      "Requested by customer",
		Status:      "pending",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/refund-review-1/review", strings.NewReader(`{"action":"approve","note":"Approved by finance"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-review-refund-1").Error)
	assert.Equal(t, "refunded", paymentRec.Status)

	var refundRequest models.PaymentRefundRequest
	assert.NoError(t, database.DB.First(&refundRequest, "id = ?", "refund-review-1").Error)
	assert.Equal(t, "processed", refundRequest.Status)
	assert.Equal(t, "admin-1", refundRequest.ApprovedBy)
}

func TestSuperAdminReviewRefundHonorsSelectedTenant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	handler.paymentSvc = &stubPaymentService{}
	r.POST("/api/payments/refund-requests/:id/review", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		handler.ReviewRefundRequest(c)
	})
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-review-super-scope", TenantID: "tenant-b", Provider: "dummy", Status: "success", Amount: 10,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentRefundRequest{
		ID: "refund-review-super-scope", PaymentID: "payment-review-super-scope", TenantID: "tenant-b", Provider: "dummy",
		RequestedBy: "owner-1", Amount: 10, Reason: "Selected tenant review", Status: "pending",
	}).Error)

	body := strings.NewReader(`{"action":"approve","note":"Wrong scope"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/refund-review-super-scope/review?tenant_id=tenant-a", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body = strings.NewReader(`{"action":"approve","note":"Selected tenant review"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/refund-review-super-scope/review?tenant_id=tenant-b", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestReviewRefundRequestRejectsAccountantAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/refund-requests/:id/review", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.ReviewRefundRequest(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentRefundRequest{
		ID:          "refund-review-accountant-1",
		PaymentID:   "payment-review-accountant-1",
		TenantID:    "tenant-a",
		Provider:    "wechat",
		RequestedBy: "owner-1",
		Amount:      12,
		Reason:      "Customer requested refund",
		Status:      "pending",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/refund-requests/refund-review-accountant-1/review", strings.NewReader(`{"action":"approve","note":"Nope"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCreateRefundRequestRejectsAccountantAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/:id/refund-requests", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.CreateRefundRequest(c)
	})

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-refund-request-accountant-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "success",
		Amount:   30,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-refund-request-accountant-1/refund-requests", strings.NewReader(`{"amount":12.5,"reason":"Customer changed order"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestListPartnersReturnsTenantScopedPartners(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/partners", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.ListPartners(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentPartner{
		ID:              "partner-1",
		TenantID:        "tenant-a",
		GatewayType:     "wechat",
		ReceiverAccount: "wx-openid-1",
		ReceiverName:    "Store A",
		ReceiverType:    "PERSONAL_OPENID",
		RelationType:    "SUPPLIER",
		Status:          "active",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentPartner{
		ID:              "partner-2",
		TenantID:        "tenant-b",
		GatewayType:     "alipay",
		ReceiverAccount: "2088",
		ReceiverName:    "Store B",
		IdentityType:    "userId",
		RelationType:    "PARTNER",
		Status:          "active",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/partners", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Partners []models.PaymentPartner `json:"partners"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Partners, 1) {
		assert.Equal(t, "partner-1", resp.Partners[0].ID)
	}
}

func TestListPartnersAllowsSuperAdminToViewAllTenants(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/partners", func(c *gin.Context) {
		c.Set("user_id", "root-1")
		c.Set("user_role", "super_admin")
		handler.ListPartners(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-b", Name: "Tenant B", Slug: "tenant-b"}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentPartner{
		ID:              "partner-global-1",
		TenantID:        "tenant-a",
		GatewayType:     "wechat",
		ReceiverAccount: "wx-openid-1",
		ReceiverName:    "Store A",
		ReceiverType:    "PERSONAL_OPENID",
		RelationType:    "SUPPLIER",
		Status:          "active",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentPartner{
		ID:              "partner-global-2",
		TenantID:        "tenant-b",
		GatewayType:     "alipay",
		ReceiverAccount: "2088",
		ReceiverName:    "Store B",
		IdentityType:    "userId",
		RelationType:    "PARTNER",
		Status:          "inactive",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/partners", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Partners []struct {
			ID         string `json:"id"`
			TenantID   string `json:"tenant_id"`
			TenantName string `json:"tenant_name"`
		} `json:"partners"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Partners, 2) {
		names := []string{resp.Partners[0].TenantName, resp.Partners[1].TenantName}
		assert.ElementsMatch(t, []string{"Tenant A", "Tenant B"}, names)
	}
}

func TestRegisterPartnerPersistsAndUsesGatewayMetadata(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		registerSplitPartner: func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error) {
			assert.Equal(t, "alipay", config.GatewayType)
			assert.Equal(t, "2088-partner-1", req.ReceiverAccount)
			assert.Equal(t, "Store A", req.ReceiverName)
			assert.Equal(t, "userId", req.IdentityType)
			assert.Equal(t, "SUPPLIER", req.RelationType)
			assert.Equal(t, "bind memo", req.Memo)
			assert.Equal(t, "bind-req-1", req.OutRequestNo)
			return map[string]any{"result_code": "SUCCESS"}, nil
		},
	}

	r.POST("/api/payments/partners/register", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.RegisterPartner(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/partners/register", strings.NewReader(`{
		"gateway_type":"alipay",
		"receiver_account":"2088-partner-1",
		"receiver_name":"Store A",
		"identity_type":"userId",
		"relation_type":"SUPPLIER",
		"memo":"bind memo",
		"out_request_no":"bind-req-1"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var partner models.PaymentPartner
	assert.NoError(t, database.DB.First(&partner, "tenant_id = ? AND receiver_account = ?", "tenant-a", "2088-partner-1").Error)
	assert.Equal(t, "active", partner.Status)
	assert.Equal(t, "SUPPLIER", partner.RelationType)
}

func TestUnregisterPartnerMarksPartnerInactive(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		unregisterPartner: func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.SplitPartnerRequest) (map[string]any, error) {
			assert.Equal(t, "wechat", config.GatewayType)
			assert.Equal(t, "openid-1", req.ReceiverAccount)
			assert.Equal(t, "PERSONAL_OPENID", req.ReceiverType)
			return map[string]any{"result": "SUCCESS"}, nil
		},
	}

	r.POST("/api/payments/partners/unregister", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UnregisterPartner(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentPartner{
		ID:              "partner-unreg-1",
		TenantID:        "tenant-a",
		GatewayType:     "wechat",
		ReceiverAccount: "openid-1",
		ReceiverType:    "PERSONAL_OPENID",
		RelationType:    "SUPPLIER",
		Status:          "active",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/partners/unregister", strings.NewReader(`{
		"gateway_type":"wechat",
		"receiver_account":"openid-1"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var partner models.PaymentPartner
	assert.NoError(t, database.DB.First(&partner, "id = ?", "partner-unreg-1").Error)
	assert.Equal(t, "inactive", partner.Status)
}

func TestRequestSplitUsesGatewayTransactionIDAndStoresMerchantOrderNo(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		executeProfitShare: func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareRequest) (*paymentsvc.ProfitShareExecutionResult, error) {
			assert.Equal(t, "wechat", config.GatewayType)
			assert.Equal(t, "wx-transaction-1", req.GatewayTransactionID)
			assert.Len(t, req.SplitDetails, 1)
			return &paymentsvc.ProfitShareExecutionResult{
				MerchantOrderNo: "split-req-1",
				GatewayOrderID:  "wx-split-order-1",
				Status:          "PROCESSING",
				Raw:             map[string]any{"state": "PROCESSING"},
			}, nil
		},
	}

	r.POST("/api/payments/:id/split", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.RequestSplit(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:         "payment-split-1",
		TenantID:   "tenant-a",
		Provider:   "wechat",
		Status:     "success",
		Amount:     10,
		ExternalID: "wx-transaction-1",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-split-1/split", strings.NewReader(`{
		"receivers":[{"account":"openid-1","amount":100,"description":"share"}]
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var splitRec models.PaymentSplit
	assert.NoError(t, database.DB.First(&splitRec, "payment_id = ?", "payment-split-1").Error)
	assert.Equal(t, "split-req-1", splitRec.ExternalID)
	assert.Equal(t, "PROCESSING", splitRec.Status)
}

func TestQuerySplitStatusFallsBackToLatestRecordedMerchantOrderNo(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		queryProfitShare: func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.ProfitShareQueryRequest) (map[string]any, error) {
			assert.Equal(t, "alipay", config.GatewayType)
			assert.Equal(t, "ali-trade-1", req.GatewayTransactionID)
			assert.Equal(t, "split-query-1", req.MerchantOrderNo)
			return map[string]any{"out_request_no": req.MerchantOrderNo, "status": "SUCCESS"}, nil
		},
	}

	r.GET("/api/payments/:id/split-status", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.QuerySplitStatus(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:         "payment-split-status-1",
		TenantID:   "tenant-a",
		Provider:   "alipay",
		Status:     "success",
		Amount:     20,
		ExternalID: "ali-trade-1",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentSplit{
		ID:         "split-history-1",
		PaymentID:  "payment-split-status-1",
		Receiver:   "2088",
		Amount:     5,
		Status:     "PROCESSING",
		ExternalID: "split-query-1",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/payment-split-status-1/split-status", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestGetSplitHistoryIncludesProviderAndReturnsTenantScopedRows(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/split-history", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.GetSplitHistory(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-1", Email: "store@example.com", TenantID: "tenant-a", Role: "printer_store"}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-split-a",
		UserID:   "user-a",
		TenantID: "tenant-a",
		StoreID:  "store-1",
		Status:   "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:         "payment-split-history-a",
		OrderID:    "order-split-a",
		TenantID:   "tenant-a",
		Provider:   "wechat",
		Status:     "success",
		Amount:     38.5,
		ExternalID: "wx-transaction-history-a",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentSplit{
		ID:         "split-history-a",
		PaymentID:  "payment-split-history-a",
		Receiver:   "openid-history-a",
		Amount:     12.3,
		Status:     "PROCESSING",
		ExternalID: "split-out-a",
	}).Error)

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:         "payment-split-history-b",
		OrderID:    "order-split-a",
		TenantID:   "tenant-a",
		Provider:   "alipay",
		Status:     "success",
		Amount:     20,
		ExternalID: "ali-transaction-history-b",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentSplit{
		ID:         "split-history-b",
		PaymentID:  "payment-split-history-b",
		Receiver:   "2088-history-b",
		Amount:     5,
		Status:     "SUCCESS",
		ExternalID: "split-out-b",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/split-history", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		History []struct {
			ID                   string  `json:"id"`
			PaymentID            string  `json:"payment_id"`
			Provider             string  `json:"provider"`
			PaymentStatus        string  `json:"payment_status"`
			GatewayTransactionID string  `json:"gateway_transaction_id"`
			ExternalID           string  `json:"external_id"`
			TenantName           string  `json:"tenant_name"`
			StoreEmail           string  `json:"store_email"`
			OrderTotal           float64 `json:"order_total"`
		} `json:"history"`
		Total int64 `json:"total"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.History, 2) {
		byID := map[string]struct {
			Provider             string
			PaymentStatus        string
			GatewayTransactionID string
			ExternalID           string
			TenantName           string
			StoreEmail           string
			OrderTotal           float64
		}{}
		for _, item := range resp.History {
			byID[item.ID] = struct {
				Provider             string
				PaymentStatus        string
				GatewayTransactionID string
				ExternalID           string
				TenantName           string
				StoreEmail           string
				OrderTotal           float64
			}{
				Provider:             item.Provider,
				PaymentStatus:        item.PaymentStatus,
				GatewayTransactionID: item.GatewayTransactionID,
				ExternalID:           item.ExternalID,
				TenantName:           item.TenantName,
				StoreEmail:           item.StoreEmail,
				OrderTotal:           item.OrderTotal,
			}
		}
		assert.Equal(t, "wechat", byID["split-history-a"].Provider)
		assert.Equal(t, "success", byID["split-history-a"].PaymentStatus)
		assert.Equal(t, "wx-transaction-history-a", byID["split-history-a"].GatewayTransactionID)
		assert.Equal(t, "split-out-a", byID["split-history-a"].ExternalID)
		assert.Equal(t, "Tenant A", byID["split-history-a"].TenantName)
		assert.Equal(t, "store@example.com", byID["split-history-a"].StoreEmail)
		assert.Equal(t, 38.5, byID["split-history-a"].OrderTotal)
		assert.Equal(t, "alipay", byID["split-history-b"].Provider)
	}
	assert.Equal(t, int64(2), resp.Total)
}

func TestReconcilePaymentRejectsCrossTenantAccess(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/:id/reconcile", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.ReconcilePayment(c)
	})

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-reconcile-1",
		TenantID: "tenant-b",
		Provider: "wechat",
		Status:   "pending",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-reconcile-1/reconcile", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestReconcilePaymentUsesDecryptedGatewayConfig(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	called := false
	handler.paymentSvc = &stubPaymentService{
		queryOrder: func(ctx context.Context, config *models.PaymentConfig, paymentID string) (string, error) {
			called = true
			assert.Equal(t, "payment-reconcile-ok", paymentID)
			assert.Equal(t, "wechat", config.GatewayType)
			assert.Equal(t, "wechat-private-key", config.PrivateKey)
			var wc models.WeChatConfig
			assert.NoError(t, json.Unmarshal(config.ConfigData, &wc))
			assert.Equal(t, "0123456789abcdef0123456789abcdef", wc.APIV3Key)
			return "SUCCESS", nil
		},
	}

	r.POST("/api/payments/:id/reconcile", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.ReconcilePayment(c)
	})

	createEncryptedWechatPaymentConfig(t, "tenant-a")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-reconcile-ok",
		UserID:   "owner-1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-reconcile-ok",
		OrderID:  "order-reconcile-ok",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "pending",
		Amount:   20,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-reconcile-ok/reconcile", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, called)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-reconcile-ok").Error)
	assert.Equal(t, "success", paymentRec.Status)
	assert.True(t, strings.HasPrefix(paymentRec.ExternalID, "RECONCILED_"))

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-reconcile-ok").Error)
	assert.Equal(t, "paid", order.Status)
}

func TestGetPayoutStatusSupportsAlipayTransferQuery(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		queryPayoutStatus: func(ctx context.Context, config *models.PaymentConfig, req paymentsvc.PayoutStatusRequest) (map[string]any, error) {
			assert.Equal(t, "alipay", config.GatewayType)
			assert.Equal(t, "ali-order-1", req.WithdrawID)
			assert.Equal(t, "out-biz-1", req.OutRequestNo)
			return map[string]any{
				"status":     "SUCCESS",
				"order_id":   req.WithdrawID,
				"out_biz_no": req.OutRequestNo,
				"provider":   config.GatewayType,
				"tenant_id":  config.TenantID,
			}, nil
		},
	}

	r.GET("/api/payments/payouts/status", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.GetPayoutStatus(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID:                       "tenant-a",
		Name:                     "Tenant A",
		Slug:                     "tenant-a",
		ActivePaymentEnvironment: "production",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:     "tenant-a",
		GatewayType:  "alipay",
		IsEnabled:    true,
		IsProduction: true,
		AppID:        "20260001",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/payouts/status?provider=alipay&withdraw_id=ali-order-1&out_request_no=out-biz-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Payout map[string]any `json:"payout"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "SUCCESS", resp.Payout["status"])
	assert.Equal(t, "ali-order-1", resp.Payout["order_id"])
	assert.Equal(t, "out-biz-1", resp.Payout["out_biz_no"])
}

func TestGetPayoutStatusRejectsNonFinanceRoles(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{}

	r.GET("/api/payments/payouts/status", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		handler.GetPayoutStatus(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/payouts/status?provider=alipay&out_request_no=out-biz-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetPaymentConfigsAllowsTenantAdminOwnTenant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.GetPaymentConfigs(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:       "tenant-a",
		GatewayType:    "wechat",
		IsEnabled:      true,
		DefaultPayMode: "web",
		AppID:          "tenant-a-app",
	}).Error)
	req := httptest.NewRequest(http.MethodGet, "/api/payments/configs", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Configs []PaymentConfigResponse `json:"configs"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Configs, 1) {
		assert.Equal(t, "tenant-a", resp.Configs[0].TenantID)
		assert.Empty(t, resp.Configs[0].NotifyURL)
	}
}

func TestGetPaymentConfigsAllowsSuperAdminToViewAllTenants(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "root-1")
		c.Set("user_role", "super_admin")
		handler.GetPaymentConfigs(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-b", Name: "Tenant B", Slug: "tenant-b"}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:       "tenant-a",
		GatewayType:    "wechat",
		IsEnabled:      true,
		DefaultPayMode: "web",
		AppID:          "tenant-a-app",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:       "tenant-b",
		GatewayType:    "alipay",
		IsEnabled:      false,
		DefaultPayMode: "native",
		AppID:          "tenant-b-app",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/configs?page=2&page_size=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Configs  []PaymentConfigResponse `json:"configs"`
		Total    int64                   `json:"total"`
		Page     int                     `json:"page"`
		PageSize int                     `json:"page_size"`
		Pages    int                     `json:"pages"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Configs, 1)
	assert.EqualValues(t, 2, resp.Total)
	assert.Equal(t, 2, resp.Page)
	assert.Equal(t, 1, resp.PageSize)
	assert.Equal(t, 2, resp.Pages)
}

func TestGetPaymentConfigsRejectsAccountant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.GetPaymentConfigs(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/configs", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetAvailablePaymentMethodsReturnsEnabledTenantProviders(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/options", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-options-a")
		handler.GetAvailablePaymentMethods(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-wechat",
		TenantID:       "tenant-options-a",
		GatewayType:    "wechat",
		AccountName:    "Wechat main",
		IsEnabled:      true,
		DefaultPayMode: "web",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-alipay",
		TenantID:       "tenant-options-a",
		GatewayType:    "alipay",
		IsEnabled:      true,
		DefaultPayMode: "native",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-paypal",
		TenantID:       "tenant-options-a",
		GatewayType:    "paypal",
		AccountName:    "PayPal main",
		IsEnabled:      true,
		DefaultPayMode: "web",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-dummy",
		TenantID:       "tenant-options-a",
		GatewayType:    "dummy",
		AccountName:    "Prepaid main",
		IsEnabled:      true,
		DefaultPayMode: "native",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.PaymentConfig{}).
		Where("tenant_id = ? AND gateway_type = ?", "tenant-options-a", "alipay").
		Update("is_enabled", false).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:       "tenant-b",
		GatewayType:    "alipay",
		IsEnabled:      true,
		DefaultPayMode: "native",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/options", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Methods []struct {
			Provider       string `json:"provider"`
			AccountID      string `json:"account_id"`
			AccountName    string `json:"account_name"`
			DefaultPayMode string `json:"default_pay_mode"`
		} `json:"methods"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Methods, 3) {
		assert.Equal(t, "wechat", resp.Methods[0].Provider)
		assert.Equal(t, "option-wechat", resp.Methods[0].AccountID)
		assert.Equal(t, "Wechat main", resp.Methods[0].AccountName)
		assert.Equal(t, "web", resp.Methods[0].DefaultPayMode)
		assert.Equal(t, "paypal", resp.Methods[1].Provider)
		assert.Equal(t, "web", resp.Methods[1].DefaultPayMode)
		assert.Equal(t, "dummy", resp.Methods[2].Provider)
		assert.Equal(t, "native", resp.Methods[2].DefaultPayMode)
	}
}

func TestGetAvailablePaymentMethodsIgnoresLegacyTenantEnvironment(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/options", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-options-env")
		handler.GetAvailablePaymentMethods(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID:                       "tenant-options-env",
		Name:                     "Tenant Options Env",
		Slug:                     "tenant-options-env",
		ActivePaymentEnvironment: "production",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-env-wechat",
		TenantID:       "tenant-options-env",
		GatewayType:    "wechat",
		IsEnabled:      true,
		IsProduction:   false,
		DefaultPayMode: "native",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:             "option-env-paypal",
		TenantID:       "tenant-options-env",
		GatewayType:    "paypal",
		AccountName:    "PayPal production",
		IsEnabled:      true,
		IsProduction:   true,
		DefaultPayMode: "web",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/options", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Methods []PaymentMethodOptionResponse `json:"methods"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Methods, 2) {
		assert.Equal(t, "wechat", resp.Methods[0].Provider)
		assert.Equal(t, "option-env-wechat", resp.Methods[0].AccountID)
		assert.Equal(t, "paypal", resp.Methods[1].Provider)
		assert.Equal(t, "option-env-paypal", resp.Methods[1].AccountID)
	}
}

func TestGetAvailablePaymentMethodsIgnoresLegacyConfigEnvironmentFlag(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/options", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-production-dummy")
		handler.GetAvailablePaymentMethods(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID:                       "tenant-production-dummy",
		Name:                     "Production Dummy",
		Slug:                     "production-dummy",
		ActivePaymentEnvironment: "production",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "legacy-production-dummy",
		TenantID:     "tenant-production-dummy",
		GatewayType:  "dummy",
		AccountName:  "Legacy production dummy",
		IsEnabled:    true,
		IsProduction: true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "production-paypal",
		TenantID:     "tenant-production-dummy",
		GatewayType:  "paypal",
		AccountName:  "Production PayPal",
		IsEnabled:    true,
		IsProduction: true,
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/options", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Methods []PaymentMethodOptionResponse `json:"methods"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Methods, 2) {
		assert.Equal(t, "paypal", resp.Methods[0].Provider)
		assert.Equal(t, "production-paypal", resp.Methods[0].AccountID)
		assert.Equal(t, "dummy", resp.Methods[1].Provider)
		assert.Equal(t, "legacy-production-dummy", resp.Methods[1].AccountID)
	}
}

func TestUpdatePaymentConfigCanonicalizesDummyAsSimulation(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"dummy",
		"account_name":"Invalid production dummy",
		"create_new":true,
		"is_enabled":true,
		"is_production":true
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var stored models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ?", "tenant-a", "dummy").First(&stored).Error)
	assert.True(t, stored.IsEnabled)
	assert.False(t, stored.IsProduction)
}

func TestUpdatePaymentConfigCanonicalizesGatewayTypesAndKeepsEnabledChannels(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "wechat-live", TenantID: "tenant-a", GatewayType: paymentProviderWechat,
		AccountName: "Wechat live", IsEnabled: true, IsProduction: true,
	}).Error)

	saveConfig := func(body string) {
		req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}

	saveConfig(`{
		"gateway_type":"dummy",
		"account_name":"Dummy test",
		"create_new":true,
		"is_enabled":true,
		"is_production":false
	}`)
	saveConfig(`{
		"gateway_type":"alipay",
		"account_name":"Alipay live",
		"create_new":true,
		"is_enabled":true,
		"is_production":false,
		"app_id":"alipay-live"
	}`)

	var configs []models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ?", "tenant-a").Order("gateway_type").Find(&configs).Error)
	if !assert.Len(t, configs, 3) {
		return
	}

	byGateway := make(map[string]models.PaymentConfig, len(configs))
	for _, config := range configs {
		byGateway[config.GatewayType] = config
	}
	assert.True(t, byGateway[paymentProviderWechat].IsEnabled)
	assert.True(t, byGateway[paymentProviderWechat].IsProduction)
	assert.True(t, byGateway[paymentProviderAlipay].IsEnabled)
	assert.True(t, byGateway[paymentProviderAlipay].IsProduction)
	assert.True(t, byGateway[paymentProviderDummy].IsEnabled)
	assert.False(t, byGateway[paymentProviderDummy].IsProduction)
}

func TestCreateAuthLoginURLRejectsAccountant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/auth-login-url", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.CreateAuthLoginURL(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/auth-login-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdatePaymentConfigAllowsAdminAndUsesGlobalPaymentURLs(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	assert.NoError(t, database.ConfigDB.Where("key = ?", paymentReturnURLConfigKey).Delete(&models.SystemConfig{}).Error)
	assert.NoError(t, database.ConfigDB.Create(&models.SystemConfig{
		Key:   paymentReturnURLConfigKey,
		Value: "https://platform.example.com/payments/return",
	}).Error)

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"wechat",
		"is_enabled":true,
		"is_production":true,
		"default_pay_mode":"web",
		"app_id":"wx-admin-change",
		"private_key":"private-admin-change",
		"notify_url":"https://attacker.invalid/override"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var updated models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-a", "wechat", true).First(&updated).Error)
	assert.Equal(t, "wx-admin-change", updated.AppID)
	assert.NotEqual(t, "private-admin-change", updated.PrivateKey)
	assert.True(t, secretbox.IsEncrypted(updated.PrivateKey))
	assert.NoError(t, decryptPaymentConfigForRuntime(&updated))
	assert.Equal(t, "private-admin-change", updated.PrivateKey)
	assert.Empty(t, updated.NotifyURL)
	assert.Empty(t, updated.ReturnURL)

	var resp PaymentConfigResponse
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Empty(t, resp.NotifyURL)
	assert.Equal(t, "https://platform.example.com/payments/return", resp.ReturnURL)
}

func TestUpdatePaymentConfigSavesAlipayPublicAndPrivateKeys(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"alipay",
		"is_enabled":true,
		"is_production":false,
		"default_pay_mode":"native",
		"app_id":"ali-sandbox-app",
		"private_key":"sandbox-private-key",
		"public_key":"sandbox-alipay-public-key"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var updated models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-a", "alipay", true).First(&updated).Error)
	assert.NotEqual(t, "sandbox-private-key", updated.PrivateKey)
	assert.True(t, secretbox.IsEncrypted(updated.PrivateKey))
	assert.NoError(t, decryptPaymentConfigForRuntime(&updated))
	assert.Equal(t, "sandbox-private-key", updated.PrivateKey)
	assert.Equal(t, "sandbox-alipay-public-key", updated.PublicKey)

	var resp PaymentConfigResponse
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.HasPrivateKey)
	assert.True(t, resp.HasPublicKey)
}

func TestUpdatePaymentConfigPersistsGatewayURL(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	const gatewayURL = "https://openapi-sandbox.dl.alipaydev.com/gateway.do"
	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"alipay",
		"is_enabled":true,
		"app_id":"ali-sandbox-app",
		"gateway_url":"`+gatewayURL+`"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var response map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, gatewayURL, response["gateway_url"])
}

func TestUpdatePaymentConfigUsesOneAccountWithoutEnvironmentSplit(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	saveConfig := func(body string) {
		req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}
	}

	saveConfig(`{
		"gateway_type":"paypal",
		"is_enabled":true,
		"is_production":false,
		"default_pay_mode":"web",
		"app_id":"paypal-sandbox-fallback",
		"config_data":{
			"client_id":"paypal-sandbox-client",
			"client_secret":"paypal-sandbox-secret",
			"webhook_id":"WH-SANDBOX",
			"currency":"USD"
		}
	}`)
	saveConfig(`{
		"gateway_type":"paypal",
		"is_enabled":true,
		"is_production":true,
		"default_pay_mode":"web",
		"app_id":"paypal-live-fallback",
		"config_data":{
			"client_id":"paypal-live-client",
			"client_secret":"paypal-live-secret",
			"webhook_id":"WH-LIVE",
			"currency":"USD"
		}
	}`)

	var production models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-a", "paypal", true).First(&production).Error)
	assert.True(t, production.IsEnabled)
	assert.NoError(t, decryptPaymentConfigForRuntime(&production))
	var productionRuntime models.PayPalConfig
	assert.NoError(t, json.Unmarshal(production.ConfigData, &productionRuntime))
	assert.Equal(t, "paypal-live-client", productionRuntime.ClientID)
	assert.Equal(t, "paypal-live-secret", productionRuntime.ClientSecret)
	assert.Equal(t, "WH-LIVE", productionRuntime.WebhookID)
	var count int64
	assert.NoError(t, database.DB.Model(&models.PaymentConfig{}).Where("tenant_id = ? AND gateway_type = ?", "tenant-a", "paypal").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestUpdatePaymentConfigKeepsOtherChannelsEnabled(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-exclusive-a")
		handler.UpdatePaymentConfig(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-exclusive-a", Name: "Exclusive A", Slug: "exclusive-a", ActivePaymentEnvironment: "production",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-exclusive-b", Name: "Exclusive B", Slug: "exclusive-b", ActivePaymentEnvironment: "production",
	}).Error)
	for _, config := range []models.PaymentConfig{
		{ID: "sandbox-target", TenantID: "tenant-exclusive-a", GatewayType: "wechat", IsEnabled: false, IsProduction: false},
		{ID: "sandbox-peer", TenantID: "tenant-exclusive-a", GatewayType: "alipay", IsEnabled: true, IsProduction: false},
		{ID: "production-a", TenantID: "tenant-exclusive-a", GatewayType: "paypal", IsEnabled: true, IsProduction: true},
		{ID: "production-b", TenantID: "tenant-exclusive-b", GatewayType: "paypal", IsEnabled: true, IsProduction: true},
	} {
		assert.NoError(t, database.DB.Create(&config).Error)
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"id":"sandbox-target",
		"gateway_type":"wechat",
		"is_enabled":true,
		"is_production":false
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var sandboxTarget, sandboxPeer, productionA, productionB models.PaymentConfig
	assert.NoError(t, database.DB.First(&sandboxTarget, "id = ?", "sandbox-target").Error)
	assert.NoError(t, database.DB.First(&sandboxPeer, "id = ?", "sandbox-peer").Error)
	assert.NoError(t, database.DB.First(&productionA, "id = ?", "production-a").Error)
	assert.NoError(t, database.DB.First(&productionB, "id = ?", "production-b").Error)
	assert.True(t, sandboxTarget.IsEnabled)
	assert.True(t, sandboxTarget.IsProduction)
	assert.True(t, sandboxPeer.IsEnabled)
	assert.True(t, productionA.IsEnabled)
	assert.True(t, productionB.IsEnabled)

	var tenant models.Tenant
	assert.NoError(t, database.DB.First(&tenant, "id = ?", "tenant-exclusive-a").Error)
	assert.Equal(t, paymentEnvironmentProduction, tenant.ActivePaymentEnvironment)
}

func TestUpdatePaymentConfigDoesNotChangeLegacyTenantEnvironment(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-exclusive-production")
		handler.UpdatePaymentConfig(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-exclusive-production", Name: "Exclusive Production", Slug: "exclusive-production", ActivePaymentEnvironment: "sandbox",
	}).Error)
	for _, config := range []models.PaymentConfig{
		{ID: "production-target", TenantID: "tenant-exclusive-production", GatewayType: "paypal", IsEnabled: false, IsProduction: true},
		{ID: "production-peer", TenantID: "tenant-exclusive-production", GatewayType: "alipay", IsEnabled: true, IsProduction: true},
		{ID: "sandbox-wechat", TenantID: "tenant-exclusive-production", GatewayType: "wechat", IsEnabled: true, IsProduction: false},
		{ID: "sandbox-dummy", TenantID: "tenant-exclusive-production", GatewayType: "dummy", IsEnabled: true, IsProduction: false},
	} {
		assert.NoError(t, database.DB.Create(&config).Error)
	}

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"id":"production-target",
		"gateway_type":"paypal",
		"is_enabled":true,
		"is_production":true
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var configs []models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ?", "tenant-exclusive-production").Find(&configs).Error)
	for _, config := range configs {
		assert.True(t, config.IsEnabled, config.ID)
	}

	var tenant models.Tenant
	assert.NoError(t, database.DB.First(&tenant, "id = ?", "tenant-exclusive-production").Error)
	assert.Equal(t, paymentEnvironmentSandbox, tenant.ActivePaymentEnvironment)
}

func TestLoadActivePaymentConfigsReturnsEveryEnabledAccount(t *testing.T) {
	_, _, cleanup := setupPaymentTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "paypal-primary",
		TenantID:     "tenant-a",
		GatewayType:  "paypal",
		AccountName:  "Primary",
		IsEnabled:    true,
		IsProduction: false,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "paypal-secondary",
		TenantID:     "tenant-a",
		GatewayType:  "paypal",
		AccountName:  "Secondary",
		IsEnabled:    true,
		IsProduction: false,
	}).Error)

	configs, err := loadActivePaymentConfigs("tenant-a", "paypal")
	assert.NoError(t, err)
	if assert.Len(t, configs, 2) {
		assert.ElementsMatch(t, []string{"paypal-primary", "paypal-secondary"}, []string{configs[0].ID, configs[1].ID})
	}
}

func TestUpdatePaymentConfigCreatesMultipleEnabledAccounts(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	save := func(body string) PaymentConfigResponse {
		req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
		}
		var response PaymentConfigResponse
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		return response
	}

	primary := save(`{
		"gateway_type":"wechat",
		"account_name":"Wechat primary",
		"create_new":true,
		"is_enabled":true,
		"app_id":"wx-primary"
	}`)
	secondary := save(`{
		"gateway_type":"wechat",
		"account_name":"Wechat secondary",
		"create_new":true,
		"is_enabled":true,
		"app_id":"wx-secondary"
	}`)

	assert.NotEqual(t, primary.ID, secondary.ID)
	var configs []models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ?", "tenant-a", "wechat").Order("account_name").Find(&configs).Error)
	if assert.Len(t, configs, 2) {
		assert.True(t, configs[0].IsEnabled)
		assert.True(t, configs[1].IsEnabled)
	}

	methods := availablePaymentMethods("tenant-a")
	if assert.Len(t, methods, 2) {
		assert.ElementsMatch(t, []string{primary.ID, secondary.ID}, []string{methods[0].AccountID, methods[1].AccountID})
	}
}

func TestLoadPaymentConfigForRecordKeepsOriginalAccount(t *testing.T) {
	_, _, cleanup := setupPaymentTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "paypal-original",
		TenantID:     "tenant-a",
		GatewayType:  "paypal",
		AccountName:  "Original",
		AppID:        "original-client",
		IsEnabled:    false,
		IsProduction: false,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:           "paypal-current",
		TenantID:     "tenant-a",
		GatewayType:  "paypal",
		AccountName:  "Current",
		AppID:        "current-client",
		IsEnabled:    true,
		IsProduction: false,
	}).Error)

	config, err := loadPaymentConfigForRecord(&models.Payment{
		TenantID:        "tenant-a",
		Provider:        "paypal",
		PaymentConfigID: "paypal-original",
	})
	assert.NoError(t, err)
	assert.Equal(t, "paypal-original", config.ID)
	assert.Equal(t, "original-client", config.AppID)
}

func TestUpdatePaymentConfigEncryptsSensitiveConfigData(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"wechat",
		"is_enabled":true,
		"is_production":false,
		"app_id":"wx-sensitive",
		"private_key":"wechat-private-key",
		"config_data":{
			"mch_id":"1900000109",
			"serial_no":"serial-1",
			"api_v3_key":"0123456789abcdef0123456789abcdef",
			"public_key_id":"PUB_KEY_ID_TEST",
			"public_key":"-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----"
		}
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var stored models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ?", "tenant-a", "wechat").First(&stored).Error)
	var storedData map[string]any
	assert.NoError(t, json.Unmarshal(stored.ConfigData, &storedData))
	assert.Equal(t, "1900000109", storedData["mch_id"])
	assert.NotEqual(t, "0123456789abcdef0123456789abcdef", storedData["api_v3_key"])
	assert.True(t, secretbox.IsEncrypted(storedData["api_v3_key"].(string)))

	assert.NoError(t, decryptPaymentConfigForRuntime(&stored))
	var runtimeData models.WeChatConfig
	assert.NoError(t, json.Unmarshal(stored.ConfigData, &runtimeData))
	assert.Equal(t, "0123456789abcdef0123456789abcdef", runtimeData.APIV3Key)
}

func TestUpdatePaymentConfigAcceptsDummyGatewayType(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":" Dummy ",
		"is_enabled":true,
		"is_production":false,
		"default_pay_mode":"web",
		"app_id":"dummy-prepaid"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var updated models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-a", "dummy", false).First(&updated).Error)
	assert.Equal(t, "dummy", updated.GatewayType)
	assert.Equal(t, "dummy-prepaid", updated.AppID)
	assert.Equal(t, "web", updated.DefaultPayMode)
}

func TestCreateDevicePaymentQRCodeBuildsRoutableDummyURL(t *testing.T) {
	t.Setenv("API_PUBLIC_BASE_URL", "https://api.dev.my-photo.xyz")
	t.Setenv("PUBLIC_API_BASE_URL", "")
	t.Setenv("BACKEND_PUBLIC_URL", "")
	t.Setenv("PICIMPACT_API_BASE_URL", "")

	url, err := createDevicePaymentQRCode(
		paymentProviderDummy,
		&models.PaymentConfig{GatewayType: paymentProviderDummy},
		"payment-dummy-route",
		9.5,
		"CNY",
	)

	assert.NoError(t, err)
	assert.Equal(t, "https://api.dev.my-photo.xyz/payments/payment-dummy-route/simulate", url)
}

func TestCreateDevicePaymentQRCodeAppliesRuntimeNotifyURLBeforeProviderCall(t *testing.T) {
	t.Setenv("API_PUBLIC_BASE_URL", "")
	t.Setenv("PUBLIC_API_BASE_URL", "")
	t.Setenv("BACKEND_PUBLIC_URL", "")
	t.Setenv("PICIMPACT_API_BASE_URL", "")
	t.Setenv("PUBLIC_BASE_DOMAIN", "test.my-photo.xyz")

	config := &models.PaymentConfig{GatewayType: paymentProviderAlipay}
	_, err := createDevicePaymentQRCode(
		paymentProviderAlipay,
		config,
		"payment-alipay-notify",
		9.5,
		"Print Order",
	)

	assert.Error(t, err)
	assert.Equal(t, "https://api.test.my-photo.xyz/api/payments/webhook/alipay", config.NotifyURL)
}

func TestUpdatePaymentConfigRejectsLakalaGatewayType(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{"gateway_type":"lakala","is_enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var stored models.PaymentConfig
	assert.Error(t, database.DB.Where("tenant_id = ? AND gateway_type = ?", "tenant-a", "lakala").First(&stored).Error)
}

func TestUpdatePaymentConfigAcceptsPaypalGatewayType(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":" PayPal ",
		"is_enabled":true,
		"is_production":false,
		"default_pay_mode":"web",
		"app_id":"paypal-client-fallback",
		"config_data":{
			"client_id":"paypal-client-001",
			"client_secret":"paypal-secret",
			"webhook_id":"WH-123",
			"currency":"USD"
		}
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var stored models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-a", "paypal", true).First(&stored).Error)
	assert.Equal(t, "paypal", stored.GatewayType)

	var storedData map[string]any
	assert.NoError(t, json.Unmarshal(stored.ConfigData, &storedData))
	assert.Equal(t, "paypal-client-001", storedData["client_id"])
	assert.NotEqual(t, "paypal-secret", storedData["client_secret"])
	assert.True(t, secretbox.IsEncrypted(storedData["client_secret"].(string)))

	assert.NoError(t, decryptPaymentConfigForRuntime(&stored))
	var runtimeData models.PayPalConfig
	assert.NoError(t, json.Unmarshal(stored.ConfigData, &runtimeData))
	assert.Equal(t, "paypal-secret", runtimeData.ClientSecret)
	assert.Equal(t, "WH-123", runtimeData.WebhookID)
}

func TestWechatWebhookPublicKeyUsesConfigDataPublicKey(t *testing.T) {
	publicKeyPEM := newWechatTestPublicKeyPEM(t)
	configData, err := (&models.WeChatConfig{PublicKey: publicKeyPEM}).ToJSON()
	assert.NoError(t, err)

	publicKey, err := wechatWebhookPublicKey(models.PaymentConfig{ConfigData: configData})

	assert.NoError(t, err)
	assert.NotNil(t, publicKey)
}

func TestWechatWebhookPublicKeyRejectsTopLevelPlatformKey(t *testing.T) {
	publicKeyPEM := newWechatTestPublicKeyPEM(t)
	configData, err := (&models.WeChatConfig{}).ToJSON()
	assert.NoError(t, err)

	_, err = wechatWebhookPublicKey(models.PaymentConfig{
		PlatformKey: publicKeyPEM,
		ConfigData:  configData,
	})

	assert.ErrorContains(t, err, "missing wechat public_key")
}

func TestSanitizePaymentConfigReportsWechatPublicKeyFromConfigData(t *testing.T) {
	configData, err := (&models.WeChatConfig{PublicKey: newWechatTestPublicKeyPEM(t)}).ToJSON()
	assert.NoError(t, err)

	resp := sanitizePaymentConfig(models.PaymentConfig{
		GatewayType: "wechat",
		ConfigData:  configData,
	})

	assert.True(t, resp.HasPlatformKey)
}

func TestDecryptPaymentConfigForRuntimeAcceptsLegacyPlaintextSensitiveValues(t *testing.T) {
	_, _, cleanup := setupPaymentTestRouter()
	defer cleanup()

	configData, err := (&models.WeChatConfig{APIV3Key: "plaintext-api-key"}).ToJSON()
	assert.NoError(t, err)
	config := models.PaymentConfig{
		PrivateKey: "plaintext-private-key",
		ConfigData: configData,
	}

	assert.NoError(t, decryptPaymentConfigForRuntime(&config))
	assert.Equal(t, "plaintext-private-key", config.PrivateKey)
	var runtimeData models.WeChatConfig
	assert.NoError(t, json.Unmarshal(config.ConfigData, &runtimeData))
	assert.Equal(t, "plaintext-api-key", runtimeData.APIV3Key)
}

func TestUpdatePaymentConfigRejectsAccountant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"wechat",
		"is_enabled":true,
		"is_production":true
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdatePaymentConfigRequiresTenantForUnscopedSuperAdmin(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"gateway_type":"alipay",
		"is_enabled":true,
		"is_production":true,
		"default_pay_mode":"web",
		"app_id":"ali-app-b",
		"private_key":"ali-private-b",
		"notify_url":"https://tenant-b.example.com/alipay-notify"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "tenant_id")
}

func TestUpdatePaymentConfigAllowsSuperAdminRequestedTenant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.PATCH("/api/payments/configs", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		handler.UpdatePaymentConfig(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/payments/configs", strings.NewReader(`{
		"tenant_id":"tenant-b",
		"gateway_type":"alipay",
		"is_enabled":true,
		"is_production":true,
		"default_pay_mode":"web",
		"app_id":"ali-app-b",
		"private_key":"ali-private-b",
		"public_key":"ali-public-b"
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var updated models.PaymentConfig
	assert.NoError(t, database.DB.Where("tenant_id = ? AND gateway_type = ? AND is_production = ?", "tenant-b", "alipay", true).First(&updated).Error)
	assert.NotEqual(t, "ali-private-b", updated.PrivateKey)
	assert.True(t, secretbox.IsEncrypted(updated.PrivateKey))
	assert.NoError(t, decryptPaymentConfigForRuntime(&updated))
	assert.Equal(t, "ali-private-b", updated.PrivateKey)
	assert.Equal(t, "ali-public-b", updated.PublicKey)
}

func TestSimulatePaymentSuccessRejectsAccountant(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/:id/simulate-success", func(c *gin.Context) {
		c.Set("user_id", "acct-1")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		handler.SimulatePaymentSuccess(c)
	})

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-simulate-accountant-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Status:   "pending",
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/payment-simulate-accountant-1/simulate-success", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCreateAuthLoginURLIgnoresForeignTenantForNonSuperAdmins(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/auth-login-url", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.CreateAuthLoginURL(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest("GET", "/api/payments/auth-login-url?tenant_id=tenant-b&provider=wechat", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.NotEmpty(t, resp["login_session_id"])

	var payment models.Payment
	database.DB.First(&payment, "id = ?", resp["login_session_id"])
	assert.Equal(t, "tenant-a", payment.TenantID)
	assert.NotEmpty(t, payment.LoginSessionSecretHash)
	assert.NotNil(t, payment.LoginSessionExpiresAt)
}

func TestCreateAuthLoginURLReturnsTwoH5PaymentOptions(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/auth-login-url", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.CreateAuthLoginURL(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/auth-login-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		LoginSessionID string                   `json:"login_session_id"`
		PaymentOptions []map[string]interface{} `json:"payment_options"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.NotEmpty(t, resp.LoginSessionID)
	if assert.Len(t, resp.PaymentOptions, 2) {
		assert.Equal(t, "wechat", resp.PaymentOptions[0]["provider"])
		assert.Equal(t, "alipay", resp.PaymentOptions[1]["provider"])
		assert.Contains(t, resp.PaymentOptions[0]["pay_url"], "claim=")
		assert.Contains(t, resp.PaymentOptions[1]["pay_url"], "claim=")
	}
}

func TestCreateAuthLoginURLIncludesPaypalPaymentOption(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/auth-login-url", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		handler.CreateAuthLoginURL(c)
	})

	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "paypal",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/auth-login-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		PaymentOptions []map[string]interface{} `json:"payment_options"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.PaymentOptions, 3) {
		assert.Equal(t, "wechat", resp.PaymentOptions[0]["provider"])
		assert.Equal(t, "alipay", resp.PaymentOptions[1]["provider"])
		assert.Equal(t, "paypal", resp.PaymentOptions[2]["provider"])
		assert.Contains(t, resp.PaymentOptions[2]["pay_url"], "provider=paypal")
		assert.Contains(t, resp.PaymentOptions[2]["pay_url"], "claim=")
	}
}

func TestStartAuthLoginSessionReturnsProviderH5URL(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		createAlipayWeb: func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
			assert.Equal(t, "session-pay-1", orderID)
			assert.Equal(t, 1.0, amount)
			assert.Equal(t, "alipay", config.GatewayType)
			assert.Equal(t, "http://example.com/api/payments/webhook/alipay", config.NotifyURL)
			assert.Contains(t, config.ReturnURL, "/session/session-pay-1")
			return "https://example.com/alipay-h5", nil
		},
	}

	r.POST("/api/payments/auth-login-sessions/:id/start", handler.StartAuthLoginSession)

	claim := "claim-session-pay-1"
	expiresAt := time.Now().Add(time.Hour)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                     "session-pay-1",
		TenantID:               "tenant-a",
		Provider:               "wechat",
		Amount:                 1.0,
		Status:                 "pending",
		LoginSessionSecretHash: authLoginClaimHash(claim),
		LoginSessionExpiresAt:  &expiresAt,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/auth-login-sessions/session-pay-1/start", strings.NewReader(`{"provider":"alipay","pay_mode":"web","claim":"claim-session-pay-1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "https://example.com/alipay-h5", resp["pay_url"])
	assert.Equal(t, "alipay", resp["provider"])
}

func TestStartAuthLoginSessionReturnsPaypalH5URLAndStoresOrderID(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		createPaypalWeb: func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
			assert.Equal(t, "session-pay-paypal", orderID)
			assert.Equal(t, 1.0, amount)
			assert.Equal(t, "paypal", config.GatewayType)
			assert.Equal(t, "http://example.com/api/payments/webhook/paypal", config.NotifyURL)
			assert.Contains(t, config.ReturnURL, "/session/session-pay-paypal")
			assert.Contains(t, config.ReturnURL, "provider=paypal")
			return "https://www.paypal.com/checkoutnow?token=PAYPAL-SESSION-ORDER-1", nil
		},
	}

	r.POST("/api/payments/auth-login-sessions/:id/start", handler.StartAuthLoginSession)

	claim := "claim-session-paypal"
	expiresAt := time.Now().Add(time.Hour)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                     "session-pay-paypal",
		TenantID:               "tenant-a",
		Provider:               "wechat",
		Amount:                 1.0,
		Status:                 "pending",
		LoginSessionSecretHash: authLoginClaimHash(claim),
		LoginSessionExpiresAt:  &expiresAt,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "paypal",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/auth-login-sessions/session-pay-paypal/start", strings.NewReader(`{"provider":"paypal","pay_mode":"web","claim":"claim-session-paypal"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "https://www.paypal.com/checkoutnow?token=PAYPAL-SESSION-ORDER-1", resp["pay_url"])
	assert.Equal(t, "paypal", resp["provider"])

	var stored models.Payment
	assert.NoError(t, database.DB.First(&stored, "id = ?", "session-pay-paypal").Error)
	assert.Equal(t, "paypal", stored.Provider)
	assert.Equal(t, "PAYPAL_ORDER:PAYPAL-SESSION-ORDER-1", stored.ExternalID)
}

func TestStartAuthLoginSessionAppendsWechatRedirectURL(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	handler.paymentSvc = &stubPaymentService{
		createWechatWeb: func(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
			assert.Equal(t, "http://example.com/api/payments/webhook/wechat", config.NotifyURL)
			assert.Contains(t, config.ReturnURL, "/session/session-pay-wechat")
			return "https://example.com/wechat-h5?prepay_id=abc", nil
		},
	}

	r.POST("/api/payments/auth-login-sessions/:id/start", handler.StartAuthLoginSession)

	claim := "claim-session-pay-wechat"
	expiresAt := time.Now().Add(time.Hour)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                     "session-pay-wechat",
		TenantID:               "tenant-a",
		Provider:               "wechat",
		Amount:                 1.0,
		Status:                 "pending",
		LoginSessionSecretHash: authLoginClaimHash(claim),
		LoginSessionExpiresAt:  &expiresAt,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "wechat",
		IsEnabled:   true,
	}).Error)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/auth-login-sessions/session-pay-wechat/start", strings.NewReader(`{"provider":"wechat","pay_mode":"web","claim":"claim-session-pay-wechat"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Contains(t, resp["pay_url"].(string), "redirect_url=")
}

func TestGetAuthLoginSessionStatusReturnsTokenAndUser(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/auth-login-sessions/:id/status", handler.GetAuthLoginSessionStatus)

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "session-user-1",
		Email:    "session@example.com",
		TenantID: "tenant-a",
		Role:     "user",
	}).Error)
	token, err := middleware.GenerateToken("session-user-1", "session@example.com", "tenant-a", "user")
	assert.NoError(t, err)
	claim := "claim-session-pay-2"
	expiresAt := time.Now().Add(time.Hour)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                     "session-pay-2",
		TenantID:               "tenant-a",
		Provider:               "wechat",
		Amount:                 1.0,
		Status:                 "success",
		ExternalID:             "TOKEN:" + token,
		LoginSessionSecretHash: authLoginClaimHash(claim),
		LoginSessionExpiresAt:  &expiresAt,
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/auth-login-sessions/session-pay-2/status?claim=claim-session-pay-2", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Status string         `json:"status"`
		Token  string         `json:"token"`
		User   map[string]any `json:"user"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "success", resp.Status)
	assert.NotEmpty(t, resp.Token)
	assert.Equal(t, "session@example.com", resp.User["email"])
	assert.NotEmpty(t, w.Result().Cookies())

	var claimed models.Payment
	assert.NoError(t, database.DB.First(&claimed, "id = ?", "session-pay-2").Error)
	assert.NotNil(t, claimed.LoginSessionConsumedAt)

	req = httptest.NewRequest(http.MethodGet, "/api/payments/auth-login-sessions/session-pay-2/status?claim=claim-session-pay-2", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusGone, w.Code)
	assert.Empty(t, w.Result().Cookies())
}

func TestHandlePaymentStatusUpdateUsesVerifiedProviderSubjectForLoginPayments(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	paymentRec := models.Payment{
		ID:       "payment-login-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Amount:   1.0,
		Status:   "pending",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)

	err := handler.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		"wechat",
		"success",
		`{"event":"paid"}`,
		"tx-123",
		"",
		"wx-openid-123",
		"wechat-notify-1",
	)
	assert.NoError(t, err)

	var storedPayment models.Payment
	assert.NoError(t, database.DB.First(&storedPayment, "id = ?", paymentRec.ID).Error)
	assert.Equal(t, "success", storedPayment.Status)
	assert.Contains(t, storedPayment.ExternalID, "TOKEN:")

	var openAccount models.OpenIDAccount
	assert.NoError(t, database.DB.First(&openAccount, "subject = ?", "wx-openid-123").Error)
	assert.Equal(t, "wechat", openAccount.Issuer)
	assert.Equal(t, "tenant-a", openAccount.TenantID)
}

func TestSuccessfulPaymentCreatesCustomerAlbumForMatchingWechatAccount(t *testing.T) {
	t.Setenv("FRAME_WECHAT_APP_ID", "  wx-customer-album-app  ")
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID:          "config-customer-album-wechat",
		TenantID:    "tenant-customer-album",
		GatewayType: "wechat",
		AppID:       "wx-customer-album-app",
		IsEnabled:   true,
	}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-customer-album-wechat",
		UserID:   "operator-customer-album",
		TenantID: "tenant-customer-album",
		Status:   "created",
	}).Error)
	paymentRec := models.Payment{
		ID:              "payment-customer-album-wechat",
		OrderID:         "order-customer-album-wechat",
		TenantID:        "tenant-customer-album",
		Provider:        "wechat",
		PaymentConfigID: "config-customer-album-wechat",
		Amount:          25,
		Status:          "pending",
	}
	require.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)
	require.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-customer-album-wechat",
		"", "openid-customer-album", "notification-customer-album-wechat",
	))

	var identity models.CustomerPlatformIdentity
	require.NoError(t, database.DB.First(&identity,
		"provider = ? AND app_id = ? AND subject = ?", "wechat", "wx-customer-album-app", "openid-customer-album").Error)
	var album models.CustomerAlbum
	require.NoError(t, database.DB.First(&album,
		"tenant_id = ? AND order_id = ?", "tenant-customer-album", "order-customer-album-wechat").Error)
	assert.Equal(t, identity.CustomerID, album.CustomerID)
	assert.Equal(t, "operator-customer-album", album.OperatorID)
}

func TestSuccessfulPaymentCustomerAlbumReplayIsIdempotent(t *testing.T) {
	t.Setenv("FRAME_WECHAT_APP_ID", "wx-replay-app")
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "config-customer-album-replay", TenantID: "tenant-customer-album-replay",
		GatewayType: "wechat", AppID: "wx-replay-app", IsEnabled: true,
	}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-customer-album-replay", UserID: "operator-replay", TenantID: "tenant-customer-album-replay", Status: "created",
	}).Error)
	paymentRec := models.Payment{
		ID: "payment-customer-album-replay", OrderID: "order-customer-album-replay", TenantID: "tenant-customer-album-replay",
		Provider: "wechat", PaymentConfigID: "config-customer-album-replay", Amount: 18, Status: "pending",
	}
	require.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)
	var logOutput strings.Builder
	originalLogOutput := log.Writer()
	log.SetOutput(&logOutput)
	defer log.SetOutput(originalLogOutput)
	require.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-customer-album-replay",
		"", "openid-customer-album-replay", "notification-customer-album-replay-1",
	))
	require.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "wechat", "success", `{"event":"paid","replay":true}`, "tx-customer-album-replay",
		"", "openid-customer-album-replay", "notification-customer-album-replay-2",
	))

	for name, model := range map[string]any{
		"customer accounts":            &models.CustomerAccount{},
		"customer platform identities": &models.CustomerPlatformIdentity{},
		"customer albums":              &models.CustomerAlbum{},
	} {
		var count int64
		require.NoError(t, database.DB.Model(model).Count(&count).Error)
		assert.Equal(t, int64(1), count, name)
	}
}

func TestSuccessfulPaymentCustomerAlbumRequiresMatchingPaymentAccountAppID(t *testing.T) {
	testCases := []struct {
		name         string
		accountAppID string
		payerSubject string
	}{
		{name: "missing payer subject", accountAppID: "wx-required-app", payerSubject: ""},
		{name: "missing payment account app id", accountAppID: "", payerSubject: "openid-missing-account-app"},
		{name: "mismatched payment account app id", accountAppID: "wx-other-app", payerSubject: "openid-mismatched-account-app"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FRAME_WECHAT_APP_ID", "wx-required-app")
			_, handler, cleanup := setupPaymentTestRouter()
			defer cleanup()

			configID := "config-customer-album-skip-" + strings.ReplaceAll(tc.name, " ", "-")
			orderID := "order-customer-album-skip-" + strings.ReplaceAll(tc.name, " ", "-")
			paymentID := "payment-customer-album-skip-" + strings.ReplaceAll(tc.name, " ", "-")
			require.NoError(t, database.DB.Create(&models.PaymentConfig{
				ID: configID, TenantID: "tenant-customer-album-skip", GatewayType: "wechat",
				AppID: tc.accountAppID, IsEnabled: true,
			}).Error)
			require.NoError(t, database.DB.Create(&models.PrintOrder{
				ID: orderID, UserID: "operator-skip", TenantID: "tenant-customer-album-skip", Status: "created",
			}).Error)
			paymentRec := models.Payment{
				ID: paymentID, OrderID: orderID, TenantID: "tenant-customer-album-skip", Provider: "wechat",
				PaymentConfigID: configID, Amount: 11, Status: "pending",
			}
			require.NoError(t, database.DB.Create(&paymentRec).Error)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)
			require.NoError(t, handler.handlePaymentStatusUpdate(
				c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-customer-album-skip",
				"", tc.payerSubject, "notification-customer-album-skip",
			))

			var albumCount int64
			require.NoError(t, database.DB.Model(&models.CustomerAlbum{}).Count(&albumCount).Error)
			assert.Equal(t, int64(0), albumCount)
			var identityCount int64
			require.NoError(t, database.DB.Model(&models.CustomerPlatformIdentity{}).Count(&identityCount).Error)
			assert.Equal(t, int64(0), identityCount)
			var storedPayment models.Payment
			require.NoError(t, database.DB.First(&storedPayment, "id = ?", paymentID).Error)
			assert.Equal(t, "success", storedPayment.Status)
			var order models.PrintOrder
			require.NoError(t, database.DB.First(&order, "id = ?", orderID).Error)
			assert.Equal(t, "paid", order.Status)
		})
	}
}

func TestSuccessfulPaymentCustomerAlbumConflictPreservesOwnerAndSettlement(t *testing.T) {
	t.Setenv("FRAME_WECHAT_APP_ID", "wx-conflict-app")
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	var logOutput strings.Builder
	originalLogOutput := log.Writer()
	log.SetOutput(&logOutput)
	defer log.SetOutput(originalLogOutput)

	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "config-customer-album-conflict", TenantID: "tenant-customer-album-conflict",
		GatewayType: "wechat", AppID: "wx-conflict-app", IsEnabled: true,
	}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-customer-album-conflict", UserID: "operator-conflict", TenantID: "tenant-customer-album-conflict", Status: "created",
	}).Error)
	require.NoError(t, database.DB.Create(&models.CustomerAccount{ID: "customer-existing-owner"}).Error)
	require.NoError(t, database.DB.Create(&models.CustomerAlbum{
		ID: "album-existing-owner", TenantID: "tenant-customer-album-conflict", OrderID: "order-customer-album-conflict",
		CustomerID: "customer-existing-owner", OperatorID: "operator-legacy",
	}).Error)
	paymentRec := models.Payment{
		ID: "payment-customer-album-conflict", OrderID: "order-customer-album-conflict", TenantID: "tenant-customer-album-conflict",
		Provider: "wechat", PaymentConfigID: "config-customer-album-conflict", Amount: 21, Status: "pending",
	}
	require.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)
	require.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-customer-album-conflict",
		"", "openid-must-not-appear-in-log", "notification-customer-album-conflict",
	))

	var album models.CustomerAlbum
	require.NoError(t, database.DB.First(&album,
		"tenant_id = ? AND order_id = ?", "tenant-customer-album-conflict", "order-customer-album-conflict").Error)
	assert.Equal(t, "customer-existing-owner", album.CustomerID)
	assert.Equal(t, "operator-legacy", album.OperatorID)
	var storedPayment models.Payment
	require.NoError(t, database.DB.First(&storedPayment, "id = ?", paymentRec.ID).Error)
	assert.Equal(t, "success", storedPayment.Status)
	var order models.PrintOrder
	require.NoError(t, database.DB.First(&order, "id = ?", "order-customer-album-conflict").Error)
	assert.Equal(t, "paid", order.Status)
	var identityCount int64
	require.NoError(t, database.DB.Model(&models.CustomerPlatformIdentity{}).Count(&identityCount).Error)
	assert.Equal(t, int64(0), identityCount)
	assert.Contains(t, logOutput.String(), "tenant_id=tenant-customer-album-conflict")
	assert.Contains(t, logOutput.String(), "order_id=order-customer-album-conflict")
	assert.Contains(t, logOutput.String(), "payment_id=payment-customer-album-conflict")
	assert.NotContains(t, logOutput.String(), "openid-must-not-appear-in-log")
}

func TestSuccessfulPaymentCustomerAlbumBindingDatabaseErrorRollsBackSettlement(t *testing.T) {
	t.Setenv("FRAME_ALIPAY_APP_ID", "alipay-customer-album-app")
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "config-customer-album-db-error", TenantID: "tenant-customer-album-db-error",
		GatewayType: "alipay", AppID: "alipay-customer-album-app", IsEnabled: true,
	}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-customer-album-db-error", UserID: "operator-db-error", TenantID: "tenant-customer-album-db-error", Status: "created",
	}).Error)
	paymentRec := models.Payment{
		ID: "payment-customer-album-db-error", OrderID: "order-customer-album-db-error", TenantID: "tenant-customer-album-db-error",
		Provider: "alipay", PaymentConfigID: "config-customer-album-db-error", Amount: 14, Status: "pending",
	}
	require.NoError(t, database.DB.Create(&paymentRec).Error)
	require.NoError(t, database.DB.Migrator().DropTable(&models.CustomerAccount{}))

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", nil)
	err := handler.handlePaymentStatusUpdate(
		c, &paymentRec, "alipay", "success", `{"event":"paid"}`, "tx-customer-album-db-error",
		"", "alipay-subject-db-error", "notification-customer-album-db-error",
	)
	require.Error(t, err)

	var storedPayment models.Payment
	require.NoError(t, database.DB.First(&storedPayment, "id = ?", paymentRec.ID).Error)
	assert.Equal(t, "pending", storedPayment.Status)
	var order models.PrintOrder
	require.NoError(t, database.DB.First(&order, "id = ?", "order-customer-album-db-error").Error)
	assert.Equal(t, "created", order.Status)
}

func TestHandlePaymentStatusUpdateDoesNotPublishPrinterCommandForStoreOrders(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID: "printer-1", TenantID: "tenant-a", StoreID: "store-1", Name: "Printer 1", Identifier: "printer-1", Status: "active",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerPrinter, "printer-1")

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "buyer-1",
		Email:    "buyer-1@example.com",
		TenantID: "tenant-a",
		Role:     "user",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "store-1",
		Email:    "store-1@example.com",
		TenantID: "tenant-a",
		Role:     "printer_store",
	}).Error)
	printerDeviceID := "printer-1"
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:              "order-paid-1",
		UserID:          "buyer-1",
		TenantID:        "tenant-a",
		StoreID:         "store-1",
		PrinterDeviceID: &printerDeviceID,
		Status:          "created",
	}).Error)

	paymentRec := models.Payment{
		ID:       "payment-order-1",
		OrderID:  "order-paid-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Amount:   10.0,
		Status:   "pending",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)

	err := handler.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		"wechat",
		"success",
		`{"event":"paid"}`,
		"tx-paid-1",
		"",
		"",
		"wechat-notify-ordered",
	)
	assert.NoError(t, err)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-paid-1").Error)
	assert.Equal(t, "paid", order.Status)

	var outboxCount int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Count(&outboxCount).Error)
	assert.Equal(t, int64(0), outboxCount)
}

func TestHandlePaymentStatusUpdatePublishesAllProviderResultsToCamera(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "camera-device-1", TenantID: "tenant-a", Name: "Camera 1",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerStation, "camera-device-1")

	for _, provider := range []string{"wechat", "alipay", "paypal", "dummy"} {
		provider := provider
		t.Run(provider, func(t *testing.T) {
			orderID := "order-device-" + provider
			paymentID := "payment-device-" + provider
			transactionID := provider + "-tx-device"
			assert.NoError(t, database.DB.Create(&models.PrintOrder{
				ID:              orderID,
				DeviceID:        "camera-device-1",
				TenantID:        "tenant-a",
				Status:          "created",
				PrinterDeviceID: stringPtr("legacy-printer-must-not-leak"),
			}).Error)

			paymentRec := models.Payment{
				ID:       paymentID,
				OrderID:  orderID,
				TenantID: "tenant-a",
				Provider: provider,
				Amount:   5.0,
				Status:   "pending",
			}
			assert.NoError(t, database.DB.Create(&paymentRec).Error)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/"+provider, nil)

			err := handler.handlePaymentStatusUpdate(
				c,
				&paymentRec,
				provider,
				"success",
				`{"event":"paid"}`,
				transactionID,
				"",
				"",
				provider+"-notify-device",
			)
			assert.NoError(t, err)

			var order models.PrintOrder
			assert.NoError(t, database.DB.First(&order, "id = ?", orderID).Error)
			assert.Equal(t, "paid", order.Status)

			var outbox models.DeviceCommandOutbox
			assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "payment:"+paymentID+":success").Error)
			assert.Equal(t, "booth/groups/great-wall/devices/camera-device-1/camera/command", outbox.Topic)
			var envelope map[string]interface{}
			assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
			assert.Equal(t, "picimpact.payment.v1", envelope["schema"])
			assert.Equal(t, "payment_update", envelope["type"])
			payload := envelope["payload"].(map[string]interface{})
			assert.Equal(t, paymentID, payload["payment_id"])
			assert.Equal(t, orderID, payload["order_id"])
			assert.Equal(t, "camera-device-1", payload["device_id"])
			assert.Equal(t, provider, payload["provider"])
			assert.Equal(t, "success", payload["status"])
			assert.Equal(t, transactionID, payload["transaction_id"])
			assert.NotContains(t, payload, "printer_device_id")
		})
	}
}

func TestPaymentSuccessClaimsOrderAndClosesPendingSiblings(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-payment-winner", Slug: "tenant-payment-winner", Name: "Payment Winner", RegionID: "beijing", GroupID: "winner-group",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "winner-camera", TenantID: "tenant-payment-winner", Name: "Winner Camera",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-payment-winner", models.MQTTPrincipalOwnerStation, "winner-camera")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-payment-winner", DeviceID: "winner-camera", TenantID: "tenant-payment-winner", Status: "created", TotalAmount: 30,
	}).Error)

	payments := []models.Payment{
		{ID: "payment-winner", OrderID: "order-payment-winner", TenantID: "tenant-payment-winner", Provider: "wechat", Amount: 30, Status: "pending"},
		{ID: "payment-alipay-sibling", OrderID: "order-payment-winner", TenantID: "tenant-payment-winner", Provider: "alipay", Amount: 30, Status: "pending"},
		{ID: "payment-paypal-sibling", OrderID: "order-payment-winner", TenantID: "tenant-payment-winner", Provider: "paypal", Amount: 30, Status: "pending"},
	}
	for index := range payments {
		assert.NoError(t, database.DB.Create(&payments[index]).Error)
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)
	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &payments[0], "wechat", "success", `{"event":"paid"}`, "winner-tx", "", "", "winner-notification",
	))

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-payment-winner").Error)
	assert.Equal(t, "paid", order.Status)
	assert.Equal(t, "payment-winner", order.PaymentID)

	var storedPayments []models.Payment
	assert.NoError(t, database.DB.Where("order_id = ?", order.ID).Order("id ASC").Find(&storedPayments).Error)
	statuses := make(map[string]string, len(storedPayments))
	for _, paymentRec := range storedPayments {
		statuses[paymentRec.ID] = paymentRec.Status
	}
	assert.Equal(t, "success", statuses["payment-winner"])
	assert.Equal(t, "closed", statuses["payment-alipay-sibling"])
	assert.Equal(t, "closed", statuses["payment-paypal-sibling"])

	var successCommands int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", "payment:payment-winner:success").Count(&successCommands).Error)
	assert.Equal(t, int64(1), successCommands)
}

func TestLateSuccessfulPaymentCreatesSingleRefundRequestWithoutDeviceCommand(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-late-payment", Slug: "tenant-late-payment", Name: "Late Payment", RegionID: "beijing", GroupID: "late-group",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "late-camera", TenantID: "tenant-late-payment", Name: "Late Camera",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-late-payment", models.MQTTPrincipalOwnerStation, "late-camera")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-late-payment", DeviceID: "late-camera", TenantID: "tenant-late-payment",
		PaymentID: "payment-original-winner", Status: "paid", TotalAmount: 18,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-original-winner", OrderID: "order-late-payment", TenantID: "tenant-late-payment",
		Provider: "wechat", Amount: 18, Status: "success", ExternalID: "winner-external-id",
	}).Error)
	latePayment := models.Payment{
		ID: "payment-late-success", OrderID: "order-late-payment", TenantID: "tenant-late-payment",
		Provider: "alipay", Amount: 18, Status: "closed",
	}
	assert.NoError(t, database.DB.Create(&latePayment).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", nil)
	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &latePayment, "alipay", "success", `{"event":"paid","late":true}`, "late-external-id", "", "", "late-notification-1",
	))
	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &latePayment, "alipay", "success", `{"event":"paid","late":true,"retry":true}`, "late-external-id", "", "", "late-notification-2",
	))

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-late-payment").Error)
	assert.Equal(t, "payment-original-winner", order.PaymentID)
	assert.Equal(t, "paid", order.Status)

	var storedPayment models.Payment
	assert.NoError(t, database.DB.First(&storedPayment, "id = ?", latePayment.ID).Error)
	assert.Equal(t, "success", storedPayment.Status)
	assert.Equal(t, "late-external-id", storedPayment.ExternalID)

	var refundRequests []models.PaymentRefundRequest
	assert.NoError(t, database.DB.Where("payment_id = ?", latePayment.ID).Find(&refundRequests).Error)
	if assert.Len(t, refundRequests, 1) {
		assert.Equal(t, "system", refundRequests[0].RequestedBy)
		assert.Equal(t, "pending", refundRequests[0].Status)
		assert.Equal(t, 18.0, refundRequests[0].Amount)
		assert.Contains(t, refundRequests[0].Reason, "duplicate")
		assert.Contains(t, refundRequests[0].Reason, "payment-original-winner")
	}

	var duplicateCommands int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", "payment:payment-late-success:success").Count(&duplicateCommands).Error)
	assert.Equal(t, int64(0), duplicateCommands)
}

func TestLosingPaymentFailureAfterOrderPaidDoesNotNotifyDevice(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-losing-payment", Slug: "tenant-losing-payment", Name: "Losing Payment", RegionID: "beijing", GroupID: "losing-group",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "losing-camera", TenantID: "tenant-losing-payment", Name: "Losing Camera",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-losing-payment", models.MQTTPrincipalOwnerStation, "losing-camera")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-losing-payment", DeviceID: "losing-camera", TenantID: "tenant-losing-payment",
		PaymentID: "payment-winning-payment", Status: "paid", TotalAmount: 12,
	}).Error)
	losingPayment := models.Payment{
		ID: "payment-losing-payment", OrderID: "order-losing-payment", TenantID: "tenant-losing-payment",
		Provider: "paypal", Amount: 12, Status: "closed",
	}
	assert.NoError(t, database.DB.Create(&losingPayment).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/paypal", nil)
	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &losingPayment, "paypal", "failed", `{"event":"failed"}`, "losing-external-id", "", "", "losing-notification",
	))

	var storedPayment models.Payment
	assert.NoError(t, database.DB.First(&storedPayment, "id = ?", losingPayment.ID).Error)
	assert.Equal(t, "failed", storedPayment.Status)
	var commands int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", "payment:payment-losing-payment:failed").Count(&commands).Error)
	assert.Equal(t, int64(0), commands)
}

func TestHandlePaymentStatusUpdateRepublishesAlreadySuccessfulDevicePayment(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "camera-device-1", TenantID: "tenant-a", Name: "Camera 1",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerStation, "camera-device-1")

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-device-repeat-1",
		DeviceID: "camera-device-1",
		TenantID: "tenant-a",
		Status:   "paid",
	}).Error)

	paymentRec := models.Payment{
		ID:         "payment-device-repeat-1",
		OrderID:    "order-device-repeat-1",
		TenantID:   "tenant-a",
		Provider:   "alipay",
		Amount:     5.0,
		Status:     "success",
		ExternalID: "alipay-tx-existing-1",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", nil)

	err := handler.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		"alipay",
		"success",
		`{"event":"paid","repeat":true}`,
		"alipay-tx-repeat-1",
		"",
		"",
		"alipay-notify-repeat-new",
	)
	assert.NoError(t, err)
	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "payment:payment-device-repeat-1:success").Error)
	assert.Equal(t, "booth/groups/great-wall/devices/camera-device-1/camera/command", outbox.Topic)
	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
	payload := envelope["payload"].(map[string]interface{})
	assert.Equal(t, "payment_update", envelope["type"])
	assert.Equal(t, "payment-device-repeat-1", payload["payment_id"])
	assert.Equal(t, "order-device-repeat-1", payload["order_id"])
	assert.Equal(t, "success", payload["status"])
	assert.Equal(t, "alipay-tx-repeat-1", payload["transaction_id"])
}

func TestHandlePaymentStatusUpdateDoesNotFanOutToStorePrinters(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-1",
		TenantID:   "tenant-a",
		StoreID:    "store-1",
		Name:       "Printer 1",
		Identifier: "printer-1",
		Status:     "active",
		IsDefault:  true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-2",
		TenantID:   "tenant-a",
		StoreID:    "store-1",
		Name:       "Printer 2",
		Identifier: "printer-2",
		Status:     "busy",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerPrinter, "printer-1")
	createTestDeviceMQTTPrincipal(t, "tenant-a", models.MQTTPrincipalOwnerPrinter, "printer-2")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-relay-2",
		UserID:   "buyer-1",
		TenantID: "tenant-a",
		StoreID:  "store-1",
		Status:   "created",
	}).Error)

	paymentRec := models.Payment{
		ID:       "payment-relay-2",
		OrderID:  "order-relay-2",
		TenantID: "tenant-a",
		Provider: "wechat",
		Amount:   12,
		Status:   "pending",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)

	err := handler.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		"wechat",
		"success",
		`{"event":"paid"}`,
		"tx-relay-2",
		"",
		"",
		"wechat-notify-store-devices",
	)
	assert.NoError(t, err)

	var outboxCount int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Count(&outboxCount).Error)
	assert.Equal(t, int64(0), outboxCount)
}

func TestPaymentUpdateCanonicalEnvelopeIsStableAcrossReplay(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-canonical", Slug: "tenant-canonical", Name: "Tenant Canonical",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "camera-canonical", TenantID: "tenant-canonical", Name: "Camera Canonical",
	}).Error)
	createTestDeviceMQTTPrincipal(t, "tenant-canonical", models.MQTTPrincipalOwnerStation, "camera-canonical")
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-canonical", TenantID: "tenant-canonical", DeviceID: "camera-canonical",
		Status: "created", PaymentID: "payment-canonical",
	}).Error)
	paymentRec := models.Payment{
		ID: "payment-canonical", TenantID: "tenant-canonical", OrderID: "order-canonical",
		Provider: "alipay", Amount: 12.5, Currency: "CNY", Status: "pending",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", nil)

	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "alipay", "success", `{"event":"paid"}`, "txn-canonical",
		"", "", "notification-1"))
	var first models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&first, "message_id = ?", "payment:payment-canonical:success").Error)
	firstPayload := append([]byte(nil), first.PayloadJSON...)

	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-canonical").Error)
	assert.NoError(t, handler.handlePaymentStatusUpdate(
		c, &paymentRec, "alipay", "success", `{"event":"paid","retry":true}`, "txn-canonical",
		"", "", "notification-2"))
	var count int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", "payment:payment-canonical:success").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var replay models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&replay, "message_id = ?", "payment:payment-canonical:success").Error)
	assert.Equal(t, string(firstPayload), string(replay.PayloadJSON))

	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(first.PayloadJSON, &envelope))
	assert.Equal(t, "picimpact.payment.v1", envelope["schema"])
	assert.Equal(t, "event", envelope["kind"])
	assert.Equal(t, "payment_update", envelope["type"])
	assert.Equal(t, "payment:payment-canonical:success", envelope["message_id"])
	assert.Equal(t, "payment:payment-canonical", envelope["operation_id"])
	assert.Equal(t, "order-canonical", envelope["correlation_id"])
	assert.Equal(t, "provider:alipay:txn-canonical", envelope["causation_id"])
	assert.Equal(t, "payment-canonical", envelope["aggregate_id"])
	assert.Equal(t, "payment-v1", envelope["generation"])
	assert.Equal(t, float64(1), envelope["aggregate_sequence"])
	payload := envelope["payload"].(map[string]interface{})
	assert.Equal(t, "payment-canonical", payload["payment_id"])
	assert.Equal(t, "order-canonical", payload["order_id"])
	assert.Equal(t, "success", payload["status"])
}

func TestAlipayWebhookRejectsUnsignedPayloads(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/webhook/alipay", handler.AlipayWebhook)

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-webhook-1",
		TenantID: "tenant-a",
		Provider: "alipay",
		Status:   "pending",
	}).Error)
	configData, err := (&models.AlipayConfig{CredentialMode: "keypair"}).ToJSON()
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		IsEnabled:   true,
		PublicKey:   "invalid-public-key",
		ConfigData:  configData,
	}).Error)

	form := url.Values{}
	form.Set("out_trade_no", "payment-webhook-1")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("sign_type", "RSA2")
	form.Set("sign", "bogus")

	req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, "failure", w.Body.String())

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-webhook-1").Error)
	assert.Equal(t, "pending", paymentRec.Status)
}

func TestAlipayWebhookAcceptsSignedSandboxNotification(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/webhook/alipay", handler.AlipayWebhook)

	privateKey, publicKey := newAlipayTestKeyPair(t)
	configData, err := (&models.AlipayConfig{CredentialMode: "keypair"}).ToJSON()
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:          "order-sandbox-1",
		UserID:      "buyer-user-1",
		TenantID:    "tenant-a",
		TotalAmount: 12.30,
		Status:      "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-sandbox-1",
		OrderID:  "order-sandbox-1",
		TenantID: "tenant-a",
		Provider: "alipay",
		Amount:   12.30,
		Status:   "pending",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		TenantID:    "tenant-a",
		GatewayType: "alipay",
		AppID:       "sandbox-app-id",
		IsEnabled:   true,
		PublicKey:   publicKey,
		ConfigData:  configData,
	}).Error)

	form := url.Values{}
	form.Set("notify_id", "sandbox-notify-1")
	form.Set("app_id", "sandbox-app-id")
	form.Set("out_trade_no", "payment-sandbox-1")
	form.Set("trade_no", "202604262200141234050000001")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "12.30")
	form.Set("buyer_id", "2088000000000000")
	signAlipayTestForm(t, form, privateKey)

	req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "success", w.Body.String())

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-sandbox-1").Error)
	assert.Equal(t, "success", paymentRec.Status)
	assert.Equal(t, "202604262200141234050000001", paymentRec.ExternalID)

	var paymentLog models.PaymentLog
	assert.NoError(t, database.DB.First(&paymentLog, "payment_id = ?", "payment-sandbox-1").Error)
	assert.Equal(t, "sandbox-notify-1", paymentLog.SourceID)
	assert.Equal(t, "webhook_success", paymentLog.Status)
}

func TestVerifyAlipayWebhookSignatureAcceptsConfiguredPublicCertificate(t *testing.T) {
	privateKey, _ := newAlipayTestKeyPair(t)
	certPEM := newAlipayTestCertificate(t, privateKey)
	configData, err := (&models.AlipayConfig{CredentialMode: "cert", AlipayPublicCert: certPEM}).ToJSON()
	assert.NoError(t, err)

	form := url.Values{}
	form.Set("notify_id", "sandbox-cert-notify-1")
	form.Set("app_id", "sandbox-app-id")
	form.Set("out_trade_no", "payment-sandbox-cert-1")
	form.Set("trade_no", "202604262200141234050000002")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "8.00")
	signAlipayTestForm(t, form, privateKey)

	bodyMap := make(gopay.BodyMap, len(form))
	for key := range form {
		bodyMap.Set(key, form.Get(key))
	}

	assert.True(t, verifyAlipayWebhookSignature(models.PaymentConfig{
		GatewayType: "alipay",
		AppID:       "sandbox-app-id",
		IsEnabled:   true,
		ConfigData:  configData,
	}, bodyMap))
}

func TestVerifyAlipayWebhookSignatureHonorsKeyPairMode(t *testing.T) {
	privateKey, _ := newAlipayTestKeyPair(t)
	certPEM := newAlipayTestCertificate(t, privateKey)
	configData, err := (&models.AlipayConfig{CredentialMode: "keypair", AlipayPublicCert: certPEM}).ToJSON()
	assert.NoError(t, err)

	form := url.Values{}
	form.Set("notify_id", "sandbox-cert-notify-2")
	form.Set("app_id", "sandbox-app-id")
	form.Set("out_trade_no", "payment-sandbox-cert-2")
	form.Set("trade_no", "202604262200141234050000003")
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("total_amount", "8.00")
	signAlipayTestForm(t, form, privateKey)

	bodyMap := make(gopay.BodyMap, len(form))
	for key := range form {
		bodyMap.Set(key, form.Get(key))
	}

	assert.False(t, verifyAlipayWebhookSignature(models.PaymentConfig{
		GatewayType: "alipay",
		AppID:       "sandbox-app-id",
		IsEnabled:   true,
		ConfigData:  configData,
	}, bodyMap))
}

func newAlipayTestKeyPair(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	assert.NoError(t, err)
	return privateKey, base64.StdEncoding.EncodeToString(publicDER)
}

func newWechatTestPublicKeyPEM(t *testing.T) string {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NoError(t, err)
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	assert.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
}

func signAlipayTestForm(t *testing.T, form url.Values, privateKey *rsa.PrivateKey) {
	t.Helper()

	bm := make(gopay.BodyMap, len(form))
	for key := range form {
		bm.Set(key, form.Get(key))
	}
	sign, err := alipay.GetRsaSign(bm, alipay.RSA2, privateKey)
	assert.NoError(t, err)
	form.Set("sign_type", alipay.RSA2)
	form.Set("sign", sign)
}

func newAlipayTestCertificate(t *testing.T, privateKey *rsa.PrivateKey) string {
	t.Helper()

	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "alipay-sandbox-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	certDER, err := x509.CreateCertificate(rand.Reader, &template, &template, &privateKey.PublicKey, privateKey)
	assert.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}))
}

func TestAlipayWebhookDoesNotTrustQueryStringPaymentID(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.POST("/api/payments/webhook/alipay", handler.AlipayWebhook)

	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-query-1",
		TenantID: "tenant-a",
		Provider: "alipay",
		Status:   "pending",
	}).Error)

	form := url.Values{}
	form.Set("trade_status", "TRADE_SUCCESS")
	form.Set("sign_type", "RSA2")
	form.Set("sign", "bogus")

	req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook/alipay?payment_id=payment-query-1", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "failure", w.Body.String())
}

func TestHandlePaymentStatusUpdateIsIdempotentForRepeatedNotificationID(t *testing.T) {
	_, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	paymentRec := models.Payment{
		ID:       "payment-repeat-1",
		TenantID: "tenant-a",
		Provider: "wechat",
		Amount:   10.0,
		Status:   "pending",
	}
	assert.NoError(t, database.DB.Create(&paymentRec).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/payments/webhook/wechat", nil)

	err := handler.handlePaymentStatusUpdate(c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-abc", "", "", "wechat-notify-repeat")
	assert.NoError(t, err)
	err = handler.handlePaymentStatusUpdate(c, &paymentRec, "wechat", "success", `{"event":"paid"}`, "tx-abc", "", "", "wechat-notify-repeat")
	assert.NoError(t, err)

	var logs []models.PaymentLog
	assert.NoError(t, database.DB.Where("payment_id = ?", paymentRec.ID).Find(&logs).Error)
	assert.Len(t, logs, 1)
	assert.Equal(t, "wechat-notify-repeat", logs[0].SourceID)
}

func TestAmountNormalizationHelpers(t *testing.T) {
	assert.True(t, amountStringMatchesPayment(10, "10.00"))
	assert.True(t, amountStringMatchesPayment(10, "10"))
	assert.True(t, amountStringMatchesPayment(10.01, "10.01"))
	assert.False(t, amountStringMatchesPayment(10.01, "10.00"))

	assert.True(t, amountCentsMatchesPayment(10.01, 1001))
	assert.False(t, amountCentsMatchesPayment(10.01, 1000))
}

func TestGetTenantPaymentOperationsReturnsTenantScopedPaginatedCheckoutData(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "admin-1")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-ops-a")
		handler.GetTenantPaymentOperations(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-ops-a", Name: "Tenant Ops A", Slug: "tenant-ops-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-ops-b", Name: "Tenant Ops B", Slug: "tenant-ops-b"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "cust-ops-a", Email: "customer-a@example.com", TenantID: "tenant-ops-a", Role: "user"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-ops-a", Email: "store-a@example.com", TenantID: "tenant-ops-a", Role: "printer_store"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "cust-ops-b", Email: "customer-b@example.com", TenantID: "tenant-ops-b", Role: "user"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-ops-b", Email: "store-b@example.com", TenantID: "tenant-ops-b", Role: "printer_store"}).Error)

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:          "order-a-1",
		UserID:      "cust-ops-a",
		TenantID:    "tenant-ops-a",
		StoreID:     "store-ops-a",
		Status:      "processing",
		TotalAmount: 20,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:          "order-a-2",
		UserID:      "cust-ops-a",
		TenantID:    "tenant-ops-a",
		StoreID:     "store-ops-a",
		Status:      "delivered",
		TotalAmount: 15,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:          "order-b-1",
		UserID:      "cust-ops-b",
		TenantID:    "tenant-ops-b",
		StoreID:     "store-ops-b",
		Status:      "processing",
		TotalAmount: 999,
	}).Error)

	earlier := time.Date(2026, time.March, 18, 9, 0, 0, 0, time.UTC)
	later := time.Date(2026, time.March, 19, 9, 0, 0, 0, time.UTC)
	foreign := time.Date(2026, time.March, 20, 9, 0, 0, 0, time.UTC)
	assert.NoError(t, database.DB.Model(&models.PrintOrder{}).Where("id IN ?", []string{"order-a-1", "order-a-2"}).Update("created_at", earlier).Error)
	assert.NoError(t, database.DB.Model(&models.PrintOrder{}).Where("id = ?", "order-b-1").Update("created_at", foreign).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                 "payment-a-1",
		OrderID:            "order-a-1",
		TenantID:           "tenant-ops-a",
		Provider:           "wechat",
		Amount:             20,
		Currency:           "CNY",
		PaymentEnvironment: "sandbox",
		Status:             "success",
		ExternalID:         "wx-123",
		BankType:           "BOC_DEBIT",
		ServiceFee:         1.5,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Payment{}).Where("id = ?", "payment-a-1").Update("created_at", earlier).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                 "payment-a-2",
		OrderID:            "order-a-2",
		TenantID:           "tenant-ops-a",
		Provider:           "alipay",
		Amount:             15,
		Currency:           "CNY",
		PaymentEnvironment: "sandbox",
		Status:             "pending",
		ExternalID:         "ali-456",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Payment{}).Where("id = ?", "payment-a-2").Update("created_at", later).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:                 "payment-b-1",
		OrderID:            "order-b-1",
		TenantID:           "tenant-ops-b",
		Provider:           "wechat",
		Amount:             999,
		Currency:           "CNY",
		PaymentEnvironment: "sandbox",
		Status:             "success",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Payment{}).Where("id = ?", "payment-b-1").Update("created_at", foreign).Error)

	assert.NoError(t, database.DB.Create(&models.AuditLog{
		ID:        "audit-a-1",
		UserID:    "acct-1",
		UserEmail: "acct@example.com",
		TenantID:  "tenant-ops-a",
		Action:    "payment_received",
		Status:    "success",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.AuditLog{}).Where("id = ?", "audit-a-1").Update("created_at", earlier).Error)
	assert.NoError(t, database.DB.Create(&models.AuditLog{
		ID:        "audit-b-1",
		UserID:    "acct-2",
		UserEmail: "acct-b@example.com",
		TenantID:  "tenant-ops-b",
		Action:    "payment_received",
		Status:    "success",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.AuditLog{}).Where("id = ?", "audit-b-1").Update("created_at", foreign).Error)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-ops-a-1",
		Name:     "Booth A1",
		TenantID: "tenant-ops-a",
		Status:   "active",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-ops-b-1",
		Name:     "Booth B1",
		TenantID: "tenant-ops-b",
		Status:   "active",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/payments/operations/tenant?page=2&page_size=1&start_date=2026-03-18&end_date=2026-03-19", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Summary struct {
			TotalCheckouts      int     `json:"total_checkouts"`
			SuccessfulCheckouts int     `json:"successful_checkouts"`
			PendingCheckouts    int     `json:"pending_checkouts"`
			GrossRevenue        float64 `json:"gross_revenue"`
			TotalGatewayFees    float64 `json:"total_gateway_fees"`
			NetRevenue          float64 `json:"net_revenue"`
		} `json:"summary"`
		CheckoutTrends []struct {
			Bucket string  `json:"bucket"`
			Count  int     `json:"count"`
			Amount float64 `json:"amount"`
		} `json:"checkout_trends"`
		ProviderBreakdown []struct {
			Provider string  `json:"provider"`
			Currency string  `json:"currency"`
			Count    int     `json:"count"`
			Amount   float64 `json:"amount"`
		} `json:"provider_breakdown"`
		CurrencyBreakdown []struct {
			Currency string  `json:"currency"`
			Count    int     `json:"count"`
			Amount   float64 `json:"amount"`
		} `json:"currency_breakdown"`
		MachineActivity []struct {
			StoreID            string  `json:"store_id"`
			StoreEmail         string  `json:"store_email"`
			TotalOrders        int     `json:"total_orders"`
			TotalPayments      int     `json:"total_payments"`
			SuccessfulPayments int     `json:"successful_payments"`
			ActiveOrders       int     `json:"active_orders"`
			GrossRevenue       float64 `json:"gross_revenue"`
		} `json:"machine_activity"`
		RecentPaymentLogs []struct {
			ID         string `json:"id"`
			OrderID    string `json:"order_id"`
			Provider   string `json:"provider"`
			Currency   string `json:"currency"`
			UserEmail  string `json:"user_email"`
			StoreEmail string `json:"store_email"`
		} `json:"recent_payment_logs"`
		RecentActivity []struct {
			ID       string `json:"id"`
			TenantID string `json:"tenant_id"`
			Action   string `json:"action"`
		} `json:"recent_activity"`
		Stations []struct {
			ID       string `json:"id"`
			TenantID string `json:"tenant_id"`
		} `json:"stations"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	assert.Equal(t, 2, resp.Summary.TotalCheckouts)
	assert.Equal(t, 1, resp.Summary.SuccessfulCheckouts)
	assert.Equal(t, 1, resp.Summary.PendingCheckouts)
	assert.Equal(t, 20.0, resp.Summary.GrossRevenue)
	assert.Equal(t, 1.5, resp.Summary.TotalGatewayFees)
	assert.Equal(t, 18.5, resp.Summary.NetRevenue)

	assert.Len(t, resp.CheckoutTrends, 2)
	assert.Len(t, resp.ProviderBreakdown, 2)
	assert.Len(t, resp.CurrencyBreakdown, 1)
	assert.Equal(t, "CNY", resp.CurrencyBreakdown[0].Currency)
	if assert.Len(t, resp.MachineActivity, 1) {
		assert.Equal(t, "store-ops-a", resp.MachineActivity[0].StoreID)
		assert.Equal(t, "store-a@example.com", resp.MachineActivity[0].StoreEmail)
		assert.Equal(t, 2, resp.MachineActivity[0].TotalOrders)
		assert.Equal(t, 2, resp.MachineActivity[0].TotalPayments)
		assert.Equal(t, 1, resp.MachineActivity[0].SuccessfulPayments)
		assert.Equal(t, 1, resp.MachineActivity[0].ActiveOrders)
		assert.Equal(t, 20.0, resp.MachineActivity[0].GrossRevenue)
	}

	if assert.Len(t, resp.RecentPaymentLogs, 1) {
		assert.Equal(t, "payment-a-1", resp.RecentPaymentLogs[0].ID)
		assert.Equal(t, "customer-a@example.com", resp.RecentPaymentLogs[0].UserEmail)
		assert.Equal(t, "store-a@example.com", resp.RecentPaymentLogs[0].StoreEmail)
	}

	if assert.Len(t, resp.RecentActivity, 1) {
		assert.Equal(t, "tenant-ops-a", resp.RecentActivity[0].TenantID)
		assert.Equal(t, "payment_received", resp.RecentActivity[0].Action)
	}

	if assert.Len(t, resp.Stations, 1) {
		assert.Equal(t, "tenant-ops-a", resp.Stations[0].TenantID)
	}
}

func TestPaymentOperationsCountsOnlyWinningOrderPaymentAsRevenue(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "admin-winner-stats")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-winner-stats")
		handler.GetTenantPaymentOperations(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-winner-stats", Name: "Winner Stats", Slug: "winner-stats",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.User{
		ID: "customer-winner-stats", Email: "winner@example.com", TenantID: "tenant-winner-stats", Role: "user",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-winner-stats", UserID: "customer-winner-stats", TenantID: "tenant-winner-stats",
		PaymentID: "payment-winner-stats", Status: "paid", TotalAmount: 25,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-pending-stats", UserID: "customer-winner-stats", TenantID: "tenant-winner-stats",
		Status: "created", TotalAmount: 30,
	}).Error)
	for _, paymentRec := range []models.Payment{
		{
			ID: "payment-winner-stats", OrderID: "order-winner-stats", TenantID: "tenant-winner-stats",
			Provider: "wechat", Amount: 25, Currency: "CNY", PaymentEnvironment: "production",
			Status: "success", ServiceFee: 1, CreatedAt: time.Now().UTC(),
		},
		{
			ID: "payment-late-stats", OrderID: "order-winner-stats", TenantID: "tenant-winner-stats",
			Provider: "alipay", Amount: 25, Currency: "CNY", PaymentEnvironment: "production",
			Status: "success", ServiceFee: 2, CreatedAt: time.Now().UTC(),
		},
		{
			ID: "payment-pending-stats", OrderID: "order-pending-stats", TenantID: "tenant-winner-stats",
			Provider: "wechat", Amount: 30, Currency: "CNY", PaymentEnvironment: "production",
			Status: "pending", CreatedAt: time.Now().UTC(),
		},
		{
			ID: "payment-failed-stats", OrderID: "order-pending-stats", TenantID: "tenant-winner-stats",
			Provider: "alipay", Amount: 30, Currency: "CNY", PaymentEnvironment: "production",
			Status: "failed", CreatedAt: time.Now().UTC(),
		},
	} {
		assert.NoError(t, database.DB.Create(&paymentRec).Error)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/payments/operations/tenant?start_at=2020-01-01T00%3A00%3A00Z&end_at=2030-01-01T00%3A00%3A00Z", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Summary struct {
			TotalCheckouts      int     `json:"total_checkouts"`
			SuccessfulCheckouts int     `json:"successful_checkouts"`
			PendingCheckouts    int     `json:"pending_checkouts"`
			FailedCheckouts     int     `json:"failed_checkouts"`
			GrossRevenue        float64 `json:"gross_revenue"`
			TotalGatewayFees    float64 `json:"total_gateway_fees"`
		} `json:"summary"`
		ProviderBreakdown []struct {
			Provider string  `json:"provider"`
			Count    int     `json:"count"`
			Amount   float64 `json:"amount"`
		} `json:"provider_breakdown"`
		RecentPaymentLogs []struct {
			ID string `json:"id"`
		} `json:"recent_payment_logs"`
		RecentPaymentLogsTotal int64 `json:"recent_payment_logs_total"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 2, resp.Summary.TotalCheckouts)
	assert.Equal(t, 1, resp.Summary.SuccessfulCheckouts)
	assert.Equal(t, 1, resp.Summary.PendingCheckouts)
	assert.Equal(t, 0, resp.Summary.FailedCheckouts)
	assert.Equal(t, 25.0, resp.Summary.GrossRevenue)
	assert.Equal(t, 1.0, resp.Summary.TotalGatewayFees)
	assert.Len(t, resp.RecentPaymentLogs, 4)
	assert.Equal(t, int64(4), resp.RecentPaymentLogsTotal)

	providerAmounts := make(map[string]float64, len(resp.ProviderBreakdown))
	providerCounts := make(map[string]int, len(resp.ProviderBreakdown))
	for _, row := range resp.ProviderBreakdown {
		providerAmounts[row.Provider] = row.Amount
		providerCounts[row.Provider] = row.Count
	}
	assert.Equal(t, 25.0, providerAmounts["wechat"])
	assert.Equal(t, 1, providerCounts["wechat"])
	assert.Equal(t, 0.0, providerAmounts["alipay"])
	assert.Equal(t, 0, providerCounts["alipay"])
}

func TestPaymentOperationsWithoutSandboxSeparatesRealAndDummyStatusMatrix(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "admin-status-matrix")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-status-matrix")
		handler.GetTenantPaymentOperations(c)
	})

	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-status-matrix", Name: "Status Matrix", Slug: "status-matrix",
	}).Error)
	now := time.Now().UTC().Add(-10 * time.Minute)
	fixtures := []struct {
		orderID, paymentID, provider, status string
		amount                               float64
	}{
		{"order-real-success", "payment-real-success", paymentProviderWechat, "success", 10},
		{"order-real-pending", "payment-real-pending", paymentProviderAlipay, "pending", 20},
		{"order-real-failed", "payment-real-failed", paymentProviderPaypal, "failed", 30},
		{"order-real-refunded", "payment-real-refunded", paymentProviderWechat, "refunded", 40},
		{"order-dummy-success", "payment-dummy-success", paymentProviderDummy, "success", 99},
	}
	for index, fixture := range fixtures {
		orderStatus := "created"
		paymentID := ""
		if fixture.status == "success" || fixture.status == "refunded" {
			orderStatus = "paid"
			paymentID = fixture.paymentID
		}
		assert.NoError(t, database.DB.Create(&models.PrintOrder{
			ID: fixture.orderID, TenantID: "tenant-status-matrix", PaymentID: paymentID,
			Status: orderStatus, TotalAmount: fixture.amount, CreatedAt: now.Add(time.Duration(index) * time.Second),
		}).Error)
		environment := paymentEnvironmentProduction
		if fixture.provider == paymentProviderDummy {
			environment = paymentEnvironmentSandbox
		}
		assert.NoError(t, database.DB.Create(&models.Payment{
			ID: fixture.paymentID, OrderID: fixture.orderID, TenantID: "tenant-status-matrix",
			Provider: fixture.provider, Amount: fixture.amount, Currency: "CNY",
			PaymentEnvironment: environment, Status: fixture.status,
			CreatedAt: now.Add(time.Duration(index) * time.Second),
		}).Error)
	}

	type operationsResponse struct {
		Summary struct {
			TotalCheckouts      int     `json:"total_checkouts"`
			SuccessfulCheckouts int     `json:"successful_checkouts"`
			PendingCheckouts    int     `json:"pending_checkouts"`
			FailedCheckouts     int     `json:"failed_checkouts"`
			RefundedCheckouts   int     `json:"refunded_checkouts"`
			GrossRevenue        float64 `json:"gross_revenue"`
			RefundedAmount      float64 `json:"refunded_amount"`
		} `json:"summary"`
		RecentPaymentLogs []struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
			Status   string `json:"status"`
		} `json:"recent_payment_logs"`
	}

	query := func(path string) operationsResponse {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var response operationsResponse
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		return response
	}

	real := query("/api/payments/operations/tenant")
	assert.Equal(t, 4, real.Summary.TotalCheckouts)
	assert.Equal(t, 1, real.Summary.SuccessfulCheckouts)
	assert.Equal(t, 1, real.Summary.PendingCheckouts)
	assert.Equal(t, 1, real.Summary.FailedCheckouts)
	assert.Equal(t, 1, real.Summary.RefundedCheckouts)
	assert.Equal(t, 10.0, real.Summary.GrossRevenue)
	assert.Equal(t, 40.0, real.Summary.RefundedAmount)
	if assert.Len(t, real.RecentPaymentLogs, 4) {
		for _, payment := range real.RecentPaymentLogs {
			assert.NotEqual(t, paymentProviderDummy, payment.Provider)
		}
	}

	dummy := query("/api/payments/operations/tenant?provider=dummy")
	assert.Equal(t, 1, dummy.Summary.TotalCheckouts)
	assert.Equal(t, 1, dummy.Summary.SuccessfulCheckouts)
	assert.Equal(t, 99.0, dummy.Summary.GrossRevenue)
	if assert.Len(t, dummy.RecentPaymentLogs, 1) {
		assert.Equal(t, "payment-dummy-success", dummy.RecentPaymentLogs[0].ID)
		assert.Equal(t, "success", dummy.RecentPaymentLogs[0].Status)
	}
}

func TestPaymentOperationsDefaultsToRecentWindowAcrossLegacyFlags(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "admin-default-window")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-default-window")
		handler.GetTenantPaymentOperations(c)
	})
	assert.NoError(t, database.DB.Create(&models.Tenant{
		ID: "tenant-default-window", Name: "Default Window", Slug: "default-window",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.User{
		ID: "customer-default-window", Email: "window@example.com", TenantID: "tenant-default-window", Role: "user",
	}).Error)

	now := time.Now().UTC()
	fixtures := []struct {
		orderID     string
		paymentID   string
		environment string
		amount      float64
		createdAt   time.Time
	}{
		{orderID: "order-recent-production", paymentID: "payment-recent-production", environment: "production", amount: 10, createdAt: now.Add(-10 * time.Minute)},
		{orderID: "order-old-production", paymentID: "payment-old-production", environment: "production", amount: 20, createdAt: now.Add(-2 * time.Hour)},
		{orderID: "order-recent-sandbox", paymentID: "payment-recent-sandbox", environment: "sandbox", amount: 30, createdAt: now.Add(-5 * time.Minute)},
	}
	for _, fixture := range fixtures {
		assert.NoError(t, database.DB.Create(&models.PrintOrder{
			ID: fixture.orderID, UserID: "customer-default-window", TenantID: "tenant-default-window",
			PaymentID: fixture.paymentID, Status: "paid", TotalAmount: fixture.amount,
		}).Error)
		assert.NoError(t, database.DB.Create(&models.Payment{
			ID: fixture.paymentID, OrderID: fixture.orderID, TenantID: "tenant-default-window",
			Provider: "wechat", Amount: fixture.amount, Currency: "CNY",
			PaymentEnvironment: fixture.environment, Status: "success", CreatedAt: fixture.createdAt,
		}).Error)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/payments/operations/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Summary struct {
			TotalCheckouts      int     `json:"total_checkouts"`
			SuccessfulCheckouts int     `json:"successful_checkouts"`
			GrossRevenue        float64 `json:"gross_revenue"`
		} `json:"summary"`
		RecentPaymentLogs []struct {
			ID string `json:"id"`
		} `json:"recent_payment_logs"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 2, resp.Summary.TotalCheckouts)
	assert.Equal(t, 2, resp.Summary.SuccessfulCheckouts)
	assert.Equal(t, 40.0, resp.Summary.GrossRevenue)
	if assert.Len(t, resp.RecentPaymentLogs, 2) {
		ids := []string{resp.RecentPaymentLogs[0].ID, resp.RecentPaymentLogs[1].ID}
		assert.ElementsMatch(t, []string{"payment-recent-production", "payment-recent-sandbox"}, ids)
	}
}

func TestGetTenantPaymentOperationsRejectsUnauthorizedRole(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		handler.GetTenantPaymentOperations(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/operations/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetTenantPaymentOperationsRejectsPrinterStoreRole(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/operations/tenant", func(c *gin.Context) {
		c.Set("user_id", "store-1")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		handler.GetTenantPaymentOperations(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/operations/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestListTenantPaymentHistoryRejectsPrinterStoreRole(t *testing.T) {
	r, handler, cleanup := setupPaymentTestRouter()
	defer cleanup()

	r.GET("/api/payments/history/tenant", func(c *gin.Context) {
		c.Set("user_id", "store-1")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		handler.ListTenantPaymentHistory(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/payments/history/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}
