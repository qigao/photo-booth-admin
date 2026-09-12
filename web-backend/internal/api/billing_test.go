package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestGetTenantBillingAllowsAccountant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = originalDB
	})

	assert.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Image{}))
	assert.NoError(t, db.Create(&models.Tenant{
		ID:                 "tenant-billing-a",
		Name:               "Tenant A",
		BillingPlan:        "pro",
		SubscriptionStatus: "active",
		StorageQuota:       1000,
	}).Error)
	assert.NoError(t, db.Create(&models.Image{
		ID:       "billing-image-1",
		UserID:   "user-a",
		TenantID: "tenant-billing-a",
		URL:      "https://example.com/a.jpg",
		Size:     200,
	}).Error)

	r.GET("/api/billing/tenant", func(c *gin.Context) {
		c.Set("tenant_id", "tenant-billing-a")
		c.Set("user_role", "accountant")
		GetTenantBilling(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/billing/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "pro", resp["plan"])
	assert.Equal(t, "active", resp["status"])
	assert.Equal(t, float64(1000), resp["storage_quota"])
	assert.Equal(t, float64(200), resp["storage_used"])
}

func TestGetTenantBillingRejectsPrinterStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	r.GET("/api/billing/tenant", func(c *gin.Context) {
		c.Set("tenant_id", "tenant-billing-a")
		c.Set("user_role", "printer_store")
		GetTenantBilling(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/billing/tenant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetTenantBillingUsesExplicitOperatorScopeForSuperAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = originalDB
	})

	assert.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Image{}))
	assert.NoError(t, db.Create(&models.Tenant{ID: "tenant-billing-a", Name: "Operator A", Slug: "operator-a", BillingPlan: "pro", StorageQuota: 1000}).Error)
	assert.NoError(t, db.Create(&models.Tenant{ID: "tenant-billing-b", Name: "Operator B", Slug: "operator-b", BillingPlan: "starter", StorageQuota: 2000}).Error)
	assert.NoError(t, db.Create(&models.Image{ID: "billing-image-a", UserID: "user-a", TenantID: "tenant-billing-a", Size: 250}).Error)
	assert.NoError(t, db.Create(&models.Image{ID: "billing-image-b", UserID: "user-b", TenantID: "tenant-billing-b", Size: 900}).Error)

	r.GET("/api/billing/tenant", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		GetTenantBilling(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/billing/tenant?tenant_id=tenant-billing-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "pro", resp["plan"])
	assert.Equal(t, float64(250), resp["storage_used"])
}
