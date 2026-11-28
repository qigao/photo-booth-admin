package api

import (
	"context"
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
	t.Setenv("S3_REGION", "us-east-1")
	previousDB, previousConfig := database.DB, database.ConfigDB
	t.Cleanup(func() { database.DB, database.ConfigDB = previousDB, previousConfig })
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}, &models.ServiceHealthCheck{}))
	database.DB, database.ConfigDB = db, db
	require.NoError(t, db.Create(&models.SystemConfig{Key: "rustfs_admin_settings", Value: "retired-stored-configuration"}).Error)

	var requests, s3Status atomic.Int32
	s3Status.Store(http.StatusForbidden)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/":
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "1", r.URL.Query().Get("max-buckets"))
			require.Contains(t, r.Header.Get("Authorization"), "Credential=s3-data-account/")
			status := int(s3Status.Load())
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(status)
			if status == http.StatusOK {
				_, _ = w.Write([]byte("<ListAllMyBucketsResult><Buckets/></ListAllMyBucketsResult>"))
			}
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
	health := NewServiceHealthHandler(store)
	router.GET("/service-health", SuperAdminMiddleware(), health.History)
	router.POST("/service-health", SuperAdminMiddleware(), health.Check)
	call := func(method, role, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/service-health"+query, nil)
		req.Header.Set("X-Test-Role", role)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}
	require.Equal(t, http.StatusForbidden, call(http.MethodGet, "admin", "").Code)
	require.Equal(t, http.StatusForbidden, call(http.MethodPost, "admin", "?service=s3").Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, "super_admin", "?service=unknown").Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodPost, "super_admin", "?service=flowie").Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodGet, "super_admin", "?service=flowie").Code)
	require.Equal(t, http.StatusBadRequest, call(http.MethodPost, "super_admin", "").Code)
	require.Equal(t, serviceHealthState{"disabled", "s3_not_configured"}, checkS3Health(context.Background(), nil))
	emptyHistory := call(http.MethodGet, "super_admin", "")
	require.Equal(t, http.StatusOK, emptyHistory.Code)
	require.JSONEq(t, `{"services":[]}`, emptyHistory.Body.String())
	require.Zero(t, requests.Load())
	var lastOK *time.Time
	for _, scenario := range []struct {
		status int
		code   string
	}{
		{http.StatusForbidden, "s3_access_denied"},
		{http.StatusUnauthorized, "s3_access_denied"},
		{http.StatusNotFound, "s3_check_failed"},
		{http.StatusOK, "s3_accessible"},
		{http.StatusForbidden, "s3_access_denied"},
	} {
		s3Status.Store(int32(scenario.status))
		result := call(http.MethodPost, "super_admin", "?service=s3")
		require.Equal(t, http.StatusOK, result.Code, result.Body.String())
		require.Equal(t, "no-store", result.Header().Get("Cache-Control"))
		var report struct {
			Services []models.ServiceHealthCheck `json:"services"`
			Recorded bool                        `json:"recorded"`
		}
		require.NoError(t, json.Unmarshal(result.Body.Bytes(), &report))
		require.True(t, report.Recorded)
		require.Len(t, report.Services, 1)
		service := report.Services[0]
		require.Equal(t, "s3", service.Service)
		require.Equal(t, scenario.code, service.Code)
		require.False(t, service.CheckedAt.IsZero())
		if scenario.status == http.StatusOK {
			require.NotNil(t, service.LastOKAt)
			require.True(t, service.LastOKAt.Equal(service.CheckedAt))
			lastOK = service.LastOKAt
		} else if lastOK == nil {
			require.Nil(t, service.LastOKAt)
		} else {
			require.Equal(t, "failed", service.Status)
			require.NotNil(t, service.LastOKAt)
			require.True(t, service.LastOKAt.Equal(*lastOK))
		}
		for _, configValue := range []string{"s3-data-account", "s3-data-secret", "management-account", "management-secret", server.URL, "gallery"} {
			require.NotContains(t, result.Body.String(), configValue)
		}
	}
	require.EqualValues(t, 5, requests.Load())
	history := call(http.MethodGet, "super_admin", "")
	require.Equal(t, http.StatusOK, history.Code)
	var saved struct {
		Services []models.ServiceHealthCheck `json:"services"`
	}
	require.NoError(t, json.Unmarshal(history.Body.Bytes(), &saved))
	require.Len(t, saved.Services, 1)
	require.Equal(t, "failed", saved.Services[0].Status)
	require.NotNil(t, saved.Services[0].LastOKAt)
	require.True(t, saved.Services[0].LastOKAt.Equal(*lastOK))
	require.EqualValues(t, 5, requests.Load(), "reading history must not contact a service")
	require.Contains(t, call(http.MethodPost, "super_admin", "?service=database").Body.String(), "database_connected")
	require.Contains(t, call(http.MethodPost, "super_admin", "?service=rustfs").Body.String(), "rustfs_management_ready")
	require.EqualValues(t, 6, requests.Load())

	database.DB = nil
	require.Equal(t, http.StatusServiceUnavailable, call(http.MethodGet, "super_admin", "").Code)
	unrecorded := call(http.MethodPost, "super_admin", "?service=database")
	require.Equal(t, http.StatusMultiStatus, unrecorded.Code)
	require.Contains(t, unrecorded.Body.String(), `"recorded":false`)
	require.Contains(t, unrecorded.Body.String(), "database_unavailable")
}

func TestServiceHealthKeepsLatestResultAndMostRecentSuccess(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.ServiceHealthCheck{}))
	base := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	success := base.Add(time.Minute)
	latest := base.Add(2 * time.Minute)
	samples := []models.ServiceHealthCheck{
		{Service: "s3", Status: "failed", Code: "latest_failure", CheckedAt: latest},
		{Service: "s3", Status: "ok", Code: "success", CheckedAt: success, LastOKAt: &success},
		{Service: "s3", Status: "ok", Code: "older_success", CheckedAt: base, LastOKAt: &base},
	}
	for _, sample := range samples {
		require.NoError(t, saveServiceHealthCheck(context.Background(), db, &sample))
	}
	var saved models.ServiceHealthCheck
	require.NoError(t, db.First(&saved, "service = ?", "s3").Error)
	require.Equal(t, "failed", saved.Status)
	require.Equal(t, "latest_failure", saved.Code)
	require.True(t, saved.CheckedAt.Equal(latest))
	require.NotNil(t, saved.LastOKAt)
	require.True(t, saved.LastOKAt.Equal(success))
}
