package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestListAuditLogsAllowsSuperAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = originalDB
	})

	assert.NoError(t, db.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, db.Create(&models.AuditLog{
		ID:        "audit-1",
		UserID:    "root-1",
		UserEmail: "root@example.com",
		TenantID:  "tenant-a",
		Action:    "login",
		Status:    "success",
		CreatedAt: time.Now(),
	}).Error)

	r.GET("/api/security/audit", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		ListAuditLogs(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/security/audit", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Logs []models.AuditLog `json:"logs"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Logs, 1) {
		assert.Equal(t, "audit-1", resp.Logs[0].ID)
	}
}

func TestListAuditLogsRejectsNonSuperAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	r.GET("/api/security/audit", func(c *gin.Context) {
		c.Set("user_role", "admin")
		ListAuditLogs(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/security/audit", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestListAuditLogsSupportsLegacyTargetFilter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	assert.NoError(t, db.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, db.Create(&models.AuditLog{ID: "audit-target", UserID: "operator-1", Action: "station_command", Resource: "booth-1", Status: "success", CreatedAt: time.Now()}).Error)
	assert.NoError(t, db.Create(&models.AuditLog{ID: "audit-other", UserID: "operator-1", Action: "station_command", Resource: "booth-2", Status: "success", CreatedAt: time.Now()}).Error)
	r.GET("/api/security/audit", func(c *gin.Context) { c.Set("user_role", "super_admin"); ListAuditLogs(c) })

	req := httptest.NewRequest(http.MethodGet, "/api/security/audit?resource=booth-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Logs []models.AuditLog `json:"logs"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Logs, 1) {
		assert.Equal(t, "audit-target", resp.Logs[0].ID)
	}
}
