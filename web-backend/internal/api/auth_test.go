package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

func setupAuthTestRouter(t *testing.T) (*gin.Engine, *gorm.DB) {
	t.Helper()
	t.Setenv("JWT_SECRET", "test-secret")
	startFlowieMock(t)
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.SystemConfig{}, &models.Tenant{}, &models.User{}, &models.OpenIDAccount{}, &models.MQTTPrincipal{}, &models.StoragePrincipal{}, &models.Station{}, &models.PrinterDevice{}, &models.PrintOrder{}, &models.Payment{})

	// Create a default tenant
	db.Create(&models.Tenant{
		ID: "def-tenant", Slug: "default", Name: "Default",
		RegionID: "beijing", GroupID: "great-wall",
	})

	return r, db
}

func TestRegister(t *testing.T) {
	r, _ := setupAuthTestRouter(t)
	r.POST("/api/auth/register", Register)

	reqBody := map[string]string{
		"email":    "walkin@test.com",
		"password": "password123",
	}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", "/api/auth/register", bytes.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "Self-registration is disabled. Accounts must be created by an administrator.", resp["error"])
}

func TestBrowserFormLogoutRedirectsAndClearsCookie(t *testing.T) {
	r, _ := setupAuthTestRouter(t)
	r.POST("/api/auth/logout", Logout)
	req, _ := http.NewRequest(http.MethodPost, "/api/auth/logout", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusSeeOther, w.Code)
	assert.Equal(t, "/login", w.Header().Get("Location"))
	cookies := w.Result().Cookies()
	if assert.NotEmpty(t, cookies) {
		assert.Equal(t, middleware.AuthCookieName, cookies[0].Name)
		assert.Equal(t, -1, cookies[0].MaxAge)
		assert.True(t, cookies[0].HttpOnly)
	}
}

func TestLogin(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/login", Login)
	r.GET("/api/auth/me", AuthMiddleware(), GetCurrentUser)
	t.Setenv("PUBLIC_BASE_DOMAIN", "my-photo.xyz")

	// Create user
	pw := "secret123"
	hashed, _ := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	hashedStr := string(hashed)
	db.Create(&models.User{
		ID:                     "login-user",
		Email:                  "login@my-photo.xyz",
		PasswordHash:           &hashedStr,
		PasswordChangeRequired: true,
		TenantID:               "def-tenant",
	})

	t.Run("Successful Login", func(t *testing.T) {
		reqBody := map[string]string{
			"username":    "login",
			"password":    pw,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp map[string]interface{}
		json.Unmarshal(w.Body.Bytes(), &resp)
		assert.NotNil(t, resp["token"])
		user, _ := resp["user"].(map[string]any)
		assert.Equal(t, true, user["password_change_required"])
		assert.Equal(t, "def-tenant", user["operator_id"])
		assert.NotEmpty(t, w.Result().Cookies())
		assert.Equal(t, middleware.AuthCookieName, w.Result().Cookies()[0].Name)
	})

	t.Run("Browser form login redirects with a secure auth cookie", func(t *testing.T) {
		form := url.Values{
			"username":      {"login"},
			"password":      {pw},
			"operator_slug": {"default"},
			"return_to":     {"/bookings/order-1?scope=mine"},
		}
		req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "text/html")
		req.Header.Set("X-Forwarded-Proto", "https")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Equal(t, "/bookings/order-1?scope=mine", w.Header().Get("Location"))
		cookies := w.Result().Cookies()
		if assert.NotEmpty(t, cookies) {
			assert.Equal(t, middleware.AuthCookieName, cookies[0].Name)
			assert.True(t, cookies[0].HttpOnly)
			assert.True(t, cookies[0].Secure)
			assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)

			meReq, _ := http.NewRequest(http.MethodGet, "/api/auth/me", nil)
			meReq.AddCookie(cookies[0])
			me := httptest.NewRecorder()
			r.ServeHTTP(me, meReq)
			assert.Equal(t, http.StatusOK, me.Code)
		}
	})

	t.Run("Browser form login redirects invalid credentials back to sign in", func(t *testing.T) {
		form := url.Values{
			"username":      {"login"},
			"password":      {"wrong-password"},
			"operator_slug": {"default"},
			"return_to":     {"/bookings/order-1?scope=mine"},
		}
		req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Equal(t, "/login?login_error=invalid_credentials&return_to=%2Fbookings%2Forder-1%3Fscope%3Dmine", w.Header().Get("Location"))
		assert.Empty(t, w.Result().Cookies())
	})

	t.Run("Browser form login rejects an external return destination", func(t *testing.T) {
		form := url.Values{
			"username":      {"login"},
			"password":      {pw},
			"operator_slug": {"default"},
			"return_to":     {"https://evil.example/collect"},
		}
		req, _ := http.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusSeeOther, w.Code)
		assert.Equal(t, "/", w.Header().Get("Location"))
	})

	t.Run("Operator slug is accepted as the public scope name", func(t *testing.T) {
		reqBody := map[string]string{
			"username":      "login",
			"password":      pw,
			"operator_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("Legacy API may use the email-shaped compatibility identifier", func(t *testing.T) {
		reqBody := map[string]string{
			"email":       "login",
			"password":    pw,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("Versioned API rejects email-only login", func(t *testing.T) {
		versioned := gin.New()
		versioned.POST("/api/v1/auth/login", func(c *gin.Context) {
			c.Set(versionedAPIContextKey, true)
			Login(c)
		})
		reqBody := map[string]string{
			"email":       "login",
			"password":    pw,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		versioned.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("Failed Login - Wrong Password", func(t *testing.T) {
		reqBody := map[string]string{
			"username":    "login",
			"password":    "wrongpassword",
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("Tenant path login accepts username without email domain", func(t *testing.T) {
		assert.NoError(t, db.Create(&models.Tenant{
			ID: "dev-tenant", Slug: "dev", Name: "Dev Tenant",
			RegionID: "beijing", GroupID: "dev",
		}).Error)
		localPassword := "local-secret"
		hashedLocalPassword, _ := bcrypt.GenerateFromPassword([]byte(localPassword), bcrypt.DefaultCost)
		hashedLocalPasswordStr := string(hashedLocalPassword)
		assert.NoError(t, db.Create(&models.User{
			ID:           "local-login-user",
			Email:        "operator@my-photo.xyz",
			PasswordHash: &hashedLocalPasswordStr,
			TenantID:     "dev-tenant",
			Role:         "admin",
		}).Error)

		reqBody := map[string]string{
			"username":    "operator",
			"password":    localPassword,
			"tenant_slug": "dev",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp map[string]any
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		user, _ := resp["user"].(map[string]any)
		assert.Equal(t, "operator@my-photo.xyz", user["email"])
		assert.Equal(t, "operator", user["username"])
		assert.Equal(t, "dev-tenant", user["tenant_id"])
	})

	t.Run("Admin login does not provision MQTT credentials when Flowie is unavailable", func(t *testing.T) {
		adminPassword := "admin-secret"
		hashedAdminPassword, _ := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		hashedAdminPasswordStr := string(hashedAdminPassword)
		assert.NoError(t, db.Create(&models.User{
			ID:           "admin-login-user",
			Email:        "admin-login@my-photo.xyz",
			PasswordHash: &hashedAdminPasswordStr,
			TenantID:     "def-tenant",
			Role:         "admin",
		}).Error)
		t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

		reqBody := map[string]string{
			"username":    "admin-login",
			"password":    adminPassword,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp map[string]any
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		user, _ := resp["user"].(map[string]any)
		assert.NotNil(t, resp["token"])
		assert.NotContains(t, user, "mqtt")

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "admin-login-user").
			Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})

	t.Run("Admin login returns sanitized own MQTT metadata", func(t *testing.T) {
		adminPassword := "admin-secret-2"
		hashedAdminPassword, _ := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		hashedAdminPasswordStr := string(hashedAdminPassword)
		assert.NoError(t, db.Create(&models.User{
			ID:           "admin-login-user-with-mqtt",
			Email:        "admin-login-mqtt@my-photo.xyz",
			PasswordHash: &hashedAdminPasswordStr,
			TenantID:     "def-tenant",
			Role:         "admin",
		}).Error)
		principal := models.MQTTPrincipal{
			ID:         "mqtt-admin-login-user",
			TenantID:   "def-tenant",
			OwnerType:  models.MQTTPrincipalOwnerUser,
			OwnerID:    "admin-login-user-with-mqtt",
			Username:   "tenant-def-tenant-tenant-admin-admin-login-user-with-mqtt",
			Password:   "admin-mqtt-secret",
			Enabled:    true,
			SyncStatus: models.MQTTPrincipalSyncSynced,
		}
		assert.NoError(t, db.Create(&principal).Error)
		assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), db, &principal))
		t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

		reqBody := map[string]string{
			"username":    "admin-login-mqtt",
			"password":    adminPassword,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp map[string]any
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		user, _ := resp["user"].(map[string]any)
		mqtt, _ := user["mqtt"].(map[string]any)
		assert.Empty(t, mqtt["username"])
		assert.Empty(t, mqtt["password"])
		assert.NotContains(t, w.Body.String(), "admin-mqtt-secret")
	})

	t.Run("Admin login does not resync an existing pending principal", func(t *testing.T) {
		adminPassword := "admin-secret-3"
		hashedAdminPassword, _ := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		hashedAdminPasswordStr := string(hashedAdminPassword)
		assert.NoError(t, db.Create(&models.User{
			ID:           "admin-login-user-drifted-mqtt",
			Email:        "admin-login-drifted@my-photo.xyz",
			PasswordHash: &hashedAdminPasswordStr,
			TenantID:     "def-tenant",
			Role:         "admin",
		}).Error)
		assert.NoError(t, db.Create(&models.MQTTPrincipal{
			ID:         "mqtt-admin-login-drifted",
			TenantID:   "def-tenant",
			OwnerType:  models.MQTTPrincipalOwnerUser,
			OwnerID:    "admin-login-user-drifted-mqtt",
			Username:   "tenant-def-tenant-tenant-admin-admin-login-user-drifted-mqtt",
			Password:   "drifted-admin-mqtt-secret",
			Enabled:    true,
			SyncStatus: models.MQTTPrincipalSyncPending,
		}).Error)
		t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

		reqBody := map[string]string{
			"username":    "admin-login-drifted",
			"password":    adminPassword,
			"tenant_slug": "default",
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var principal models.MQTTPrincipal
		err := db.First(&principal, "id = ?", "mqtt-admin-login-drifted").Error
		assert.NoError(t, err)
		assert.Equal(t, models.MQTTPrincipalSyncPending, principal.SyncStatus)
		assert.NotContains(t, w.Body.String(), "drifted-admin-mqtt-secret")
	})

	t.Run("Tenant user without tenant context is rejected", func(t *testing.T) {
		reqBody := map[string]string{
			"username": "login",
			"password": pw,
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})

	t.Run("Super admin can login without tenant context using bare username", func(t *testing.T) {
		rootPassword := "root-secret"
		hashedRootPassword, _ := bcrypt.GenerateFromPassword([]byte(rootPassword), bcrypt.DefaultCost)
		hashedRootPasswordStr := string(hashedRootPassword)
		assert.NoError(t, db.Create(&models.User{
			ID:           "root-login-user",
			Email:        "root",
			PasswordHash: &hashedRootPasswordStr,
			TenantID:     "def-tenant",
			Role:         "super_admin",
		}).Error)
		assert.NoError(t, db.Create(&models.MQTTPrincipal{
			ID:         "legacy-root-principal",
			TenantID:   "def-tenant",
			OwnerType:  models.MQTTPrincipalOwnerUser,
			OwnerID:    "root-login-user",
			Username:   "legacy-root",
			Password:   "legacy-secret-2026",
			Enabled:    true,
			SyncStatus: models.MQTTPrincipalSyncPending,
		}).Error)

		reqBody := map[string]string{
			"username": "root",
			"password": rootPassword,
		}
		body, _ := json.Marshal(reqBody)
		req, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.NotContains(t, w.Body.String(), "legacy-root")
		assert.NotContains(t, w.Body.String(), "legacy-secret")
	})
}

func TestPaymentAccessLoginRejectsBarePaymentID(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/payment-access", PaymentAccessLogin)

	assert.NoError(t, db.Create(&models.User{
		ID:       "pay-user-1",
		Email:    "pay-user@example.com",
		TenantID: "def-tenant",
		Role:     "user",
	}).Error)
	assert.NoError(t, db.Create(&models.PrintOrder{
		ID:       "pay-order-1",
		UserID:   "pay-user-1",
		TenantID: "def-tenant",
		Status:   "paid",
	}).Error)
	assert.NoError(t, db.Create(&models.Payment{
		ID:       "pay-payment-1",
		OrderID:  "pay-order-1",
		TenantID: "def-tenant",
		Provider: "wechat",
		Status:   "success",
		Amount:   25,
	}).Error)

	reqBody := map[string]string{"payment_id": "pay-payment-1"}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", "/api/auth/payment-access", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, w.Result().Cookies())
}

func TestPaymentAccessLoginRejectsBareAccount(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/payment-access", PaymentAccessLogin)

	assert.NoError(t, db.Create(&models.User{
		ID:       "openid-user-1",
		Email:    "openid-user@example.com",
		TenantID: "def-tenant",
		Role:     "user",
	}).Error)
	assert.NoError(t, db.Create(&models.OpenIDAccount{
		ID:       "openid-account-1",
		UserID:   "openid-user-1",
		Subject:  "wx-openid-001",
		Issuer:   "wechat",
		TenantID: "def-tenant",
	}).Error)

	reqBody := map[string]string{"provider": "wechat", "account": "wx-openid-001", "tenant_id": "def-tenant"}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", "/api/auth/payment-access", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, w.Result().Cookies())
}

func TestPaymentAccessLoginRejectsAccountWithoutTenantID(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/payment-access", PaymentAccessLogin)

	assert.NoError(t, db.Create(&models.User{
		ID:       "openid-user-2",
		Email:    "openid-user-2@example.com",
		TenantID: "def-tenant",
		Role:     "user",
	}).Error)
	assert.NoError(t, db.Create(&models.OpenIDAccount{
		ID:       "openid-account-2",
		UserID:   "openid-user-2",
		Subject:  "wx-openid-002",
		Issuer:   "wechat",
		TenantID: "def-tenant",
	}).Error)

	reqBody := map[string]string{"provider": "wechat", "account": "wx-openid-002"}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", "/api/auth/payment-access", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, w.Result().Cookies())
}

func TestAuthMiddlewareAcceptsCookieToken(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/me", middleware.AuthMiddleware(), GetCurrentUser)

	assert.NoError(t, db.Create(&models.User{
		ID:       "cookie-user-1",
		Email:    "cookie-user@example.com",
		TenantID: "def-tenant",
		Role:     "user",
	}).Error)
	token, err := middleware.GenerateToken("cookie-user-1", "cookie-user@example.com", "def-tenant", "user")
	assert.NoError(t, err)

	req, _ := http.NewRequest("GET", "/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "cookie-user@example.com", resp["email"])
	assert.Equal(t, "cookie-user", resp["username"])
}

func TestAuthMiddlewareRechecksCurrentRoleAfterJWTIssuance(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/admin-only", middleware.AuthMiddleware(), middleware.AdminOnly(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	assert.NoError(t, db.Create(&models.User{
		ID:       "role-refresh-user",
		Email:    "role-refresh-user@example.com",
		TenantID: "def-tenant",
		Role:     "admin",
	}).Error)
	token, err := middleware.GenerateToken("role-refresh-user", "role-refresh-user@example.com", "def-tenant", "admin")
	assert.NoError(t, err)

	request := func() *httptest.ResponseRecorder {
		req, reqErr := http.NewRequest(http.MethodGet, "/api/admin-only", nil)
		assert.NoError(t, reqErr)
		req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		return response
	}

	assert.Equal(t, http.StatusOK, request().Code)
	assert.NoError(t, db.Model(&models.User{}).Where("id = ?", "role-refresh-user").Update("role", "user").Error)
	response := request()
	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, `{"error":"Access denied: insufficient permissions"}`, response.Body.String())
}

func TestGetCurrentUserRejectsStaleCookieSession(t *testing.T) {
	r, _ := setupAuthTestRouter(t)
	r.GET("/api/auth/me", middleware.AuthMiddleware(), GetCurrentUser)

	token, err := middleware.GenerateToken("deleted-user", "deleted@example.com", "def-tenant", "user")
	assert.NoError(t, err)

	req, _ := http.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: token})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "Session is no longer valid", resp["error"])

	responseCookies := w.Result().Cookies()
	assert.Len(t, responseCookies, 1)
	assert.Equal(t, middleware.AuthCookieName, responseCookies[0].Name)
	assert.Less(t, responseCookies[0].MaxAge, 0)
}

func TestGetCurrentUserMQTTCredentials(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/mqtt-credentials", middleware.AuthMiddleware(), GetCurrentUserMQTTCredentials)

	assert.NoError(t, db.Create(&models.User{
		ID:       "mqtt-user-1",
		Email:    "mqtt-user@example.com",
		TenantID: "def-tenant",
		Role:     "admin",
	}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-current-user",
		TenantID:   "def-tenant",
		OwnerType:  models.MQTTPrincipalOwnerUser,
		OwnerID:    "mqtt-user-1",
		Username:   "tenant-def-tenant-tenant-admin-mqtt-user-1",
		Password:   "current-user-mqtt-secret",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, db.Create(&principal).Error)
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

	token, err := middleware.GenerateToken("mqtt-user-1", "mqtt-user@example.com", "def-tenant", "admin")
	assert.NoError(t, err)

	req, _ := http.NewRequest(http.MethodGet, "/api/auth/mqtt-credentials", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		MQTT mqttCredentialResponse `json:"mqtt"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "tenant-def-tenant-tenant-admin-mqtt-user-1", resp.MQTT.Username)
	assert.Equal(t, "mqtt-current-user", resp.MQTT.ClientID)
	assert.Equal(t, principal.Password, resp.MQTT.Token)

	t.Run("tenant user without existing principal is not provisioned", func(t *testing.T) {
		assert.NoError(t, db.Create(&models.User{
			ID:       "mqtt-user-2",
			Email:    "mqtt-user-2@example.com",
			TenantID: "def-tenant",
			Role:     "user",
		}).Error)

		token, err := middleware.GenerateToken("mqtt-user-2", "mqtt-user-2@example.com", "def-tenant", "user")
		assert.NoError(t, err)

		req, _ := http.NewRequest(http.MethodGet, "/api/auth/mqtt-credentials", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "mqtt-user-2").
			Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})

	t.Run("tenant user with pending principal must wait for administrator sync", func(t *testing.T) {
		assert.NoError(t, db.Create(&models.User{
			ID:       "mqtt-user-pending",
			Email:    "mqtt-user-pending@example.com",
			TenantID: "def-tenant",
			Role:     "admin",
		}).Error)
		assert.NoError(t, db.Create(&models.MQTTPrincipal{
			ID:         "mqtt-current-user-pending",
			TenantID:   "def-tenant",
			OwnerType:  models.MQTTPrincipalOwnerUser,
			OwnerID:    "mqtt-user-pending",
			Username:   "tenant-def-tenant-tenant-admin-mqtt-user-pending",
			Password:   "pending-user-mqtt-secret",
			Enabled:    true,
			SyncStatus: models.MQTTPrincipalSyncPending,
		}).Error)

		token, err := middleware.GenerateToken("mqtt-user-pending", "mqtt-user-pending@example.com", "def-tenant", "admin")
		assert.NoError(t, err)
		req, _ := http.NewRequest(http.MethodGet, "/api/auth/mqtt-credentials", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "administrator")

		var stored models.MQTTPrincipal
		assert.NoError(t, db.First(&stored, "id = ?", "mqtt-current-user-pending").Error)
		assert.Equal(t, models.MQTTPrincipalSyncPending, stored.SyncStatus)
		assert.Nil(t, stored.LastSyncError)
	})

	t.Run("super admin cannot read an mqtt principal", func(t *testing.T) {
		assert.NoError(t, db.Create(&models.User{
			ID:       "mqtt-root-user",
			Email:    "root@example.com",
			TenantID: "def-tenant",
			Role:     "super_admin",
		}).Error)
		principal := models.MQTTPrincipal{
			ID:        "mqtt-root-principal",
			TenantID:  "def-tenant",
			OwnerType: models.MQTTPrincipalOwnerUser,
			OwnerID:   "mqtt-root-user",
			Username:  "root-mqtt",
			Password:  "root-mqtt-secret",
			Enabled:   true,
		}
		assert.NoError(t, db.Create(&principal).Error)

		token, err := middleware.GenerateToken("mqtt-root-user", "root@example.com", "def-tenant", "super_admin")
		assert.NoError(t, err)

		req, _ := http.NewRequest(http.MethodGet, "/api/auth/mqtt-credentials", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)
		assert.NotContains(t, w.Body.String(), "root-mqtt")
		assert.NotContains(t, w.Body.String(), "root-mqtt-secret")
	})
}

func TestGetCurrentUser(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/me", func(c *gin.Context) {
		c.Set("user_id", "test-user-id")
		GetCurrentUser(c)
	})

	database.DB.Create(&models.User{ID: "test-user-id", Email: "me@test.com", TenantID: "def-tenant", Role: "user"})

	req, _ := http.NewRequest("GET", "/api/auth/me", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]interface{}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "me@test.com", resp["email"])
	assert.Equal(t, "me", resp["username"])
	assert.NotContains(t, resp, "mqtt")

	var principalCount int64
	assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
		Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "test-user-id").
		Count(&principalCount).Error)
	assert.Zero(t, principalCount)
}

func TestGetUserMQTTTokenReturnsOnlyTokenForAuthorizedAdmin(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/users/:id/mqtt-credentials", func(c *gin.Context) {
		c.Set("user_id", "root-user")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "def-tenant")
		GetUserMQTTToken(c)
	})

	assert.NoError(t, db.Create(&models.User{
		ID:       "managed-admin",
		Email:    "managed-admin@example.com",
		TenantID: "def-tenant",
		Role:     "admin",
	}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-managed-admin",
		TenantID:   "def-tenant",
		OwnerType:  models.MQTTPrincipalOwnerUser,
		OwnerID:    "managed-admin",
		Username:   "tenant-def-tenant-tenant-admin-managed-admin",
		Password:   "managed-admin-mqtt-token",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, db.Create(&principal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), db, &principal))

	req, _ := http.NewRequest(http.MethodGet, "/api/auth/users/managed-admin/mqtt-credentials", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var response struct {
		MQTT map[string]string `json:"mqtt"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, map[string]string{"token": principal.Password}, response.MQTT)
	assert.NotContains(t, w.Body.String(), principal.Username)
	assert.NotContains(t, w.Body.String(), "client_id")
}

func TestGetUserMQTTTokenDoesNotProvisionForTenantAdmin(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/users/:id/mqtt-credentials", func(c *gin.Context) {
		c.Set("user_id", "tenant-admin")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "def-tenant")
		GetUserMQTTToken(c)
	})

	assert.NoError(t, db.Create(&models.User{
		ID: "managed-store", Email: "managed-store@example.com", TenantID: "def-tenant", Role: "printer_store",
	}).Error)
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

	req, _ := http.NewRequest(http.MethodGet, "/api/auth/users/managed-store/mqtt-credentials", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
	var principalCount int64
	assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
		Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "managed-store").
		Count(&principalCount).Error)
	assert.Zero(t, principalCount)
}

func TestListUsers(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/users", func(c *gin.Context) {
		role := c.Query("role")
		if role == "admin" {
			c.Set("user_id", "admin-id")
		} else {
			c.Set("user_id", "user-id")
		}
		c.Set("user_role", role)
		c.Set("tenant_id", "def-tenant")
		ListUsers(c)
	})

	db.Create(&models.User{ID: "admin-id", Email: "admin@test.com", Role: "admin", TenantID: "def-tenant"})
	db.Create(&models.User{ID: "user-id", Email: "user@test.com", Role: "user", TenantID: "def-tenant"})
	db.Create(&models.User{ID: "store-id", Email: "store@test.com", Role: "printer_store", TenantID: "def-tenant"})
	db.Create(&models.User{ID: "store-id-2", Email: "store2@test.com", Role: "printer_store", TenantID: "def-tenant"})
	storePrincipal := models.MQTTPrincipal{
		ID:         "mqtt-store-id",
		TenantID:   "def-tenant",
		OwnerType:  models.MQTTPrincipalOwnerUser,
		OwnerID:    "store-id",
		Username:   "tenant-def-tenant-store-store-id",
		Password:   "store-mqtt-secret",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, db.Create(&storePrincipal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), db, &storePrincipal))

	t.Run("Admin only sees printer store accounts", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/auth/users?role=admin&page=2&page_size=1", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Users    []models.User `json:"users"`
			Total    int64         `json:"total"`
			Page     int           `json:"page"`
			PageSize int           `json:"page_size"`
			Pages    int           `json:"pages"`
		}
		json.Unmarshal(w.Body.Bytes(), &resp)
		assert.Len(t, resp.Users, 1)
		assert.EqualValues(t, 2, resp.Total)
		assert.Equal(t, 2, resp.Page)
		assert.Equal(t, 1, resp.PageSize)
		assert.Equal(t, 2, resp.Pages)
		for _, listedUser := range resp.Users {
			assert.Equal(t, "printer_store", listedUser.Role)
			if assert.NotNil(t, listedUser.MQTT) {
				assert.Empty(t, listedUser.MQTT.Username)
				assert.Empty(t, listedUser.MQTT.Password)
				assert.Equal(t, models.MQTTPrincipalSyncSynced, listedUser.MQTT.SyncStatus)
			}
		}
	})

	t.Run("Regular user cannot list users", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/auth/users?role=user", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Admin list does not fail when stored MQTT sync status is error", func(t *testing.T) {
		syncErr := "flowie timeout"
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("id = ?", "mqtt-store-id").
			Updates(map[string]any{
				"sync_status":     models.MQTTPrincipalSyncError,
				"last_sync_error": &syncErr,
			}).Error)

		req, _ := http.NewRequest("GET", "/api/auth/users?role=admin", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Users []models.User `json:"users"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		if assert.NotEmpty(t, resp.Users) {
			for _, listedUser := range resp.Users {
				if listedUser.ID == "store-id" && assert.NotNil(t, listedUser.MQTT) {
					assert.Equal(t, models.MQTTPrincipalSyncError, listedUser.MQTT.SyncStatus)
					assert.NotNil(t, listedUser.MQTT.LastSyncError)
					return
				}
			}
			t.Fatal("store-id was not returned")
		}
	})
}

func TestAuthUserResponseClearsOperatorScopeForPlatformAdministrator(t *testing.T) {
	response := authUserResponse(models.User{ID: "root", Email: "root", Role: "super_admin", TenantID: "stale-platform-tenant"})

	assert.Empty(t, response["tenant_id"])
	assert.Empty(t, response["operator_id"])
}

func TestListUsersForTargetTenantExcludesSuperAdminAndDeletedUsers(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/users", func(c *gin.Context) {
		c.Set("user_id", "root-user")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "def-tenant")
		ListUsers(c)
	})

	assert.NoError(t, db.Create(&models.Tenant{ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root", Role: "super_admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "target-admin", Email: "target@my-photo.xyz", Role: "admin", TenantID: "tenant-b"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "target-root", Email: "target-root", Role: "super_admin", TenantID: "tenant-b"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "target-deleted", Email: "deleted@my-photo.xyz", Role: "admin", TenantID: "tenant-b"}).Error)
	assert.NoError(t, db.Delete(&models.User{}, "id = ?", "target-deleted").Error)

	req, _ := http.NewRequest(http.MethodGet, "/api/auth/users?target_tenant_id=tenant-b&role=admin", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Users []models.User `json:"users"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Users, 1) {
		assert.Equal(t, "target-admin", resp.Users[0].ID)
	}
}

func TestListAllUsersRequiresSuperAdmin(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.GET("/api/auth/all-users", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		ListAllUsers(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-accountant", Email: "tenant-accountant@test.com", Role: "accountant", TenantID: "def-tenant"}).Error)

	t.Run("super admin can list all users", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/auth/all-users?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant&page=2&page_size=1", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Users    []map[string]any `json:"users"`
			Total    int64            `json:"total"`
			Page     int              `json:"page"`
			PageSize int              `json:"page_size"`
			Pages    int              `json:"pages"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Len(t, resp.Users, 1)
		assert.EqualValues(t, 2, resp.Total)
		assert.Equal(t, 2, resp.Page)
		assert.Equal(t, 1, resp.PageSize)
		assert.Equal(t, 2, resp.Pages)
	})

	t.Run("tenant admin is rejected", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/auth/all-users?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestManagedUserEndpointsRejectNonAdminActors(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/users", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		CreateUser(c)
	})
	r.PATCH("/api/auth/users/:id", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		UpdateUser(c)
	})
	r.DELETE("/api/auth/users/:id", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		DeleteUser(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "printer-store", Email: "printer@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "acct-user", Email: "acct@test.com", Role: "accountant", TenantID: "def-tenant"}).Error)

	req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=acct-user&actor_role=accountant&tenant_id=def-tenant", bytes.NewBufferString(`{"email":"nope@test.com","password":"password123","role":"printer_store"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	req, _ = http.NewRequest("PATCH", "/api/auth/users/printer-store?actor_id=acct-user&actor_role=accountant&tenant_id=def-tenant", bytes.NewBufferString(`{"email":"mutated@test.com"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	req, _ = http.NewRequest("DELETE", "/api/auth/users/printer-store?actor_id=acct-user&actor_role=accountant&tenant_id=def-tenant", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestDeleteUserRejectsSelfDeletion(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.DELETE("/api/auth/users/:id", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		DeleteUser(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)

	req, _ := http.NewRequest("DELETE", "/api/auth/users/tenant-admin?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdateUserRole(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/users/:id/role", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		UpdateUserRole(c)
	})

	assert.NoError(t, db.Create(&models.Tenant{ID: "other-tenant", Slug: "other-tenant", Name: "Other Tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-store", Email: "tenant-store@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-user", Email: "tenant-user@test.com", Role: "user", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "other-tenant-user", Email: "other-tenant-user@test.com", Role: "user", TenantID: "other-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)

	t.Run("Tenant admin can keep printer store role unchanged", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"printer_store"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/tenant-store/role?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var user models.User
		assert.NoError(t, db.First(&user, "id = ?", "tenant-store").Error)
		assert.Equal(t, "printer_store", user.Role)
		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "tenant-store").
			Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})

	t.Run("Tenant admin cannot promote printer store to accountant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"accountant"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/tenant-store/role?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Tenant admin cannot promote end user to printer store", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"printer_store"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/tenant-user/role?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Tenant admin cannot update user in another tenant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"printer_store"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/other-tenant-user/role?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Tenant admin cannot manage super admin", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"admin"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/root-user/role?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Super admin can promote end user without implicit MQTT synchronization", func(t *testing.T) {
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-role-update")
		reqBody := bytes.NewBufferString(`{"role":"admin"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/tenant-user/role?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var updated models.User
		assert.NoError(t, db.First(&updated, "id = ?", "tenant-user").Error)
		assert.Equal(t, "admin", updated.Role)

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, updated.ID).
			Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})
}

func TestUpdateUserRoleRevokesAndReissuesExistingMQTTPrincipal(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/users/:id/role", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		UpdateUserRole(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "role-root", Email: "role-root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)
	target := models.User{ID: "role-target", Email: "role-target@test.com", Role: "printer_store", TenantID: "def-tenant"}
	assert.NoError(t, db.Create(&target).Error)
	_, err := syncManagedUserPrincipals(context.Background(), &target)
	assert.NoError(t, err)

	var before models.MQTTPrincipal
	assert.NoError(t, db.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, target.ID).First(&before).Error)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, before.SyncStatus)

	req := httptest.NewRequest(http.MethodPatch, "/api/auth/users/role-target/role?actor_id=role-root&actor_role=super_admin&tenant_id=def-tenant", strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var updated models.User
	assert.NoError(t, db.First(&updated, "id = ?", target.ID).Error)
	assert.Equal(t, "admin", updated.Role)

	var after models.MQTTPrincipal
	assert.NoError(t, db.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, target.ID).First(&after).Error)
	assert.NotEqual(t, before.ID, after.ID, "role changes must not reuse the old remotely-authorized principal")
	assert.Equal(t, models.MQTTPrincipalSyncSynced, after.SyncStatus)
}

func TestUpdateUserRoleRefusesWhenExistingMQTTPrincipalCannotBeRevoked(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/users/:id/role", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		UpdateUserRole(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "blocked-root", Email: "blocked-root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)
	target := models.User{ID: "blocked-target", Email: "blocked-target@test.com", Role: "printer_store", TenantID: "def-tenant"}
	assert.NoError(t, db.Create(&target).Error)
	_, err := syncManagedUserPrincipals(context.Background(), &target)
	assert.NoError(t, err)
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "wrong-management-password")

	req := httptest.NewRequest(http.MethodPatch, "/api/auth/users/blocked-target/role?actor_id=blocked-root&actor_role=super_admin&tenant_id=def-tenant", strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadGateway, w.Code)
	var unchanged models.User
	assert.NoError(t, db.First(&unchanged, "id = ?", target.ID).Error)
	assert.Equal(t, "printer_store", unchanged.Role, "role mutation must wait for remote principal revocation")
	var principal models.MQTTPrincipal
	assert.NoError(t, db.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, target.ID).First(&principal).Error)
	assert.Equal(t, models.MQTTPrincipalSyncError, principal.SyncStatus)
}

func TestCreateUser(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/users", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		CreateUser(c)
	})

	assert.NoError(t, db.Create(&models.Tenant{ID: "other-tenant", Slug: "other-tenant", Name: "Other Tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)

	t.Run("Tenant admin can create printer store within own tenant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"username":"store-owner","password":"password123","role":"printer_store","contact_name":"Store Owner","phone":"13800000000"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var created models.User
		assert.NoError(t, db.First(&created, "contact_name = ?", "Store Owner").Error)
		assert.Equal(t, "store-owner@my-photo.xyz", created.Email)
		assert.Equal(t, "printer_store", created.Role)
		assert.Equal(t, "def-tenant", created.TenantID)
		assert.Equal(t, "Store Owner", created.ContactName)
		assert.Equal(t, "13800000000", created.Phone)
		if assert.NotNil(t, created.PasswordHash) {
			assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(*created.PasswordHash), []byte("password123")))
		}

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, created.ID).Count(&principalCount).Error)
		assert.Zero(t, principalCount)

		var resp struct {
			User struct {
				models.User
				Username string `json:"username"`
			} `json:"user"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "store-owner", resp.User.Username)
		assert.Nil(t, resp.User.MQTT)
	})

	t.Run("Versioned API rejects email-only member creation", func(t *testing.T) {
		versioned := gin.New()
		versioned.POST("/api/v1/auth/users", func(c *gin.Context) {
			c.Set(versionedAPIContextKey, true)
			c.Set("user_id", "root-user")
			c.Set("user_role", "super_admin")
			c.Set("tenant_id", "def-tenant")
			CreateUser(c)
		})
		reqBody := bytes.NewBufferString(`{"email":"email-only","password":"password123","role":"accountant","target_operator_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/v1/auth/users", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		versioned.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "username")
	})

	t.Run("Tenant admin cannot create accountant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"email":"finance-new","password":"password123","role":"accountant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Tenant admin cannot create printer store in another tenant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"username":"cross-store","password":"password123","role":"printer_store","contact_name":"Cross Store","phone":"13900000000","target_operator_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var created models.User
		assert.NoError(t, db.First(&created, "contact_name = ?", "Cross Store").Error)
		assert.Equal(t, "printer_store", created.Role)
		assert.Equal(t, "def-tenant", created.TenantID)
	})

	t.Run("Super admin can create accountant for target tenant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"email":"finance-root","password":"password123","role":"accountant","target_tenant_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var created models.User
		assert.NoError(t, db.First(&created, "email = ?", "finance-root@my-photo.xyz").Error)
		assert.Equal(t, "accountant", created.Role)
		assert.Equal(t, "other-tenant", created.TenantID)
	})

	t.Run("Super admin can create tenant user with username only", func(t *testing.T) {
		t.Setenv("PUBLIC_BASE_DOMAIN", "my-photo.xyz")
		reqBody := bytes.NewBufferString(`{"username":"finance-local","password":"password123","role":"accountant","target_tenant_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var created models.User
		assert.NoError(t, db.First(&created, "email = ?", "finance-local@my-photo.xyz").Error)
		assert.Equal(t, "accountant", created.Role)
		assert.Equal(t, "other-tenant", created.TenantID)
	})

	t.Run("Super admin can create tenant admin with external principals", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"email":"ops-admin","password":"password123","role":"admin","target_tenant_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var created models.User
		assert.NoError(t, db.First(&created, "email = ?", "ops-admin@my-photo.xyz").Error)
		assert.Equal(t, "admin", created.Role)
		assert.Equal(t, "other-tenant", created.TenantID)

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, created.ID).Count(&principalCount).Error)
		assert.EqualValues(t, 1, principalCount)
	})

	t.Run("User create records principal sync failure when Flowie is unavailable", func(t *testing.T) {
		t.Setenv("FLOWIE_CONTROL_URL", "")

		reqBody := bytes.NewBufferString(`{"email":"ops-warning","password":"password123","role":"admin","target_tenant_id":"other-tenant"}`)
		req, _ := http.NewRequest("POST", "/api/auth/users?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)
		var resp struct {
			User       models.User       `json:"user"`
			SyncErrors map[string]string `json:"principal_sync_errors"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Contains(t, resp.SyncErrors, "mqtt")
		assert.NotNil(t, resp.User.MQTT)

		var created models.User
		assert.NoError(t, db.First(&created, "email = ?", "ops-warning@my-photo.xyz").Error)
		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, created.ID).Count(&principalCount).Error)
		assert.EqualValues(t, 1, principalCount)
	})
}

func TestSyncUserPrincipals(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.POST("/api/auth/users/:id/sync-principals", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		SyncUserPrincipals(c)
	})

	assert.NoError(t, db.Create(&models.User{
		ID: "tenant-store-to-sync", Email: "store-sync@my-photo.xyz", Role: "printer_store", TenantID: "def-tenant",
	}).Error)

	t.Run("tenant admin cannot synchronize a managed printer store principal", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/api/auth/users/tenant-store-to-sync/sync-principals?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "tenant-store-to-sync").
			Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})

	t.Run("super admin synchronizes managed tenant user principal", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, "/api/auth/users/tenant-store-to-sync/sync-principals?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var principal models.MQTTPrincipal
		assert.NoError(t, db.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "tenant-store-to-sync").First(&principal).Error)
		assert.Equal(t, models.MQTTPrincipalSyncSynced, principal.SyncStatus)
	})
}

func TestUpdateUser(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/users/:id", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		UpdateUser(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "printer-store", Email: "printer@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "accountant-user", Email: "finance@test.com", Role: "accountant", TenantID: "def-tenant"}).Error)

	t.Run("Tenant admin can update printer store contact and phone", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"contact_name":"Updated Owner","phone":"13700000000"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/printer-store?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var updated models.User
		assert.NoError(t, db.First(&updated, "id = ?", "printer-store").Error)
		assert.Equal(t, "printer@test.com", updated.Email)
		assert.Equal(t, "Updated Owner", updated.ContactName)
		assert.Equal(t, "13700000000", updated.Phone)
		assert.Nil(t, updated.PasswordHash)

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, updated.ID).Count(&principalCount).Error)
		assert.Zero(t, principalCount)

		var resp struct {
			User models.User `json:"user"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Nil(t, resp.User.MQTT)
	})

	t.Run("Tenant admin can update a printer store username", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"username":"store-updated"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/printer-store?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var updated models.User
		assert.NoError(t, db.First(&updated, "id = ?", "printer-store").Error)
		assert.Equal(t, "store-updated@my-photo.xyz", updated.Email)
	})

	t.Run("Tenant admin cannot update accountant", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"email":"finance-updated"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/accountant-user?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Super admin can promote accountant without repairing a missing principal", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"role":"admin"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/accountant-user?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var updated models.User
		assert.NoError(t, db.First(&updated, "id = ?", "accountant-user").Error)
		assert.Equal(t, "admin", updated.Role)

		var principalCount int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, updated.ID).Count(&principalCount).Error)
		assert.Zero(t, principalCount)
	})

	t.Run("Super admin contact update does not synchronize an existing principal", func(t *testing.T) {
		principal := models.MQTTPrincipal{
			ID: "mqtt-tenant-admin", TenantID: "def-tenant", OwnerType: models.MQTTPrincipalOwnerUser,
			OwnerID: "tenant-admin", Username: "tenant-def-tenant-tenant-admin-tenant-admin",
			Password: "stored-token", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
		}
		assert.NoError(t, db.Create(&principal).Error)
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-user-update")

		reqBody := bytes.NewBufferString(`{"contact_name":"No Remote Sync"}`)
		req, _ := http.NewRequest("PATCH", "/api/auth/users/tenant-admin?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", reqBody)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.NotContains(t, w.Body.String(), "principal_sync_errors")
		var stored models.MQTTPrincipal
		assert.NoError(t, db.First(&stored, "id = ?", principal.ID).Error)
		assert.Equal(t, models.MQTTPrincipalSyncSynced, stored.SyncStatus)
	})
}

func TestDeleteUser(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.DELETE("/api/auth/users/:id", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		DeleteUser(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "printer-store", Email: "printer@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "busy-store", Email: "busy@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.PrintOrder{ID: "order-1", UserID: "tenant-admin", StoreID: "busy-store", TenantID: "def-tenant", Status: "paid"}).Error)

	t.Run("Tenant admin cannot delete printer store users", func(t *testing.T) {
		req, _ := http.NewRequest("DELETE", "/api/auth/users/printer-store?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)

		var count int64
		assert.NoError(t, db.Model(&models.User{}).Where("id = ?", "printer-store").Count(&count).Error)
		assert.EqualValues(t, 1, count)
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "printer-store").Count(&count).Error)
		assert.EqualValues(t, 0, count)
	})

	t.Run("Super admin can delete printer store without related orders", func(t *testing.T) {
		req, _ := http.NewRequest("DELETE", "/api/auth/users/printer-store?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var count int64
		assert.NoError(t, db.Model(&models.User{}).Where("id = ?", "printer-store").Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("Super admin MQTT revoke failure does not delete storage principal first", func(t *testing.T) {
		t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "bad-management-password")
		assert.NoError(t, db.Create(&models.User{ID: "mqtt-fail-store", Email: "mqtt-fail@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
		assert.NoError(t, db.Create(&models.MQTTPrincipal{
			ID:         "mqtt-fail-principal",
			TenantID:   "def-tenant",
			OwnerType:  models.MQTTPrincipalOwnerUser,
			OwnerID:    "mqtt-fail-store",
			Username:   "tenant-def-tenant-store-mqtt-fail-store",
			Password:   "mqtt-secret-2026",
			Enabled:    true,
			SyncStatus: models.MQTTPrincipalSyncSynced,
		}).Error)
		assert.NoError(t, db.Create(&models.StoragePrincipal{
			ID:                  "storage-mqtt-fail-principal",
			TenantID:            "def-tenant",
			OwnerType:           models.StoragePrincipalOwnerUser,
			OwnerID:             "mqtt-fail-store",
			AccessKey:           "tenant-def-tenant-store-mqtt-fail-store",
			SecretKeyCiphertext: "mqtt-secret",
			PolicyName:          "picimpact:def-tenant:user:mqtt-fail-store",
			AllowedPrefixes:     datatypes.JSON([]byte(`["beijing/great-wall/"]`)),
			AllowedActions:      datatypes.JSON([]byte(`["s3:GetObject"]`)),
			Enabled:             true,
			SyncStatus:          models.StoragePrincipalSyncSynced,
		}).Error)

		req, _ := http.NewRequest("DELETE", "/api/auth/users/mqtt-fail-store?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadGateway, w.Code)

		var count int64
		assert.NoError(t, db.Model(&models.User{}).Where("id = ?", "mqtt-fail-store").Count(&count).Error)
		assert.EqualValues(t, 1, count)
		assert.NoError(t, db.Model(&models.StoragePrincipal{}).Where("owner_type = ? AND owner_id = ?", models.StoragePrincipalOwnerUser, "mqtt-fail-store").Count(&count).Error)
		assert.EqualValues(t, 1, count)

		var mqttPrincipal models.MQTTPrincipal
		assert.NoError(t, db.First(&mqttPrincipal, "id = ?", "mqtt-fail-principal").Error)
		assert.Equal(t, models.MQTTPrincipalSyncError, mqttPrincipal.SyncStatus)
	})

	t.Run("Tenant admin cannot delete printer store with related orders", func(t *testing.T) {
		req, _ := http.NewRequest("DELETE", "/api/auth/users/busy-store?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestDeleteUserPrincipals(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.DELETE("/api/auth/users/:id/principals", func(c *gin.Context) {
		c.Set("user_id", c.Query("actor_id"))
		c.Set("user_role", c.Query("actor_role"))
		c.Set("tenant_id", c.Query("tenant_id"))
		DeleteUserPrincipals(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@test.com", Role: "super_admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant-admin@test.com", Role: "admin", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.MQTTPrincipal{
		ID:         "mqtt-tenant-admin",
		TenantID:   "def-tenant",
		OwnerType:  models.MQTTPrincipalOwnerUser,
		OwnerID:    "tenant-admin",
		Username:   "tenant-def-tenant-tenant-admin-tenant-admin",
		Password:   "mqtt-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, db.Create(&models.StoragePrincipal{
		ID:                  "storage-tenant-admin",
		TenantID:            "def-tenant",
		OwnerType:           models.StoragePrincipalOwnerUser,
		OwnerID:             "tenant-admin",
		AccessKey:           "tenant-def-tenant-tenant-admin-tenant-admin",
		SecretKeyCiphertext: "mqtt-secret",
		PolicyName:          "picimpact:beijing:great-wall:user:tenant-admin",
		AllowedPrefixes:     datatypes.JSON([]byte(`["beijing/great-wall/"]`)),
		AllowedActions:      datatypes.JSON([]byte(`["s3:GetObject","s3:PutObject","s3:DeleteObject"]`)),
		Enabled:             true,
		SyncStatus:          models.StoragePrincipalSyncSynced,
	}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "printer-store-principals", Email: "printer-store-principals@test.com", Role: "printer_store", TenantID: "def-tenant"}).Error)
	assert.NoError(t, db.Create(&models.MQTTPrincipal{
		ID:         "mqtt-printer-store-principals",
		TenantID:   "def-tenant",
		OwnerType:  models.MQTTPrincipalOwnerUser,
		OwnerID:    "printer-store-principals",
		Username:   "tenant-def-tenant-store-printer-store-principals",
		Password:   "store-mqtt-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	t.Run("tenant admin cannot delete managed user principals", func(t *testing.T) {
		req, _ := http.NewRequest("DELETE", "/api/auth/users/printer-store-principals/principals?actor_id=tenant-admin&actor_role=admin&tenant_id=def-tenant", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
		var count int64
		assert.NoError(t, db.Model(&models.MQTTPrincipal{}).
			Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "printer-store-principals").
			Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})

	req, _ := http.NewRequest("DELETE", "/api/auth/users/tenant-admin/principals?actor_id=root-user&actor_role=super_admin&tenant_id=def-tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var count int64
	assert.NoError(t, db.Model(&models.User{}).Where("id = ?", "tenant-admin").Count(&count).Error)
	assert.EqualValues(t, 1, count)
	assert.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, "tenant-admin").Count(&count).Error)
	assert.EqualValues(t, 0, count)
}

func TestUpdateProfile(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PUT("/api/auth/profile", func(c *gin.Context) {
		c.Set("user_id", "test-user")
		UpdateProfile(c)
	})

	assert.NoError(t, db.Create(&models.User{ID: "test-user", Email: "old@my-photo.xyz", TenantID: "def-tenant", Role: "user"}).Error)

	reqBody := map[string]string{"email": "new"}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("PUT", "/api/auth/profile", bytes.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var user models.User
	db.First(&user, "id = ?", "test-user")
	assert.Equal(t, "new@my-photo.xyz", user.Email)
}

func TestChangePasswordWithoutPasswordHash(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/password", func(c *gin.Context) {
		c.Set("user_id", "oidc-user")
		ChangePassword(c)
	})

	db.Create(&models.User{ID: "oidc-user", Email: "oidc@test.com", TenantID: "def-tenant"})

	reqBody := map[string]string{
		"old_password": "oldpass123",
		"new_password": "newpass123",
	}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("PATCH", "/api/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "Password login is not enabled for this account", resp["error"])
}

func TestChangePasswordClearsTemporaryPasswordFlag(t *testing.T) {
	r, db := setupAuthTestRouter(t)
	r.PATCH("/api/auth/password", func(c *gin.Context) {
		c.Set("user_id", "temporary-root")
		ChangePassword(c)
	})

	hash, _ := bcrypt.GenerateFromPassword([]byte("oldpass123"), bcrypt.DefaultCost)
	hashStr := string(hash)
	assert.NoError(t, db.Create(&models.User{
		ID:                     "temporary-root",
		Email:                  "superadmin",
		TenantID:               "def-tenant",
		Role:                   "super_admin",
		PasswordHash:           &hashStr,
		PasswordChangeRequired: true,
	}).Error)

	reqBody := map[string]string{
		"old_password": "oldpass123",
		"new_password": "newpass123",
	}
	body, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("PATCH", "/api/auth/password", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, false, resp["password_change_required"])

	var user models.User
	assert.NoError(t, db.First(&user, "id = ?", "temporary-root").Error)
	assert.False(t, user.PasswordChangeRequired)
	assert.NotNil(t, user.PasswordHash)
	assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte("newpass123")))
}
