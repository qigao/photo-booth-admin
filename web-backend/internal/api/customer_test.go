package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type fakeCustomerAuthenticator struct{}

func (fakeCustomerAuthenticator) Configured(provider string) bool {
	return provider == customeridentity.ProviderWechat
}

func (fakeCustomerAuthenticator) Exchange(_ context.Context, provider, code string) (VerifiedCustomerIdentity, error) {
	return VerifiedCustomerIdentity{Provider: provider, AppID: "test-app", Subject: "subject-" + code}, nil
}

func newCustomerAPIHandler(t *testing.T) *CustomerHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:customer-api-test?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}))
	return NewCustomerHandler(customeridentity.New(db, nil), fakeCustomerAuthenticator{})
}

func TestCustomerLoginSessionAndLogoutUseBearerContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newCustomerAPIHandler(t)
	r := gin.New()
	r.GET("/api/customer/config", handler.Config)
	r.POST("/api/customer/login", handler.Login)
	r.GET("/api/customer/me", handler.Authenticate(), handler.Me)
	r.POST("/api/customer/logout", handler.Authenticate(), handler.Logout)

	config := httptest.NewRecorder()
	r.ServeHTTP(config, httptest.NewRequest(http.MethodGet, "/api/customer/config", nil))
	require.Equal(t, http.StatusOK, config.Code)
	var configBody map[string]any
	require.NoError(t, json.Unmarshal(config.Body.Bytes(), &configBody))
	require.Equal(t, true, configBody["providers"].(map[string]any)[customeridentity.ProviderWechat])
	require.Equal(t, false, configBody["providers"].(map[string]any)[customeridentity.ProviderAlipay])

	login := httptest.NewRecorder()
	r.ServeHTTP(login, httptest.NewRequest(http.MethodPost, "/api/customer/login", jsonBody(`{"provider":"wechat","code":"one"}`)))
	require.Equal(t, http.StatusOK, login.Code)
	var loginBody struct {
		Token      string `json:"token"`
		CustomerID string `json:"customerId"`
	}
	require.NoError(t, json.Unmarshal(login.Body.Bytes(), &loginBody))
	require.Len(t, loginBody.Token, 43)
	require.NotEmpty(t, loginBody.CustomerID)

	me := httptest.NewRecorder()
	meRequest := httptest.NewRequest(http.MethodGet, "/api/customer/me", nil)
	meRequest.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(me, meRequest)
	require.Equal(t, http.StatusOK, me.Code)
	require.Contains(t, me.Body.String(), loginBody.CustomerID)

	logout := httptest.NewRecorder()
	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/customer/logout", jsonBody(`{}`))
	logoutRequest.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(logout, logoutRequest)
	require.Equal(t, http.StatusNoContent, logout.Code)

	afterLogout := httptest.NewRecorder()
	requestAfterLogout := httptest.NewRequest(http.MethodGet, "/api/customer/me", nil)
	requestAfterLogout.Header.Set("Authorization", "Bearer "+loginBody.Token)
	r.ServeHTTP(afterLogout, requestAfterLogout)
	require.Equal(t, http.StatusUnauthorized, afterLogout.Code)
}

func TestWechatCustomerAuthenticatorExchangesCodeWithoutReturningSessionKey(t *testing.T) {
	var received url.Values
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"openid":"openid-1","session_key":"do-not-forward"}`))
	}))
	defer provider.Close()

	auth := newCustomerAuthenticator(map[string]string{
		"FRAME_WECHAT_APP_ID":     "mini-app",
		"FRAME_WECHAT_APP_SECRET": "server-secret",
	}, provider.Client(), provider.URL)
	require.True(t, auth.Configured("wechat"))

	identity, err := auth.Exchange(context.Background(), "wechat", "login-code")
	require.NoError(t, err)
	require.Equal(t, VerifiedCustomerIdentity{Provider: "wechat", AppID: "mini-app", Subject: "openid-1"}, identity)
	require.Equal(t, "mini-app", received.Get("appid"))
	require.Equal(t, "server-secret", received.Get("secret"))
	require.Equal(t, "login-code", received.Get("js_code"))
	require.NotEqual(t, "do-not-forward", identity.Subject)
}

func TestCustomerLoginRejectsTrailingJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := newCustomerAPIHandler(t)
	r := gin.New()
	r.POST("/api/customer/login", handler.Login)

	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/customer/login", jsonBody(`{"provider":"wechat","code":"one"}{}`)))
	require.Equal(t, http.StatusUnprocessableEntity, response.Code)
}

func jsonBody(value string) *strings.Reader { return strings.NewReader(value) }
