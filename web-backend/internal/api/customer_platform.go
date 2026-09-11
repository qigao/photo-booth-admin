package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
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
}

type wechatCodeExchangeResponse struct {
	ErrCode    *int   `json:"errcode"`
	OpenID     string `json:"openid"`
	SessionKey string `json:"session_key"`
}

func NewEnvCustomerAuthenticator() CustomerAuthenticator {
	return newCustomerAuthenticator(map[string]string{
		"FRAME_WECHAT_APP_ID":     os.Getenv("FRAME_WECHAT_APP_ID"),
		"FRAME_WECHAT_APP_SECRET": os.Getenv("FRAME_WECHAT_APP_SECRET"),
	}, &http.Client{}, wechatCodeExchangeURL)
}

func newCustomerAuthenticator(env map[string]string, client customerHTTPClient, wechatEndpoint string) *envCustomerAuthenticator {
	return &envCustomerAuthenticator{
		wechatAppID:     strings.TrimSpace(env["FRAME_WECHAT_APP_ID"]),
		wechatAppSecret: strings.TrimSpace(env["FRAME_WECHAT_APP_SECRET"]),
		client:          client,
		wechatEndpoint:  wechatEndpoint,
	}
}

func (a *envCustomerAuthenticator) Configured(provider string) bool {
	return provider == customeridentity.ProviderWechat && a.wechatAppID != "" && a.wechatAppSecret != ""
}

func (a *envCustomerAuthenticator) Exchange(ctx context.Context, provider, code string) (VerifiedCustomerIdentity, error) {
	if provider != customeridentity.ProviderWechat || !a.Configured(provider) || !validCustomerLoginCode(code) {
		return VerifiedCustomerIdentity{}, errors.New("customer platform login unavailable")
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
