package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/go-pay/gopay/paypal"
	gopayhttp "github.com/go-pay/gopay/pkg/xhttp"
	"github.com/go-pay/gopay/wechat/v3"
)

type Service struct {
}

type gatewayURLRoundTripper struct {
	base   http.RoundTripper
	target *url.URL
}

func (t gatewayURLRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.base == nil || t.target == nil {
		return http.DefaultTransport.RoundTrip(req)
	}
	clone := req.Clone(req.Context())
	target := *t.target
	if target.Path == "" {
		target.Path = req.URL.Path
		target.RawPath = req.URL.RawPath
	}
	query := target.Query()
	for key, values := range req.URL.Query() {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	target.RawQuery = query.Encode()
	clone.URL = &target
	clone.Host = target.Host
	return t.base.RoundTrip(clone)
}

func parseGatewayURL(raw string) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, nil
	}
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("gateway_url must be an absolute HTTP(S) URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("gateway_url must use http or https")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return nil, fmt.Errorf("gateway_url must not contain credentials or a fragment")
	}
	return parsed, nil
}

func alipayV3ProxyHost(rawGatewayURL string) (string, error) {
	parsed, err := parseGatewayURL(rawGatewayURL)
	if err != nil || parsed == nil {
		return "", err
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" || path == "/gateway.do" {
		path = ""
	}
	return parsed.Scheme + "://" + parsed.Host + path, nil
}

func configureAlipayGateway(client *alipay.Client, rawGatewayURL string) error {
	target, err := parseGatewayURL(rawGatewayURL)
	if err != nil || target == nil {
		return err
	}
	httpClient := gopayhttp.NewClient()
	base := httpClient.HttpClient.Transport
	httpClient.SetTransport(gatewayURLRoundTripper{base: base, target: target})
	client.SetHttpClient(httpClient)
	return nil
}

func rewriteAlipayGatewayURL(paymentURL, rawGatewayURL string) (string, error) {
	target, err := parseGatewayURL(rawGatewayURL)
	if err != nil || target == nil {
		return paymentURL, err
	}
	parsed, err := url.Parse(paymentURL)
	if err != nil {
		return "", fmt.Errorf("invalid alipay payment URL: %w", err)
	}
	if target.Path == "" {
		target.Path = parsed.Path
		target.RawPath = parsed.RawPath
	}
	query := target.Query()
	for key, values := range parsed.Query() {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	target.RawQuery = query.Encode()
	return target.String(), nil
}

type BillRequest struct {
	Provider    string
	BillType    string
	BillDate    string
	TarType     string
	AccountType string
	SubMchID    string
}

type PayoutRequest struct {
	Provider          string
	Mode              string
	Amount            float64
	Remark            string
	OutRequestNo      string
	SubMchID          string
	AccountType       string
	PayeeIdentity     string
	PayeeIdentityType string
	PayeeName         string
	OrderTitle        string
	ProductCode       string
	BizScene          string
	AppAuthToken      string
}

type PayoutStatusRequest struct {
	Provider     string
	Mode         string
	WithdrawID   string
	OutRequestNo string
	SubMchID     string
}

type RefundQueryResult struct {
	MerchantRefundNo string         `json:"merchant_refund_no"`
	GatewayRefundID  string         `json:"gateway_refund_id"`
	Status           string         `json:"status"`
	SuccessTime      string         `json:"success_time"`
	RefundAmount     float64        `json:"refund_amount"`
	Raw              map[string]any `json:"raw"`
}

type PaypalCaptureResult struct {
	OrderID   string         `json:"order_id"`
	CaptureID string         `json:"capture_id"`
	Status    string         `json:"status"`
	Raw       map[string]any `json:"raw"`
}

func NewService() *Service {
	return &Service{}
}

func (s *Service) parseAlipayConfig(config *models.PaymentConfig) (*models.AlipayConfig, error) {
	var aliCfg models.AlipayConfig
	if len(config.ConfigData) > 0 {
		if err := json.Unmarshal(config.ConfigData, &aliCfg); err != nil {
			return nil, fmt.Errorf("invalid alipay config: %w", err)
		}
	}
	switch aliCfg.CredentialMode {
	case "keypair", "cert":
		return &aliCfg, nil
	default:
		return nil, fmt.Errorf("alipay credential_mode must be keypair or cert")
	}
}

func (s *Service) GetAlipayClient(config *models.PaymentConfig) (*alipayv3.ClientV3, error) {
	aliCfg, err := s.parseAlipayConfig(config)
	if err != nil {
		return nil, err
	}
	if aliCfg.CredentialMode != "cert" {
		return nil, fmt.Errorf("alipay certificate mode is required for synchronous response signature verification")
	}
	if aliCfg.AppPublicCert == "" || aliCfg.AlipayRootCert == "" || aliCfg.AlipayPublicCert == "" {
		return nil, fmt.Errorf("alipay certificate mode requires app_public_cert, alipay_root_cert, and alipay_public_cert")
	}
	client, err := alipayv3.NewClientV3(config.AppID, config.PrivateKey, config.IsProduction)
	if err != nil {
		return nil, err
	}
	if err := client.SetCert([]byte(aliCfg.AppPublicCert), []byte(aliCfg.AlipayRootCert), []byte(aliCfg.AlipayPublicCert)); err != nil {
		return nil, fmt.Errorf("invalid alipay certificate chain: %w", err)
	}
	if proxyHost, err := alipayV3ProxyHost(config.GatewayURL); err != nil {
		return nil, err
	} else if proxyHost != "" {
		client.SetProxyHost(proxyHost)
	}
	if aliCfg.AppAuthToken != "" {
		client.SetAppAuthToken(aliCfg.AppAuthToken)
	}
	return client, nil
}

func (s *Service) GetAlipayKeyPairClient(config *models.PaymentConfig) (*alipay.Client, error) {
	aliCfg, err := s.parseAlipayConfig(config)
	if err != nil {
		return nil, err
	}
	if aliCfg.CredentialMode != "keypair" {
		return nil, fmt.Errorf("alipay keypair mode is required")
	}
	if strings.TrimSpace(config.PublicKey) == "" {
		return nil, fmt.Errorf("alipay public_key is required for synchronous response signature verification")
	}
	client, err := alipay.NewClient(config.AppID, config.PrivateKey, config.IsProduction)
	if err != nil {
		return nil, err
	}
	if err := configureAlipayGateway(client, config.GatewayURL); err != nil {
		return nil, err
	}
	if aliCfg.AppAuthToken != "" {
		client.SetAppAuthToken(aliCfg.AppAuthToken)
	}
	if config.NotifyURL != "" {
		client.SetNotifyUrl(config.NotifyURL)
	}
	if config.ReturnURL != "" {
		client.SetReturnUrl(config.ReturnURL)
	}
	return client, nil
}

func verifyAlipayKeyPairSyncSign(config *models.PaymentConfig, signData, sign string) error {
	if strings.TrimSpace(signData) == "" || strings.TrimSpace(sign) == "" {
		return fmt.Errorf("alipay synchronous response signature is missing")
	}
	ok, err := alipay.VerifySyncSign(config.PublicKey, signData, sign)
	if err != nil {
		return fmt.Errorf("alipay synchronous response signature verification failed: %w", err)
	}
	if !ok {
		return fmt.Errorf("alipay synchronous response signature verification failed")
	}
	return nil
}

func (s *Service) GetWechatClient(config *models.PaymentConfig) (*wechat.ClientV3, error) {
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return nil, err
	}
	client, err := wechat.NewClientV3(wc.MchID, wc.SerialNo, wc.APIV3Key, config.PrivateKey)
	if err != nil {
		return nil, err
	}
	if wc.PublicKey == "" || wc.PublicKeyID == "" {
		return nil, fmt.Errorf("wechat public_key and public_key_id are required for synchronous response signature verification")
	}
	if err := client.AutoVerifySignByPublicKey([]byte(wc.PublicKey), wc.PublicKeyID); err != nil {
		return nil, fmt.Errorf("invalid wechat public key config: %w", err)
	}
	if gatewayURL := strings.TrimSpace(config.GatewayURL); gatewayURL != "" {
		client.SetProxyHost(strings.TrimRight(gatewayURL, "/"))
	}
	return client, nil
}

func (s *Service) parseWechatConfig(config *models.PaymentConfig) (*models.WeChatConfig, error) {
	var wc models.WeChatConfig
	if err := json.Unmarshal(config.ConfigData, &wc); err != nil {
		return nil, fmt.Errorf("invalid wechat config: %w", err)
	}
	return &wc, nil
}

func (s *Service) parsePayPalConfig(config *models.PaymentConfig) (*models.PayPalConfig, error) {
	var pc models.PayPalConfig
	if len(config.ConfigData) > 0 {
		if err := json.Unmarshal(config.ConfigData, &pc); err != nil {
			return nil, fmt.Errorf("invalid paypal config: %w", err)
		}
	}
	if strings.TrimSpace(pc.ClientID) == "" {
		pc.ClientID = strings.TrimSpace(config.AppID)
	}
	if strings.TrimSpace(pc.ClientSecret) == "" {
		pc.ClientSecret = strings.TrimSpace(pc.Secret)
	}
	if strings.TrimSpace(pc.ClientID) == "" {
		return nil, fmt.Errorf("paypal client_id is required")
	}
	if strings.TrimSpace(pc.ClientSecret) == "" {
		return nil, fmt.Errorf("paypal client_secret is required")
	}
	if strings.TrimSpace(pc.Currency) == "" {
		pc.Currency = "USD"
	}
	if strings.TrimSpace(pc.Intent) == "" {
		pc.Intent = "CAPTURE"
	}
	if strings.TrimSpace(pc.BrandName) == "" {
		pc.BrandName = "PicImpact"
	}
	if strings.TrimSpace(pc.Locale) == "" {
		pc.Locale = "en-US"
	}
	if strings.TrimSpace(pc.UserAction) == "" {
		pc.UserAction = "PAY_NOW"
	}
	return &pc, nil
}

func (s *Service) GetPayPalClient(config *models.PaymentConfig) (*paypal.Client, *models.PayPalConfig, error) {
	pc, err := s.parsePayPalConfig(config)
	if err != nil {
		return nil, nil, err
	}
	options := []paypal.Option{paypal.WithoutAutoRefreshToken()}
	if gatewayURL := strings.TrimSpace(config.GatewayURL); gatewayURL != "" {
		options = append(options, paypal.WithProxyUrl(gatewayURL, gatewayURL))
	}
	client, err := paypal.NewClient(pc.ClientID, pc.ClientSecret, config.IsProduction, options...)
	if err != nil {
		return nil, nil, err
	}
	return client, pc, nil
}

func (s *Service) isWechatPartnerMode(wc *models.WeChatConfig) bool {
	return wc.SPAppID != "" && wc.SubMchID != ""
}

func refundRequestNo(paymentID string) string {
	return "R_" + paymentID
}

func parseDecimalAmount(raw string) float64 {
	amount, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return amount
}

func toMap(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func paypalAmountValue(amount float64) string {
	return fmt.Sprintf("%.2f", amount)
}

func paymentAmountMinorUnits(amount float64) int {
	return int(math.Round(amount * 100))
}

func buildPayPalOrderBodyMap(config *models.PaymentConfig, pc *models.PayPalConfig, paymentID string, amount float64, title string) gopay.BodyMap {
	purchaseUnits := []*paypal.PurchaseUnit{
		{
			ReferenceId: paymentID,
			Description: strings.TrimSpace(title),
			CustomId:    paymentID,
			InvoiceId:   paymentID,
			Amount: &paypal.Amount{
				CurrencyCode: strings.TrimSpace(pc.Currency),
				Value:        paypalAmountValue(amount),
			},
		},
	}
	bm := make(gopay.BodyMap)
	bm.Set("intent", strings.ToUpper(strings.TrimSpace(pc.Intent))).
		Set("purchase_units", purchaseUnits).
		SetBodyMap("application_context", func(ctx gopay.BodyMap) {
			ctx.Set("brand_name", strings.TrimSpace(pc.BrandName)).
				Set("locale", strings.TrimSpace(pc.Locale)).
				Set("user_action", strings.TrimSpace(pc.UserAction))
			if config.ReturnURL != "" {
				ctx.Set("return_url", config.ReturnURL)
			}
			if pc.CancelURL != "" {
				ctx.Set("cancel_url", pc.CancelURL)
			} else if config.ReturnURL != "" {
				ctx.Set("cancel_url", config.ReturnURL)
			}
		})
	return bm
}

func paypalApprovalURL(order *paypal.OrderDetail) string {
	if order == nil {
		return ""
	}
	for _, link := range order.Links {
		if link == nil {
			continue
		}
		if strings.EqualFold(link.Rel, "approve") {
			return strings.TrimSpace(link.Href)
		}
	}
	for _, link := range order.Links {
		if link == nil {
			continue
		}
		if strings.TrimSpace(link.Href) != "" {
			return strings.TrimSpace(link.Href)
		}
	}
	return ""
}

func paypalError(prefix string, code int, raw string, errResp *paypal.ErrorResponse) error {
	parts := []string{prefix}
	if code != paypal.Success {
		parts = append(parts, fmt.Sprintf("status=%d", code))
	}
	if errResp != nil {
		if errResp.Name != "" {
			parts = append(parts, "name="+errResp.Name)
		}
		if errResp.Message != "" {
			parts = append(parts, "message="+errResp.Message)
		}
		if errResp.DebugId != "" {
			parts = append(parts, "debug_id="+errResp.DebugId)
		}
	}
	if raw != "" && len(parts) == 1 {
		parts = append(parts, raw)
	}
	return fmt.Errorf("%s", strings.Join(parts, ", "))
}

func paypalCaptureFromOrder(order *paypal.OrderDetail) (string, string) {
	if order == nil {
		return "", ""
	}
	for _, unit := range order.PurchaseUnits {
		if unit == nil || unit.Payments == nil {
			continue
		}
		for _, capture := range unit.Payments.Captures {
			if capture == nil {
				continue
			}
			return strings.TrimSpace(capture.Id), strings.ToUpper(strings.TrimSpace(capture.Status))
		}
	}
	return "", ""
}

func stripPaypalExternalID(value string) (kind string, id string) {
	trimmed := strings.TrimSpace(value)
	switch {
	case strings.HasPrefix(trimmed, "PAYPAL_ORDER:"):
		return "order", strings.TrimSpace(strings.TrimPrefix(trimmed, "PAYPAL_ORDER:"))
	case strings.HasPrefix(trimmed, "PAYPAL_CAPTURE:"):
		return "capture", strings.TrimSpace(strings.TrimPrefix(trimmed, "PAYPAL_CAPTURE:"))
	default:
		return "", trimmed
	}
}

func (s *Service) CreatePaypalNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	return s.CreatePaypalWeb(ctx, config, orderID, amount, title)
}

func (s *Service) CreatePaypalWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	client, pc, err := s.GetPayPalClient(config)
	if err != nil {
		return "", err
	}
	res, err := client.CreateOrder(ctx, buildPayPalOrderBodyMap(config, pc, orderID, amount, title))
	if err != nil {
		return "", err
	}
	if res == nil || res.Response == nil {
		return "", fmt.Errorf("paypal error: empty response")
	}
	if res.Code != paypal.Success {
		return "", paypalError("paypal create order error", res.Code, res.Error, res.ErrorResponse)
	}
	payURL := paypalApprovalURL(res.Response)
	if payURL == "" {
		return "", fmt.Errorf("paypal error: approve URL is empty")
	}
	return payURL, nil
}

func (s *Service) CapturePaypalOrder(ctx context.Context, config *models.PaymentConfig, orderID string) (*PaypalCaptureResult, error) {
	client, _, err := s.GetPayPalClient(config)
	if err != nil {
		return nil, err
	}
	_, cleanOrderID := stripPaypalExternalID(orderID)
	if cleanOrderID == "" {
		return nil, fmt.Errorf("paypal order id is required for capture")
	}
	res, err := client.OrderCapture(ctx, cleanOrderID, make(gopay.BodyMap))
	if err != nil {
		return nil, err
	}
	if res == nil || res.Response == nil {
		return nil, fmt.Errorf("paypal capture error: empty response")
	}
	if res.Code != paypal.Success {
		return nil, paypalError("paypal capture error", res.Code, res.Error, res.ErrorResponse)
	}
	raw, err := toMap(res.Response)
	if err != nil {
		return nil, err
	}
	captureID, captureStatus := paypalCaptureFromOrder(res.Response)
	if captureStatus == "" {
		captureStatus = strings.ToUpper(strings.TrimSpace(res.Response.Status))
	}
	return &PaypalCaptureResult{
		OrderID:   strings.TrimSpace(res.Response.Id),
		CaptureID: captureID,
		Status:    captureStatus,
		Raw:       raw,
	}, nil
}

// CreateAlipayNative returns QR code string (TradePrecreate)
func (s *Service) CreateAlipayNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	aliCfg, err := s.parseAlipayConfig(config)
	if err != nil {
		return "", err
	}
	if aliCfg.CredentialMode == "keypair" {
		client, err := s.GetAlipayKeyPairClient(config)
		if err != nil {
			return "", err
		}
		bm := buildAlipayNativeBodyMap(config, orderID, amount, title)
		res, err := client.TradePrecreate(ctx, bm)
		if err != nil {
			return "", err
		}
		if err := verifyAlipayKeyPairSyncSign(config, res.SignData, res.Sign); err != nil {
			return "", err
		}
		if res.Response == nil || res.Response.QrCode == "" {
			return "", fmt.Errorf("alipay error: qr_code empty")
		}
		return res.Response.QrCode, nil
	}

	client, err := s.GetAlipayClient(config)
	if err != nil {
		return "", err
	}
	bm := buildAlipayNativeBodyMap(config, orderID, amount, title)

	res, err := client.TradePrecreate(ctx, bm)
	if err != nil {
		return "", err
	}
	if res.StatusCode != 200 || res.QrCode == "" {
		return "", alipayTradePrecreateError(res)
	}
	return res.QrCode, nil
}

func alipayTradePrecreateError(res *alipayv3.TradePrecreateRsp) error {
	if res == nil {
		return fmt.Errorf("alipay error: empty response")
	}

	parts := []string{fmt.Sprintf("alipay error: status=%d", res.StatusCode)}
	if res.ErrResponse.Code != "" {
		parts = append(parts, "code="+res.ErrResponse.Code)
	}
	if res.ErrResponse.Message != "" {
		parts = append(parts, "message="+res.ErrResponse.Message)
	}
	if len(res.ErrResponse.Details) > 0 {
		details := make([]string, 0, len(res.ErrResponse.Details))
		for _, detail := range res.ErrResponse.Details {
			if detail == nil {
				continue
			}
			items := make([]string, 0, 3)
			if detail.Field != "" {
				items = append(items, "field="+detail.Field)
			}
			if detail.Issue != "" {
				items = append(items, "issue="+detail.Issue)
			}
			if detail.Description != "" {
				items = append(items, "description="+detail.Description)
			}
			if len(items) > 0 {
				details = append(details, strings.Join(items, " "))
			}
		}
		if len(details) > 0 {
			parts = append(parts, "details="+strings.Join(details, "; "))
		}
	}
	if res.QrCode == "" {
		parts = append(parts, "qr_code empty")
	}
	return fmt.Errorf("%s", strings.Join(parts, ", "))
}

func buildAlipayNativeBodyMap(config *models.PaymentConfig, orderID string, amount float64, title string) gopay.BodyMap {
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", orderID).
		Set("total_amount", fmt.Sprintf("%.2f", amount)).
		Set("subject", normalizeAlipaySubject(title))

	if config.NotifyURL != "" {
		bm.Set("notify_url", config.NotifyURL)
	}

	return bm
}

// CreateAlipayWeb returns a redirect URL (TradePagePay)
func (s *Service) CreateAlipayWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	aliCfg, err := s.parseAlipayConfig(config)
	if err != nil {
		return "", err
	}
	if aliCfg.CredentialMode == "keypair" {
		client, err := s.GetAlipayKeyPairClient(config)
		if err != nil {
			return "", err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", orderID).
			Set("total_amount", fmt.Sprintf("%.2f", amount)).
			Set("subject", normalizeAlipaySubject(title)).
			Set("product_code", "FAST_INSTANT_TRADE_PAY")
		if config.ReturnURL != "" {
			bm.Set("return_url", config.ReturnURL)
		}
		if config.NotifyURL != "" {
			bm.Set("notify_url", config.NotifyURL)
		}
		payURL, err := client.TradePagePay(ctx, bm)
		if err != nil {
			return "", err
		}
		return rewriteAlipayGatewayURL(payURL, config.GatewayURL)
	}

	client, err := s.GetAlipayClient(config)
	if err != nil {
		return "", err
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", orderID).
		Set("total_amount", fmt.Sprintf("%.2f", amount)).
		Set("subject", normalizeAlipaySubject(title)).
		Set("product_code", "FAST_INSTANT_TRADE_PAY")

	if config.ReturnURL != "" {
		bm.Set("return_url", config.ReturnURL)
	}
	if config.NotifyURL != "" {
		bm.Set("notify_url", config.NotifyURL)
	}

	payURL, err := client.TradePagePay(ctx, bm)
	if err != nil {
		return "", err
	}
	return rewriteAlipayGatewayURL(payURL, config.GatewayURL)
}

func normalizeAlipaySubject(title string) string {
	subject := strings.TrimSpace(strings.ReplaceAll(title, "#", ""))
	if subject == "" {
		return "Print Order"
	}
	return subject
}

// CreateWechatNative returns a QR code URL
func (s *Service) CreateWechatNative(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	client, err := s.GetWechatClient(config)
	if err != nil {
		return "", err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return "", err
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", orderID).
		Set("description", title).
		Set("notify_url", config.NotifyURL).
		Set("settle_info", gopay.BodyMap{"profit_sharing": true}).
		SetBodyMap("amount", func(bm gopay.BodyMap) {
			bm.Set("total", paymentAmountMinorUnits(amount)).
				Set("currency", "CNY")
		})

	var res *wechat.NativeRsp
	if s.isWechatPartnerMode(wc) {
		bm.Set("sp_appid", wc.SPAppID).
			Set("sub_mchid", wc.SubMchID)
		res, err = client.V3PartnerTransactionNative(ctx, bm)
	} else {
		bm.Set("appid", config.AppID)
		res, err = client.V3TransactionNative(ctx, bm)
	}
	if err != nil {
		return "", err
	}
	if res.Code != wechat.Success {
		return "", fmt.Errorf("wechat error: %s", res.Error)
	}
	return res.Response.CodeUrl, nil
}

// CreateWechatWeb returns a H5 pay URL (V3TransactionH5)
func (s *Service) CreateWechatWeb(ctx context.Context, config *models.PaymentConfig, orderID string, amount float64, title string) (string, error) {
	client, err := s.GetWechatClient(config)
	if err != nil {
		return "", err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return "", err
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_trade_no", orderID).
		Set("description", title).
		Set("notify_url", config.NotifyURL).
		Set("settle_info", gopay.BodyMap{"profit_sharing": true}).
		SetBodyMap("amount", func(bm gopay.BodyMap) {
			bm.Set("total", paymentAmountMinorUnits(amount)).
				Set("currency", "CNY")
		}).
		SetBodyMap("scene_info", func(bm gopay.BodyMap) {
			bm.Set("payer_client_ip", "127.0.0.1").
				SetBodyMap("h5_info", func(bm gopay.BodyMap) {
					bm.Set("type", "Wap")
				})
		})

	var res *wechat.H5Rsp
	if s.isWechatPartnerMode(wc) {
		bm.Set("sp_appid", wc.SPAppID).
			Set("sub_mchid", wc.SubMchID)
		res, err = client.V3PartnerTransactionH5(ctx, bm)
	} else {
		bm.Set("appid", config.AppID)
		res, err = client.V3TransactionH5(ctx, bm)
	}
	if err != nil {
		return "", err
	}
	if res.Code != wechat.Success {
		return "", fmt.Errorf("wechat error: %s", res.Error)
	}
	return res.Response.H5Url, nil
}

// RefundOrder processes a refund for a payment
func (s *Service) RefundOrder(ctx context.Context, config *models.PaymentConfig, paymentID string, totalAmount float64, refundAmount float64, reason string) error {
	switch config.GatewayType {
	case "alipay":
		aliCfg, err := s.parseAlipayConfig(config)
		if err != nil {
			return err
		}
		if aliCfg.CredentialMode == "keypair" {
			client, err := s.GetAlipayKeyPairClient(config)
			if err != nil {
				return err
			}
			bm := make(gopay.BodyMap)
			bm.Set("out_trade_no", paymentID).
				Set("out_request_no", refundRequestNo(paymentID)).
				Set("refund_amount", fmt.Sprintf("%.2f", refundAmount)).
				Set("refund_reason", reason)
			res, err := client.TradeRefund(ctx, bm)
			if err != nil {
				return err
			}
			return verifyAlipayKeyPairSyncSign(config, res.SignData, res.Sign)
		}

		client, err := s.GetAlipayClient(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", paymentID).
			Set("out_request_no", refundRequestNo(paymentID)).
			Set("refund_amount", fmt.Sprintf("%.2f", refundAmount)).
			Set("refund_reason", reason)

		res, err := client.TradeRefund(ctx, bm)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 {
			return fmt.Errorf("alipay refund error: status=%d", res.StatusCode)
		}
		return nil
	case "paypal":
		client, pc, err := s.GetPayPalClient(config)
		if err != nil {
			return err
		}
		kind, cleanPaymentID := stripPaypalExternalID(paymentID)
		if cleanPaymentID == "" || kind == "order" {
			return fmt.Errorf("paypal capture id is required for refund")
		}
		bm := make(gopay.BodyMap)
		bm.SetBodyMap("amount", func(amount gopay.BodyMap) {
			amount.Set("currency_code", strings.TrimSpace(pc.Currency)).
				Set("value", paypalAmountValue(refundAmount))
		})
		if strings.TrimSpace(reason) != "" {
			bm.Set("note_to_payer", reason)
		}
		res, err := client.PaymentCaptureRefund(ctx, cleanPaymentID, bm)
		if err != nil {
			return err
		}
		if res == nil || res.Response == nil {
			return fmt.Errorf("paypal refund error: empty response")
		}
		if res.Code != paypal.Success {
			return paypalError("paypal refund error", res.Code, res.Error, res.ErrorResponse)
		}
		return nil
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		// WeChat V3 uses out_refund_no for idempotency
		bm.Set("out_trade_no", paymentID).
			Set("out_refund_no", refundRequestNo(paymentID)).
			Set("reason", reason).
			SetBodyMap("amount", func(bm gopay.BodyMap) {
				bm.Set("refund", int(refundAmount*100)).
					Set("total", int(totalAmount*100)).
					Set("currency", "CNY")
			})
		if wc.SubMchID != "" {
			bm.Set("sub_mchid", wc.SubMchID)
		}

		res, err := client.V3Refund(ctx, bm)
		if err != nil {
			return err
		}
		if res.Code != wechat.Success {
			return fmt.Errorf("wechat refund error: %s", res.Error)
		}
		return nil
	default:
		return fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) QueryRefund(ctx context.Context, config *models.PaymentConfig, paymentID string) (*RefundQueryResult, error) {
	merchantRefundNo := refundRequestNo(paymentID)

	if config.GatewayType == "alipay" {
		aliCfg, err := s.parseAlipayConfig(config)
		if err != nil {
			return nil, err
		}
		if aliCfg.CredentialMode == "keypair" {
			client, err := s.GetAlipayKeyPairClient(config)
			if err != nil {
				return nil, err
			}
			bm := make(gopay.BodyMap)
			bm.Set("out_trade_no", paymentID).
				Set("out_request_no", merchantRefundNo)
			res, err := client.TradeFastPayRefundQuery(ctx, bm)
			if err != nil {
				return nil, err
			}
			if err := verifyAlipayKeyPairSyncSign(config, res.SignData, res.Sign); err != nil {
				return nil, err
			}
			raw, err := toMap(res.Response)
			if err != nil {
				return nil, err
			}
			return &RefundQueryResult{
				MerchantRefundNo: merchantRefundNo,
				GatewayRefundID:  res.Response.TradeNo,
				Status:           res.Response.RefundStatus,
				SuccessTime:      res.Response.GmtRefundPay,
				RefundAmount:     parseDecimalAmount(res.Response.RefundAmount),
				Raw:              raw,
			}, nil
		}

		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", paymentID).
			Set("out_request_no", merchantRefundNo)

		res, err := client.TradeFastPayRefundQuery(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay refund query error: status=%d", res.StatusCode)
		}
		raw, err := toMap(res)
		if err != nil {
			return nil, err
		}
		return &RefundQueryResult{
			MerchantRefundNo: merchantRefundNo,
			GatewayRefundID:  res.TradeNo,
			Status:           res.RefundStatus,
			SuccessTime:      res.GmtRefundPay,
			RefundAmount:     parseDecimalAmount(res.RefundAmount),
			Raw:              raw,
		}, nil
	}

	if config.GatewayType == "paypal" {
		return nil, fmt.Errorf("paypal refund query requires paypal refund id; local payment id lookup is not supported")
	}
	if config.GatewayType != "wechat" {
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return nil, err
	}

	var bm gopay.BodyMap
	if wc.SubMchID != "" {
		bm = make(gopay.BodyMap)
		bm.Set("sub_mchid", wc.SubMchID)
	}

	res, err := client.V3RefundQuery(ctx, merchantRefundNo, bm)
	if err != nil {
		return nil, err
	}
	if res.Code != wechat.Success {
		return nil, fmt.Errorf("wechat refund query error: %s", res.Error)
	}
	raw, err := toMap(res.Response)
	if err != nil {
		return nil, err
	}
	return &RefundQueryResult{
		MerchantRefundNo: merchantRefundNo,
		GatewayRefundID:  res.Response.RefundId,
		Status:           res.Response.Status,
		SuccessTime:      res.Response.SuccessTime,
		RefundAmount:     float64(res.Response.Amount.Refund) / 100,
		Raw:              raw,
	}, nil
}

// QueryOrder checks the current status of a payment at the gateway
func (s *Service) QueryOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) (string, error) {
	switch config.GatewayType {
	case "alipay":
		aliCfg, err := s.parseAlipayConfig(config)
		if err != nil {
			return "", err
		}
		if aliCfg.CredentialMode == "keypair" {
			client, err := s.GetAlipayKeyPairClient(config)
			if err != nil {
				return "", err
			}
			bm := make(gopay.BodyMap)
			bm.Set("out_trade_no", paymentID)
			res, err := client.TradeQuery(ctx, bm)
			if err != nil {
				return "", err
			}
			if err := verifyAlipayKeyPairSyncSign(config, res.SignData, res.Sign); err != nil {
				return "", err
			}
			return res.Response.TradeStatus, nil
		}

		client, err := s.GetAlipayClient(config)
		if err != nil {
			return "", err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", paymentID)

		res, err := client.TradeQuery(ctx, bm)
		if err != nil {
			return "", err
		}
		return res.TradeStatus, nil
	case "paypal":
		client, _, err := s.GetPayPalClient(config)
		if err != nil {
			return "", err
		}
		kind, cleanPaymentID := stripPaypalExternalID(paymentID)
		if kind == "capture" {
			res, err := client.PaymentCaptureDetail(ctx, cleanPaymentID)
			if err != nil {
				return "", err
			}
			if res == nil || res.Response == nil {
				return "", fmt.Errorf("paypal capture query error: empty response")
			}
			if res.Code != paypal.Success {
				return "", paypalError("paypal capture query error", res.Code, res.Error, res.ErrorResponse)
			}
			return strings.ToUpper(strings.TrimSpace(res.Response.Status)), nil
		}
		res, err := client.OrderDetail(ctx, cleanPaymentID, make(gopay.BodyMap))
		if err != nil {
			return "", err
		}
		if res == nil || res.Response == nil {
			return "", fmt.Errorf("paypal query error: empty response")
		}
		if res.Code != paypal.Success {
			return "", paypalError("paypal query error", res.Code, res.Error, res.ErrorResponse)
		}
		return strings.ToUpper(strings.TrimSpace(res.Response.Status)), nil
	case "wechat":
		client, err := s.GetWechatClient(config)
		if err != nil {
			return "", err
		}
		wc, err := s.parseWechatConfig(config)
		if err != nil {
			return "", err
		}
		if s.isWechatPartnerMode(wc) {
			bm := make(gopay.BodyMap)
			bm.Set("sub_mchid", wc.SubMchID)
			res, err := client.V3PartnerQueryOrder(ctx, wechat.OutTradeNo, paymentID, bm)
			if err != nil {
				return "", err
			}
			return res.Response.TradeState, nil
		}
		res, err := client.V3TransactionQueryOrder(ctx, wechat.OutTradeNo, paymentID)
		if err != nil {
			return "", err
		}
		return res.Response.TradeState, nil
	default:
		return "", fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}
}

func (s *Service) CloseOrder(ctx context.Context, config *models.PaymentConfig, paymentID string) error {
	if config.GatewayType == "alipay" {
		aliCfg, err := s.parseAlipayConfig(config)
		if err != nil {
			return err
		}
		if aliCfg.CredentialMode == "keypair" {
			client, err := s.GetAlipayKeyPairClient(config)
			if err != nil {
				return err
			}
			bm := make(gopay.BodyMap)
			bm.Set("out_trade_no", paymentID)
			res, err := client.TradeClose(ctx, bm)
			if err != nil {
				return err
			}
			return verifyAlipayKeyPairSyncSign(config, res.SignData, res.Sign)
		}

		client, err := s.GetAlipayClient(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", paymentID)
		res, err := client.TradeClose(ctx, bm)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 {
			return fmt.Errorf("alipay close error: status=%d", res.StatusCode)
		}
		return nil
	}
	if config.GatewayType == "paypal" {
		return fmt.Errorf("paypal orders cannot be closed through the current gateway abstraction")
	}
	if config.GatewayType != "wechat" {
		return fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return err
	}
	wc, err := s.parseWechatConfig(config)
	if err != nil {
		return err
	}
	if s.isWechatPartnerMode(wc) {
		bm := make(gopay.BodyMap)
		bm.Set("sub_mchid", wc.SubMchID)
		res, err := client.V3PartnerCloseOrder(ctx, paymentID, bm)
		if err != nil {
			return err
		}
		if res.Code != wechat.Success {
			return fmt.Errorf("wechat close error: %s", res.Error)
		}
		return nil
	}

	res, err := client.V3TransactionCloseOrder(ctx, paymentID)
	if err != nil {
		return err
	}
	if res.Code != wechat.Success {
		return fmt.Errorf("wechat close error: %s", res.Error)
	}
	return nil
}

func (s *Service) GetBillDownloadURL(ctx context.Context, config *models.PaymentConfig, req BillRequest) (map[string]any, error) {
	if config.GatewayType == "alipay" {
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}
		bm := make(gopay.BodyMap)
		bm.Set("bill_type", req.BillType).
			Set("bill_date", req.BillDate)
		if req.TarType != "" {
			bm.Set("tar_type", req.TarType)
		}
		res, err := client.DataBillDownloadUrlQuery(ctx, bm)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"provider":          "alipay",
			"bill_type":         req.BillType,
			"bill_date":         req.BillDate,
			"status_code":       res.StatusCode,
			"bill_download_url": res.BillDownloadUrl,
			"bill_file_code":    res.BillFileCode,
		}, nil
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	bm := make(gopay.BodyMap)
	if req.BillDate != "" {
		bm.Set("bill_date", req.BillDate)
	}
	if req.TarType != "" {
		bm.Set("tar_type", req.TarType)
	}

	switch req.BillType {
	case "trade":
		res, err := client.V3BillTradeBill(ctx, bm)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"provider":     "wechat",
			"bill_type":    req.BillType,
			"bill_date":    req.BillDate,
			"download_url": res.Response.DownloadUrl,
			"hash_type":    res.Response.HashType,
			"hash_value":   res.Response.HashValue,
		}, nil
	case "fund_flow":
		res, err := client.V3BillFundFlowBill(ctx, bm)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"provider":     "wechat",
			"bill_type":    req.BillType,
			"bill_date":    req.BillDate,
			"download_url": res.Response.DownloadUrl,
			"hash_type":    res.Response.HashType,
			"hash_value":   res.Response.HashValue,
		}, nil
	case "ecommerce_fund_flow":
		if req.SubMchID == "" {
			return nil, fmt.Errorf("sub_mchid is required for ecommerce_fund_flow bills")
		}
		bm.Set("sub_mchid", req.SubMchID)
		if req.AccountType != "" {
			bm.Set("account_type", req.AccountType)
		}
		res, err := client.V3BillEcommerceFundFlowBill(ctx, bm)
		if err != nil {
			return nil, err
		}
		return toMap(res.Response)
	case "withdraw_exception":
		res, err := client.V3WithdrawDownloadErrBill(ctx, bm)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"provider":     "wechat",
			"bill_type":    req.BillType,
			"bill_date":    req.BillDate,
			"download_url": res.Response.DownloadUrl,
			"hash_type":    res.Response.HashType,
			"hash_value":   res.Response.HashValue,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported wechat bill type: %s", req.BillType)
	}
}

func (s *Service) CreatePayout(ctx context.Context, config *models.PaymentConfig, req PayoutRequest) (map[string]any, error) {
	if config.GatewayType == "alipay" {
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}
		if req.PayeeIdentity == "" || req.PayeeIdentityType == "" {
			return nil, fmt.Errorf("payee_identity and payee_identity_type are required for alipay payouts")
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_biz_no", req.OutRequestNo).
			Set("trans_amount", fmt.Sprintf("%.2f", req.Amount)).
			Set("product_code", firstNonEmpty(req.ProductCode, "TRANS_ACCOUNT_NO_PWD")).
			Set("biz_scene", firstNonEmpty(req.BizScene, "DIRECT_TRANSFER")).
			Set("order_title", firstNonEmpty(req.OrderTitle, "PicImpact Payout")).
			Set("payee_info", gopay.BodyMap{
				"identity":      req.PayeeIdentity,
				"identity_type": req.PayeeIdentityType,
				"name":          req.PayeeName,
			})
		if req.Remark != "" {
			bm.Set("remark", req.Remark)
		}
		if req.AppAuthToken != "" {
			bm.Set(alipayv3.HeaderAppAuthToken, req.AppAuthToken)
		}
		res, err := client.FundTransUniTransfer(ctx, bm)
		if err != nil {
			return nil, err
		}
		return toMap(res)
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}
	bm := make(gopay.BodyMap)
	bm.Set("out_request_no", req.OutRequestNo).
		Set("amount", paymentAmountMinorUnits(req.Amount))
	if req.Remark != "" {
		bm.Set("remark", req.Remark)
	}

	switch req.Mode {
	case "ecommerce":
		bm.Set("account_type", firstNonEmpty(req.AccountType, "BASIC"))
		res, err := client.V3EcommerceWithdraw(ctx, bm)
		if err != nil {
			return nil, err
		}
		return toMap(res.Response)
	default:
		bm.Set("sub_mchid", req.SubMchID)
		res, err := client.V3Withdraw(ctx, bm)
		if err != nil {
			return nil, err
		}
		return toMap(res.Response)
	}
}

func (s *Service) QueryPayoutStatus(ctx context.Context, config *models.PaymentConfig, req PayoutStatusRequest) (map[string]any, error) {
	if config.GatewayType == "alipay" {
		if req.WithdrawID == "" && req.OutRequestNo == "" {
			return nil, fmt.Errorf("withdraw_id or out_request_no is required")
		}
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return nil, err
		}
		bm := make(gopay.BodyMap)
		if req.WithdrawID != "" {
			bm.Set("order_id", req.WithdrawID)
		}
		if req.OutRequestNo != "" {
			bm.Set("out_biz_no", req.OutRequestNo)
		}
		res, err := client.FundTransCommonQuery(ctx, bm)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("alipay payout status query error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		return toMap(res)
	}

	if config.GatewayType != "wechat" {
		return nil, fmt.Errorf("unsupported gateway type: %s", config.GatewayType)
	}

	client, err := s.GetWechatClient(config)
	if err != nil {
		return nil, err
	}

	switch req.Mode {
	case "ecommerce":
		res, err := client.V3EcommerceWithdrawStatus(ctx, req.WithdrawID, req.OutRequestNo)
		if err != nil {
			return nil, err
		}
		return toMap(res.Response)
	default:
		bm := make(gopay.BodyMap)
		if req.SubMchID != "" {
			bm.Set("sub_mchid", req.SubMchID)
		}
		res, err := client.V3WithdrawStatus(ctx, req.WithdrawID, req.OutRequestNo, bm)
		if err != nil {
			return nil, err
		}
		return toMap(res.Response)
	}
}

// AddSplitReceiver registers a partner account for profit sharing
func (s *Service) AddSplitReceiver(ctx context.Context, config *models.PaymentConfig, receiverAccount string, receiverName string, relationType string) error {
	if config.GatewayType == "wechat" {
		client, err := s.GetWechatClient(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		bm.Set("type", "PERSONAL_OPENID"). // Or MERCHANT_ID
							Set("account", receiverAccount).
							Set("name", receiverName).
							Set("relation_type", relationType) // e.g., PARTNER, SUPPLIER

		res, err := client.V3ProfitShareAddReceiver(ctx, bm)
		if err != nil {
			return err
		}

		if res.Code != wechat.Success {
			return fmt.Errorf("wechat add receiver error: %s", res.Error)
		}
	}
	// Alipay receivers are typically specified during the Settle/Pay call
	return nil
}

// ExecuteSplit performs the actual splitting of a successful transaction
func (s *Service) ExecuteSplit(ctx context.Context, config *models.PaymentConfig, transactionID string, splitDetails []map[string]interface{}) error {
	if config.GatewayType == "alipay" {
		client, err := s.GetAlipayClient(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_request_no", "S_"+transactionID).
			Set("trade_no", transactionID).
			Set("royalty_parameters", splitDetails)

		res, err := client.TradeOrderSettle(ctx, bm)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 {
			return fmt.Errorf("alipay settle error: %s", firstNonEmpty(res.ErrResponse.Message, fmt.Sprintf("status=%d", res.StatusCode)))
		}
		return nil
	} else {
		client, err := s.GetWechatClient(config)
		if err != nil {
			return err
		}
		bm := make(gopay.BodyMap)
		bm.Set("transaction_id", transactionID).
			Set("out_order_no", "S_"+transactionID).
			Set("receivers", splitDetails).
			Set("unfreeze_unsplit", true)

		res, err := client.V3ProfitShareOrder(ctx, bm)
		if err != nil {
			return err
		}

		if res.Code != wechat.Success {
			return fmt.Errorf("wechat split error: %s", res.Error)
		}
		return nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
