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

func TestGetAnalytics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.MQTTPrincipal{}, &models.Image{}, &models.Tag{}, &models.PrinterDevice{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Payment{}, &models.Station{}, &models.AuditLog{})
	db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))")

	tenantID := "test-tenant"
	userID := "finance-user"

	// Seed data
	assert.NoError(t, db.Create(&models.Tenant{ID: tenantID, Slug: "test", StorageQuota: 1024}).Error)
	assert.NoError(t, db.Create(&models.User{ID: userID, TenantID: tenantID, Role: "accountant"}).Error)

	img := models.Image{
		ID:         "img1",
		UserID:     userID,
		TenantID:   tenantID,
		URL:        "url1",
		StorageKey: "beijing/great-wall/users/finance-user/photos/img1.jpg",
		Format:     "jpg",
		Size:       256,
	}
	assert.NoError(t, db.Create(&img).Error)

	tag := models.Tag{ID: "tag1", Name: "nature", UserID: userID, TenantID: tenantID}
	assert.NoError(t, db.Create(&tag).Error)
	assert.NoError(t, db.Exec("INSERT INTO image_tags (image_id, tag_id) VALUES (?, ?)", img.ID, tag.ID).Error)
	assert.NoError(t, db.Create(&models.PrintOrder{
		ID:          "order-1",
		UserID:      userID,
		TenantID:    tenantID,
		PaymentID:   "payment-1",
		Status:      "paid",
		TotalAmount: 12.5,
	}).Error)
	assert.NoError(t, db.Create(&models.PrintOrderItem{
		ID:           "order-item-1",
		PrintOrderID: "order-1",
		ImageID:      img.ID,
		Quantity:     1,
		Size:         "4x6",
	}).Error)
	assert.NoError(t, db.Create(&models.PrintOrderItem{
		ID:           "order-item-2",
		PrintOrderID: "order-1",
		ImageID:      img.ID,
		Quantity:     2,
		Size:         "5x7",
	}).Error)
	assert.NoError(t, db.Create(&models.Payment{
		ID:       "payment-1",
		OrderID:  "order-1",
		TenantID: tenantID,
		Provider: "wechat",
		Amount:   12.5,
		Status:   "success",
	}).Error)

	r.GET("/api/analytics", func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("tenant_id", tenantID)
		GetAnalytics(c)
	})

	req, _ := http.NewRequest("GET", "/api/analytics", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)

	overview := resp["overview"].(map[string]interface{})
	assert.Equal(t, float64(1), overview["total_images"])
	assert.Equal(t, float64(1), overview["billable_photos"])
	assert.Equal(t, float64(1024), overview["storage_quota"])
	assert.Equal(t, float64(1), overview["total_tags"])
	assert.Equal(t, float64(0), overview["total_operators"])
	assert.NotNil(t, resp["operators"])

	topTags := resp["topTags"].([]interface{})
	assert.Equal(t, 1, len(topTags))
	assert.Equal(t, "nature", topTags[0].(map[string]interface{})["name"])

	billableSizes := resp["billable_sizes"].([]interface{})
	assert.Equal(t, 2, len(billableSizes))
	assert.Equal(t, "5x7", billableSizes[0].(map[string]interface{})["name"])
	assert.Equal(t, float64(2), billableSizes[0].(map[string]interface{})["value"])
	assert.Equal(t, "4x6", billableSizes[1].(map[string]interface{})["name"])
	assert.Equal(t, float64(1), billableSizes[1].(map[string]interface{})["value"])
}

func TestGetAnalyticsGlobalUserCountExcludesSuperAdminAndDeletedUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Image{}, &models.Tag{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Payment{}, &models.Station{}, &models.AuditLog{})

	assert.NoError(t, db.Create(&models.Tenant{ID: "platform-tenant", Slug: "platform", Name: "Platform"}).Error)
	assert.NoError(t, db.Create(&models.Tenant{ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "superadmin", TenantID: "platform-tenant", Role: "super_admin"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "platform-admin", Email: "admin@my-photo.xyz", TenantID: "platform-tenant", Role: "admin"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "tenant-admin", Email: "tenant@my-photo.xyz", TenantID: "tenant-b", Role: "admin"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "deleted-admin", Email: "deleted@my-photo.xyz", TenantID: "tenant-b", Role: "admin"}).Error)
	assert.NoError(t, db.Delete(&models.User{}, "id = ?", "deleted-admin").Error)

	r.GET("/api/analytics", func(c *gin.Context) {
		c.Set("user_id", "root-user")
		c.Set("tenant_id", "platform-tenant")
		GetAnalytics(c)
	})

	req, _ := http.NewRequest(http.MethodGet, "/api/analytics", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]interface{}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	overview := resp["overview"].(map[string]interface{})
	assert.Equal(t, float64(2), overview["total_users"])
	assert.Equal(t, float64(2), overview["total_operators"])
	assert.NotNil(t, resp["operators"])
}

func TestGetAnalyticsRejectsPrinterStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.MQTTPrincipal{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Payment{})

	tenantID := "tenant-printer"
	userID := "store-user"
	db.Create(&models.Tenant{ID: tenantID, Slug: "tenant-printer"})
	db.Create(&models.User{ID: userID, TenantID: tenantID, Role: "printer_store"})

	r.GET("/api/analytics", func(c *gin.Context) {
		c.Set("user_id", userID)
		c.Set("tenant_id", tenantID)
		GetAnalytics(c)
	})

	req, _ := http.NewRequest("GET", "/api/analytics", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}
