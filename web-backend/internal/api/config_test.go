package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func setupConfigTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	r.Use(func(c *gin.Context) {
		role := c.GetHeader("X-Test-Role")
		if role != "" {
			c.Set("user_role", role)
		}
		c.Next()
	})

	db, _ := database.NewTestConnection()
	database.ConfigDB = db
	db.AutoMigrate(&models.SystemConfig{})

	return r
}

func TestGetSystemConfig(t *testing.T) {
	r := setupConfigTestRouter()
	r.GET("/api/config", GetSystemConfig)

	database.ConfigDB.Create(&models.SystemConfig{Key: "SITE_TITLE", Value: "PicImpact Test"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "DATABASE_URL", Value: "postgres://secret"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "access_matrix", Value: "{\"roles\":[]}"})

	req, _ := http.NewRequest("GET", "/api/config", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]string
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "{\"roles\":[]}", resp["access_matrix"])
	_, hasSiteTitle := resp["SITE_TITLE"]
	_, hasDatabaseURL := resp["DATABASE_URL"]
	assert.False(t, hasSiteTitle)
	assert.False(t, hasDatabaseURL)
}

func TestGetProviderConfig(t *testing.T) {
	r := setupConfigTestRouter()
	r.GET("/api/config/provider", GetProviderConfig)

	database.ConfigDB.Create(&models.SystemConfig{Key: "PAYMENT_NOTIFY_URL", Value: "https://platform.example.com/payments/notify"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "PAYMENT_RETURN_URL", Value: "https://platform.example.com/payments/return"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "ALIPAY_WEBHOOK_SECRET", Value: "top-secret"})
	database.ConfigDB.Create(&models.SystemConfig{Key: "access_matrix", Value: "{\"roles\":[]}"})

	t.Run("Super admins receive provider config only", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/config/provider", nil)
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp map[string]string
		json.Unmarshal(w.Body.Bytes(), &resp)
		assert.Equal(t, "https://platform.example.com/payments/return", resp["PAYMENT_RETURN_URL"])
		assert.Equal(t, "top-secret", resp["ALIPAY_WEBHOOK_SECRET"])
		_, hasNotifyURL := resp["PAYMENT_NOTIFY_URL"]
		assert.False(t, hasNotifyURL)
		_, hasAccessMatrix := resp["access_matrix"]
		assert.False(t, hasAccessMatrix)
	})

	t.Run("Non super admins are rejected", func(t *testing.T) {
		req, _ := http.NewRequest("GET", "/api/config/provider", nil)
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestUpdateSystemConfig(t *testing.T) {
	r := setupConfigTestRouter()
	r.POST("/api/config", UpdateSystemConfig)

	t.Run("Public access matrix can be updated", func(t *testing.T) {
		updates := map[string]string{
			"access_matrix": "{\"roles\":[\"user\"]}",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var cfg models.SystemConfig
		database.ConfigDB.Where("key = ?", "access_matrix").First(&cfg)
		assert.Equal(t, "{\"roles\":[\"user\"]}", cfg.Value)
	})

	t.Run("Provider keys are rejected on public endpoint", func(t *testing.T) {
		updates := map[string]string{
			"MINIO_SECRET_KEY": "secret",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Non admins are rejected", func(t *testing.T) {
		updates := map[string]string{
			"access_matrix": "{\"roles\":[\"user\"]}",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "user")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestUpdateProviderConfig(t *testing.T) {
	r := setupConfigTestRouter()
	r.POST("/api/config/provider", UpdateProviderConfig)

	t.Run("Super admins can update provider settings", func(t *testing.T) {
		updates := map[string]string{
			"PAYMENT_RETURN_URL": "https://platform.example.com/payments/return",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config/provider", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var cfg models.SystemConfig
		database.ConfigDB.Where("key = ?", "PAYMENT_RETURN_URL").First(&cfg)
		assert.Equal(t, "https://platform.example.com/payments/return", cfg.Value)
	})

	t.Run("Non super admins are rejected", func(t *testing.T) {
		updates := map[string]string{
			"PAYMENT_RETURN_URL": "https://platform.example.com/payments/return",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config/provider", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Payment notify URL is no longer writable", func(t *testing.T) {
		updates := map[string]string{
			"PAYMENT_NOTIFY_URL": "https://platform.example.com/payments/notify",
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config/provider", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "not writable")
	})

	t.Run("Storage and database keys are rejected", func(t *testing.T) {
		updates := map[string]string{
			"DATABASE_URL": filepath.Join(t.TempDir(), "picimpact.db"),
		}
		body, _ := json.Marshal(updates)

		req, _ := http.NewRequest("POST", "/api/config/provider", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "not writable")
	})
}

func TestTestProviderConnectionAPI(t *testing.T) {
	r := setupConfigTestRouter()
	r.POST("/api/config/provider/test", TestProviderConnection)

	t.Run("Database test accepts sqlite", func(t *testing.T) {
		input := map[string]interface{}{
			"type": "database",
			"settings": map[string]string{
				"DATABASE_URL": filepath.Join(t.TempDir(), "test_connection.db"),
			},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", "/api/config/provider/test", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Database connection successful")
	})

	t.Run("Database test accepts postgres dsn", func(t *testing.T) {
		input := map[string]interface{}{
			"type": "database",
			"settings": map[string]string{
				"DATABASE_URL": "postgresql://picimpact:secret@127.0.0.1:1/picimpact?sslmode=disable",
			},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", "/api/config/provider/test", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.NotContains(t, w.Body.String(), "SQLite")
	})

	t.Run("Storage test rejects local path", func(t *testing.T) {
		input := map[string]interface{}{
			"type": "storage",
			"settings": map[string]string{
				"STORAGE_TYPE": "local",
				"CONTENT_PATH": filepath.Join(t.TempDir(), "uploads"),
			},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", "/api/config/provider/test", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "super_admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("Non super admins are rejected", func(t *testing.T) {
		input := map[string]interface{}{
			"type": "database",
			"settings": map[string]string{
				"DATABASE_URL": filepath.Join(t.TempDir(), "test_connection.db"),
			},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", "/api/config/provider/test", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Role", "admin")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}
