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
	t.Setenv("S3_BUCKET", "gallery")
	created := false
	putCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rustfs/admin/v3/info" {
			require.Equal(t, http.MethodGet, r.Method)
			return
		}
		require.Equal(t, "/gallery", r.URL.Path)
		if r.Method == http.MethodHead {
			if !created {
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}
		require.Equal(t, http.MethodPut, r.Method)
		putCount++
		created = true
	}))
	defer server.Close()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("X-Role"))
		c.Set("tenant_id", c.GetHeader("X-Operator"))
		c.Next()
	})
	r.PUT("/settings", SaveStorageSettings)
	r.GET("/settings", GetStorageSettings)
	r.POST("/check", CheckStorageSettings)

	put := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(`{"enabled":true,"endpoint":"`+server.URL+`","access_key":"shared-manager","secret_key":"shared-secret","timeout_seconds":10}`))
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
	require.Contains(t, getResponse.Body.String(), `"endpoint":"`+server.URL+`"`)
	require.NotContains(t, getResponse.Body.String(), "shared-secret")
	require.Equal(t, 1, putCount)

	secondPut := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(`{"enabled":true,"endpoint":"`+server.URL+`","access_key":"shared-manager","secret_key":"","timeout_seconds":10}`))
	secondPut.Header.Set("Content-Type", "application/json")
	secondPut.Header.Set("X-Role", "super_admin")
	secondResponse := httptest.NewRecorder()
	r.ServeHTTP(secondResponse, secondPut)
	require.Equal(t, http.StatusOK, secondResponse.Code, secondResponse.Body.String())
	require.Equal(t, 1, putCount)
	created = false
	check := httptest.NewRequest(http.MethodPost, "/check", nil)
	check.Header.Set("X-Role", "super_admin")
	checkResponse := httptest.NewRecorder()
	r.ServeHTTP(checkResponse, check)
	require.Equal(t, http.StatusOK, checkResponse.Code, checkResponse.Body.String())
	require.Equal(t, 2, putCount)

	var count int64
	require.NoError(t, db.Model(&models.SystemConfig{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestStorageSettingsRejectsBucketFailureWithoutSaving(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	previous := database.ConfigDB
	database.ConfigDB = db
	t.Cleanup(func() { database.ConfigDB = previous })
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "false")
	t.Setenv("S3_BUCKET", "gallery")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodHead, r.Method)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("user_role", "super_admin"); c.Next() })
	r.PUT("/settings", SaveStorageSettings)
	request := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(`{"enabled":true,"endpoint":"`+server.URL+`","access_key":"manager","secret_key":"secret","timeout_seconds":10}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
	var count int64
	require.NoError(t, db.Model(&models.SystemConfig{}).Count(&count).Error)
	require.Zero(t, count)
}
