package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"

	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/payment"
	"github.com/besscroft/picimpact/backend/internal/services/secretbox"
	"github.com/gin-gonic/gin"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/paypal"
	"github.com/go-pay/gopay/wechat/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type paymentService interface {
	CreateAlipayNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	CreateAlipayWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	CreatePaypalNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	CreatePaypalWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	CapturePaypalOrder(ctx context.Context, config *models.PaymentConfig, orderID string) (*payment.PaypalCaptureResult, error)
	CreateWechatNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	CreateWechatWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error)
	RefundOrder(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error
	QueryOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) (string, error)
	CloseOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) error
	GetBillDownloadURL(ctx context.Context, config *models.PaymentConfig, req payment.BillRequest) (map[string]any, error)
	CreatePayout(ctx context.Context, config *models.PaymentConfig, req payment.PayoutRequest) (map[string]any, error)
	QueryPayoutStatus(ctx context.Context, config *models.PaymentConfig, req payment.PayoutStatusRequest) (map[string]any, error)
	RegisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req payment.SplitPartnerRequest) (map[string]any, error)
	UnregisterSplitPartner(ctx context.Context, config *models.PaymentConfig, req payment.SplitPartnerRequest) (map[string]any, error)
	QuerySplitPartners(ctx context.Context, config *models.PaymentConfig, req payment.SplitPartnerQueryRequest) (map[string]any, error)
	QuerySplitPartnerRate(ctx context.Context, config *models.PaymentConfig, req payment.SplitPartnerRateQueryRequest) (map[string]any, error)
	ExecuteProfitShare(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareRequest) (*payment.ProfitShareExecutionResult, error)
	QueryProfitShare(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareQueryRequest) (map[string]any, error)
	ReturnProfitShare(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareReturnRequest) (map[string]any, error)
	QueryProfitShareReturn(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareReturnQueryRequest) (map[string]any, error)
	UnfreezeProfitShare(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareUnfreezeRequest) (map[string]any, error)
	QueryProfitShareUnsplitAmount(ctx context.Context, config *models.PaymentConfig, req payment.ProfitShareUnsplitAmountRequest) (map[string]any, error)
	QueryRefund(ctx context.Context, config *models.PaymentConfig, paymentID string) (*payment.RefundQueryResult, error)
}

type PaymentHandler struct {
	paymentSvc paymentService
}

const (
	paymentProviderWechat = "wechat"
	paymentProviderAlipay = "alipay"
	paymentProviderPaypal = "paypal"
	paymentProviderDummy  = "dummy"

	paymentEnvironmentSandbox    = "sandbox"
	paymentEnvironmentProduction = "production"

	paypalOrderExternalIDPrefix   = "PAYPAL_ORDER:"
	paypalCaptureExternalIDPrefix = "PAYPAL_CAPTURE:"

	authLoginClaimBytes    = 32
	authLoginSessionTTL    = 30 * time.Minute
	authLoginClaimParamKey = "claim"
)

func isDummyPaymentProvider(provider string) bool {
	return strings.EqualFold(strings.TrimSpace(provider), paymentProviderDummy)
}

// createDevicePaymentQRCode creates a native payment QR code / URL for a kiosk
// order. The provider orderID is the Payment record ID so provider webhooks can
// resolve the payment record by out_trade_no.
var createDevicePaymentQRCode = func(provider string, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	provider = normalizePaymentGatewayType(provider)
	if err := applyDevicePaymentNotifyURL(provider, config); err != nil {
		return "", err
	}
	svc := payment.NewService()
	ctx := context.Background()
	switch provider {
	case paymentProviderAlipay:
		return svc.CreateAlipayNative(ctx, config, orderID, amount, title)
	case paymentProviderWechat:
		return svc.CreateWechatNative(ctx, config, orderID, amount, title)
	case paymentProviderPaypal:
		return svc.CreatePaypalNative(ctx, config, orderID, amount, title)
	case paymentProviderDummy:
		// API 独立域名会在反代边界补 /api 前缀；公开 URL 不应重复携带该前缀。
		return devicePaymentPublicBase() + "/payments/" + orderID + "/simulate", nil
	default:
		return "", fmt.Errorf("unsupported payment provider %q", provider)
	}
}

func applyDevicePaymentNotifyURL(provider string, config *models.PaymentConfig) error {
	switch provider {
	case paymentProviderDummy:
		return nil
	case paymentProviderAlipay, paymentProviderWechat, paymentProviderPaypal:
	default:
		return fmt.Errorf("unsupported payment provider %q", provider)
	}
	if config == nil {
		return errors.New("payment config is required")
	}
	baseURL := strings.TrimRight(devicePaymentPublicBase(), "/")
	if baseURL == "" {
		return errors.New("public API base URL is required for payment notifications")
	}
	config.NotifyURL = baseURL + "/api/payments/webhook/" + provider
	return nil
}

func devicePaymentPublicBase() string {
	if base := configuredPublicAPIBaseURL(); base != "" {
		return base
	}
	if domain := strings.TrimSpace(os.Getenv("PUBLIC_BASE_DOMAIN")); domain != "" {
		return "https://api." + domain
	}
	return ""
}

func requestBaseURL(c *gin.Context) string {
	if baseURL := configuredPublicAPIBaseURL(); baseURL != "" {
		return baseURL
	}

	scheme := "http"
	if c.Request != nil && c.Request.TLS != nil {
		scheme = "https"
	} else if strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}

	host := c.Request.Host
	if forwardedHost := strings.TrimSpace(c.GetHeader("X-Forwarded-Host")); forwardedHost != "" {
		host = forwardedHost
	}
	if isLoopbackRequestHost(host) {
		if publicHost := strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ID")); publicHost != "" {
			host = publicHostWithPort(publicHost, requestHostPort(host))
		}
	}
	if host == "" {
		host = "localhost:8080"
	}
	return fmt.Sprintf("%s://%s", scheme, host)
}

func configuredPublicAPIBaseURL() string {
	for _, key := range []string{"API_PUBLIC_BASE_URL", "PUBLIC_API_BASE_URL", "BACKEND_PUBLIC_URL", "PICIMPACT_API_BASE_URL"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return strings.TrimRight(value, "/")
		}
	}
	return ""
}

func isLoopbackRequestHost(host string) bool {
	hostOnly := requestHostName(host)
	return hostOnly == "localhost" || hostOnly == "127.0.0.1" || hostOnly == "::1"
}

func requestHostName(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if name, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(name, "[]")
	}
	return strings.Trim(strings.TrimPrefix(host, "["), "]")
}

func requestHostPort(host string) string {
	_, port, err := net.SplitHostPort(strings.TrimSpace(host))
	if err == nil {
		return port
	}
	return strings.TrimSpace(os.Getenv("PORT"))
}

func publicHostWithPort(host, fallbackPort string) string {
	host = strings.TrimSpace(host)
	if host == "" || fallbackPort == "" {
		return host
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return host
	}
	return net.JoinHostPort(host, fallbackPort)
}

func buildPublicGalleryReturnURL(c *gin.Context, tenantSlug, albumID, paymentID string) string {
	values := url.Values{}
	values.Set("album", albumID)
	values.Set("payment_id", paymentID)
	values.Set("view", "mobile")
	return fmt.Sprintf("%s/p/%s?%s", requestBaseURL(c), url.PathEscape(tenantSlug), values.Encode())
}

func buildSessionReturnURL(c *gin.Context, sessionID, provider, claim string) string {
	values := url.Values{}
	values.Set("provider", provider)
	values.Set(authLoginClaimParamKey, claim)
	values.Set("gateway_return", "1")
	return fmt.Sprintf("%s/session/%s?%s", requestBaseURL(c), url.PathEscape(sessionID), values.Encode())
}

func appendWechatRedirectURL(payURL, redirectURL string) string {
	if strings.TrimSpace(payURL) == "" || strings.TrimSpace(redirectURL) == "" {
		return payURL
	}
	separator := "&"
	if !strings.Contains(payURL, "?") {
		separator = "?"
	}
	return payURL + separator + "redirect_url=" + url.QueryEscape(redirectURL)
}

func NewPaymentHandler(svc *payment.Service) *PaymentHandler {
	return &PaymentHandler{paymentSvc: svc}
}

func generateAuthLoginClaim() (string, string, time.Time, error) {
	raw := make([]byte, authLoginClaimBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", time.Time{}, err
	}
	claim := hex.EncodeToString(raw)
	claimHash := authLoginClaimHash(claim)
	return claim, claimHash, time.Now().Add(authLoginSessionTTL), nil
}

func authLoginClaimHash(claim string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(claim)))
	return hex.EncodeToString(sum[:])
}

func verifyAuthLoginClaim(paymentRec *models.Payment, claim string) error {
	if paymentRec == nil {
		return errors.New("login session not found")
	}
	if strings.TrimSpace(paymentRec.LoginSessionSecretHash) == "" {
		return errors.New("login session claim is missing")
	}
	if strings.TrimSpace(claim) == "" {
		return errors.New("login session claim is required")
	}
	if paymentRec.LoginSessionExpiresAt == nil || time.Now().After(*paymentRec.LoginSessionExpiresAt) {
		return errors.New("login session expired")
	}
	expected := []byte(strings.TrimSpace(paymentRec.LoginSessionSecretHash))
	actual := []byte(authLoginClaimHash(claim))
	if subtle.ConstantTimeCompare(expected, actual) != 1 {
		return errors.New("invalid login session claim")
	}
	if paymentRec.LoginSessionConsumedAt != nil {
		return errors.New("login session already claimed")
	}
	return nil
}

func respondAuthLoginClaimError(c *gin.Context, err error) {
	statusCode := http.StatusUnauthorized
	if err != nil {
		switch err.Error() {
		case "login session expired", "login session already claimed":
			statusCode = http.StatusGone
		}
	}
	c.JSON(statusCode, gin.H{"error": err.Error()})
}

type PaymentBillQuery struct {
	Provider    string `form:"provider" binding:"required,oneof=wechat alipay"`
	BillType    string `form:"bill_type" binding:"required"`
	BillDate    string `form:"bill_date"`
	TarType     string `form:"tar_type"`
	AccountType string `form:"account_type"`
	SubMchID    string `form:"sub_mchid"`
	TenantID    string `form:"tenant_id"`
}

type PaymentPayoutRequest struct {
	Provider          string  `json:"provider" binding:"required,oneof=wechat alipay"`
	Mode              string  `json:"mode"`
	Amount            float64 `json:"amount" binding:"required,gt=0"`
	Remark            string  `json:"remark"`
	OutRequestNo      string  `json:"out_request_no"`
	TenantID          string  `json:"tenant_id"`
	SubMchID          string  `json:"sub_mchid"`
	AccountType       string  `json:"account_type"`
	PayeeIdentity     string  `json:"payee_identity"`
	PayeeIdentityType string  `json:"payee_identity_type"`
	PayeeName         string  `json:"payee_name"`
	OrderTitle        string  `json:"order_title"`
	ProductCode       string  `json:"product_code"`
	BizScene          string  `json:"biz_scene"`
	AppAuthToken      string  `json:"app_auth_token"`
}

type PaymentPayoutStatusQuery struct {
	Provider     string `form:"provider" binding:"required,oneof=wechat alipay"`
	Mode         string `form:"mode"`
	WithdrawID   string `form:"withdraw_id"`
	OutRequestNo string `form:"out_request_no"`
	TenantID     string `form:"tenant_id"`
	SubMchID     string `form:"sub_mchid"`
}

type StartAuthLoginSessionRequest struct {
	Provider string `json:"provider" binding:"required,oneof=wechat alipay paypal"`
	PayMode  string `json:"pay_mode" binding:"omitempty,oneof=native web"`
	Claim    string `json:"claim" binding:"required"`
}

type CreateRefundRequestInput struct {
	Amount      float64 `json:"amount" binding:"required,gt=0"`
	Reason      string  `json:"reason" binding:"required"`
	RequestKey  string  `json:"request_key"`
	EarlyRefund bool    `json:"early_refund"`
}

type ReviewRefundRequestInput struct {
	Action      string `json:"action" binding:"required,oneof=approve reject"`
	Note        string `json:"note"`
	AcceptEarly bool   `json:"accept_early"`
}

type ListRefundRequestsQuery struct {
	TenantID  string `form:"tenant_id"`
	Status    string `form:"status"`
	Provider  string `form:"provider"`
	PaymentID string `form:"payment_id"`
}

type ListPaymentPartnersQuery struct {
	TenantID    string `form:"tenant_id"`
	GatewayType string `form:"gateway_type"`
	Status      string `form:"status"`
}

type PaymentSplitStatusQuery struct {
	TenantID     string `form:"tenant_id"`
	OutRequestNo string `form:"out_request_no"`
	AppAuthToken string `form:"app_auth_token"`
}

type PaymentSplitReturnStatusQuery struct {
	TenantID     string `form:"tenant_id"`
	OutRequestNo string `form:"out_request_no"`
	OutReturnNo  string `form:"out_return_no" binding:"required"`
	AppAuthToken string `form:"app_auth_token"`
}

type PaymentSplitUnsplitAmountQuery struct {
	TenantID     string `form:"tenant_id"`
	AppAuthToken string `form:"app_auth_token"`
}

// CreateAuthLoginURL creates a payment URL that also performs OpenID auth
func (h *PaymentHandler) CreateAuthLoginURL(c *gin.Context) {
	role := c.GetString("user_role")
	if !canCreatePaymentLoginSession(role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to create login payment sessions"})
		return
	}

	tenantID := GetTenantID(c)
	if role == "super_admin" {
		if requestedTenantID := c.Query("tenant_id"); requestedTenantID != "" {
			tenantID = requestedTenantID
		}
	}
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return
	}

	requestedProvider := normalizePaymentGatewayType(c.Query("provider"))
	providers := []string{}
	if requestedProvider != "" {
		availableProviders := availableAuthLoginProviders(tenantID)
		allowed := false
		for _, candidate := range availableProviders {
			if candidate == requestedProvider {
				allowed = true
				break
			}
		}
		if !allowed {
			c.JSON(http.StatusForbidden, gin.H{"error": "Payment login provider is not enabled"})
			return
		}
		providers = []string{requestedProvider}
	} else {
		providers = availableAuthLoginProviders(tenantID)
	}
	if len(providers) == 0 {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "No active payment login providers"})
		return
	}
	provider := providers[0]

	claim, claimHash, expiresAt, err := generateAuthLoginClaim()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create login session"})
		return
	}

	paymentRec := models.Payment{
		TenantID:               tenantID,
		Provider:               provider,
		Amount:                 1.0,
		Currency:               defaultPaymentCurrency(provider),
		PaymentEnvironment:     paymentEnvironmentProduction,
		Status:                 "pending",
		LoginSessionSecretHash: claimHash,
		LoginSessionExpiresAt:  &expiresAt,
	}
	if err := database.DB.Create(&paymentRec).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create login session"})
		return
	}

	options := make([]gin.H, 0, len(providers))
	for _, candidate := range providers {
		values := url.Values{}
		values.Set("provider", candidate)
		values.Set(authLoginClaimParamKey, claim)
		options = append(options, gin.H{
			"provider": candidate,
			"pay_mode": "web",
			"pay_url":  fmt.Sprintf("/session/%s?%s", paymentRec.ID, values.Encode()),
		})
	}

	sessionValues := url.Values{}
	sessionValues.Set("provider", provider)
	sessionValues.Set(authLoginClaimParamKey, claim)
	sessionURL := fmt.Sprintf("/session/%s?%s", paymentRec.ID, sessionValues.Encode())
	response := gin.H{
		"login_session_id": paymentRec.ID,
		"session_url":      sessionURL,
		"pay_url":          sessionURL,
		"pay_mode":         "web",
		"instruction":      "Scan this to pay and log in",
		"payment_options":  options,
		"expires_at":       expiresAt,
	}

	if len(options) > 1 {
		response["instruction"] = "Render H5 payment options so the user can choose an enabled provider"
	} else if len(options) == 1 {
		response["provider"] = options[0]["provider"]
		response["pay_url"] = options[0]["pay_url"]
	}

	c.JSON(http.StatusOK, response)
}

func (h *PaymentHandler) StartAuthLoginSession(c *gin.Context) {
	var req StartAuthLoginSessionRequest
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	sessionID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.Where("id = ? AND order_id = ''", sessionID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Login session not found"})
		return
	}
	if err := verifyAuthLoginClaim(&paymentRec, req.Claim); err != nil {
		respondAuthLoginClaimError(c, err)
		return
	}
	if paymentRec.Status == "success" {
		user, err := findUserByPaymentRecord(&paymentRec)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"payment_id": paymentRec.ID, "status": paymentRec.Status})
			return
		}
		token, err := middleware.GenerateToken(user.ID, user.Email, user.TenantID, user.Role)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate token"})
			return
		}
		now := time.Now()
		if err := database.DB.Model(&paymentRec).Update("login_session_consumed_at", &now).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to claim login session"})
			return
		}
		setAuthCookie(c, token)
		c.JSON(http.StatusOK, gin.H{"payment_id": paymentRec.ID, "status": paymentRec.Status, "token": token, "user": authUserResponse(*user)})
		return
	}
	if paymentRec.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Login session is not payable"})
		return
	}

	if paymentRec.Provider != req.Provider {
		paymentRec.Provider = req.Provider
		if err := database.DB.Model(&paymentRec).Update("provider", req.Provider).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update payment provider"})
			return
		}
	}

	config, err := loadActivePaymentConfig(paymentRec.TenantID, paymentRec.Provider)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Payment gateway not configured or disabled for this tenant"})
		return
	}
	configForRequest := *config
	applyRuntimePaymentNotifyURL(c, paymentRec.Provider, &configForRequest)
	paymentRec.Currency = paymentCurrencyFromConfig(paymentRec.Provider, config)
	paymentRec.PaymentEnvironment = paymentEnvironmentFromConfig(config)
	paymentRec.PaymentConfigID = config.ID
	if err := database.DB.Model(&paymentRec).Updates(map[string]any{
		"currency":            paymentRec.Currency,
		"payment_environment": paymentRec.PaymentEnvironment,
		"payment_config_id":   paymentRec.PaymentConfigID,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update login payment session"})
		return
	}

	title := configForRequest.Subject
	if title == "" {
		title = "PicImpact Website Access"
	}
	payMode := resolvePaymentMode(req.PayMode, config)
	if payMode == "web" {
		configForRequest.ReturnURL = buildSessionReturnURL(c, paymentRec.ID, req.Provider, req.Claim)
	}
	payURL, err := initiateGatewayPayment(c.Request.Context(), h.paymentSvc, &configForRequest, paymentRec.Provider, payMode, paymentRec.ID, paymentRec.Amount, title)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to initiate payment: " + err.Error()})
		return
	}
	if paymentRec.Provider == "wechat" && payMode == "web" {
		payURL = appendWechatRedirectURL(payURL, configForRequest.ReturnURL)
	}
	if paymentRec.Provider == paymentProviderPaypal {
		if paypalOrderID := paypalOrderIDFromApprovalURL(payURL); paypalOrderID != "" {
			paymentRec.ExternalID = paypalOrderExternalIDPrefix + paypalOrderID
			_ = database.DB.Model(&paymentRec).Update("external_id", paymentRec.ExternalID).Error
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"payment_id": paymentRec.ID,
		"pay_url":    payURL,
		"status":     paymentRec.Status,
		"pay_mode":   payMode,
		"provider":   paymentRec.Provider,
	})
}

func (h *PaymentHandler) GetAuthLoginSessionStatus(c *gin.Context) {
	sessionID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.Where("id = ? AND order_id = ''", sessionID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Login session not found"})
		return
	}
	if err := verifyAuthLoginClaim(&paymentRec, c.Query(authLoginClaimParamKey)); err != nil {
		respondAuthLoginClaimError(c, err)
		return
	}

	res := gin.H{
		"payment_id": paymentRec.ID,
		"status":     paymentRec.Status,
		"provider":   paymentRec.Provider,
		"available_providers": func() []string {
			return availableAuthLoginProviders(paymentRec.TenantID)
		}(),
	}
	if paymentRec.Status == "success" {
		user, err := findUserByPaymentRecord(&paymentRec)
		if err == nil {
			token, tokenErr := middleware.GenerateToken(user.ID, user.Email, user.TenantID, user.Role)
			if tokenErr == nil {
				now := time.Now()
				if err := database.DB.Model(&paymentRec).Update("login_session_consumed_at", &now).Error; err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to claim login session"})
					return
				}
				setAuthCookie(c, token)
				res["token"] = token
				res["user"] = authUserResponse(*user)
			}
		}
	}
	c.JSON(http.StatusOK, res)
}

// WechatWebhook handles notifications from WeChat Pay with V3 signature verification
func (h *PaymentHandler) WechatWebhook(c *gin.Context) {
	var configs []models.PaymentConfig
	if err := database.DB.Where("gateway_type = ?", "wechat").Find(&configs).Error; err != nil {
		respondWechatWebhook(c, http.StatusInternalServerError, "failed to load payment configuration")
		return
	}
	if len(configs) == 0 {
		respondWechatWebhook(c, http.StatusServiceUnavailable, "wechat payment configuration is unavailable")
		return
	}
	for i := range configs {
		if err := decryptPaymentConfigForRuntime(&configs[i]); err != nil {
			respondWechatWebhook(c, http.StatusUnauthorized, "wechat payment configuration cannot be decrypted")
			return
		}
	}

	notifyReq, err := wechat.V3ParseNotify(c.Request)
	if err != nil {
		respondWechatWebhook(c, http.StatusBadRequest, "invalid wechat webhook payload")
		return
	}

	paymentRec, status, externalID, bankType, payerSubject, notificationID, rawBody, err := resolveWechatWebhook(configs, notifyReq)
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			respondWechatWebhook(c, http.StatusNotFound, "payment not found")
		default:
			respondWechatWebhook(c, http.StatusUnauthorized, "wechat webhook verification failed")
		}
		return
	}

	if err := h.handlePaymentStatusUpdate(c, paymentRec, "wechat", status, rawBody, externalID, bankType, payerSubject, notificationID); err != nil {
		respondWechatWebhook(c, http.StatusInternalServerError, "failed to persist payment update")
		return
	}

	respondWechatWebhook(c, http.StatusOK, "success")
}

func (h *PaymentHandler) WechatWebhookProbe(c *gin.Context) {
	c.String(http.StatusOK, "ok")
}

// AlipayWebhook handles notifications from Alipay with signature verification
func (h *PaymentHandler) AlipayWebhook(c *gin.Context) {
	bodyMap, err := alipay.ParseNotifyToBodyMap(c.Request)
	if err != nil {
		respondAlipayWebhook(c, http.StatusBadRequest)
		return
	}

	paymentID := strings.TrimSpace(bodyMap.GetString("out_trade_no"))
	if paymentID == "" {
		respondAlipayWebhook(c, http.StatusBadRequest)
		return
	}

	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
		respondAlipayWebhook(c, http.StatusNotFound)
		return
	}

	selectedConfig, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		respondAlipayWebhook(c, http.StatusInternalServerError)
		return
	}
	if !verifyAlipayWebhookSignature(*selectedConfig, bodyMap) {
		respondAlipayWebhook(c, http.StatusUnauthorized)
		return
	}

	if paymentRec.TenantID != selectedConfig.TenantID || paymentRec.Provider != "alipay" {
		respondAlipayWebhook(c, http.StatusForbidden)
		return
	}
	if selectedConfig.AppID != "" && bodyMap.GetString("app_id") != "" && bodyMap.GetString("app_id") != selectedConfig.AppID {
		respondAlipayWebhook(c, http.StatusUnauthorized)
		return
	}
	if !amountStringMatchesPayment(paymentRec.Amount, bodyMap.GetString("total_amount")) {
		respondAlipayWebhook(c, http.StatusUnauthorized)
		return
	}

	rawBody, _ := json.Marshal(bodyMap)
	status := mapAlipayTradeStatus(bodyMap)
	payerSubject := firstNonEmpty(
		bodyMap.GetString("buyer_open_id"),
		bodyMap.GetString("open_id"),
		bodyMap.GetString("buyer_id"),
	)
	if err := h.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		"alipay",
		status,
		string(rawBody),
		bodyMap.GetString("trade_no"),
		"",
		payerSubject,
		bodyMap.GetString("notify_id"),
	); err != nil {
		respondAlipayWebhook(c, http.StatusInternalServerError)
		return
	}

	respondAlipayWebhook(c, http.StatusOK)
}

func (h *PaymentHandler) AlipayWebhookProbe(c *gin.Context) {
	c.String(http.StatusOK, "ok")
}

// PaypalWebhook handles notifications from PayPal Webhooks.
func (h *PaymentHandler) PaypalWebhook(c *gin.Context) {
	rawBody, err := c.GetRawData()
	if err != nil {
		respondPaypalWebhook(c, http.StatusBadRequest, "invalid paypal webhook payload")
		return
	}

	var event paypal.WebhookEvent
	if err := json.Unmarshal(rawBody, &event); err != nil {
		respondPaypalWebhook(c, http.StatusBadRequest, "invalid paypal webhook json")
		return
	}

	paymentID := paypalEventPaymentID(&event)
	if paymentID == "" {
		respondPaypalWebhook(c, http.StatusBadRequest, "missing paypal custom_id")
		return
	}

	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
		respondPaypalWebhook(c, http.StatusNotFound, "payment not found")
		return
	}

	selectedConfig, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		respondPaypalWebhook(c, http.StatusInternalServerError, "failed to load payment configuration")
		return
	}
	if !verifyPaypalWebhookSignature(c, *selectedConfig, rawBody, &event) {
		respondPaypalWebhook(c, http.StatusUnauthorized, "paypal webhook verification failed")
		return
	}

	if paymentRec.TenantID != selectedConfig.TenantID || paymentRec.Provider != paymentProviderPaypal {
		respondPaypalWebhook(c, http.StatusForbidden, "paypal payment tenant mismatch")
		return
	}
	if amount := paypalEventAmount(&event); amount > 0 && !amountStringMatchesPayment(paymentRec.Amount, fmt.Sprintf("%.2f", amount)) {
		respondPaypalWebhook(c, http.StatusUnauthorized, "paypal payment amount mismatch")
		return
	}

	if err := h.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		paymentProviderPaypal,
		mapPaypalEventStatus(&event),
		string(rawBody),
		paypalEventExternalID(&event),
		"",
		paypalEventPayerSubject(&event),
		event.Id,
	); err != nil {
		respondPaypalWebhook(c, http.StatusInternalServerError, "failed to persist payment update")
		return
	}

	respondPaypalWebhook(c, http.StatusOK, "success")
}

func (h *PaymentHandler) PaypalWebhookProbe(c *gin.Context) {
	c.String(http.StatusOK, "ok")
}

func (h *PaymentHandler) CapturePaypalPayment(c *gin.Context) {
	paymentID := strings.TrimSpace(c.Param("id"))
	var req struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}
	if paymentRec.Provider != paymentProviderPaypal {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Payment provider is not PayPal"})
		return
	}
	if paymentRec.Status == "success" {
		c.JSON(http.StatusOK, gin.H{"payment_id": paymentRec.ID, "status": paymentRec.Status})
		return
	}

	storedKind, storedID := paypalExternalIDParts(paymentRec.ExternalID)
	token := strings.TrimSpace(req.Token)
	if storedKind != "order" || storedID == "" || token == "" || storedID != token {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "PayPal order token does not match this payment"})
		return
	}

	config, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing: " + err.Error()})
		return
	}
	result, err := h.paymentSvc.CapturePaypalOrder(c.Request.Context(), config, paypalOrderExternalIDPrefix+storedID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "PayPal capture failed: " + err.Error()})
		return
	}
	if strings.EqualFold(result.Status, "COMPLETED") && strings.TrimSpace(result.CaptureID) == "" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "PayPal capture completed without capture id"})
		return
	}
	raw, _ := json.Marshal(result.Raw)
	status := "pending"
	if strings.EqualFold(result.Status, "COMPLETED") {
		status = "success"
	} else if strings.EqualFold(result.Status, "DECLINED") || strings.EqualFold(result.Status, "FAILED") {
		status = "failed"
	}
	externalID := paypalCaptureExternalIDPrefix + firstNonEmpty(result.CaptureID, result.OrderID, storedID)
	if err := h.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		paymentProviderPaypal,
		status,
		string(raw),
		externalID,
		"",
		"",
		firstNonEmpty(result.CaptureID, result.OrderID),
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to persist payment capture"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"payment_id":  paymentRec.ID,
		"status":      status,
		"capture_id":  result.CaptureID,
		"paypal_id":   firstNonEmpty(result.CaptureID, result.OrderID),
		"paypal_stat": result.Status,
	})
}

func (h *PaymentHandler) handlePaymentStatusUpdate(
	c *gin.Context,
	paymentRec *models.Payment,
	provider string,
	status string,
	rawBody string,
	externalID string,
	bankType string,
	payerSubject string,
	notificationID string,
) error {
	processed, err := applyPaymentStatusUpdate(
		paymentRec, provider, status, rawBody, externalID, bankType, payerSubject, notificationID)
	if err != nil {
		return err
	}
	if processed {
		LogSecurityEvent(c, "", "", "", "payment_received", status, "Payment ID: "+paymentRec.ID)
	}
	return nil
}

func applyPaymentStatusUpdate(
	paymentRec *models.Payment,
	provider string,
	status string,
	rawBody string,
	externalID string,
	bankType string,
	payerSubject string,
	notificationID string,
) (bool, error) {
	if alreadyProcessedPaymentNotification(paymentRec.ID, provider, notificationID, rawBody, status) {
		return false, nil
	}

	orderID := strings.TrimSpace(paymentRec.OrderID)
	tenantID := strings.TrimSpace(paymentRec.TenantID)

	paymentLog := models.PaymentLog{
		PaymentID: paymentRec.ID,
		Provider:  provider,
		SourceID:  notificationID,
		RawData:   rawBody,
		Status:    "webhook_" + status,
	}
	database.DB.Create(&paymentLog)

	if paymentRec.Status == status {
		confirmationTime := time.Now()
		var realtimePayload map[string]interface{}
		shouldNotify := true
		if err := database.DB.Transaction(func(tx *gorm.DB) error {
			if status == "success" && paymentRec.ConfirmedAt == nil {
				if err := tx.Model(&models.Payment{}).Where("id = ? AND confirmed_at IS NULL", paymentRec.ID).Update("confirmed_at", confirmationTime).Error; err != nil {
					return err
				}
				paymentRec.ConfirmedAt = &confirmationTime
			}
			if orderID != "" {
				var err error
				if status == "success" {
					shouldNotify, err = settleSuccessfulOrderPayment(tx, paymentRec, orderID, tenantID, payerSubject, time.Now())
				} else {
					shouldNotify, err = shouldNotifyOrderPayment(tx, paymentRec.ID, orderID, tenantID)
				}
				if err != nil {
					return err
				}
			}
			if !shouldNotify {
				return nil
			}
			var err error
			realtimePayload, err = enqueuePaymentStatusUpdate(
				tx, paymentRec, provider, status, externalID, orderID, tenantID, notificationID)
			return err
		}); err != nil {
			return false, err
		}
		if shouldNotify {
			requestDeviceCommandFlush()
			broadcastPaymentStatusUpdate(tenantID, realtimePayload)
		}
		return true, nil
	}

	tx := database.DB.Begin()
	now := time.Now()

	updates := map[string]interface{}{
		"status":       status,
		"updated_at":   now,
		"raw_callback": rawBody,
	}

	if externalID != "" {
		updates["external_id"] = externalID
	}
	if bankType != "" {
		updates["bank_type"] = bankType
	}
	if status == "success" && paymentRec.ConfirmedAt == nil {
		updates["confirmed_at"] = now
	}
	effectiveExternalID := externalID
	if status == "success" && effectiveExternalID == "" && strings.Contains(rawBody, `"simulated":true`) {
		effectiveExternalID = "SIMULATED_" + time.Now().Format("20060102150405")
		updates["external_id"] = effectiveExternalID
	}

	if err := tx.Model(paymentRec).Updates(updates).Error; err != nil {
		tx.Rollback()
		return false, err
	}

	shouldNotify := true
	if orderID != "" {
		var err error
		if status == "success" {
			shouldNotify, err = settleSuccessfulOrderPayment(tx, paymentRec, orderID, tenantID, payerSubject, now)
		} else {
			shouldNotify, err = shouldNotifyOrderPayment(tx, paymentRec.ID, orderID, tenantID)
		}
		if err != nil {
			tx.Rollback()
			return false, err
		}
	} else if status == "success" && payerSubject != "" {
		// Flow 2: Mapping a verified provider payer identity to a user
		if payerSubject != "" {
			var openAccount models.OpenIDAccount
			var user models.User
			err := tx.Where("subject = ? AND issuer = ? AND tenant_id = ?", payerSubject, provider, paymentRec.TenantID).First(&openAccount).Error
			if err == nil {
				tx.First(&user, "id = ?", openAccount.UserID)
			} else {
				user = models.User{
					Email:    payerSubject + "@" + provider + ".local",
					Role:     "user",
					TenantID: tenantID,
				}
				tx.Create(&user)
				openAccount = models.OpenIDAccount{
					UserID:   user.ID,
					Subject:  payerSubject,
					Issuer:   provider,
					TenantID: user.TenantID,
				}
				tx.Create(&openAccount)
			}
			token, _ := middleware.GenerateToken(user.ID, user.Email, user.TenantID, user.Role)
			tx.Model(paymentRec).Update("external_id", "TOKEN:"+token)
		}
	}

	var realtimePayload map[string]interface{}
	if shouldNotify {
		payload, enqueueErr := enqueuePaymentStatusUpdate(
			tx, paymentRec, provider, status, effectiveExternalID, orderID, tenantID, notificationID)
		if enqueueErr != nil {
			tx.Rollback()
			return false, enqueueErr
		}
		realtimePayload = payload
	}

	if err := tx.Commit().Error; err != nil {
		return false, err
	}

	paymentRec.Status = status
	if status == "success" && paymentRec.ConfirmedAt == nil {
		paymentRec.ConfirmedAt = &now
	}
	if effectiveExternalID != "" {
		paymentRec.ExternalID = effectiveExternalID
	}
	if shouldNotify {
		requestDeviceCommandFlush()
		broadcastPaymentStatusUpdate(tenantID, realtimePayload)
	}
	return true, nil
}

func settleSuccessfulOrderPayment(
	tx *gorm.DB,
	paymentRec *models.Payment,
	orderID string,
	tenantID string,
	payerSubject string,
	now time.Time,
) (bool, error) {
	var order models.PrintOrder
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "tenant_id", "payment_id", "status", "user_id").
		Where("id = ? AND tenant_id = ?", orderID, tenantID).
		First(&order).Error; err != nil {
		return false, err
	}

	if order.PaymentID != "" && order.PaymentID != paymentRec.ID {
		var pendingRefundCount int64
		if err := tx.Model(&models.PaymentRefundRequest{}).
			Where("payment_id = ? AND status = ? AND requested_by = ?", paymentRec.ID, "pending", "system").
			Count(&pendingRefundCount).Error; err != nil {
			return false, err
		}
		if pendingRefundCount == 0 {
			refundRequest := models.PaymentRefundRequest{
				PaymentID:   paymentRec.ID,
				TenantID:    tenantID,
				Provider:    paymentRec.Provider,
				RequestedBy: "system",
				Amount:      paymentRec.Amount,
				Reason: fmt.Sprintf(
					"duplicate payment for order %s; winning payment %s",
					orderID,
					order.PaymentID,
				),
				Status: "pending",
			}
			if err := tx.Create(&refundRequest).Error; err != nil {
				return false, err
			}
		}
		return false, nil
	}

	orderUpdates := map[string]interface{}{
		"payment_id": paymentRec.ID,
		"updated_at": now,
	}
	if order.Status == "created" {
		orderUpdates["status"] = "paid"
	}
	if err := tx.Model(&models.PrintOrder{}).
		Where("id = ? AND tenant_id = ?", orderID, tenantID).
		Updates(orderUpdates).Error; err != nil {
		return false, err
	}
	if err := tx.Model(&models.Payment{}).
		Where("order_id = ? AND tenant_id = ? AND id <> ? AND status = ?", orderID, tenantID, paymentRec.ID, "pending").
		Updates(map[string]interface{}{"status": "closed", "updated_at": now}).Error; err != nil {
		return false, err
	}

	// A verified provider payer subject is the only source of customer album
	// ownership. Bind it only when the payment account is explicitly configured
	// for the same mini-program AppID used by customer login.
	if subject := strings.TrimSpace(payerSubject); subject != "" {
		var config models.PaymentConfig
		configID := strings.TrimSpace(paymentRec.PaymentConfigID)
		if configID != "" {
			configErr := tx.Select("id", "tenant_id", "gateway_type", "app_id").
				Where("id = ? AND tenant_id = ?", configID, tenantID).First(&config).Error
			if configErr != nil && !errors.Is(configErr, gorm.ErrRecordNotFound) {
				return false, configErr
			}
			provider := strings.ToLower(strings.TrimSpace(paymentRec.Provider))
			configuredAppID := ""
			switch provider {
			case customeridentity.ProviderWechat:
				configuredAppID = strings.TrimSpace(os.Getenv("FRAME_WECHAT_APP_ID"))
			case customeridentity.ProviderAlipay:
				configuredAppID = strings.TrimSpace(os.Getenv("FRAME_ALIPAY_APP_ID"))
			}
			if configErr == nil && strings.EqualFold(strings.TrimSpace(config.GatewayType), provider) &&
				configuredAppID != "" && strings.TrimSpace(config.AppID) == configuredAppID {
				_, bindErr := customeridentity.BindPaidOrder(tx, provider, configuredAppID, subject, tenantID, orderID, order.UserID)
				if errors.Is(bindErr, customeridentity.ErrOrderOwnershipConflict) {
					log.Printf("paid order ownership conflict tenant_id=%s order_id=%s payment_id=%s", tenantID, orderID, paymentRec.ID)
				} else if bindErr != nil {
					return false, bindErr
				}
			}
		}
	}
	return true, nil
}

func shouldNotifyOrderPayment(tx *gorm.DB, paymentID, orderID, tenantID string) (bool, error) {
	var order models.PrintOrder
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "payment_id").
		Where("id = ? AND tenant_id = ?", orderID, tenantID).
		First(&order).Error; err != nil {
		return false, err
	}
	return order.PaymentID == "" || order.PaymentID == paymentID, nil
}

func enqueuePaymentStatusUpdate(
	tx *gorm.DB,
	paymentRec *models.Payment,
	provider string,
	status string,
	externalID string,
	orderID string,
	tenantID string,
	notificationID string,
) (map[string]interface{}, error) {
	payload := map[string]interface{}{
		"type":       "payment_update",
		"payment_id": paymentRec.ID,
		"order_id":   orderID,
		"status":     status,
		"amount":     paymentRec.Amount,
		"provider":   provider,
	}
	if accountID := strings.TrimSpace(paymentRec.PaymentConfigID); accountID != "" {
		payload["account_id"] = accountID
	}
	transactionID := strings.TrimSpace(externalID)
	if transactionID == "" {
		transactionID = strings.TrimSpace(paymentRec.ExternalID)
	}
	if transactionID != "" && !strings.HasPrefix(transactionID, "TOKEN:") {
		payload["transaction_id"] = transactionID
	}

	deviceID := ""
	if orderID != "" {
		var order models.PrintOrder
		orderErr := tx.Select("id", "tenant_id", "user_id", "device_id", "store_id").First(&order, "id = ? AND tenant_id = ?", orderID, tenantID).Error
		if orderErr == nil {
			if order.UserID != "" {
				payload["user_id"] = order.UserID
			}
			if order.DeviceID != "" {
				payload["device_id"] = order.DeviceID
				deviceID = order.DeviceID
			}
			if order.StoreID != "" {
				payload["store_id"] = order.StoreID
			}
		} else if !errors.Is(orderErr, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("load payment update order: %w", orderErr)
		}
	}
	if deviceID != "" {
		topic := stationCameraCommandTopic(tenantID, deviceID)
		if topic == "" {
			return nil, errors.New("payment update Camera command topic cannot be resolved")
		}
		causeIdentity := firstNonEmpty(transactionID, notificationID, paymentRec.ID)
		causationID := fmt.Sprintf("provider:%s:%s", strings.ToLower(strings.TrimSpace(provider)), causeIdentity)
		sequence := uint64(1)
		if status == "refunded" {
			sequence = 2
		}
		messageID := fmt.Sprintf("payment:%s:%s", paymentRec.ID, status)
		envelope := map[string]interface{}{
			"schema": "picimpact.payment.v1", "kind": "event", "type": "payment_update",
			"message_id": messageID, "operation_id": "payment:" + paymentRec.ID,
			"correlation_id": orderID, "causation_id": causationID, "aggregate_id": paymentRec.ID,
			"generation": "payment-v1", "aggregate_sequence": sequence, "payload": payload,
		}
		payloadJSON, err := json.Marshal(envelope)
		if err != nil {
			return nil, fmt.Errorf("encode payment update command: %w", err)
		}
		if _, err := deviceoutbox.Enqueue(tx, deviceoutbox.Message{
			MessageID: messageID, OperationID: "payment:" + paymentRec.ID,
			TenantID: tenantID, DeviceID: deviceID, Topic: topic,
			Kind: "payment_update", PayloadJSON: payloadJSON,
			CorrelationID: orderID, CausationID: causationID, AggregateID: paymentRec.ID,
			Generation: "payment-v1", AggregateSequence: sequence,
		}); err != nil {
			return nil, err
		}
	}
	return payload, nil
}

func broadcastPaymentStatusUpdate(tenantID string, payload map[string]interface{}) {
	if userID, ok := payload["user_id"].(string); ok {
		defaultRealtimeHub.sendToUser(tenantID, userID, payload)
	}
}

func (h *PaymentHandler) CheckPaymentStatus(c *gin.Context) {
	id := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", id).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentAccess(c, &paymentRec); !ok {
		return
	}

	res := gin.H{
		"status": paymentRec.Status,
	}
	if paymentRec.Status == "success" {
		if len(paymentRec.ExternalID) > 6 && paymentRec.ExternalID[:6] == "TOKEN:" {
			res["token"] = paymentRec.ExternalID[6:]
		}
	}
	c.JSON(http.StatusOK, res)
}

func (h *PaymentHandler) SimulatePaymentSuccess(c *gin.Context) {
	if os.Getenv("GIN_MODE") == "release" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
		return
	}
	switch c.GetString("user_role") {
	case "accountant":
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentAccess(c, &paymentRec); !ok {
		return
	}

	payerSubject := ""
	if paymentRec.OrderID == "" {
		payerSubject = "simulated_" + paymentRec.ID
	}

	if err := h.handlePaymentStatusUpdate(
		c,
		&paymentRec,
		paymentRec.Provider,
		"success",
		`{"simulated":true}`,
		"",
		"",
		payerSubject,
		"",
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to simulate payment success"})
		return
	}

	c.String(http.StatusOK, "success")
}

// SimulateDummyPayment marks a dummy (模拟预付) payment as success so the kiosk
// order.add_request -> order.ready flow can be exercised end-to-end without a
// real gateway. It is intentionally public and only affects dummy-provider
// payments (simulation only).
func (h *PaymentHandler) SimulateDummyPayment(c *gin.Context) {
	paymentID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}
	if !isDummyPaymentProvider(paymentRec.Provider) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
		return
	}
	if err := h.handlePaymentStatusUpdate(
		c, &paymentRec, paymentRec.Provider, "success",
		`{"simulated":true}`, "", "", "simulated_"+paymentRec.ID, "",
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to simulate payment success"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"payment_id": paymentRec.ID, "status": "success", "simulated": true})
}

func (h *PaymentHandler) RefundPayment(c *gin.Context) {
	paymentID := c.Param("id")
	var req struct {
		Amount float64 `json:"amount" binding:"required"`
		Reason string  `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentMutation(c, &paymentRec); !ok {
		return
	}
	if paymentRec.Status != "success" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only successful payments can be refunded"})
		return
	}
	if req.Amount > paymentRec.Amount {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Refund amount exceeds payment amount"})
		return
	}
	if paymentRec.OrderID != "" {
		if err := ensureRefundPrintSafe(database.DB, paymentRec.TenantID, paymentRec.OrderID, false); err != nil {
			if errors.Is(err, errRefundPrintEvidenceUnresolved) || errors.Is(err, errRefundPrintEvidenceUnknown) {
				c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify print evidence"})
			return
		}
	}

	operatorID := c.GetString("user_id")
	refundRequest := models.PaymentRefundRequest{
		PaymentID:   paymentRec.ID,
		TenantID:    paymentRec.TenantID,
		Provider:    paymentRec.Provider,
		RequestedBy: operatorID,
		Amount:      req.Amount,
		Reason:      req.Reason,
		Status:      "pending",
	}
	if err := database.DB.Create(&refundRequest).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create refund request"})
		return
	}
	LogSecurityEvent(c, operatorID, "", paymentRec.TenantID, "payment_refund_requested", "success", "Payment ID: "+paymentID)

	if _, err := h.processRefundRequest(
		c.Request.Context(),
		&refundRequest,
		operatorID,
		"Automatically approved",
		"REFUND_REQUEST_AUTO_APPROVED",
	); err != nil {
		LogSecurityEvent(c, operatorID, "", paymentRec.TenantID, "payment_refund_auto_approval", "failure", "Refund Request ID: "+refundRequest.ID)
		if errors.Is(err, errPaymentGatewayConfigMissing) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration error: " + err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Refund failed: " + err.Error()})
		return
	}

	LogSecurityEvent(c, operatorID, "", paymentRec.TenantID, "payment_refund_approved", "success", "Refund Request ID: "+refundRequest.ID)
	LogSecurityEvent(c, operatorID, "", paymentRec.TenantID, "payment_refunded", "success", "Payment ID: "+paymentID)
	c.JSON(http.StatusOK, gin.H{
		"message":           "Refund processed successfully",
		"refund_request_id": refundRequest.ID,
	})
}

func (h *PaymentHandler) CheckRefundStatus(c *gin.Context) {
	paymentID := c.Param("id")

	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentAccess(c, &paymentRec); !ok {
		return
	}

	if isDummyPaymentProvider(paymentRec.Provider) {
		status := strings.ToUpper(strings.TrimSpace(paymentRec.Status))
		if status == "" {
			status = "UNKNOWN"
		}
		if paymentRec.Status == "refunded" {
			status = "SUCCESS"
		}
		c.JSON(http.StatusOK, gin.H{
			"payment_id":         paymentRec.ID,
			"provider":           paymentRec.Provider,
			"merchant_refund_no": paymentRec.ID,
			"gateway_refund_id":  paymentRec.ExternalID,
			"refund_status":      status,
			"success_time":       paymentRec.UpdatedAt,
			"refund_amount":      paymentRec.Amount,
		})
		return
	}
	if paymentRec.Provider == paymentProviderPaypal && paymentRec.Status == "refunded" {
		c.JSON(http.StatusOK, gin.H{
			"payment_id":         paymentRec.ID,
			"provider":           paymentRec.Provider,
			"merchant_refund_no": "R_" + gatewayRefundPaymentID(&paymentRec),
			"gateway_refund_id":  paymentRec.ExternalID,
			"refund_status":      "COMPLETED",
			"success_time":       paymentRec.UpdatedAt,
			"refund_amount":      paymentRec.Amount,
		})
		return
	}

	config, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration error: " + err.Error()})
		return
	}

	result, err := h.paymentSvc.QueryRefund(c.Request.Context(), config, paymentRec.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Refund query failed: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"payment_id":         paymentRec.ID,
		"provider":           paymentRec.Provider,
		"merchant_refund_no": result.MerchantRefundNo,
		"gateway_refund_id":  result.GatewayRefundID,
		"refund_status":      result.Status,
		"success_time":       result.SuccessTime,
		"refund_amount":      result.RefundAmount,
		"raw":                result.Raw,
	})
}

func (h *PaymentHandler) CreateRefundRequest(c *gin.Context) {
	var req CreateRefundRequestInput
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	paymentID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentAccess(c, &paymentRec); !ok {
		return
	}
	switch c.GetString("user_role") {
	case "printer_store":
		c.JSON(http.StatusForbidden, gin.H{"error": "Printer stores cannot request refunds"})
		return
	case "accountant":
		c.JSON(http.StatusForbidden, gin.H{"error": "Accountants cannot request refunds"})
		return
	}
	if paymentRec.Status != "success" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only successful payments can be refunded"})
		return
	}
	if req.Amount > paymentRec.Amount {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Refund amount exceeds payment amount"})
		return
	}
	requestKey := strings.TrimSpace(req.RequestKey)
	if requestKey == "" {
		requestKey = uuid.NewString()
	}
	if len(requestKey) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request_key must be 1–128 characters"})
		return
	}
	var existing models.PaymentRefundRequest
	if err := database.DB.Where("tenant_id = ? AND payment_id = ? AND request_key = ?", paymentRec.TenantID, paymentRec.ID, requestKey).First(&existing).Error; err == nil {
		if existing.Amount != req.Amount || existing.Reason != strings.TrimSpace(req.Reason) || existing.RequestedBy != c.GetString("user_id") || existing.EarlyRefund != req.EarlyRefund {
			c.JSON(http.StatusConflict, gin.H{"error": "Conflicting refund request"})
			return
		}
		c.JSON(http.StatusCreated, gin.H{"refund_request": existing})
		return
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to inspect refund request"})
		return
	}
	if paymentRec.OrderID != "" {
		safetyReason, err := printRefundSafetyReason(database.DB, paymentRec.TenantID, paymentRec.OrderID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify print evidence"})
			return
		}
		if req.EarlyRefund && safetyReason == "" {
			c.JSON(http.StatusConflict, gin.H{"error": "Exceptional early refund is only available while print evidence is unresolved"})
			return
		}
		if !req.EarlyRefund && safetyReason != "" {
			c.JSON(http.StatusConflict, gin.H{"error": safetyReason})
			return
		}
	}

	var pendingCount int64
	if err := database.DB.Model(&models.PaymentRefundRequest{}).
		Where("payment_id = ? AND status = ?", paymentRec.ID, "pending").
		Count(&pendingCount).Error; err == nil && pendingCount > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "A pending refund request already exists for this payment"})
		return
	}

	refundRequest := models.PaymentRefundRequest{
		PaymentID:   paymentRec.ID,
		TenantID:    paymentRec.TenantID,
		Provider:    paymentRec.Provider,
		RequestKey:  requestKey,
		RequestedBy: c.GetString("user_id"),
		Amount:      req.Amount,
		Reason:      strings.TrimSpace(req.Reason),
		EarlyRefund: req.EarlyRefund,
		Status:      "pending",
	}
	if err := database.DB.Create(&refundRequest).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create refund request"})
		return
	}

	action := "payment_refund_requested"
	if req.EarlyRefund {
		action = "payment_refund_early_requested"
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", paymentRec.TenantID, action, "success", "Payment ID: "+paymentID)
	c.JSON(http.StatusCreated, gin.H{"refund_request": refundRequest})
}

func (h *PaymentHandler) processRefundRequest(
	ctx context.Context,
	refundRequest *models.PaymentRefundRequest,
	approvedBy string,
	processorNote string,
	rawCallback string,
) (map[string]interface{}, error) {
	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", refundRequest.PaymentID).Error; err != nil {
		return nil, fmt.Errorf("load refund payment: %w", err)
	}
	if paymentRec.Status != "success" {
		return nil, fmt.Errorf("payment status %q cannot be refunded", paymentRec.Status)
	}
	if paymentRec.OrderID != "" && !refundRequest.EarlyRefund {
		if err := ensureRefundPrintSafe(database.DB, paymentRec.TenantID, paymentRec.OrderID, false); err != nil {
			return nil, err
		}
	}

	if !isDummyPaymentProvider(paymentRec.Provider) {
		config, err := loadPaymentConfigForRecord(&paymentRec)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errPaymentGatewayConfigMissing, err)
		}
		refundPaymentID := gatewayRefundPaymentID(&paymentRec)
		if err := h.paymentSvc.RefundOrder(ctx, config, refundPaymentID, paymentRec.Amount, refundRequest.Amount, refundRequest.Reason); err != nil {
			return nil, err
		}
	}

	now := time.Now()
	tx := database.DB.Begin()
	if tx.Error != nil {
		return nil, fmt.Errorf("begin refund transaction: %w", tx.Error)
	}
	paymentResult := tx.Model(&models.Payment{}).
		Where("id = ? AND status = ?", paymentRec.ID, "success").
		Updates(map[string]any{
			"status":       "refunded",
			"updated_at":   now,
			"raw_callback": rawCallback,
		})
	if paymentResult.Error != nil {
		tx.Rollback()
		return nil, fmt.Errorf("persist payment refund status: %w", paymentResult.Error)
	}
	if paymentResult.RowsAffected != 1 {
		tx.Rollback()
		return nil, errors.New("payment is no longer refundable")
	}

	requestResult := tx.Model(&models.PaymentRefundRequest{}).
		Where("id = ? AND status = ?", refundRequest.ID, "pending").
		Updates(map[string]any{
			"status":             "processed",
			"approved_by":        approvedBy,
			"processor_note":     processorNote,
			"early_acknowledged": refundRequest.EarlyAcknowledged,
			"processed_at":       &now,
			"updated_at":         now,
		})
	if requestResult.Error != nil {
		tx.Rollback()
		return nil, fmt.Errorf("persist refund approval: %w", requestResult.Error)
	}
	if requestResult.RowsAffected != 1 {
		tx.Rollback()
		return nil, errors.New("refund request is no longer pending")
	}

	payload, err := enqueuePaymentStatusUpdate(
		tx,
		&paymentRec,
		paymentRec.Provider,
		"refunded",
		paymentRec.ExternalID,
		paymentRec.OrderID,
		paymentRec.TenantID,
		refundRequest.ID,
	)
	if err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("enqueue refund status update: %w", err)
	}
	if err := tx.Commit().Error; err != nil {
		return nil, fmt.Errorf("commit refund transaction: %w", err)
	}

	paymentRec.Status = "refunded"
	refundRequest.Status = "processed"
	refundRequest.ApprovedBy = approvedBy
	refundRequest.ProcessorNote = processorNote
	refundRequest.ProcessedAt = &now
	refundRequest.UpdatedAt = now
	requestDeviceCommandFlush()
	broadcastPaymentStatusUpdate(paymentRec.TenantID, payload)
	return payload, nil
}

func (h *PaymentHandler) ListRefundRequests(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req ListRefundRequestsQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	var requests []models.PaymentRefundRequest
	query := database.DB.Where("tenant_id = ?", tenantID)
	if strings.TrimSpace(req.Status) != "" {
		query = query.Where("status = ?", strings.TrimSpace(req.Status))
	}
	if strings.TrimSpace(req.Provider) != "" {
		query = query.Where("provider = ?", strings.TrimSpace(req.Provider))
	}
	if strings.TrimSpace(req.PaymentID) != "" {
		query = query.Where("payment_id = ?", strings.TrimSpace(req.PaymentID))
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Model(&models.PaymentRefundRequest{}).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count refund requests"})
		return
	}
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&requests).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch refund requests"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"refund_requests": requests, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

func (h *PaymentHandler) ReviewRefundRequest(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req ReviewRefundRequestInput
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	refundRequestID := c.Param("id")
	var refundRequest models.PaymentRefundRequest
	if err := database.DB.First(&refundRequest, "id = ?", refundRequestID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Refund request not found"})
		return
	}
	if c.GetString("user_role") != "super_admin" && refundRequest.TenantID != GetTenantID(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(c.Query("tenant_id")) != "" && refundRequest.TenantID != strings.TrimSpace(c.Query("tenant_id")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if refundRequest.Status != "pending" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Refund request has already been processed"})
		return
	}
	if req.Action == "approve" && refundRequest.RequestedBy == c.GetString("user_id") {
		c.JSON(http.StatusConflict, gin.H{"error": "The requester cannot approve their own refund"})
		return
	}
	if req.Action == "approve" && refundRequest.EarlyRefund && !req.AcceptEarly {
		c.JSON(http.StatusConflict, gin.H{"error": "Explicitly acknowledge the unresolved print risk before approving this exceptional refund"})
		return
	}
	if req.Action == "approve" && refundRequest.EarlyRefund {
		refundRequest.EarlyAcknowledged = true
	}

	now := time.Now()
	updates := map[string]any{
		"approved_by":    c.GetString("user_id"),
		"processor_note": req.Note,
		"processed_at":   &now,
		"updated_at":     now,
	}
	if req.Action == "reject" {
		updates["status"] = "rejected"
		if err := database.DB.Model(&refundRequest).Updates(updates).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reject refund request"})
			return
		}
		LogSecurityEvent(c, c.GetString("user_id"), "", refundRequest.TenantID, "payment_refund_rejected", "success", "Refund Request ID: "+refundRequest.ID)
		c.JSON(http.StatusOK, gin.H{"refund_request": refundRequest.ID, "status": "rejected"})
		return
	}

	if _, err := h.processRefundRequest(
		c.Request.Context(),
		&refundRequest,
		c.GetString("user_id"),
		req.Note,
		"REFUND_REQUEST_APPROVED",
	); err != nil {
		if errors.Is(err, errRefundPrintEvidenceUnresolved) || errors.Is(err, errRefundPrintEvidenceUnknown) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, errPaymentGatewayConfigMissing) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration error: " + err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Refund failed: " + err.Error()})
		return
	}

	LogSecurityEvent(c, c.GetString("user_id"), "", refundRequest.TenantID, "payment_refund_approved", "success", "Refund Request ID: "+refundRequest.ID)
	c.JSON(http.StatusOK, gin.H{"refund_request": refundRequest.ID, "status": "processed"})
}

// ReconcilePayment actively queries the bank to sync local records with gateway truth
func (h *PaymentHandler) ReconcilePayment(c *gin.Context) {
	paymentID := c.Param("id")
	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentMutation(c, &paymentRec); !ok {
		return
	}

	if isDummyPaymentProvider(paymentRec.Provider) {
		c.JSON(http.StatusOK, gin.H{
			"payment_id":      paymentRec.ID,
			"gateway_status":  strings.ToUpper(strings.TrimSpace(paymentRec.Status)),
			"internal_status": paymentRec.Status == "success",
			"message":         "Dummy payment uses local state only",
		})
		return
	}

	config, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing: " + err.Error()})
		return
	}

	status, err := h.paymentSvc.QueryOrder(c.Request.Context(), config, gatewayQueryPaymentID(&paymentRec))
	if err != nil {
		log.Printf("payment reconcile gateway query failed: payment_id=%s tenant_id=%s provider=%s err=%v", paymentRec.ID, paymentRec.TenantID, paymentRec.Provider, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Gateway query failed: " + err.Error()})
		return
	}

	// Map gateway status to internal status
	// Wechat: SUCCESS, REFUND, NOTPAY, CLOSED, REVOKED, USERPAYING, PAYERROR
	// Alipay: TRADE_SUCCESS, TRADE_FINISHED, TRADE_CLOSED, WAIT_BUYER_PAY
	isSuccess := status == "SUCCESS" || status == "TRADE_SUCCESS" || status == "TRADE_FINISHED" || status == "COMPLETED"

	updates := map[string]interface{}{
		"updated_at":   time.Now(),
		"raw_callback": "MANUAL_RECONCILE: " + status,
	}

	if isSuccess && paymentRec.Status != "success" {
		updates["status"] = "success"
		updates["confirmed_at"] = time.Now()
		updates["external_id"] = "RECONCILED_" + time.Now().Format("20060102150405")

		// If it's an order, mark it as paid
		if paymentRec.OrderID != "" {
			database.DB.Model(&models.PrintOrder{}).Where("id = ?", paymentRec.OrderID).Update("status", "paid")
		}
	}

	database.DB.Model(&paymentRec).Updates(updates)

	c.JSON(http.StatusOK, gin.H{
		"payment_id":      paymentRec.ID,
		"gateway_status":  status,
		"internal_status": isSuccess,
		"message":         "Reconciliation complete",
	})
}

func (h *PaymentHandler) ClosePayment(c *gin.Context) {
	paymentID := c.Param("id")

	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if _, ok := authorizePaymentCloseAccess(c, &paymentRec); !ok {
		return
	}
	if err := h.closePendingPayment(c.Request.Context(), &paymentRec, "MANUAL_CLOSE"); err != nil {
		if errors.Is(err, errPaymentCloseNotAllowed) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Only pending payments can be closed"})
			return
		}
		if errors.Is(err, errPaymentGatewayConfigMissing) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Close order failed: " + err.Error()})
		return
	}

	LogSecurityEvent(c, c.GetString("user_id"), "", paymentRec.TenantID, "payment_closed", "success", "Payment ID: "+paymentID)
	c.JSON(http.StatusOK, gin.H{"message": "Payment closed successfully", "payment_id": paymentRec.ID, "status": "closed"})
}

type closePublicGalleryPaymentInput struct {
	AlbumID string `json:"album_id" binding:"required"`
}

func (h *PaymentHandler) ClosePublicGalleryPayment(c *gin.Context) {
	paymentID := strings.TrimSpace(c.Param("id"))
	slug := strings.TrimSpace(c.Param("slug"))

	var input closePublicGalleryPaymentInput
	if err := h.shouldBindJSON(c, &input); err != nil {
		return
	}

	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", slug).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}

	var order models.PrintOrder
	if err := database.DB.Where("tenant_id = ? AND album_id = ? AND payment_id = ?", tenant.ID, strings.TrimSpace(input.AlbumID), paymentID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	var paymentRec models.Payment
	if err := database.DB.Where("id = ? AND order_id = ? AND tenant_id = ?", paymentID, order.ID, tenant.ID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	if err := h.closePendingPayment(c.Request.Context(), &paymentRec, "PUBLIC_RETURN_CLOSE"); err != nil {
		if errors.Is(err, errPaymentCloseNotAllowed) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Only pending payments can be closed"})
			return
		}
		if errors.Is(err, errPaymentGatewayConfigMissing) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Close order failed: " + err.Error()})
		return
	}

	LogSecurityEvent(c, "", "", tenant.ID, "public_payment_closed", "success", "Payment ID: "+paymentID)
	c.JSON(http.StatusOK, gin.H{
		"message":    "Payment closed successfully",
		"payment_id": paymentRec.ID,
		"order_id":   order.ID,
		"status":     "closed",
	})
}

var (
	errPaymentCloseNotAllowed      = errors.New("payment close not allowed")
	errPaymentGatewayConfigMissing = errors.New("payment gateway configuration missing")
)

func (h *PaymentHandler) closePendingPayment(ctx context.Context, paymentRec *models.Payment, rawCallback string) error {
	switch paymentRec.Status {
	case "closed":
		return nil
	case "success", "refunded":
		return errPaymentCloseNotAllowed
	case "pending":
	default:
		return errPaymentCloseNotAllowed
	}

	if isDummyPaymentProvider(paymentRec.Provider) {
		updates := map[string]any{
			"status":       "closed",
			"updated_at":   time.Now(),
			"raw_callback": rawCallback,
		}
		if err := database.DB.Model(paymentRec).Updates(updates).Error; err != nil {
			return err
		}
		paymentRec.Status = "closed"
		return nil
	}

	config, err := loadPaymentConfigForRecord(paymentRec)
	if err != nil {
		return errPaymentGatewayConfigMissing
	}
	if err := h.paymentSvc.CloseOrder(ctx, config, paymentRec.ID); err != nil {
		return err
	}

	updates := map[string]any{
		"status":       "closed",
		"updated_at":   time.Now(),
		"raw_callback": rawCallback,
	}
	if err := database.DB.Model(paymentRec).Updates(updates).Error; err != nil {
		return err
	}
	paymentRec.Status = "closed"
	return nil
}

// RegisterPartner registers a partner for profit sharing
func (h *PaymentHandler) RegisterPartner(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		GatewayType     string `json:"gateway_type" binding:"required,oneof=wechat alipay"`
		ReceiverAccount string `json:"receiver_account" binding:"required"`
		ReceiverName    string `json:"receiver_name"`
		ReceiverType    string `json:"receiver_type"`
		IdentityType    string `json:"identity_type"`
		RelationType    string `json:"relation_type" binding:"required"` // e.g., SUPPLIER, PARTNER
		CustomRelation  string `json:"custom_relation"`
		Memo            string `json:"memo"`
		OutRequestNo    string `json:"out_request_no"`
		AppAuthToken    string `json:"app_auth_token"`
		TenantID        string `json:"tenant_id"`
	}
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.GatewayType)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	gatewayResult, err := h.paymentSvc.RegisterSplitPartner(c.Request.Context(), config, payment.SplitPartnerRequest{
		ReceiverAccount: req.ReceiverAccount,
		ReceiverName:    req.ReceiverName,
		ReceiverType:    req.ReceiverType,
		IdentityType:    req.IdentityType,
		RelationType:    req.RelationType,
		CustomRelation:  req.CustomRelation,
		Memo:            req.Memo,
		OutRequestNo:    req.OutRequestNo,
		AppAuthToken:    req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to register partner: " + err.Error()})
		return
	}

	partner := models.PaymentPartner{
		TenantID:        tenantID,
		GatewayType:     req.GatewayType,
		ReceiverAccount: req.ReceiverAccount,
		ReceiverName:    req.ReceiverName,
		ReceiverType:    firstNonEmpty(req.ReceiverType, "PERSONAL_OPENID"),
		IdentityType:    firstNonEmpty(req.IdentityType, "userId"),
		RelationType:    req.RelationType,
		Status:          "active",
	}
	var existing models.PaymentPartner
	if err := database.DB.Where("tenant_id = ? AND gateway_type = ? AND receiver_account = ?", tenantID, req.GatewayType, req.ReceiverAccount).First(&existing).Error; err == nil {
		existing.ReceiverName = partner.ReceiverName
		existing.ReceiverType = partner.ReceiverType
		existing.IdentityType = partner.IdentityType
		existing.RelationType = partner.RelationType
		existing.Status = "active"
		if err := database.DB.Save(&existing).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to persist partner"})
			return
		}
		partner = existing
	} else if err := database.DB.Create(&partner).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to persist partner"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Partner registered successfully", "partner": partner, "gateway_result": gatewayResult})
}

func (h *PaymentHandler) UnregisterPartner(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		GatewayType     string `json:"gateway_type" binding:"required,oneof=wechat alipay"`
		ReceiverAccount string `json:"receiver_account" binding:"required"`
		ReceiverName    string `json:"receiver_name"`
		ReceiverType    string `json:"receiver_type"`
		IdentityType    string `json:"identity_type"`
		RelationType    string `json:"relation_type"`
		Memo            string `json:"memo"`
		OutRequestNo    string `json:"out_request_no"`
		AppAuthToken    string `json:"app_auth_token"`
		TenantID        string `json:"tenant_id"`
	}
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.GatewayType)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	var partner models.PaymentPartner
	err = database.DB.Where("tenant_id = ? AND gateway_type = ? AND receiver_account = ?", tenantID, req.GatewayType, req.ReceiverAccount).First(&partner).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load partner"})
		return
	}

	gatewayResult, err := h.paymentSvc.UnregisterSplitPartner(c.Request.Context(), config, payment.SplitPartnerRequest{
		ReceiverAccount: req.ReceiverAccount,
		ReceiverName:    firstNonEmpty(req.ReceiverName, partner.ReceiverName),
		ReceiverType:    firstNonEmpty(req.ReceiverType, partner.ReceiverType),
		IdentityType:    firstNonEmpty(req.IdentityType, partner.IdentityType),
		RelationType:    firstNonEmpty(req.RelationType, partner.RelationType),
		Memo:            firstNonEmpty(req.Memo, partner.RelationType),
		OutRequestNo:    req.OutRequestNo,
		AppAuthToken:    req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unregister partner: " + err.Error()})
		return
	}

	if partner.ID != "" {
		partner.Status = "inactive"
		if err := database.DB.Save(&partner).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update partner status"})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Partner unregistered successfully", "partner": partner, "gateway_result": gatewayResult})
}

func (h *PaymentHandler) ListPartners(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req ListPaymentPartnersQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	isGlobalAdmin := c.GetString("user_role") == "super_admin"

	var partners []struct {
		models.PaymentPartner
		TenantName string `json:"tenant_name"`
	}

	query := database.DB.Table("payment_partners").
		Select("payment_partners.*, tenants.name as tenant_name").
		Joins("LEFT JOIN tenants ON tenants.id = payment_partners.tenant_id")

	if isGlobalAdmin {
		if scopedTenantID := strings.TrimSpace(req.TenantID); scopedTenantID != "" {
			query = query.Where("payment_partners.tenant_id = ?", scopedTenantID)
		}
	} else {
		tenantID, ok := resolveScopedTenantID(c, req.TenantID)
		if !ok {
			return
		}
		query = query.Where("payment_partners.tenant_id = ?", tenantID)
	}
	if strings.TrimSpace(req.GatewayType) != "" {
		query = query.Where("payment_partners.gateway_type = ?", strings.TrimSpace(req.GatewayType))
	}
	if strings.TrimSpace(req.Status) != "" {
		query = query.Where("payment_partners.status = ?", strings.TrimSpace(req.Status))
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Session(&gorm.Session{}).Select("payment_partners.id").Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count partners"})
		return
	}
	if err := query.Order("payment_partners.created_at DESC").Order("payment_partners.id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Scan(&partners).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch partners"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"partners": partners, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

func (h *PaymentHandler) QueryPartnerRelations(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		TenantID        string `form:"tenant_id"`
		GatewayType     string `form:"gateway_type" binding:"required,oneof=alipay"`
		CurrentPageNum  int    `form:"current_page_num"`
		CurrentPageSize int    `form:"current_page_size"`
		AppAuthToken    string `form:"app_auth_token"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.GatewayType)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.QuerySplitPartners(c.Request.Context(), config, payment.SplitPartnerQueryRequest{
		CurrentPageNum:  req.CurrentPageNum,
		CurrentPageSize: req.CurrentPageSize,
		AppAuthToken:    req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query partner relations: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"relations": result})
}

func (h *PaymentHandler) QueryPartnerRate(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req struct {
		TenantID     string `form:"tenant_id"`
		GatewayType  string `form:"gateway_type" binding:"required,oneof=alipay"`
		OutRequestNo string `form:"out_request_no" binding:"required"`
		AppAuthToken string `form:"app_auth_token"`
	}
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.GatewayType)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.QuerySplitPartnerRate(c.Request.Context(), config, payment.SplitPartnerRateQueryRequest{
		OutRequestNo: req.OutRequestNo,
		AppAuthToken: req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query partner rate: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"rate": result})
}

// RequestSplit requests profit sharing for a payment
func (h *PaymentHandler) RequestSplit(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentID := c.Param("id")
	var req struct {
		OutRequestNo string                   `json:"out_request_no"`
		AppAuthToken string                   `json:"app_auth_token"`
		Receivers    []map[string]interface{} `json:"receivers" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}
	if c.GetString("user_role") != "super_admin" && paymentRec.TenantID != GetTenantID(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if paymentRec.Status != "success" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Payment must be successful to split"})
		return
	}
	if strings.TrimSpace(paymentRec.ExternalID) == "" {
		c.JSON(http.StatusFailedDependency, gin.H{"error": "Payment is missing provider transaction id"})
		return
	}

	config, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.ExecuteProfitShare(c.Request.Context(), config, payment.ProfitShareRequest{
		GatewayTransactionID: paymentRec.ExternalID,
		MerchantOrderNo:      req.OutRequestNo,
		SplitDetails:         req.Receivers,
		AppAuthToken:         req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Split request failed: " + err.Error()})
		return
	}

	// Record success in history
	for _, rec := range req.Receivers {
		amount := parseSplitAmount(paymentRec.Provider, rec["amount"])

		account := ""
		if acc, ok := rec["account"].(string); ok {
			account = acc
		} else if acc, ok := rec["trans_in"].(string); ok {
			account = acc
		}

		splitRec := models.PaymentSplit{
			PaymentID:  paymentRec.ID,
			Receiver:   account,
			Amount:     amount,
			Status:     firstNonEmpty(result.Status, "success"),
			ExternalID: result.MerchantOrderNo,
			CreatedAt:  time.Now(),
		}
		database.DB.Create(&splitRec)
	}

	c.JSON(http.StatusOK, gin.H{"message": "Split request processed successfully", "split": result})
}

func (h *PaymentHandler) QuerySplitStatus(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentRec, config, ok := h.loadSplitPaymentAndConfig(c, c.Param("id"))
	if !ok {
		return
	}

	var req PaymentSplitStatusQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	merchantOrderNo := strings.TrimSpace(req.OutRequestNo)
	if merchantOrderNo == "" {
		var splitRec models.PaymentSplit
		if err := database.DB.Where("payment_id = ?", paymentRec.ID).Order("created_at DESC").First(&splitRec).Error; err == nil {
			merchantOrderNo = strings.TrimSpace(splitRec.ExternalID)
		}
	}
	if merchantOrderNo == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "out_request_no required"})
		return
	}

	result, err := h.paymentSvc.QueryProfitShare(c.Request.Context(), config, payment.ProfitShareQueryRequest{
		GatewayTransactionID: paymentRec.ExternalID,
		MerchantOrderNo:      merchantOrderNo,
		AppAuthToken:         req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query split status: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"split": result})
}

func (h *PaymentHandler) ReturnSplit(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentRec, config, ok := h.loadSplitPaymentAndConfig(c, c.Param("id"))
	if !ok {
		return
	}

	var req struct {
		OutRequestNo    string  `json:"out_request_no"`
		OutReturnNo     string  `json:"out_return_no"`
		ReceiverAccount string  `json:"receiver_account"`
		Amount          float64 `json:"amount" binding:"required,gt=0"`
		Description     string  `json:"description" binding:"required"`
		AppAuthToken    string  `json:"app_auth_token"`
	}
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	merchantOrderNo := strings.TrimSpace(req.OutRequestNo)
	if merchantOrderNo == "" {
		var splitRec models.PaymentSplit
		if err := database.DB.Where("payment_id = ?", paymentRec.ID).Order("created_at DESC").First(&splitRec).Error; err == nil {
			merchantOrderNo = strings.TrimSpace(splitRec.ExternalID)
		}
	}
	if merchantOrderNo == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "out_request_no required"})
		return
	}

	result, err := h.paymentSvc.ReturnProfitShare(c.Request.Context(), config, payment.ProfitShareReturnRequest{
		MerchantOrderNo:  merchantOrderNo,
		MerchantReturnNo: firstNonEmpty(req.OutReturnNo, "SR_"+paymentRec.ID+"_"+time.Now().Format("20060102150405")),
		ReceiverAccount:  req.ReceiverAccount,
		Amount:           req.Amount,
		Description:      req.Description,
		AppAuthToken:     req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to request split return: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"return": result})
}

func (h *PaymentHandler) QuerySplitReturnStatus(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentRec, config, ok := h.loadSplitPaymentAndConfig(c, c.Param("id"))
	if !ok {
		return
	}

	var req PaymentSplitReturnStatusQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	merchantOrderNo := strings.TrimSpace(req.OutRequestNo)
	if merchantOrderNo == "" {
		var splitRec models.PaymentSplit
		if err := database.DB.Where("payment_id = ?", paymentRec.ID).Order("created_at DESC").First(&splitRec).Error; err == nil {
			merchantOrderNo = strings.TrimSpace(splitRec.ExternalID)
		}
	}

	result, err := h.paymentSvc.QueryProfitShareReturn(c.Request.Context(), config, payment.ProfitShareReturnQueryRequest{
		MerchantOrderNo:  merchantOrderNo,
		MerchantReturnNo: req.OutReturnNo,
		AppAuthToken:     req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query split return status: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"return": result})
}

func (h *PaymentHandler) UnfreezeSplit(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentRec, config, ok := h.loadSplitPaymentAndConfig(c, c.Param("id"))
	if !ok {
		return
	}

	var req struct {
		OutRequestNo string `json:"out_request_no"`
		Description  string `json:"description" binding:"required"`
		AppAuthToken string `json:"app_auth_token"`
	}
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}

	merchantOrderNo := strings.TrimSpace(req.OutRequestNo)
	if merchantOrderNo == "" {
		var splitRec models.PaymentSplit
		if err := database.DB.Where("payment_id = ?", paymentRec.ID).Order("created_at DESC").First(&splitRec).Error; err == nil {
			merchantOrderNo = strings.TrimSpace(splitRec.ExternalID)
		}
	}
	if merchantOrderNo == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "out_request_no required"})
		return
	}

	result, err := h.paymentSvc.UnfreezeProfitShare(c.Request.Context(), config, payment.ProfitShareUnfreezeRequest{
		GatewayTransactionID: paymentRec.ExternalID,
		MerchantOrderNo:      merchantOrderNo,
		Description:          req.Description,
		AppAuthToken:         req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to unfreeze split: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"split": result})
}

func (h *PaymentHandler) QuerySplitUnsplitAmount(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	paymentRec, config, ok := h.loadSplitPaymentAndConfig(c, c.Param("id"))
	if !ok {
		return
	}

	var req PaymentSplitUnsplitAmountQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := h.paymentSvc.QueryProfitShareUnsplitAmount(c.Request.Context(), config, payment.ProfitShareUnsplitAmountRequest{
		GatewayTransactionID: paymentRec.ExternalID,
		AppAuthToken:         req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to query unsplit amount: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"split": result})
}

// GetSplitHistory returns split audit history scoped by tenant and date.
func (h *PaymentHandler) GetSplitHistory(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	tenantID := GetTenantID(c)
	targetTenantID := c.Query("tenant_id")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")

	var total int64
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	// Get user role for permission check
	userID := c.GetString("user_id")
	var user models.User
	database.DB.First(&user, "id = ?", userID)
	isGlobalAdmin := user.Role == "super_admin"

	var history []struct {
		models.PaymentSplit
		TenantName           string  `json:"tenant_name"`
		StoreEmail           string  `json:"store_email"`
		OrderTotal           float64 `json:"order_total"`
		Provider             string  `json:"provider"`
		PaymentStatus        string  `json:"payment_status"`
		GatewayTransactionID string  `json:"gateway_transaction_id"`
	}

	query := database.DB.Table("payment_splits").
		Select("payment_splits.*, tenants.name as tenant_name, users.email as store_email, payments.amount as order_total, payments.provider as provider, payments.status as payment_status, payments.external_id as gateway_transaction_id").
		Joins("JOIN payments ON payments.id = payment_splits.payment_id").
		Joins("JOIN tenants ON tenants.id = payments.tenant_id").
		Joins("LEFT JOIN print_orders ON print_orders.id = payments.order_id").
		Joins("LEFT JOIN users ON users.id = print_orders.store_id")

	// 1. Tenant Security Filter
	if isGlobalAdmin {
		if targetTenantID != "" {
			query = query.Where("payments.tenant_id = ?", targetTenantID)
		}
	} else {
		query = query.Where("payments.tenant_id = ?", tenantID)
	}

	// 2. Search contract: distributor and date only. Provider/status are returned for display, not query filters.
	if startDate != "" {
		query = query.Where("payment_splits.created_at >= ?", startDate)
	}
	if endDate != "" {
		query = query.Where("payment_splits.created_at <= ?", endDate+" 23:59:59")
	}

	// Count total records
	query.Count(&total)

	// Fetch paginated data
	offset := (page - 1) * pageSize
	if err := query.Order("payment_splits.created_at DESC").Limit(pageSize).Offset(offset).Scan(&history).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch split history: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"history":   history,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *PaymentHandler) loadSplitPaymentAndConfig(c *gin.Context, paymentID string) (*models.Payment, *models.PaymentConfig, bool) {
	var paymentRec models.Payment
	if err := database.DB.First(&paymentRec, "id = ?", paymentID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return nil, nil, false
	}
	if c.GetString("user_role") != "super_admin" && paymentRec.TenantID != GetTenantID(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, nil, false
	}
	if strings.TrimSpace(paymentRec.ExternalID) == "" {
		c.JSON(http.StatusFailedDependency, gin.H{"error": "Payment is missing provider transaction id"})
		return nil, nil, false
	}

	config, err := loadPaymentConfigForRecord(&paymentRec)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return nil, nil, false
	}

	return &paymentRec, config, true
}

func (h *PaymentHandler) GetBillDownloadURL(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req PaymentBillQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.Provider)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.GetBillDownloadURL(c.Request.Context(), config, payment.BillRequest{
		Provider:    req.Provider,
		BillType:    req.BillType,
		BillDate:    req.BillDate,
		TarType:     req.TarType,
		AccountType: req.AccountType,
		SubMchID:    req.SubMchID,
	})
	if err != nil {
		log.Printf("payment bill download lookup failed: tenant_id=%s provider=%s bill_type=%s bill_date=%s err=%v", tenantID, req.Provider, req.BillType, req.BillDate, err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"bill": result})
}

func (h *PaymentHandler) CreatePayout(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req PaymentPayoutRequest
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}
	if req.OutRequestNo == "" {
		req.OutRequestNo = "PO_" + models.NewID()
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.Provider)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.CreatePayout(c.Request.Context(), config, payment.PayoutRequest{
		Provider:          req.Provider,
		Mode:              req.Mode,
		Amount:            req.Amount,
		Remark:            req.Remark,
		OutRequestNo:      req.OutRequestNo,
		SubMchID:          req.SubMchID,
		AccountType:       req.AccountType,
		PayeeIdentity:     req.PayeeIdentity,
		PayeeIdentityType: req.PayeeIdentityType,
		PayeeName:         req.PayeeName,
		OrderTitle:        req.OrderTitle,
		ProductCode:       req.ProductCode,
		BizScene:          req.BizScene,
		AppAuthToken:      req.AppAuthToken,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "payment_payout_created", "success", fmt.Sprintf("Provider: %s, OutRequestNo: %s", req.Provider, req.OutRequestNo))
	c.JSON(http.StatusOK, gin.H{"payout": result, "out_request_no": req.OutRequestNo})
}

func (h *PaymentHandler) GetPayoutStatus(c *gin.Context) {
	if !canManageTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req PaymentPayoutStatusQuery
	if err := c.ShouldBindQuery(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := resolveScopedTenantID(c, req.TenantID)
	if !ok {
		return
	}

	config, err := loadActivePaymentConfig(tenantID, req.Provider)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "Gateway configuration missing"})
		return
	}

	result, err := h.paymentSvc.QueryPayoutStatus(c.Request.Context(), config, payment.PayoutStatusRequest{
		Provider:     req.Provider,
		Mode:         req.Mode,
		WithdrawID:   req.WithdrawID,
		OutRequestNo: req.OutRequestNo,
		SubMchID:     req.SubMchID,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"payout": result})
}

type UpdatePaymentConfigRequest struct {
	ID             string         `json:"id"`
	TenantID       string         `json:"tenant_id"`
	GatewayType    string         `json:"gateway_type" binding:"required"`
	AccountName    string         `json:"account_name"`
	CreateNew      bool           `json:"create_new"`
	AppID          string         `json:"app_id"`
	IsEnabled      bool           `json:"is_enabled"`
	DefaultPayMode string         `json:"default_pay_mode" binding:"omitempty,oneof=native web"`
	GatewayURL     *string        `json:"gateway_url"`
	PrivateKey     string         `json:"private_key"`
	PublicKey      string         `json:"public_key"`
	PlatformKey    string         `json:"platform_key"`
	NotifyURL      string         `json:"notify_url"`
	ReturnURL      string         `json:"return_url"`
	ConfigData     map[string]any `json:"config_data"`
}

type PaymentConfigResponse struct {
	ID                     string    `json:"id"`
	TenantID               string    `json:"tenant_id"`
	TenantName             string    `json:"tenant_name,omitempty"`
	GatewayType            string    `json:"gateway_type"`
	AccountName            string    `json:"account_name"`
	AppID                  string    `json:"app_id"`
	IsEnabled              bool      `json:"is_enabled"`
	DefaultPayMode         string    `json:"default_pay_mode"`
	GatewayURL             string    `json:"gateway_url"`
	NotifyURL              string    `json:"notify_url"`
	ReturnURL              string    `json:"return_url"`
	HasPrivateKey          bool      `json:"has_private_key"`
	HasPublicKey           bool      `json:"has_public_key"`
	HasPlatformKey         bool      `json:"has_platform_key"`
	HasConfigData          bool      `json:"has_config_data"`
	HasAlipayAppPublicKey  bool      `json:"has_alipay_app_public_key"`
	HasAlipayAppPublicCert bool      `json:"has_alipay_app_public_cert"`
	HasAlipayRootCert      bool      `json:"has_alipay_root_cert"`
	HasAlipayPublicCert    bool      `json:"has_alipay_public_cert"`
	AlipayCredentialMode   string    `json:"alipay_credential_mode,omitempty"`
	HasWechatMchID         bool      `json:"has_wechat_mch_id"`
	HasWechatAPIV3Key      bool      `json:"has_wechat_api_v3_key"`
	HasWechatSerialNo      bool      `json:"has_wechat_serial_no"`
	UpdatedAt              time.Time `json:"updated_at"`
	CreatedAt              time.Time `json:"created_at"`
}

type PaymentMethodOptionResponse struct {
	Provider       string `json:"provider"`
	AccountID      string `json:"account_id"`
	AccountName    string `json:"account_name"`
	DefaultPayMode string `json:"default_pay_mode"`
}

const (
	paymentReturnURLConfigKey = "PAYMENT_RETURN_URL"
)

func applyGlobalPaymentURLOverrides(config models.PaymentConfig) models.PaymentConfig {
	if returnURL := strings.TrimSpace(database.GetConfigValue(paymentReturnURLConfigKey)); returnURL != "" {
		config.ReturnURL = returnURL
	}
	return config
}

func applyRuntimePaymentNotifyURL(c *gin.Context, provider string, config *models.PaymentConfig) {
	config.NotifyURL = strings.TrimRight(requestBaseURL(c), "/") + "/api/payments/webhook/" + provider
}

func sanitizePaymentConfig(config models.PaymentConfig) PaymentConfigResponse {
	config = applyGlobalPaymentURLOverrides(config)
	var wc models.WeChatConfig
	_ = json.Unmarshal(config.ConfigData, &wc)
	var aliCfg models.AlipayConfig
	_ = json.Unmarshal(config.ConfigData, &aliCfg)

	return PaymentConfigResponse{
		ID:                     config.ID,
		TenantID:               config.TenantID,
		GatewayType:            config.GatewayType,
		AccountName:            resolvePaymentAccountName(config.AccountName, config.AppID, "", config.GatewayType),
		AppID:                  config.AppID,
		IsEnabled:              config.IsEnabled,
		DefaultPayMode:         resolvePaymentMode(config.DefaultPayMode, &config),
		GatewayURL:             strings.TrimSpace(config.GatewayURL),
		NotifyURL:              config.NotifyURL,
		ReturnURL:              config.ReturnURL,
		HasPrivateKey:          strings.TrimSpace(config.PrivateKey) != "",
		HasPublicKey:           strings.TrimSpace(config.PublicKey) != "",
		HasPlatformKey:         strings.TrimSpace(wc.PublicKey) != "",
		HasConfigData:          len(config.ConfigData) > 0,
		HasAlipayAppPublicKey:  strings.TrimSpace(jsonStringField(config.ConfigData, "app_public_key")) != "",
		HasAlipayAppPublicCert: strings.TrimSpace(aliCfg.AppPublicCert) != "",
		HasAlipayRootCert:      strings.TrimSpace(aliCfg.AlipayRootCert) != "",
		HasAlipayPublicCert:    strings.TrimSpace(aliCfg.AlipayPublicCert) != "",
		AlipayCredentialMode:   strings.TrimSpace(aliCfg.CredentialMode),
		HasWechatMchID:         strings.TrimSpace(wc.MchID) != "",
		HasWechatAPIV3Key:      strings.TrimSpace(wc.APIV3Key) != "",
		HasWechatSerialNo:      strings.TrimSpace(wc.SerialNo) != "",
		UpdatedAt:              config.UpdatedAt,
		CreatedAt:              config.CreatedAt,
	}
}

func jsonStringField(raw []byte, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return ""
	}
	value, _ := values[key].(string)
	return value
}

var sensitivePaymentConfigDataKeys = map[string]struct{}{
	"api_v3_key":      {},
	"app_auth_token":  {},
	"credential_code": {},
	"client_secret":   {},
	"secret":          {},
}

func normalizeIncomingPaymentConfigData(data map[string]any) map[string]any {
	if len(data) == 0 {
		return map[string]any{}
	}

	cleaned := make(map[string]any, len(data))
	for key, value := range data {
		switch typed := value.(type) {
		case string:
			if strings.TrimSpace(typed) == "" {
				continue
			}
			cleaned[key] = typed
		default:
			if value != nil {
				cleaned[key] = value
			}
		}
	}

	return cleaned
}

func encryptPaymentConfigForStorage(config *models.PaymentConfig) error {
	var err error
	if strings.TrimSpace(config.PrivateKey) != "" {
		if !secretbox.IsEncrypted(config.PrivateKey) {
			config.PrivateKey, err = secretbox.EncryptString(config.PrivateKey)
			if err != nil {
				return err
			}
		}
	}
	if len(config.ConfigData) > 0 {
		encrypted, err := encryptPaymentConfigDataForStorage(config.ConfigData)
		if err != nil {
			return err
		}
		config.ConfigData = encrypted
	}
	return nil
}

func decryptPaymentConfigForRuntime(config *models.PaymentConfig) error {
	var err error
	if strings.TrimSpace(config.PrivateKey) != "" {
		config.PrivateKey, err = decryptPaymentSecretForRuntime(config.PrivateKey)
		if err != nil {
			return err
		}
	}
	if len(config.ConfigData) > 0 {
		decrypted, err := decryptPaymentConfigDataForRuntime(config.ConfigData)
		if err != nil {
			return err
		}
		config.ConfigData = decrypted
	}
	return nil
}

func decryptPaymentSecretForRuntime(value string) (string, error) {
	if strings.TrimSpace(value) == "" || !secretbox.IsEncrypted(value) {
		return value, nil
	}
	return secretbox.DecryptString(value)
}

func encryptPaymentConfigDataForStorage(raw []byte) ([]byte, error) {
	values := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
	}
	for key := range sensitivePaymentConfigDataKeys {
		value, ok := values[key]
		if !ok {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("payment config field %s must be a string", key)
		}
		if strings.TrimSpace(text) == "" {
			delete(values, key)
			continue
		}
		if secretbox.IsEncrypted(text) {
			continue
		}
		encrypted, err := secretbox.EncryptString(text)
		if err != nil {
			return nil, err
		}
		values[key] = encrypted
	}
	return json.Marshal(values)
}

func decryptPaymentConfigDataForRuntime(raw []byte) ([]byte, error) {
	values := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
	}
	for key := range sensitivePaymentConfigDataKeys {
		value, ok := values[key]
		if !ok {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("payment config field %s must be a string", key)
		}
		decrypted, err := decryptPaymentSecretForRuntime(text)
		if err != nil {
			return nil, err
		}
		values[key] = decrypted
	}
	return json.Marshal(values)
}

func mergePaymentConfigData(existingJSON []byte, incoming map[string]any) ([]byte, error) {
	existing := map[string]any{}
	if len(existingJSON) > 0 {
		if err := json.Unmarshal(existingJSON, &existing); err != nil {
			return nil, err
		}
	}

	for key, value := range normalizeIncomingPaymentConfigData(incoming) {
		existing[key] = value
	}

	raw, err := json.Marshal(existing)
	if err != nil {
		return nil, err
	}
	return encryptPaymentConfigDataForStorage(raw)
}

func paymentEnvironmentFromConfig(config *models.PaymentConfig) string {
	if config != nil && config.IsProduction {
		return paymentEnvironmentProduction
	}
	return paymentEnvironmentSandbox
}

func paymentCurrencyFromConfig(provider string, config *models.PaymentConfig) string {
	if config == nil {
		return defaultPaymentCurrency(provider)
	}
	if len(config.ConfigData) > 0 {
		if currency := jsonStringField(config.ConfigData, "currency"); currency != "" {
			return strings.ToUpper(strings.TrimSpace(currency))
		}
	}
	return defaultPaymentCurrency(provider)
}

func defaultPaymentCurrency(provider string) string {
	switch normalizePaymentGatewayType(provider) {
	case paymentProviderPaypal:
		return "USD"
	default:
		return "CNY"
	}
}

func availablePaymentMethods(tenantID string) []PaymentMethodOptionResponse {
	methods := make([]PaymentMethodOptionResponse, 0, 4)
	for _, provider := range []string{"wechat", "alipay", "paypal", "dummy"} {
		configs, err := loadActivePaymentConfigs(tenantID, provider)
		if err != nil {
			continue
		}
		for index := range configs {
			config := &configs[index]
			methods = append(methods, PaymentMethodOptionResponse{
				Provider:       provider,
				AccountID:      config.ID,
				AccountName:    resolvePaymentAccountName(config.AccountName, config.AppID, "", provider),
				DefaultPayMode: resolvePaymentMode(config.DefaultPayMode, config),
			})
		}
	}

	return methods
}

func canManagePaymentConfigs(role string) bool {
	return role == "admin" || role == "super_admin"
}

func normalizePaymentGatewayType(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func isSupportedPaymentGatewayType(value string) bool {
	switch normalizePaymentGatewayType(value) {
	case paymentProviderWechat, paymentProviderAlipay, paymentProviderPaypal, paymentProviderDummy:
		return true
	default:
		return false
	}
}

func canonicalPaymentConfigIsProduction(provider string) bool {
	return !isDummyPaymentProvider(provider)
}

func normalizePaymentGatewayURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", nil
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("gateway_url must be an absolute HTTP(S) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("gateway_url must use http or https")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return "", errors.New("gateway_url must not contain credentials or a fragment")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func paymentConfigScopeTenantID(currentTenantID string) string {
	return currentTenantID
}

func resolvePaymentConfigMutationTenantID(c *gin.Context, requestedTenantID string) (string, bool) {
	currentTenantID := paymentConfigScopeTenantID(GetTenantID(c))
	if c.GetString("user_role") == "super_admin" {
		tenantID := strings.TrimSpace(requestedTenantID)
		if tenantID == "" {
			tenantID = currentTenantID
		}
		if tenantID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id is required for super admin payment config updates"})
			return "", false
		}
		return tenantID, true
	}

	return currentTenantID, true
}

func loadActivePaymentConfigs(tenantID, provider string) ([]models.PaymentConfig, error) {
	var configs []models.PaymentConfig
	if err := database.DB.
		Where("tenant_id = ? AND gateway_type = ? AND is_enabled = ?", tenantID, provider, true).
		Order("created_at ASC, id ASC").
		Find(&configs).Error; err != nil {
		return nil, err
	}
	if len(configs) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	for i := range configs {
		prepared, err := preparePaymentConfigForRuntime(configs[i])
		if err != nil {
			return nil, err
		}
		configs[i] = *prepared
	}
	return configs, nil
}

func loadActivePaymentConfig(tenantID, provider string) (*models.PaymentConfig, error) {
	configs, err := loadActivePaymentConfigs(tenantID, provider)
	if err != nil {
		return nil, err
	}
	if len(configs) != 1 {
		return nil, fmt.Errorf("payment account_id is required when gateway %s has multiple enabled accounts", provider)
	}
	return &configs[0], nil
}

func loadPaymentConfigForRecord(paymentRec *models.Payment) (*models.PaymentConfig, error) {
	if paymentRec == nil {
		return nil, gorm.ErrRecordNotFound
	}
	if strings.TrimSpace(paymentRec.PaymentConfigID) == "" {
		return loadActivePaymentConfig(paymentRec.TenantID, paymentRec.Provider)
	}

	var config models.PaymentConfig
	if err := database.DB.Where(
		"id = ? AND tenant_id = ? AND gateway_type = ?",
		paymentRec.PaymentConfigID,
		paymentRec.TenantID,
		paymentRec.Provider,
	).First(&config).Error; err != nil {
		return nil, err
	}
	return preparePaymentConfigForRuntime(config)
}

func preparePaymentConfigForRuntime(config models.PaymentConfig) (*models.PaymentConfig, error) {
	if err := decryptPaymentConfigForRuntime(&config); err != nil {
		return nil, err
	}
	config = applyGlobalPaymentURLOverrides(config)
	return &config, nil
}

type TenantPaymentOperationsSummary struct {
	TotalCheckouts      int64   `json:"total_checkouts"`
	SuccessfulCheckouts int64   `json:"successful_checkouts"`
	PendingCheckouts    int64   `json:"pending_checkouts"`
	FailedCheckouts     int64   `json:"failed_checkouts"`
	RefundedCheckouts   int64   `json:"refunded_checkouts"`
	GrossRevenue        float64 `json:"gross_revenue"`
	RefundedAmount      float64 `json:"refunded_amount"`
	TotalGatewayFees    float64 `json:"total_gateway_fees"`
	NetRevenue          float64 `json:"net_revenue"`
}

type CheckoutTrendPoint struct {
	Bucket string  `json:"bucket"`
	Count  int64   `json:"count"`
	Amount float64 `json:"amount"`
}

type ProviderBreakdown struct {
	Provider string  `json:"provider"`
	Currency string  `json:"currency"`
	Count    int64   `json:"count"`
	Amount   float64 `json:"amount"`
}

type CurrencyBreakdown struct {
	Currency string  `json:"currency"`
	Count    int64   `json:"count"`
	Amount   float64 `json:"amount"`
}

type MachineActivitySummary struct {
	StoreID              string  `json:"store_id"`
	StoreEmail           string  `json:"store_email"`
	TotalOrders          int64   `json:"total_orders"`
	TotalPayments        int64   `json:"total_payments"`
	SuccessfulPayments   int64   `json:"successful_payments"`
	PendingPayments      int64   `json:"pending_payments"`
	FailedPayments       int64   `json:"failed_payments"`
	RefundedPayments     int64   `json:"refunded_payments"`
	GrossRevenue         float64 `json:"gross_revenue"`
	ActiveOrders         int64   `json:"active_orders"`
	LastOrderAt          *string `json:"last_order_at"`
	LastSuccessfulPaidAt *string `json:"last_successful_paid_at"`
}

type PaymentRecordSummary struct {
	ID         string    `json:"id"`
	OrderID    string    `json:"order_id"`
	Provider   string    `json:"provider"`
	Currency   string    `json:"currency"`
	Amount     float64   `json:"amount"`
	Status     string    `json:"status"`
	ExternalID string    `json:"external_id"`
	BankType   string    `json:"bank_type"`
	UserEmail  string    `json:"user_email"`
	StoreEmail string    `json:"store_email"`
	CreatedAt  time.Time `json:"created_at"`
}

func (h *PaymentHandler) GetPaymentConfigs(c *gin.Context) {
	userRole := c.GetString("user_role")
	if !canManagePaymentConfigs(userRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	page, pageSize := boundedPageQuery(c, 20, 100)

	if userRole == "super_admin" {
		targetTenantID := strings.TrimSpace(c.Query("tenant_id"))
		var configs []struct {
			models.PaymentConfig
			TenantName string `json:"tenant_name"`
		}

		countQuery := database.DB.Model(&models.PaymentConfig{})
		query := database.DB.Table("payment_configs").
			Select("payment_configs.*, tenants.name as tenant_name").
			Joins("LEFT JOIN tenants ON tenants.id = payment_configs.tenant_id")
		if targetTenantID != "" {
			countQuery = countQuery.Where("tenant_id = ?", targetTenantID)
			query = query.Where("payment_configs.tenant_id = ?", targetTenantID)
		}
		var total int64
		if err := countQuery.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count payment configs"})
			return
		}
		if err := query.Order("payment_configs.updated_at DESC").Order("payment_configs.id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Scan(&configs).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch payment configs"})
			return
		}

		responses := make([]PaymentConfigResponse, 0, len(configs))
		for _, config := range configs {
			resp := sanitizePaymentConfig(config.PaymentConfig)
			resp.TenantName = config.TenantName
			responses = append(responses, resp)
		}
		c.JSON(http.StatusOK, gin.H{"configs": responses, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
		return
	}

	tenantID := paymentConfigScopeTenantID(GetTenantID(c))

	query := database.DB.Model(&models.PaymentConfig{}).Where("tenant_id = ?", tenantID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count payment configs"})
		return
	}
	var configs []models.PaymentConfig
	if err := query.Order("updated_at DESC").Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&configs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch payment configs"})
		return
	}
	responses := make([]PaymentConfigResponse, 0, len(configs))
	for _, config := range configs {
		responses = append(responses, sanitizePaymentConfig(config))
	}
	c.JSON(http.StatusOK, gin.H{"configs": responses, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

func (h *PaymentHandler) GetAvailablePaymentMethods(c *gin.Context) {
	tenantID := GetTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return
	}

	methods := availablePaymentMethods(tenantID)

	c.JSON(http.StatusOK, gin.H{
		"methods": methods,
	})
}

func (h *PaymentHandler) UpdatePaymentConfig(c *gin.Context) {
	userRole := c.GetString("user_role")
	if !canManagePaymentConfigs(userRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var req UpdatePaymentConfigRequest
	if err := h.shouldBindJSON(c, &req); err != nil {
		return
	}
	req.GatewayType = normalizePaymentGatewayType(req.GatewayType)
	if !isSupportedPaymentGatewayType(req.GatewayType) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Key: 'UpdatePaymentConfigRequest.GatewayType' Error:Field validation for 'GatewayType' failed on the 'oneof' tag"})
		return
	}
	var gatewayURL string
	if req.GatewayURL != nil {
		var err error
		gatewayURL, err = normalizePaymentGatewayURL(*req.GatewayURL)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	isProduction := canonicalPaymentConfigIsProduction(req.GatewayType)

	tenantID, ok := resolvePaymentConfigMutationTenantID(c, req.TenantID)
	if !ok {
		return
	}
	if strings.TrimSpace(req.ID) != "" && req.CreateNew {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id and create_new cannot be used together"})
		return
	}
	userID := c.GetString("user_id")

	var config models.PaymentConfig
	responseError := "Failed to update config"
	responseStatus := http.StatusInternalServerError
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		var tenantLock models.Tenant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Where("id = ?", tenantID).First(&tenantLock).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			responseError = "Failed to lock payment account scope"
			return err
		}

		createConfig := req.CreateNew
		var err error
		switch {
		case strings.TrimSpace(req.ID) != "":
			err = tx.Where("id = ? AND tenant_id = ?", strings.TrimSpace(req.ID), tenantID).First(&config).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				responseError = "Payment account not found"
				responseStatus = http.StatusNotFound
				return err
			}
		case !createConfig:
			var matches []models.PaymentConfig
			err = tx.Where("tenant_id = ? AND gateway_type = ?", tenantID, req.GatewayType).
				Order("updated_at DESC, id").Limit(2).Find(&matches).Error
			if err == nil && len(matches) == 0 {
				createConfig = true
			} else if err == nil && len(matches) > 1 {
				responseError = "Payment account id is required when multiple accounts exist"
				responseStatus = http.StatusBadRequest
				return errors.New(responseError)
			} else if err == nil {
				config = matches[0]
			}
		}
		if err != nil {
			responseError = "Failed to fetch payment account"
			return err
		}

		if !createConfig && config.GatewayType != req.GatewayType {
			responseError = "Payment account gateway cannot be changed"
			responseStatus = http.StatusBadRequest
			return errors.New(responseError)
		}
		if createConfig {
			config = models.PaymentConfig{
				TenantID:       tenantID,
				GatewayType:    req.GatewayType,
				AccountName:    resolvePaymentAccountName(req.AccountName, req.AppID, "", req.GatewayType),
				AppID:          req.AppID,
				IsEnabled:      req.IsEnabled,
				IsProduction:   isProduction,
				GatewayURL:     gatewayURL,
				DefaultPayMode: resolvePaymentMode(req.DefaultPayMode, nil),
				PrivateKey:     req.PrivateKey,
				PublicKey:      req.PublicKey,
				PlatformKey:    req.PlatformKey,
			}
			jsonData, _ := json.Marshal(normalizeIncomingPaymentConfigData(req.ConfigData))
			config.ConfigData = jsonData
			if err := encryptPaymentConfigForStorage(&config); err != nil {
				responseError = "Failed to encrypt payment config"
				return err
			}

			if err := tx.Create(&config).Error; err != nil {
				responseError = "Failed to create config"
				return err
			}
		} else {
			config.AccountName = resolvePaymentAccountName(req.AccountName, req.AppID, config.AccountName, req.GatewayType)
			config.AppID = req.AppID
			config.IsEnabled = req.IsEnabled
			config.IsProduction = isProduction
			if req.GatewayURL != nil {
				config.GatewayURL = gatewayURL
			}
			config.DefaultPayMode = resolvePaymentMode(req.DefaultPayMode, &config)
			if strings.TrimSpace(req.PrivateKey) != "" {
				encryptedPrivateKey, err := secretbox.EncryptString(req.PrivateKey)
				if err != nil {
					responseError = "Failed to encrypt payment config"
					return err
				}
				config.PrivateKey = encryptedPrivateKey
			}
			if strings.TrimSpace(req.PublicKey) != "" {
				config.PublicKey = req.PublicKey
			}
			if strings.TrimSpace(req.PlatformKey) != "" {
				config.PlatformKey = req.PlatformKey
			}
			jsonData, err := mergePaymentConfigData(config.ConfigData, req.ConfigData)
			if err != nil {
				responseError = "Failed to merge payment config data"
				return err
			}
			config.ConfigData = jsonData

			if err := encryptPaymentConfigForStorage(&config); err != nil {
				responseError = "Failed to encrypt payment config"
				return err
			}
			if err := tx.Save(&config).Error; err != nil {
				responseError = "Failed to update config"
				return err
			}
		}

		return tx.First(&config, "id = ?", config.ID).Error
	}); err != nil {
		c.JSON(responseStatus, gin.H{"error": responseError})
		return
	}

	LogSecurityEvent(c, userID, "", tenantID, "payment_config_updated", "success", fmt.Sprintf("Gateway: %s, Account: %s", req.GatewayType, config.ID))
	c.JSON(http.StatusOK, sanitizePaymentConfig(config))
}

func resolvePaymentAccountName(requested, appID, existing, gatewayType string) string {
	for _, candidate := range []string{requested, existing, appID} {
		if value := strings.TrimSpace(candidate); value != "" {
			return value
		}
	}
	return gatewayType + " account"
}

func (h *PaymentHandler) ListUserPaymentHistory(c *gin.Context) {
	userID := c.GetString("user_id")

	var total int64
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var payments []models.Payment
	db := database.DB.Joins("JOIN print_orders ON payments.order_id = print_orders.id").
		Where("print_orders.user_id = ?", userID)

	// Filters
	if startDate := c.Query("start_date"); startDate != "" {
		db = db.Where("payments.created_at >= ?", startDate)
	}
	if endDate := c.Query("end_date"); endDate != "" {
		db = db.Where("payments.created_at <= ?", endDate+" 23:59:59")
	}

	// Count total
	db.Count(&total)

	// Fetch paginated data
	offset := (page - 1) * pageSize
	if err := db.Order("payments.created_at desc").Limit(pageSize).Offset(offset).Find(&payments).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch payment history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"payments":  payments,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *PaymentHandler) ListTenantPaymentHistory(c *gin.Context) {
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	isSuperAdmin := userRole == "super_admin"
	isAdmin := userRole == "admin" || isSuperAdmin
	isAccountant := userRole == "accountant"

	var total int64
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	// 1. Basic Query Construction
	type PaymentWithUser struct {
		models.Payment
		UserEmail  string `json:"user_email"`
		StoreEmail string `json:"store_email"`
	}
	var payments []PaymentWithUser

	db := database.DB.Model(&models.Payment{}).
		Select("payments.*, users.email as user_email, stores.email as store_email").
		Joins("JOIN print_orders ON payments.order_id = print_orders.id").
		Joins("JOIN users ON print_orders.user_id = users.id").
		Joins("LEFT JOIN users stores ON print_orders.store_id = stores.id")

	// 2. Dynamic Scoping
	if isSuperAdmin {
		if targetTenant := c.Query("tenant_id"); targetTenant != "" {
			db = db.Where("print_orders.tenant_id = ?", targetTenant)
		}
	} else if isAdmin || isAccountant {
		db = db.Where("print_orders.tenant_id = ?", tenantID)
	} else {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	// 3. Filters
	if startDate := c.Query("start_date"); startDate != "" {
		db = db.Where("payments.created_at >= ?", startDate)
	}
	if endDate := c.Query("end_date"); endDate != "" {
		db = db.Where("payments.created_at <= ?", endDate+" 23:59:59")
	}
	if status := c.Query("status"); status != "" {
		db = db.Where("payments.status = ?", status)
	}
	if provider := c.Query("provider"); provider != "" {
		db = db.Where("payments.provider = ?", provider)
	}
	if storeID := c.Query("store_id"); storeID != "" {
		db = db.Where("print_orders.store_id = ?", storeID)
	}
	if query := strings.TrimSpace(c.Query("q")); query != "" {
		pattern := "%" + query + "%"
		db = db.Where(
			"payments.id LIKE ? OR payments.order_id LIKE ? OR users.email LIKE ? OR stores.email LIKE ?",
			pattern,
			pattern,
			pattern,
			pattern,
		)
	}

	// Count total
	db.Count(&total)

	// Fetch paginated data
	offset := (page - 1) * pageSize
	if err := db.Order("payments.created_at desc").Limit(pageSize).Offset(offset).Scan(&payments).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch payment history"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"payments":  payments,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func (h *PaymentHandler) GetSystemPaymentOperations(c *gin.Context) {
	userRole := c.GetString("user_role")
	if userRole != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	h.getPaymentOperations(c, true)
}

func (h *PaymentHandler) GetTenantPaymentOperations(c *gin.Context) {
	userRole := c.GetString("user_role")
	if userRole != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	h.getPaymentOperations(c, false)
}

func (h *PaymentHandler) getPaymentOperations(c *gin.Context, systemScope bool) {
	tenantID := GetTenantID(c)
	if !systemScope && strings.TrimSpace(tenantID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	scopedTenantID := tenantID
	if systemScope {
		scopedTenantID = strings.TrimSpace(c.Query("tenant_id"))
	}
	timeRange, err := paymentOperationsTimeRange(c, time.Now())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	basePayments := database.DB.Table("payments").
		Joins("LEFT JOIN print_orders ON print_orders.id = payments.order_id").
		Joins("LEFT JOIN users customer ON customer.id = print_orders.user_id").
		Joins("LEFT JOIN users stores ON stores.id = print_orders.store_id")

	if scopedTenantID != "" {
		basePayments = basePayments.Where("payments.tenant_id = ?", scopedTenantID)
	}
	provider := normalizePaymentGatewayType(c.Query("provider"))
	if provider != "" {
		basePayments = basePayments.Where("payments.provider = ?", provider)
	} else {
		basePayments = basePayments.Where("payments.provider <> ?", paymentProviderDummy)
	}
	basePayments = applyCreatedTimeRange(basePayments, "payments.created_at", timeRange)
	checkoutKeyExpression := "CASE WHEN payments.order_id <> '' THEN payments.order_id ELSE payments.id END"
	acceptedPaymentCondition := `(
		payments.order_id = ''
		OR print_orders.payment_id = payments.id
		OR (
			COALESCE(print_orders.payment_id, '') = ''
			AND payments.id = (
				SELECT historical_winner.id
				FROM payments historical_winner
				WHERE historical_winner.order_id = payments.order_id
					AND historical_winner.tenant_id = payments.tenant_id
					AND historical_winner.status IN ('success', 'refunded')
				ORDER BY historical_winner.created_at ASC, historical_winner.id ASC
				LIMIT 1
			)
		)
	)`
	pendingCheckoutCondition := `(
		(payments.order_id = '' AND payments.status = 'pending')
		OR (
			payments.order_id <> ''
			AND COALESCE(print_orders.payment_id, '') = ''
			AND NOT EXISTS (
				SELECT 1 FROM payments settled_payment
				WHERE settled_payment.order_id = payments.order_id
					AND settled_payment.tenant_id = payments.tenant_id
					AND settled_payment.status IN ('success', 'refunded')
			)
			AND EXISTS (
				SELECT 1 FROM payments pending_payment
				WHERE pending_payment.order_id = payments.order_id
					AND pending_payment.tenant_id = payments.tenant_id
					AND pending_payment.status = 'pending'
			)
		)
	)`
	failedCheckoutCondition := `(
		(payments.order_id = '' AND payments.status = 'failed')
		OR (
			payments.order_id <> ''
			AND COALESCE(print_orders.payment_id, '') = ''
			AND NOT EXISTS (
				SELECT 1 FROM payments settled_payment
				WHERE settled_payment.order_id = payments.order_id
					AND settled_payment.tenant_id = payments.tenant_id
					AND settled_payment.status IN ('success', 'refunded')
			)
			AND NOT EXISTS (
				SELECT 1 FROM payments pending_payment
				WHERE pending_payment.order_id = payments.order_id
					AND pending_payment.tenant_id = payments.tenant_id
					AND pending_payment.status = 'pending'
			)
			AND EXISTS (
				SELECT 1 FROM payments failed_payment
				WHERE failed_payment.order_id = payments.order_id
					AND failed_payment.tenant_id = payments.tenant_id
					AND failed_payment.status = 'failed'
			)
		)
	)`

	var summary TenantPaymentOperationsSummary
	if err := basePayments.Session(&gorm.Session{}).
		Select(fmt.Sprintf(`
			COUNT(DISTINCT %s) as total_checkouts,
			COUNT(DISTINCT CASE WHEN payments.status = 'success' AND %s THEN %s END) as successful_checkouts,
			COUNT(DISTINCT CASE WHEN %s THEN %s END) as pending_checkouts,
			COUNT(DISTINCT CASE WHEN %s THEN %s END) as failed_checkouts,
			COUNT(DISTINCT CASE WHEN payments.status = 'refunded' AND %s THEN %s END) as refunded_checkouts,
			COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.amount ELSE 0 END), 0) as gross_revenue,
			COALESCE(SUM(CASE WHEN payments.status = 'refunded' AND %s THEN payments.amount ELSE 0 END), 0) as refunded_amount,
			COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.service_fee ELSE 0 END), 0) as total_gateway_fees
		`, checkoutKeyExpression,
			acceptedPaymentCondition, checkoutKeyExpression,
			pendingCheckoutCondition, checkoutKeyExpression,
			failedCheckoutCondition, checkoutKeyExpression,
			acceptedPaymentCondition, checkoutKeyExpression,
			acceptedPaymentCondition,
			acceptedPaymentCondition,
			acceptedPaymentCondition)).
		Scan(&summary).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load payment summary"})
		return
	}
	summary.NetRevenue = summary.GrossRevenue - summary.TotalGatewayFees

	dateFunc := "strftime('%Y-%m-%d', payments.created_at)"
	if database.DB.Dialector.Name() == "postgres" {
		dateFunc = "to_char(payments.created_at, 'YYYY-MM-DD')"
	}

	checkoutTrends := make([]CheckoutTrendPoint, 0)
	if err := basePayments.Session(&gorm.Session{}).
		Select(fmt.Sprintf(
			"%s as bucket, COUNT(DISTINCT %s) as count, COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.amount ELSE 0 END), 0) as amount",
			dateFunc,
			checkoutKeyExpression,
			acceptedPaymentCondition,
		)).
		Group("bucket").
		Order("bucket DESC").
		Limit(14).
		Scan(&checkoutTrends).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load checkout trends"})
		return
	}
	for i, j := 0, len(checkoutTrends)-1; i < j; i, j = i+1, j-1 {
		checkoutTrends[i], checkoutTrends[j] = checkoutTrends[j], checkoutTrends[i]
	}

	providerBreakdown := make([]ProviderBreakdown, 0)
	if err := basePayments.Session(&gorm.Session{}).
		Select(fmt.Sprintf(
			"payments.provider as provider, payments.currency as currency, COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN 1 ELSE 0 END), 0) as count, COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.amount ELSE 0 END), 0) as amount",
			acceptedPaymentCondition,
			acceptedPaymentCondition,
		)).
		Group("payments.provider, payments.currency").
		Order("count DESC").
		Scan(&providerBreakdown).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load provider breakdown"})
		return
	}

	currencyBreakdown := make([]CurrencyBreakdown, 0)
	if err := basePayments.Session(&gorm.Session{}).
		Select(fmt.Sprintf(
			"payments.currency as currency, COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN 1 ELSE 0 END), 0) as count, COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.amount ELSE 0 END), 0) as amount",
			acceptedPaymentCondition,
			acceptedPaymentCondition,
		)).
		Group("payments.currency").
		Order("amount DESC").
		Scan(&currencyBreakdown).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load currency breakdown"})
		return
	}

	baseOrders := database.DB.Table("print_orders").
		Joins("LEFT JOIN users stores ON stores.id = print_orders.store_id").
		Joins("LEFT JOIN payments ON payments.order_id = print_orders.id")

	if scopedTenantID != "" {
		baseOrders = baseOrders.Where("print_orders.tenant_id = ?", scopedTenantID)
	}
	if provider != "" {
		baseOrders = baseOrders.Where("payments.provider = ?", provider)
	} else {
		baseOrders = baseOrders.Where("payments.provider <> ?", paymentProviderDummy)
	}
	baseOrders = applyCreatedTimeRange(baseOrders, "print_orders.created_at", timeRange)

	machineActivity := make([]MachineActivitySummary, 0)
	if err := baseOrders.Session(&gorm.Session{}).
		Select(fmt.Sprintf(`
			print_orders.store_id as store_id,
			stores.email as store_email,
			COUNT(DISTINCT print_orders.id) as total_orders,
			COUNT(DISTINCT payments.id) as total_payments,
			COUNT(DISTINCT CASE WHEN payments.status = 'success' AND %s THEN print_orders.id END) as successful_payments,
			COUNT(DISTINCT CASE WHEN %s THEN print_orders.id END) as pending_payments,
			COUNT(DISTINCT CASE WHEN %s THEN print_orders.id END) as failed_payments,
			COUNT(DISTINCT CASE WHEN payments.status = 'refunded' AND %s THEN print_orders.id END) as refunded_payments,
			COALESCE(SUM(CASE WHEN payments.status = 'success' AND %s THEN payments.amount ELSE 0 END), 0) as gross_revenue,
			COALESCE(SUM(CASE WHEN print_orders.status NOT IN ('delivered', 'cancelled') THEN 1 ELSE 0 END), 0) as active_orders,
			CAST(MAX(print_orders.created_at) AS TEXT) as last_order_at,
			CAST(MAX(CASE WHEN payments.status = 'success' AND %s THEN payments.created_at ELSE NULL END) AS TEXT) as last_successful_paid_at
		`, acceptedPaymentCondition, pendingCheckoutCondition, failedCheckoutCondition, acceptedPaymentCondition, acceptedPaymentCondition, acceptedPaymentCondition)).
		Where("print_orders.store_id <> ''").
		Group("print_orders.store_id, stores.email").
		Order("gross_revenue DESC, total_orders DESC").
		Scan(&machineActivity).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load machine activity"})
		return
	}

	recentPaymentLogs := make([]PaymentRecordSummary, 0)
	var recentPaymentLogsTotal int64
	if err := basePayments.Session(&gorm.Session{}).Count(&recentPaymentLogsTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count payment logs"})
		return
	}
	if err := basePayments.Session(&gorm.Session{}).
		Select(`
			payments.id as id,
			payments.order_id as order_id,
			payments.provider as provider,
			payments.currency as currency,
			payments.amount as amount,
			payments.status as status,
			payments.external_id as external_id,
			payments.bank_type as bank_type,
			customer.email as user_email,
			stores.email as store_email,
			payments.created_at as created_at
		`).
		Order("payments.created_at DESC").
		Limit(pageSize).
		Offset((page - 1) * pageSize).
		Scan(&recentPaymentLogs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load payment logs"})
		return
	}

	activityQuery := database.DB.Model(&models.AuditLog{}).Order("created_at DESC").Limit(25)
	if scopedTenantID != "" {
		activityQuery = activityQuery.Where("tenant_id = ?", scopedTenantID)
	}
	activityQuery = applyCreatedTimeRange(activityQuery, "created_at", timeRange)
	activityQuery = activityQuery.Where("action IN ?", []string{
		"order_created",
		"payment_received",
		"payment_refunded",
	})

	recentActivity := make([]models.AuditLog, 0)
	if err := activityQuery.Find(&recentActivity).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load activity logs"})
		return
	}

	stations := make([]models.Station, 0)
	stationQuery := database.DB.Model(&models.Station{}).Order("updated_at DESC")
	if scopedTenantID != "" {
		stationQuery = stationQuery.Where("tenant_id = ?", scopedTenantID)
	}
	if err := stationQuery.Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load station status"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"summary":                   summary,
		"checkout_trends":           checkoutTrends,
		"provider_breakdown":        providerBreakdown,
		"currency_breakdown":        currencyBreakdown,
		"machine_activity":          machineActivity,
		"recent_payment_logs":       recentPaymentLogs,
		"recent_payment_logs_total": recentPaymentLogsTotal,
		"recent_activity":           recentActivity,
		"stations":                  stations,
	})
}

type paymentOperationsRange struct {
	start *time.Time
	end   *time.Time
}

func paymentOperationsTimeRange(c *gin.Context, now time.Time) (paymentOperationsRange, error) {
	startAt := strings.TrimSpace(c.Query("start_at"))
	endAt := strings.TrimSpace(c.Query("end_at"))
	startDate := strings.TrimSpace(c.Query("start_date"))
	endDate := strings.TrimSpace(c.Query("end_date"))
	if (startAt != "" || endAt != "") && (startDate != "" || endDate != "") {
		return paymentOperationsRange{}, errors.New("start_at/end_at cannot be combined with start_date/end_date")
	}

	result := paymentOperationsRange{}
	if startAt != "" || endAt != "" {
		if startAt != "" {
			parsed, err := time.Parse(time.RFC3339, startAt)
			if err != nil {
				return paymentOperationsRange{}, errors.New("start_at must be RFC3339")
			}
			parsed = parsed.UTC()
			result.start = &parsed
		}
		if endAt != "" {
			parsed, err := time.Parse(time.RFC3339, endAt)
			if err != nil {
				return paymentOperationsRange{}, errors.New("end_at must be RFC3339")
			}
			parsed = parsed.UTC()
			result.end = &parsed
		}
	} else if startDate != "" || endDate != "" {
		if startDate != "" {
			parsed, err := time.ParseInLocation("2006-01-02", startDate, time.Local)
			if err != nil {
				return paymentOperationsRange{}, errors.New("start_date must use YYYY-MM-DD")
			}
			parsed = parsed.UTC()
			result.start = &parsed
		}
		if endDate != "" {
			parsed, err := time.ParseInLocation("2006-01-02", endDate, time.Local)
			if err != nil {
				return paymentOperationsRange{}, errors.New("end_date must use YYYY-MM-DD")
			}
			exclusiveEnd := parsed.AddDate(0, 0, 1).UTC()
			result.end = &exclusiveEnd
		}
	} else {
		end := now.UTC()
		start := now.Add(-time.Hour)
		result.start = &start
		result.end = &end
	}

	if result.start != nil && result.end != nil && !result.start.Before(*result.end) {
		return paymentOperationsRange{}, errors.New("payment operation start time must be before end time")
	}
	return result, nil
}

func applyCreatedTimeRange(db *gorm.DB, column string, value paymentOperationsRange) *gorm.DB {
	if db.Dialector.Name() == "sqlite" {
		if value.start != nil {
			db = db.Where("datetime("+column+") >= datetime(?)", value.start.Format(time.RFC3339Nano))
		}
		if value.end != nil {
			db = db.Where("datetime("+column+") < datetime(?)", value.end.Format(time.RFC3339Nano))
		}
		return db
	}
	if value.start != nil {
		db = db.Where(column+" >= ?", *value.start)
	}
	if value.end != nil {
		db = db.Where(column+" < ?", *value.end)
	}
	return db
}

func (h *PaymentHandler) shouldBindJSON(c *gin.Context, obj any) error {
	if err := c.ShouldBindJSON(obj); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return err
	}
	return nil
}

func canManageTenantFunds(role string) bool {
	switch role {
	case "super_admin", "admin", "accountant":
		return true
	default:
		return false
	}
}

func canOperateTenantFunds(role string) bool {
	switch role {
	case "super_admin", "admin":
		return true
	default:
		return false
	}
}

func resolveScopedTenantID(c *gin.Context, override string) (string, bool) {
	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(override) != "" {
		tenantID = strings.TrimSpace(override)
	}
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return "", false
	}
	return tenantID, true
}

func canCreatePaymentLoginSession(role string) bool {
	switch role {
	case "super_admin", "admin", "printer_store":
		return true
	default:
		return false
	}
}

func authorizePaymentAccess(c *gin.Context, paymentRec *models.Payment) (*models.PrintOrder, bool) {
	role := c.GetString("user_role")
	userID := c.GetString("user_id")
	tenantID := GetTenantID(c)

	if role != "super_admin" && paymentRec.TenantID != tenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, false
	}
	if role == "super_admin" {
		if selectedTenant := strings.TrimSpace(c.Query("tenant_id")); selectedTenant != "" && paymentRec.TenantID != selectedTenant {
			c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
			return nil, false
		}
	}

	if paymentRec.OrderID == "" {
		if canCreatePaymentLoginSession(role) {
			return nil, true
		}
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, false
	}

	var order models.PrintOrder
	if err := database.DB.First(&order, "id = ?", paymentRec.OrderID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return nil, false
	}

	switch role {
	case "super_admin":
		return &order, true
	case "admin", "accountant":
		return &order, true
	case "printer_store":
		if order.StoreID == userID {
			return &order, true
		}
	default:
		if order.UserID == userID {
			return &order, true
		}
	}

	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return nil, false
}

func canMutatePayment(role string) bool {
	return canOperateTenantFunds(role)
}

func authorizePaymentMutation(c *gin.Context, paymentRec *models.Payment) (*models.PrintOrder, bool) {
	role := c.GetString("user_role")
	if !canMutatePayment(role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, false
	}

	return authorizePaymentAccess(c, paymentRec)
}

func authorizePaymentCloseAccess(c *gin.Context, paymentRec *models.Payment) (*models.PrintOrder, bool) {
	role := c.GetString("user_role")
	if role != "user" && !canMutatePayment(role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return nil, false
	}

	return authorizePaymentAccess(c, paymentRec)
}

func wechatWebhookPublicKey(config models.PaymentConfig) (*rsa.PublicKey, error) {
	var wc models.WeChatConfig
	if err := json.Unmarshal(config.ConfigData, &wc); err != nil {
		return nil, err
	}
	if strings.TrimSpace(wc.PublicKey) == "" {
		return nil, errors.New("missing wechat public_key")
	}
	return parseRSAPublicKeyFromPEMOrCert(wc.PublicKey)
}

func resolveWechatWebhook(
	configs []models.PaymentConfig,
	notifyReq *wechat.V3NotifyReq,
) (*models.Payment, string, string, string, string, string, string, error) {
	var lastErr error

	for i := range configs {
		publicKey, err := wechatWebhookPublicKey(configs[i])
		if err != nil {
			lastErr = err
			continue
		}
		var wc models.WeChatConfig
		if err := json.Unmarshal(configs[i].ConfigData, &wc); err != nil {
			lastErr = err
			continue
		}

		if err := notifyReq.VerifySignByPK(publicKey); err != nil {
			lastErr = err
			continue
		}

		if strings.TrimSpace(wc.APIV3Key) == "" {
			lastErr = errors.New("missing wechat api v3 key")
			continue
		}

		result, err := notifyReq.DecryptPayCipherText(wc.APIV3Key)
		if err != nil {
			lastErr = err
			continue
		}

		paymentID := strings.TrimSpace(result.OutTradeNo)
		if paymentID == "" {
			lastErr = errors.New("missing out_trade_no")
			continue
		}

		var paymentRec models.Payment
		if err := database.DB.Where("id = ?", paymentID).First(&paymentRec).Error; err != nil {
			lastErr = err
			continue
		}

		if paymentRec.TenantID != configs[i].TenantID || paymentRec.Provider != "wechat" {
			return nil, "", "", "", "", "", "", errors.New("wechat webhook tenant mismatch")
		}
		if paymentRec.PaymentConfigID != "" && paymentRec.PaymentConfigID != configs[i].ID {
			lastErr = errors.New("wechat webhook payment account mismatch")
			continue
		}
		if configs[i].AppID != "" && result.Appid != "" && result.Appid != configs[i].AppID {
			lastErr = errors.New("wechat app id mismatch")
			continue
		}
		if wc.MchID != "" && result.Mchid != "" && result.Mchid != wc.MchID {
			lastErr = errors.New("wechat merchant id mismatch")
			continue
		}
		if result.Amount == nil || !amountCentsMatchesPayment(paymentRec.Amount, result.Amount.Total) {
			lastErr = errors.New("wechat amount mismatch")
			continue
		}

		rawBody := ""
		if notifyReq.SignInfo != nil {
			rawBody = notifyReq.SignInfo.SignBody
		}
		if rawBody == "" {
			body, _ := json.Marshal(notifyReq)
			rawBody = string(body)
		}

		payerSubject := ""
		if result.Payer != nil {
			payerSubject = result.Payer.Openid
		}

		notificationID := strings.TrimSpace(notifyReq.Id)
		return &paymentRec, mapWechatTradeState(result.TradeState), result.TransactionId, result.BankType, payerSubject, notificationID, rawBody, nil
	}

	if lastErr == nil {
		lastErr = errors.New("no matching wechat configuration")
	}
	return nil, "", "", "", "", "", "", lastErr
}

func respondWechatWebhook(c *gin.Context, statusCode int, message string) {
	code := "FAIL"
	if statusCode == http.StatusOK {
		code = "SUCCESS"
	}
	c.JSON(statusCode, wechat.V3NotifyRsp{
		Code:    code,
		Message: message,
	})
}

func respondAlipayWebhook(c *gin.Context, statusCode int) {
	if statusCode == http.StatusOK {
		c.String(http.StatusOK, "success")
		return
	}
	c.String(statusCode, "failure")
}

func respondPaypalWebhook(c *gin.Context, statusCode int, message string) {
	if statusCode == http.StatusOK {
		c.String(http.StatusOK, "success")
		return
	}
	c.String(statusCode, message)
}

func alreadyProcessedPaymentNotification(paymentID, provider, notificationID, rawBody, status string) bool {
	var existing models.PaymentLog
	query := database.DB.Where("payment_id = ? AND provider = ?", paymentID, provider)
	if trimmedNotificationID := strings.TrimSpace(notificationID); trimmedNotificationID != "" {
		query = query.Where("source_id = ?", trimmedNotificationID)
	} else {
		query = query.Where("raw_data = ? AND status = ?", rawBody, "webhook_"+status)
	}
	return query.First(&existing).Error == nil
}

func parseRSAPublicKeyFromPEMOrCert(raw string) (*rsa.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty rsa public key")
	}

	if !strings.Contains(trimmed, "BEGIN ") {
		trimmed = "-----BEGIN PUBLIC KEY-----\n" + trimmed + "\n-----END PUBLIC KEY-----"
	}

	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		return nil, errors.New("failed to decode pem block")
	}

	if block.Type == "CERTIFICATE" {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		publicKey, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("certificate does not contain rsa public key")
		}
		return publicKey, nil
	}

	if publicKey, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		rsaKey, ok := publicKey.(*rsa.PublicKey)
		if !ok {
			return nil, errors.New("public key is not rsa")
		}
		return rsaKey, nil
	}

	return x509.ParsePKCS1PublicKey(block.Bytes)
}

func mapWechatTradeState(state string) string {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "SUCCESS":
		return "success"
	case "REFUND":
		return "refunded"
	case "NOTPAY", "USERPAYING":
		return "pending"
	case "CLOSED", "REVOKED", "PAYERROR":
		return "failed"
	default:
		return "pending"
	}
}

func mapAlipayTradeStatus(bodyMap gopay.BodyMap) string {
	switch strings.ToUpper(strings.TrimSpace(bodyMap.GetString("trade_status"))) {
	case "TRADE_SUCCESS", "TRADE_FINISHED":
		return "success"
	case "WAIT_BUYER_PAY":
		return "pending"
	case "TRADE_CLOSED":
		if firstNonEmpty(bodyMap.GetString("gmt_refund"), bodyMap.GetString("refund_fee")) != "" {
			return "refunded"
		}
		return "failed"
	default:
		return "pending"
	}
}

func mapPaypalEventStatus(event *paypal.WebhookEvent) string {
	if event == nil {
		return "pending"
	}
	switch strings.ToUpper(strings.TrimSpace(event.EventType)) {
	case "PAYMENT.CAPTURE.COMPLETED", "CHECKOUT.ORDER.COMPLETED":
		return "success"
	case "PAYMENT.CAPTURE.REFUNDED", "PAYMENT.CAPTURE.REVERSED":
		return "refunded"
	case "PAYMENT.CAPTURE.DENIED", "PAYMENT.CAPTURE.DECLINED", "CHECKOUT.ORDER.VOIDED":
		return "failed"
	default:
		status := strings.ToUpper(strings.TrimSpace(paypalEventResourceString(event, "status")))
		switch status {
		case "COMPLETED":
			return "success"
		case "REFUNDED", "PARTIALLY_REFUNDED":
			return "refunded"
		case "DECLINED", "DENIED", "FAILED", "VOIDED":
			return "failed"
		default:
			return "pending"
		}
	}
}

func cloneBodyMap(src gopay.BodyMap) gopay.BodyMap {
	dst := make(gopay.BodyMap, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

func verifyAlipayWebhookSignature(config models.PaymentConfig, bodyMap gopay.BodyMap) bool {
	var aliCfg models.AlipayConfig
	if len(config.ConfigData) > 0 {
		_ = json.Unmarshal(config.ConfigData, &aliCfg)
	}
	switch aliCfg.CredentialMode {
	case "keypair":
		if strings.TrimSpace(config.PublicKey) == "" {
			return false
		}
		ok, err := alipay.VerifySign(config.PublicKey, cloneBodyMap(bodyMap))
		return err == nil && ok
	case "cert":
		if strings.TrimSpace(aliCfg.AlipayPublicCert) == "" {
			return false
		}
		ok, err := alipay.VerifySignWithCert([]byte(aliCfg.AlipayPublicCert), cloneBodyMap(bodyMap))
		return err == nil && ok
	default:
		return false
	}
}

func verifyPaypalWebhookSignature(c *gin.Context, config models.PaymentConfig, rawBody []byte, event *paypal.WebhookEvent) bool {
	var pc models.PayPalConfig
	if len(config.ConfigData) > 0 {
		_ = json.Unmarshal(config.ConfigData, &pc)
	}
	if strings.TrimSpace(pc.ClientID) == "" {
		pc.ClientID = strings.TrimSpace(config.AppID)
	}
	if strings.TrimSpace(pc.ClientSecret) == "" {
		pc.ClientSecret = strings.TrimSpace(pc.Secret)
	}
	if strings.TrimSpace(pc.ClientID) == "" || strings.TrimSpace(pc.ClientSecret) == "" || strings.TrimSpace(pc.WebhookID) == "" {
		return false
	}
	client, err := paypal.NewClient(pc.ClientID, pc.ClientSecret, config.IsProduction, paypal.WithoutAutoRefreshToken())
	if err != nil {
		return false
	}
	bm := make(gopay.BodyMap)
	bm.Set("auth_algo", c.GetHeader("PAYPAL-AUTH-ALGO")).
		Set("cert_url", c.GetHeader("PAYPAL-CERT-URL")).
		Set("transmission_id", c.GetHeader("PAYPAL-TRANSMISSION-ID")).
		Set("transmission_sig", c.GetHeader("PAYPAL-TRANSMISSION-SIG")).
		Set("transmission_time", c.GetHeader("PAYPAL-TRANSMISSION-TIME")).
		Set("webhook_id", pc.WebhookID).
		Set("webhook_event", json.RawMessage(rawBody))
	if event != nil && len(event.Resource) > 0 {
		bm.Set("webhook_event", event)
	}
	res, err := client.VerifyWebhookSignature(c.Request.Context(), bm)
	if err != nil || res == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(res.VerificationStatus), "SUCCESS")
}

func paypalOrderIDFromApprovalURL(payURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(payURL))
	if err != nil {
		return ""
	}
	if token := strings.TrimSpace(parsed.Query().Get("token")); token != "" {
		return token
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[len(parts)-1])
}

func paypalEventResourceMap(event *paypal.WebhookEvent) map[string]any {
	if event == nil || len(event.Resource) == 0 {
		return nil
	}
	var resource map[string]any
	if err := json.Unmarshal(event.Resource, &resource); err != nil {
		return nil
	}
	return resource
}

func paypalEventResourceString(event *paypal.WebhookEvent, keys ...string) string {
	resource := paypalEventResourceMap(event)
	if len(resource) == 0 {
		return ""
	}
	for _, key := range keys {
		if value, ok := resource[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func paypalEventPaymentID(event *paypal.WebhookEvent) string {
	if paymentID := paypalEventResourceString(event, "custom_id", "invoice_id"); paymentID != "" {
		return paymentID
	}
	resource := paypalEventResourceMap(event)
	units, _ := resource["purchase_units"].([]any)
	for _, unit := range units {
		unitMap, _ := unit.(map[string]any)
		for _, key := range []string{"custom_id", "invoice_id", "reference_id"} {
			if value, ok := unitMap[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func paypalEventExternalID(event *paypal.WebhookEvent) string {
	id := paypalEventResourceString(event, "id")
	if id == "" {
		return ""
	}
	switch strings.ToUpper(strings.TrimSpace(event.EventType)) {
	case "PAYMENT.CAPTURE.COMPLETED", "PAYMENT.CAPTURE.REFUNDED", "PAYMENT.CAPTURE.REVERSED", "PAYMENT.CAPTURE.DENIED", "PAYMENT.CAPTURE.DECLINED":
		return paypalCaptureExternalIDPrefix + id
	default:
		return paypalOrderExternalIDPrefix + id
	}
}

func paypalEventPayerSubject(event *paypal.WebhookEvent) string {
	if subject := paypalEventResourceString(event, "payer_id", "email_address"); subject != "" {
		return subject
	}
	resource := paypalEventResourceMap(event)
	payer, _ := resource["payer"].(map[string]any)
	for _, key := range []string{"payer_id", "email_address"} {
		if value, ok := payer[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func paypalEventAmount(event *paypal.WebhookEvent) float64 {
	resource := paypalEventResourceMap(event)
	amountMap, _ := resource["amount"].(map[string]any)
	if len(amountMap) == 0 {
		units, _ := resource["purchase_units"].([]any)
		if len(units) > 0 {
			unitMap, _ := units[0].(map[string]any)
			amountMap, _ = unitMap["amount"].(map[string]any)
		}
	}
	value, _ := amountMap["value"].(string)
	amount, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}
	return amount
}

func gatewayQueryPaymentID(paymentRec *models.Payment) string {
	if paymentRec == nil {
		return ""
	}
	if paymentRec.Provider == paymentProviderPaypal && strings.TrimSpace(paymentRec.ExternalID) != "" {
		return strings.TrimSpace(paymentRec.ExternalID)
	}
	return paymentRec.ID
}

func gatewayRefundPaymentID(paymentRec *models.Payment) string {
	if paymentRec == nil {
		return ""
	}
	if paymentRec.Provider == paymentProviderPaypal && strings.TrimSpace(paymentRec.ExternalID) != "" {
		return strings.TrimSpace(paymentRec.ExternalID)
	}
	return paymentRec.ID
}

func paypalExternalIDParts(value string) (kind string, id string) {
	trimmed := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(trimmed, paypalOrderExternalIDPrefix):
		return "order", strings.TrimSpace(strings.TrimPrefix(trimmed, paypalOrderExternalIDPrefix))
	case strings.HasPrefix(trimmed, paypalCaptureExternalIDPrefix):
		return "capture", strings.TrimSpace(strings.TrimPrefix(trimmed, paypalCaptureExternalIDPrefix))
	default:
		return "", trimmed
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" && !strings.EqualFold(trimmed, "null") {
			return trimmed
		}
	}
	return ""
}

func resolvePaymentMode(requested string, config *models.PaymentConfig) string {
	if trimmed := strings.ToLower(strings.TrimSpace(requested)); trimmed == "native" || trimmed == "web" {
		return trimmed
	}
	if config != nil {
		if trimmed := strings.ToLower(strings.TrimSpace(config.DefaultPayMode)); trimmed == "native" || trimmed == "web" {
			return trimmed
		}
	}
	return "web"
}

func availableAuthLoginProviders(tenantID string) []string {
	providers := make([]string, 0, 3)
	for _, candidate := range []string{"wechat", "alipay", "paypal"} {
		if _, err := loadActivePaymentConfigs(tenantID, candidate); err == nil {
			providers = append(providers, candidate)
		}
	}
	return providers
}

func initiateGatewayPayment(
	ctx context.Context,
	svc paymentService,
	config *models.PaymentConfig,
	provider string,
	payMode string,
	paymentID string,
	amount float64,
	title string,
) (string, error) {
	switch provider {
	case "alipay":
		if payMode == "native" {
			return svc.CreateAlipayNative(ctx, config, paymentID, amount, title)
		}
		return svc.CreateAlipayWeb(ctx, config, paymentID, amount, title)
	case "paypal":
		if payMode == "native" {
			return svc.CreatePaypalNative(ctx, config, paymentID, amount, title)
		}
		return svc.CreatePaypalWeb(ctx, config, paymentID, amount, title)
	case "wechat":
		if payMode == "native" {
			return svc.CreateWechatNative(ctx, config, paymentID, amount, title)
		}
		return svc.CreateWechatWeb(ctx, config, paymentID, amount, title)
	default:
		return "", fmt.Errorf("unsupported payment provider: %s", provider)
	}
}

func parseSplitAmount(provider string, raw any) float64 {
	switch value := raw.(type) {
	case float64:
		if provider == "wechat" {
			return value / 100.0
		}
		return value
	case float32:
		if provider == "wechat" {
			return float64(value) / 100.0
		}
		return float64(value)
	case int:
		if provider == "wechat" {
			return float64(value) / 100.0
		}
		return float64(value)
	case int64:
		if provider == "wechat" {
			return float64(value) / 100.0
		}
		return float64(value)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return 0
		}
		if provider == "wechat" {
			return parsed / 100.0
		}
		return parsed
	default:
		return 0
	}
}

func findUserByPaymentRecord(paymentRec *models.Payment) (*models.User, error) {
	if paymentRec.OrderID != "" {
		var order models.PrintOrder
		if err := database.DB.First(&order, "id = ?", paymentRec.OrderID).Error; err != nil {
			return nil, err
		}
		var user models.User
		if err := database.DB.First(&user, "id = ?", order.UserID).Error; err != nil {
			return nil, err
		}
		return &user, nil
	}

	if strings.HasPrefix(paymentRec.ExternalID, "TOKEN:") {
		claims, err := middleware.ParseToken(strings.TrimPrefix(paymentRec.ExternalID, "TOKEN:"))
		if err != nil {
			return nil, err
		}
		var user models.User
		if err := database.DB.First(&user, "id = ?", claims.UserID).Error; err != nil {
			return nil, err
		}
		return &user, nil
	}

	return nil, errors.New("no website access mapping available for payment")
}

func amountStringMatchesPayment(expected float64, actual string) bool {
	value, err := strconv.ParseFloat(strings.TrimSpace(actual), 64)
	if err != nil {
		return false
	}
	return paymentAmountCents(expected) == paymentAmountCents(value)
}

func amountCentsMatchesPayment(expected float64, actualCents int) bool {
	return paymentAmountCents(expected) == actualCents
}

func paymentAmountCents(amount float64) int {
	return int(math.Round(amount * 100))
}
