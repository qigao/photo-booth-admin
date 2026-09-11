package api

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
)

const (
	wechatCodeExchangeURL = "https://api.weixin.qq.com/sns/jscode2session"
	maxCustomerAuthBody   = 65 * 1024
	customerAuthTimeout   = 5 * time.Second
)

var customerPlatformSubject = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

type customerHTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

type envCustomerAuthenticator struct {
	wechatAppID     string
	wechatAppSecret string
	client          customerHTTPClient
	wechatEndpoint  string
	alipayClient    *alipay.Client
	alipayAppID     string
}

type wechatCodeExchangeResponse struct {
	ErrCode    *int   `json:"errcode"`
	OpenID     string `json:"openid"`
	SessionKey string `json:"session_key"`
}

func NewEnvCustomerAuthenticator() CustomerAuthenticator {
	return newCustomerAuthenticator(map[string]string{
		"FRAME_WECHAT_APP_ID":      os.Getenv("FRAME_WECHAT_APP_ID"),
		"FRAME_WECHAT_APP_SECRET":  os.Getenv("FRAME_WECHAT_APP_SECRET"),
		"FRAME_ALIPAY_APP_ID":      os.Getenv("FRAME_ALIPAY_APP_ID"),
		"FRAME_ALIPAY_PRIVATE_KEY": os.Getenv("FRAME_ALIPAY_PRIVATE_KEY"),
		"FRAME_ALIPAY_PUBLIC_KEY":  os.Getenv("FRAME_ALIPAY_PUBLIC_KEY"),
		"FRAME_ALIPAY_PRODUCTION":  os.Getenv("FRAME_ALIPAY_PRODUCTION"),
	}, &http.Client{}, wechatCodeExchangeURL)
}

func newCustomerAuthenticator(env map[string]string, client customerHTTPClient, wechatEndpoint string) *envCustomerAuthenticator {
	authenticator := &envCustomerAuthenticator{
		wechatAppID:     strings.TrimSpace(env["FRAME_WECHAT_APP_ID"]),
		wechatAppSecret: strings.TrimSpace(env["FRAME_WECHAT_APP_SECRET"]),
		client:          client,
		wechatEndpoint:  wechatEndpoint,
	}
	authenticator.alipayAppID = strings.TrimSpace(env["FRAME_ALIPAY_APP_ID"])
	if authenticator.alipayAppID != "" {
		privateKey := normalizeCustomerPrivateKey(env["FRAME_ALIPAY_PRIVATE_KEY"])
		publicKey := normalizeCustomerPublicKey(env["FRAME_ALIPAY_PUBLIC_KEY"])
		if privateKey != "" && validCustomerRSAPublicKey(publicKey) {
			production := strings.EqualFold(strings.TrimSpace(env["FRAME_ALIPAY_PRODUCTION"]), "true")
			if alipayClient, err := alipay.NewClient(authenticator.alipayAppID, privateKey, production); err == nil {
				// The SDK verifies the signed response before exposing the user id.
				alipayClient.AutoVerifySign([]byte(publicKey))
				alipayClient.SetBodySize(1)
				authenticator.alipayClient = alipayClient
			}
		}
	}
	return authenticator
}

func (a *envCustomerAuthenticator) Configured(provider string) bool {
	switch provider {
	case customeridentity.ProviderWechat:
		return a.wechatAppID != "" && a.wechatAppSecret != ""
	case customeridentity.ProviderAlipay:
		return a.alipayClient != nil && a.alipayAppID != ""
	default:
		return false
	}
}

func (a *envCustomerAuthenticator) Exchange(ctx context.Context, provider, code string) (VerifiedCustomerIdentity, error) {
	if !a.Configured(provider) || !validCustomerLoginCode(code) {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	if provider == customeridentity.ProviderAlipay {
		requestContext, cancel := context.WithTimeout(ctx, customerAuthTimeout)
		defer cancel()
		body := make(gopay.BodyMap)
		body.Set("grant_type", "authorization_code").Set("code", code)
		response, err := a.alipayClient.SystemOauthToken(requestContext, body)
		if err != nil || response == nil || response.Response == nil || !customerPlatformSubject.MatchString(response.Response.UserId) {
			return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
		}
		return VerifiedCustomerIdentity{Provider: provider, AppID: a.alipayAppID, Subject: response.Response.UserId}, nil
	}

	requestContext, cancel := context.WithTimeout(ctx, customerAuthTimeout)
	defer cancel()
	exchangeURL, err := url.Parse(a.wechatEndpoint)
	if err != nil {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	query := exchangeURL.Query()
	query.Set("appid", a.wechatAppID)
	query.Set("secret", a.wechatAppSecret)
	query.Set("js_code", code)
	query.Set("grant_type", "authorization_code")
	exchangeURL.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, exchangeURL.String(), nil)
	if err != nil {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	response, err := a.client.Do(request)
	if err != nil {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxCustomerAuthBody+1))
	if err != nil || len(payload) > maxCustomerAuthBody {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	var result wechatCodeExchangeResponse
	if err := json.Unmarshal(payload, &result); err != nil || result.ErrCode != nil && *result.ErrCode != 0 || !customerPlatformSubject.MatchString(result.OpenID) {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
	}
	return VerifiedCustomerIdentity{Provider: provider, AppID: a.wechatAppID, Subject: result.OpenID}, nil
}

func validCustomerLoginCode(code string) bool {
	if len(code) == 0 || len(code) > 2048 {
		return false
	}
	for _, char := range code {
		if char < 0x21 || char > 0x7e {
			return false
		}
	}
	return true
}

func normalizeCustomerPublicKey(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, `\n`, "\n"))
	if strings.Contains(value, "-----BEGIN") {
		return value
	}
	if value == "" {
		return ""
	}
	return "-----BEGIN PUBLIC KEY-----\n" + value + "\n-----END PUBLIC KEY-----"
}

func normalizeCustomerPrivateKey(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, `\n`, "\n"))
	if block, _ := pem.Decode([]byte(value)); block != nil {
		return base64.StdEncoding.EncodeToString(block.Bytes)
	}
	return value
}

func validCustomerRSAPublicKey(value string) bool {
	block, _ := pem.Decode([]byte(value))
	if block == nil {
		return false
	}
	var publicKey any
	var err error
	switch block.Type {
	case "PUBLIC KEY":
		publicKey, err = x509.ParsePKIXPublicKey(block.Bytes)
	case "RSA PUBLIC KEY":
		publicKey, err = x509.ParsePKCS1PublicKey(block.Bytes)
	default:
		return false
	}
	if err != nil {
		return false
	}
	_, ok := publicKey.(*rsa.PublicKey)
	return ok
}
