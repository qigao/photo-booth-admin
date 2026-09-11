package payment

import (
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/go-pay/gopay"
	alipayv3 "github.com/go-pay/gopay/alipay/v3"
	"github.com/go-pay/gopay/paypal"
	"github.com/stretchr/testify/assert"
)

func TestBuildAlipayNativeBodyMapUsesGatewayNotifyURL(t *testing.T) {
	config := &models.PaymentConfig{NotifyURL: "https://platform.example.com/api/payments/webhook/alipay"}

	bm := buildAlipayNativeBodyMap(config, "payment-1", 12.3, "Print Order #1")

	assert.Equal(t, "payment-1", bm.GetString("out_trade_no"))
	assert.Equal(t, "12.30", bm.GetString("total_amount"))
	assert.Equal(t, "Print Order 1", bm.GetString("subject"))
	assert.Equal(t, "https://platform.example.com/api/payments/webhook/alipay", bm.GetString("notify_url"))
	assert.Empty(t, bm.Get("settle_info"))
}

func TestRewriteAlipayGatewayURLPreservesSignedQuery(t *testing.T) {
	got, err := rewriteAlipayGatewayURL(
		"https://openapi.alipay.com/gateway.do?app_id=app-1&sign=abc",
		"https://openapi-sandbox.dl.alipaydev.com/gateway.do",
	)
	assert.NoError(t, err)
	assert.Equal(t, "https://openapi-sandbox.dl.alipaydev.com/gateway.do?app_id=app-1&sign=abc", got)
}

func TestAlipayV3ProxyHostStripsLegacyGatewayPath(t *testing.T) {
	got, err := alipayV3ProxyHost("https://openapi-sandbox.dl.alipaydev.com/gateway.do")
	assert.NoError(t, err)
	assert.Equal(t, "https://openapi-sandbox.dl.alipaydev.com", got)
}

func TestNormalizeAlipaySubjectRemovesHash(t *testing.T) {
	assert.Equal(t, "Print Order 123", normalizeAlipaySubject(" Print Order #123 "))
	assert.Equal(t, "Print Order", normalizeAlipaySubject("#"))
}

func TestPaymentAmountMinorUnitsRoundsFloatingPointValues(t *testing.T) {
	assert.Equal(t, 29, paymentAmountMinorUnits(0.29))
	assert.Equal(t, 1230, paymentAmountMinorUnits(12.30))
}

func TestAlipayTradePrecreateErrorIncludesProviderDetails(t *testing.T) {
	err := alipayTradePrecreateError(&alipayv3.TradePrecreateRsp{
		StatusCode: 400,
		ErrResponse: alipayv3.ErrResponse{
			Code:    "40002",
			Message: "Invalid Arguments",
			Details: []*alipayv3.Detail{
				{Field: "total_amount", Issue: "INVALID_PARAMETER", Description: "amount is invalid"},
			},
		},
	})

	msg := err.Error()
	assert.True(t, strings.Contains(msg, "status=400"))
	assert.True(t, strings.Contains(msg, "code=40002"))
	assert.True(t, strings.Contains(msg, "message=Invalid Arguments"))
	assert.True(t, strings.Contains(msg, "field=total_amount"))
	assert.True(t, strings.Contains(msg, "issue=INVALID_PARAMETER"))
	assert.True(t, strings.Contains(msg, "description=amount is invalid"))
}

func TestGetAlipayClientRejectsKeypairMode(t *testing.T) {
	configData, err := (&models.AlipayConfig{CredentialMode: "keypair"}).ToJSON()
	assert.NoError(t, err)

	_, err = NewService().GetAlipayClient(&models.PaymentConfig{
		AppID:      "app-id",
		PrivateKey: "not-a-private-key",
		PublicKey:  "alipay-public-key",
		ConfigData: configData,
	})

	assert.ErrorContains(t, err, "alipay certificate mode is required")
}

func TestGetAlipayKeyPairClientRequiresPublicKey(t *testing.T) {
	configData, err := (&models.AlipayConfig{CredentialMode: "keypair"}).ToJSON()
	assert.NoError(t, err)

	_, err = NewService().GetAlipayKeyPairClient(&models.PaymentConfig{
		AppID:      "app-id",
		PrivateKey: "not-a-private-key",
		ConfigData: configData,
	})

	assert.ErrorContains(t, err, "alipay public_key is required")
}

func TestVerifyAlipayKeyPairSyncSignRejectsMissingSign(t *testing.T) {
	err := verifyAlipayKeyPairSyncSign(&models.PaymentConfig{PublicKey: "alipay-public-key"}, "sign-data", "")

	assert.ErrorContains(t, err, "synchronous response signature is missing")
}

func TestParsePayPalConfigUsesDefaultsAndAppIDFallback(t *testing.T) {
	configData, err := (&models.PayPalConfig{
		ClientSecret: "paypal-secret",
		WebhookID:    "WH-123",
	}).ToJSON()
	assert.NoError(t, err)

	pc, err := NewService().parsePayPalConfig(&models.PaymentConfig{
		AppID:      "client-from-app-id",
		ConfigData: configData,
	})

	assert.NoError(t, err)
	assert.Equal(t, "client-from-app-id", pc.ClientID)
	assert.Equal(t, "paypal-secret", pc.ClientSecret)
	assert.Equal(t, "USD", pc.Currency)
	assert.Equal(t, "CAPTURE", pc.Intent)
	assert.Equal(t, "PicImpact", pc.BrandName)
	assert.Equal(t, "en-US", pc.Locale)
}

func TestBuildPayPalOrderBodyMapIncludesCheckoutFields(t *testing.T) {
	config := &models.PaymentConfig{
		ReturnURL: "https://platform.example.com/payments/return",
	}
	pc := &models.PayPalConfig{
		Currency:   "USD",
		Intent:     "CAPTURE",
		BrandName:  "PicImpact",
		Locale:     "en-US",
		UserAction: "PAY_NOW",
		CancelURL:  "https://platform.example.com/payments/cancel",
	}

	bm := buildPayPalOrderBodyMap(config, pc, "payment-1", 12.3, "Photo Print Order")

	assert.Equal(t, "CAPTURE", bm.GetString("intent"))
	units, ok := bm.GetAny("purchase_units").([]*paypal.PurchaseUnit)
	if assert.True(t, ok) && assert.Len(t, units, 1) {
		assert.Equal(t, "payment-1", units[0].ReferenceId)
		assert.Equal(t, "payment-1", units[0].CustomId)
		assert.Equal(t, "payment-1", units[0].InvoiceId)
		assert.Equal(t, "USD", units[0].Amount.CurrencyCode)
		assert.Equal(t, "12.30", units[0].Amount.Value)
	}
	contextMap, ok := bm.GetAny("application_context").(gopay.BodyMap)
	assert.True(t, ok)
	assert.Equal(t, "PicImpact", contextMap.GetString("brand_name"))
	assert.Equal(t, "en-US", contextMap.GetString("locale"))
	assert.Equal(t, "PAY_NOW", contextMap.GetString("user_action"))
	assert.Equal(t, "https://platform.example.com/payments/return", contextMap.GetString("return_url"))
	assert.Equal(t, "https://platform.example.com/payments/cancel", contextMap.GetString("cancel_url"))
}

func TestStripPaypalExternalIDSeparatesOrderAndCapture(t *testing.T) {
	kind, id := stripPaypalExternalID("PAYPAL_ORDER:ORDER-1")
	assert.Equal(t, "order", kind)
	assert.Equal(t, "ORDER-1", id)

	kind, id = stripPaypalExternalID("PAYPAL_CAPTURE:CAPTURE-1")
	assert.Equal(t, "capture", kind)
	assert.Equal(t, "CAPTURE-1", id)
}
