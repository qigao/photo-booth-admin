package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMiniArtifactAccessRequiresCurrentAdministratorSession(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })
	require.NoError(t, db.AutoMigrate(&models.User{}))
	require.NoError(t, db.Create([]models.User{
		{ID: "admin-a", Email: "admin-a@example.test", TenantID: "tenant-a", Role: "admin"},
		{ID: "user-a", Email: "user-a@example.test", TenantID: "tenant-a", Role: "user"},
	}).Error)
	t.Setenv("JWT_SECRET", "mini-artifact-test-secret-with-at-least-32-bytes")

	router := gin.New()
	router.GET("/api/v1/tenant/mini-artifacts/access", AuthMiddleware(), AdminMiddleware(), MiniArtifactAccess)

	adminToken, err := middleware.GenerateToken("admin-a", "admin-a@example.test", "tenant-a", "admin")
	require.NoError(t, err)
	userToken, err := middleware.GenerateToken("user-a", "user-a@example.test", "tenant-a", "user")
	require.NoError(t, err)

	tests := []struct {
		name       string
		token      string
		wantStatus int
	}{
		{name: "administrator", token: adminToken, wantStatus: http.StatusNoContent},
		{name: "ordinary user", token: userToken, wantStatus: http.StatusForbidden},
		{name: "anonymous", wantStatus: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/tenant/mini-artifacts/access", nil)
			if test.token != "" {
				request.AddCookie(&http.Cookie{Name: middleware.AuthCookieName, Value: test.token, Path: "/"})
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			require.Equal(t, test.wantStatus, response.Code)
		})
	}
}
