package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestServiceHealthChecksStorageWithSeparateReadOnlyCredentials(t *testing.T) {
	previousDB, previousConfig := database.DB, database.ConfigDB
	t.Cleanup(func() { database.DB, database.ConfigDB = previousDB, previousConfig })
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	database.DB, database.ConfigDB = db, db
	require.NoError(t, db.Create(&models.SystemConfig{Key: "rustfs_admin_settings", Value: "retired-stored-configuration"}).Error)

	var requests, bucketStatus atomic.Int32
	bucketStatus.Store(http.StatusForbidden)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/gallery":
			require.Equal(t, http.MethodHead, r.Method)
			require.Contains(t, r.Header.Get("Authorization"), "Credential=s3-data-account/")
			w.WriteHeader(int(bucketStatus.Load()))
		case "/rustfs/admin/v3/info":
			require.Equal(t, http.MethodGet, r.Method)
			require.Contains(t, r.Header.Get("Authorization"), "Credential=management-account/")
		default:
			t.Errorf("unexpected HTTP request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("PICIMPACT_DOMAIN", "booth")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "true")
	t.Setenv("RUSTFS_ADMIN_ENDPOINT", server.URL)
	t.Setenv("RUSTFS_ADMIN_ACCESS_KEY", "management-account")
	t.Setenv("RUSTFS_ADMIN_SECRET_KEY", "management-secret")
	t.Setenv("RUSTFS_ADMIN_TIMEOUT", "1s")
	store, err := storage.NewS3Storage(storage.S3Config{
		Endpoint: server.URL, Region: "booth", Bucket: "gallery", AccessKey: "s3-data-account",
		SecretKey: "s3-data-secret", Timeout: time.Second, GetTTL: time.Minute, PutTTL: time.Minute,
	})
	require.NoError(t, err)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("X-Test-Role"))
		c.Next()
	})
	router.GET("/service-health", SuperAdminMiddleware(), CheckServiceHealth(store))
	get := func(role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/service-health", nil)
		req.Header.Set("X-Test-Role", role)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}
	require.Equal(t, http.StatusForbidden, get("admin").Code)
	require.Zero(t, requests.Load())
	for _, scenario := range []struct {
		status int
		code   string
	}{
		{http.StatusForbidden, "s3_bucket_forbidden"},
		{http.StatusNotFound, "s3_bucket_not_found"},
		{http.StatusOK, "s3_bucket_accessible"},
	} {
		bucketStatus.Store(int32(scenario.status))
		result := get("super_admin")
		require.Equal(t, http.StatusOK, result.Code, result.Body.String())
		require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
		var report struct {
			CheckedAt time.Time             `json:"checked_at"`
			Services  []serviceHealthResult `json:"services"`
		}
		require.NoError(t, json.Unmarshal(result.Body.Bytes(), &report))
		require.False(t, report.CheckedAt.IsZero())
		codes := map[string]string{}
		for _, service := range report.Services {
			codes[service.Service] = service.Code
		}
		require.Equal(t, scenario.code, codes["s3"])
		require.Equal(t, "rustfs_management_ready", codes["rustfs"])
		require.Equal(t, "database_connected", codes["database"])
		require.Equal(t, "database_connected", codes["config_database"])
		require.Equal(t, "flowie_not_configured", codes["flowie"])
		for _, configValue := range []string{"s3-data-account", "s3-data-secret", "management-account", "management-secret", server.URL, "gallery"} {
			require.NotContains(t, result.Body.String(), configValue)
		}
	}
	require.EqualValues(t, 6, requests.Load())
}
