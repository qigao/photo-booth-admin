package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func setupOIDCConfigTestDB(t *testing.T) {
	t.Helper()

	db, err := database.NewTestConnection()
	if err != nil {
		t.Fatalf("failed to create config test db: %v", err)
	}
	database.ConfigDB = db
	assert.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
}

func TestGetOIDCSettings(t *testing.T) {
	// Setup
	gin.SetMode(gin.TestMode)
	setupOIDCConfigTestDB(t)

	// Set some mock settings
	database.ConfigDB.Create(&models.SystemConfig{Key: "oidc_enabled", Value: "true"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "oidc_issuer", Value: "https://test.issuer"})

	r := gin.Default()
	r.GET("/auth/oidc/settings", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		GetOIDCSettings(c)
	})

	req, _ := http.NewRequest("GET", "/auth/oidc/settings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var response struct {
		Settings         map[string]string `json:"settings"`
		SecretConfigured bool              `json:"secret_configured"`
	}
	err := json.Unmarshal(w.Body.Bytes(), &response)
	assert.NoError(t, err)
	assert.Equal(t, "true", response.Settings["oidc_enabled"])
	assert.Equal(t, "https://test.issuer", response.Settings["oidc_issuer"])
	assert.False(t, response.SecretConfigured)
}

func TestUpdateOIDCSettings(t *testing.T) {
	// Setup
	gin.SetMode(gin.TestMode)
	setupOIDCConfigTestDB(t)

	r := gin.Default()
	r.PATCH("/auth/oidc/settings", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		UpdateOIDCSettings(c)
	})

	settings := map[string]string{
		"oidc_enabled": "false",
		"oidc_issuer":  "https://new.issuer",
	}
	body, _ := json.Marshal(settings)

	req, _ := http.NewRequest("PATCH", "/auth/oidc/settings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	// Verify database
	assert.Equal(t, "false", database.GetConfigValue("oidc_enabled"))
	assert.Equal(t, "https://new.issuer", database.GetConfigValue("oidc_issuer"))
}

func TestOIDCSettingsRejectNonSuperAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupOIDCConfigTestDB(t)

	r := gin.Default()
	r.GET("/auth/oidc/settings", func(c *gin.Context) {
		c.Set("user_role", "admin")
		GetOIDCSettings(c)
	})
	r.PATCH("/auth/oidc/settings", func(c *gin.Context) {
		c.Set("user_role", "admin")
		UpdateOIDCSettings(c)
	})

	req, _ := http.NewRequest(http.MethodGet, "/auth/oidc/settings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body, _ := json.Marshal(map[string]string{"oidc_enabled": "true"})
	req, _ = http.NewRequest(http.MethodPatch, "/auth/oidc/settings", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpsertOIDCUser_NewUser(t *testing.T) {
	_, db := setupAuthTestRouter(t)

	user, token, err := UpsertOIDCUser("new.oidc@test.local", "sub-1234", "https://issuer.com")
	assert.NoError(t, err)
	assert.NotNil(t, user)
	assert.NotEmpty(t, token)
	assert.Equal(t, "new.oidc@test.local", user.Email)
	assert.Equal(t, "def-tenant", user.TenantID)

	var openIDAcc models.OpenIDAccount
	err = db.Where("user_id = ?", user.ID).First(&openIDAcc).Error
	assert.NoError(t, err)
	assert.Equal(t, "sub-1234", openIDAcc.Subject)
}

func TestUpsertOIDCUser_ExistingUserByEmail(t *testing.T) {
	_, db := setupAuthTestRouter(t)

	preUser := models.User{ID: "pre-ext-user", Email: "existing@test.local", TenantID: "def-tenant"}
	db.Create(&preUser)

	user, token, err := UpsertOIDCUser("existing@test.local", "sub-5678", "https://issuer.com")
	assert.NoError(t, err)
	assert.NotEmpty(t, token)
	assert.Equal(t, "pre-ext-user", user.ID, "Should link to existing user ID")

	var openIDAcc models.OpenIDAccount
	err = db.Where("user_id = ?", user.ID).First(&openIDAcc).Error
	assert.NoError(t, err)
	assert.Equal(t, "sub-5678", openIDAcc.Subject)
}

func TestUpsertOIDCUser_ExistingOpenIDAccount(t *testing.T) {
	_, db := setupAuthTestRouter(t)

	preUser := models.User{ID: "pre-oidc-user", Email: "existing2@test.local", TenantID: "def-tenant"}
	db.Create(&preUser)
	db.Create(&models.OpenIDAccount{
		UserID:   "pre-oidc-user",
		Subject:  "sub-9999",
		Issuer:   "https://issuer.com",
		TenantID: "def-tenant",
	})

	user, token, err := UpsertOIDCUser("different_email_provided@test.local", "sub-9999", "https://issuer.com")
	assert.NoError(t, err)
	assert.NotEmpty(t, token)

	assert.Equal(t, "pre-oidc-user", user.ID, "Should resolve user by existing OpenID subject, ignoring email")
	assert.Equal(t, "existing2@test.local", user.Email)
}
