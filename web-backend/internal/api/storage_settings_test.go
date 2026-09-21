package api

import (
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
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
