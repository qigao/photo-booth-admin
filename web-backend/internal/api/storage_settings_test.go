package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestStorageSettingsAuthorizationAndRedaction(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	previous := database.ConfigDB
	database.ConfigDB = db
	t.Cleanup(func() { database.ConfigDB = previous })
	t.Setenv("RUSTFS_ADMIN_ACCESS_KEY", "manager")
	t.Setenv("RUSTFS_ADMIN_SECRET_KEY", "never-return-this-token")
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "false")
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_role", c.GetHeader("X-Role")); c.Next() })
	r.GET("/settings", GetStorageSettings)
	r.PUT("/settings", SaveStorageSettings)
	r.POST("/check", CheckStorageSettings)
	r.POST("/sync", SyncStorageAccounts)
	for _, target := range []struct{ method, path string }{{"GET", "/settings"}, {"PUT", "/settings"}, {"POST", "/check"}, {"POST", "/sync"}} {
		req := httptest.NewRequest(target.method, target.path, nil)
		req.Header.Set("X-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 403, w.Code)
	}
	req := httptest.NewRequest("GET", "/settings", nil)
	req.Header.Set("X-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.NotContains(t, w.Body.String(), "never-return-this-token")
	require.Contains(t, w.Body.String(), `"secret_configured":true`)
}

func TestStorageSettingsSharedAcrossOperatorScopes(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	previous := database.ConfigDB
	database.ConfigDB = db
	t.Cleanup(func() { database.ConfigDB = previous })
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "false")
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("X-Role"))
		c.Set("tenant_id", c.GetHeader("X-Operator"))
		c.Next()
	})
	r.PUT("/settings", SaveStorageSettings)
	r.GET("/settings", GetStorageSettings)

	put := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(`{"enabled":true,"endpoint":"https://files.example.test","access_key":"shared-manager","secret_key":"shared-secret","timeout_seconds":10}`))
	put.Header.Set("Content-Type", "application/json")
	put.Header.Set("X-Role", "super_admin")
	put.Header.Set("X-Operator", "operator-a")
	putResponse := httptest.NewRecorder()
	r.ServeHTTP(putResponse, put)
	require.Equal(t, http.StatusOK, putResponse.Code, putResponse.Body.String())
	require.NotContains(t, putResponse.Body.String(), "shared-secret")

	get := httptest.NewRequest(http.MethodGet, "/settings", nil)
	get.Header.Set("X-Role", "super_admin")
	get.Header.Set("X-Operator", "operator-b")
	getResponse := httptest.NewRecorder()
	r.ServeHTTP(getResponse, get)
	require.Equal(t, http.StatusOK, getResponse.Code, getResponse.Body.String())
	require.Contains(t, getResponse.Body.String(), `"access_key":"shared-manager"`)
	require.Contains(t, getResponse.Body.String(), `"endpoint":"https://files.example.test"`)
	require.NotContains(t, getResponse.Body.String(), "shared-secret")

	var count int64
	require.NoError(t, db.Model(&models.SystemConfig{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
