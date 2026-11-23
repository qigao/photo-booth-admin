package api

import (
	"bytes"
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

func setupTenantTestRouter() (*gin.Engine, string, string) {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Station{}, &models.PrinterDevice{}, &models.Album{}, &models.Image{}, &models.PrintOrder{}, &models.Payment{})
	db.Exec("CREATE TABLE IF NOT EXISTS album_images (album_id text NOT NULL, image_id text NOT NULL, PRIMARY KEY (album_id, image_id))")
	db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))")
	db.Exec("DELETE FROM payments")
	db.Exec("DELETE FROM print_orders")
	db.Exec("DELETE FROM album_images")
	db.Exec("DELETE FROM images")
	db.Exec("DELETE FROM albums")
	db.Exec("DELETE FROM stations")
	db.Exec("DELETE FROM users")
	db.Exec("DELETE FROM tenants")

	// Create a test tenant
	tenant := models.Tenant{
		ID:         "test-tenant-id",
		Name:       "Test Tenant",
		Slug:       "test-slug",
		SiteTitle:  "Test Site Title",
		BrandColor: "#ff0000",
	}
	db.Create(&tenant)

	// Create an admin user
	adminUser := models.User{
		ID:       "admin-user-id",
		Email:    "admin@test.com",
		Role:     "admin",
		TenantID: tenant.ID,
	}
	db.Create(&adminUser)

	// Create a regular user
	regularUser := models.User{
		ID:       "regular-user-id",
		Email:    "user@test.com",
		Role:     "user",
		TenantID: tenant.ID,
	}
	db.Create(&regularUser)

	return r, tenant.ID, adminUser.ID
}

func TestGetPublicGalleryIncludesOrderAndStoreInfo(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "store-1",
		Email:    "store@test.com",
		Role:     "printer_store",
		TenantID: tenantID,
		Address:  "123 Pickup Street",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-1",
		Name:     "Album",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-1",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Photo"),
		URL:         "https://example.com/photo.jpg",
		StorageKey:  "users/regular-user-id/original/photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-1"}).Association("Images").Append(&models.Image{ID: "img-1"}))
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:              "order-1",
		UserID:          "regular-user-id",
		TenantID:        tenantID,
		AlbumID:         "album-1",
		StoreID:         "store-1",
		Status:          "paid",
		PaymentID:       "payment-1",
		ShippingAddress: "Existing delivery address",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-1",
		OrderID:  "order-1",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-1&payment_id=payment-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	order := resp["order"].(map[string]any)
	assert.Equal(t, "paid", order["status"])
	assert.Equal(t, "Existing delivery address", order["shipping_address"])
	store := order["store"].(map[string]any)
	assert.Equal(t, "123 Pickup Street", store["address"])
}

func TestGetPublicGalleryRequiresAlbum(t *testing.T) {
	r, _, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestGetPublicGalleryRequiresPaymentForPrivateAlbum(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-private-1",
		Name:     "Private Album",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-private-1",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Photo"),
		URL:         "https://example.com/photo.jpg",
		StorageKey:  "users/regular-user-id/original/photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-private-1"}).Association("Images").Append(&models.Image{ID: "img-private-1"}))

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-private-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetPublicGalleryAllowsPaymentLinkedPrivateAlbum(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "store-private-1",
		Email:    "store2@test.com",
		Role:     "printer_store",
		TenantID: tenantID,
		Address:  "456 Pickup Road",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-private-2",
		Name:     "Private Album",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-private-2",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Photo"),
		URL:         "https://example.com/photo.jpg",
		StorageKey:  "users/regular-user-id/original/photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-private-2"}).Association("Images").Append(&models.Image{ID: "img-private-2"}))
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:              "order-private-2",
		UserID:          "regular-user-id",
		TenantID:        tenantID,
		AlbumID:         "album-private-2",
		StoreID:         "store-private-1",
		Status:          "paid",
		PaymentID:       "payment-private-2",
		ShippingAddress: "Existing address",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-private-2",
		OrderID:  "order-private-2",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-private-2&payment_id=payment-private-2", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Images []models.Image `json:"images"`
		Order  map[string]any `json:"order"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Images, 1) {
		assert.Equal(t, "https://example.com/photo.jpg", resp.Images[0].ThumbnailURL)
		assert.Equal(t, "https://example.com/photo.jpg", resp.Images[0].URL)
	}
	assert.Equal(t, "paid", resp.Order["status"])
}

func ptrString(value string) *string {
	return &value
}

func TestSubmitPublicDeliveryAddressRequiresSuccessfulPayment(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.POST("/api/tenant/gallery/:slug/delivery-address", SubmitPublicDeliveryAddress)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-2",
		Name:     "Album",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-2",
		UserID:    "regular-user-id",
		TenantID:  tenantID,
		AlbumID:   "album-2",
		PaymentID: "payment-2",
		Status:    "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-2",
		OrderID:  "order-2",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	body := bytes.NewReader([]byte(`{"album_id":"album-2","payment_id":"payment-2","shipping_address":"Room 502, New Address"}`))
	req := httptest.NewRequest("POST", "/api/tenant/gallery/test-slug/delivery-address", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "order-2", resp["order_id"])
	assert.Equal(t, "Room 502, New Address", resp["shipping_address"])

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-2").Error)
	assert.Equal(t, "Room 502, New Address", order.ShippingAddress)
}

func TestGetPublicGalleryRejectsPendingPaymentForPrivateAlbum(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-private-pending",
		Name:     "Private Album Pending",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-private-pending",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Photo"),
		URL:         "https://example.com/photo.jpg",
		StorageKey:  "users/regular-user-id/original/photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-private-pending"}).Association("Images").Append(&models.Image{ID: "img-private-pending"}))
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-private-pending",
		UserID:    "regular-user-id",
		TenantID:  tenantID,
		AlbumID:   "album-private-pending",
		Status:    "created",
		PaymentID: "payment-private-pending",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-private-pending",
		OrderID:  "order-private-pending",
		TenantID: tenantID,
		Status:   "pending",
	}).Error)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-private-pending&payment_id=payment-private-pending", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetPublicGalleryPublicAlbumWithoutPaymentDoesNotLeakOrderInfo(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "store-public-1",
		Email:    "store-public@test.com",
		Role:     "printer_store",
		TenantID: tenantID,
		Address:  "789 Public Pickup Road",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-public-1",
		Name:     "Public Album",
		TenantID: tenantID,
		IsPublic: true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-public-1",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Public Photo"),
		URL:         "https://example.com/public-photo.jpg",
		StorageKey:  "users/regular-user-id/original/public-photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-public-1"}).Association("Images").Append(&models.Image{ID: "img-public-1"}))
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:              "order-public-1",
		UserID:          "regular-user-id",
		TenantID:        tenantID,
		AlbumID:         "album-public-1",
		StoreID:         "store-public-1",
		Status:          "paid",
		PaymentID:       "payment-public-1",
		ShippingAddress: "Leaked address",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-public-1",
		OrderID:  "order-public-1",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-public-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Nil(t, resp["order"])
}

func TestGetPublicGalleryRejectsMismatchedPaymentForPrivateAlbum(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenant/gallery/:slug", GetPublicGallery)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-private-mismatch",
		Name:     "Private Album Mismatch",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:          "img-private-mismatch",
		TenantID:    tenantID,
		UserID:      "regular-user-id",
		Title:       ptrString("Photo"),
		URL:         "https://example.com/photo.jpg",
		StorageKey:  "users/regular-user-id/original/photo.jpg",
		Placeholder: "blur",
		Width:       1200,
		Height:      1600,
		Format:      "jpg",
		Size:        1024,
	}).Error)
	assert.NoError(t, database.DB.Model(&models.Album{ID: "album-private-mismatch"}).Association("Images").Append(&models.Image{ID: "img-private-mismatch"}))

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-private-other",
		Name:     "Other Private Album",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-private-other",
		UserID:    "regular-user-id",
		TenantID:  tenantID,
		AlbumID:   "album-private-other",
		Status:    "paid",
		PaymentID: "payment-private-other",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-private-other",
		OrderID:  "order-private-other",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	req := httptest.NewRequest("GET", "/api/tenant/gallery/test-slug?album=album-private-mismatch&payment_id=payment-private-other", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestSubmitPublicDeliveryAddressRejectsMismatchedPayment(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.POST("/api/tenant/gallery/:slug/delivery-address", SubmitPublicDeliveryAddress)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-address-a",
		Name:     "Album A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-address-b",
		Name:     "Album B",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-address-b",
		UserID:    "regular-user-id",
		TenantID:  tenantID,
		AlbumID:   "album-address-b",
		PaymentID: "payment-address-b",
		Status:    "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-address-b",
		OrderID:  "order-address-b",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	body := bytes.NewReader([]byte(`{"album_id":"album-address-a","payment_id":"payment-address-b","shipping_address":"Mismatch Address"}`))
	req := httptest.NewRequest("POST", "/api/tenant/gallery/test-slug/delivery-address", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestSubmitPublicDeliveryAddressRejectsBlankAddress(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.POST("/api/tenant/gallery/:slug/delivery-address", SubmitPublicDeliveryAddress)

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "album-address-blank",
		Name:     "Album Blank",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:        "order-address-blank",
		UserID:    "regular-user-id",
		TenantID:  tenantID,
		AlbumID:   "album-address-blank",
		PaymentID: "payment-address-blank",
		Status:    "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-address-blank",
		OrderID:  "order-address-blank",
		TenantID: tenantID,
		Status:   "success",
	}).Error)

	body := bytes.NewReader([]byte(`{"album_id":"album-address-blank","payment_id":"payment-address-blank","shipping_address":"   "}`))
	req := httptest.NewRequest("POST", "/api/tenant/gallery/test-slug/delivery-address", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestGetPublicTenantInfo(t *testing.T) {
	r, _, _ := setupTenantTestRouter()
	r.GET("/api/tenants/public/:slug", GetPublicTenantInfo)

	req, _ := http.NewRequest("GET", "/api/tenants/public/test-slug", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "Test Tenant", resp["name"])
	assert.Equal(t, "Test Site Title", resp["site_title"])
	assert.Equal(t, "#ff0000", resp["brand_color"])
	assert.Equal(t, "test-tenant-id", resp["id"])
	assert.Equal(t, "test-slug", resp["slug"])
}

func TestGetTenantSettings(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenants/settings", func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_role", "admin")
		GetTenantSettings(c)
	})

	req, _ := http.NewRequest("GET", "/api/tenants/settings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp models.Tenant
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, tenantID, resp.ID)
	assert.Equal(t, "Test Tenant", resp.Name)
	assert.JSONEq(t, "null", string(resp.PricePlans))
	pricing, err := tenantSizePricingMap(resp.SizePricing)
	assert.NoError(t, err)
	assert.Equal(t, 5.0, pricing["4x6"])
	discountRules, err := tenantSizeDiscountRulesMap(resp.SizeDiscountRules)
	assert.NoError(t, err)
	if assert.Len(t, discountRules["4x6"], 3) {
		assert.Equal(t, 1, discountRules["4x6"][0].MinQuantity)
		assert.Equal(t, 1.0, discountRules["4x6"][0].DiscountRate)
		assert.Equal(t, 3, discountRules["4x6"][1].MinQuantity)
		assert.Equal(t, 0.95, discountRules["4x6"][1].DiscountRate)
	}
}

func TestGetTenantSettingsRejectsNonAdmin(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenants/settings", func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_role", "accountant")
		GetTenantSettings(c)
	})

	req, _ := http.NewRequest("GET", "/api/tenants/settings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestSuperAdminTenantSettingsUseExplicitOperatorScope(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	targetID := "other-operator-id"
	assert.NoError(t, database.DB.Create(&models.Tenant{ID: targetID, Name: "Other Operator", Slug: "other-operator", SiteTitle: "Other Site"}).Error)

	withRole := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_role", "super_admin")
			handler(c)
		}
	}
	r.GET("/api/operator/settings", withRole(GetTenantSettings))
	r.PUT("/api/operator/settings", withRole(UpdateTenantSettings))

	getReq := httptest.NewRequest(http.MethodGet, "/api/operator/settings?tenant_id="+targetID, nil)
	getWriter := httptest.NewRecorder()
	r.ServeHTTP(getWriter, getReq)
	assert.Equal(t, http.StatusOK, getWriter.Code)
	var response models.Tenant
	assert.NoError(t, json.Unmarshal(getWriter.Body.Bytes(), &response))
	assert.Equal(t, targetID, response.ID)

	updateReq := httptest.NewRequest(http.MethodPut, "/api/operator/settings?tenant_id="+targetID, bytes.NewBufferString(`{"site_title":"Scoped Site"}`))
	updateReq.Header.Set("Content-Type", "application/json")
	updateWriter := httptest.NewRecorder()
	r.ServeHTTP(updateWriter, updateReq)
	assert.Equal(t, http.StatusOK, updateWriter.Code)

	var target, current models.Tenant
	assert.NoError(t, database.DB.First(&target, "id = ?", targetID).Error)
	assert.NoError(t, database.DB.First(&current, "id = ?", tenantID).Error)
	assert.Equal(t, "Scoped Site", target.SiteTitle)
	assert.NotEqual(t, "Scoped Site", current.SiteTitle)
}

func TestUpdateTenantSettings(t *testing.T) {
	r, tenantID, adminUserID := setupTenantTestRouter()

	// Mock middleware-like environment
	r.PUT("/api/tenants/settings", func(c *gin.Context) {
		// These would normally be set by AuthMiddleware
		role, _ := c.GetQuery("role")
		if role == "admin" {
			c.Set("user_id", adminUserID)
		} else {
			c.Set("user_id", "regular-user-id")
		}
		c.Set("tenant_id", tenantID)
		c.Set("user_role", role)
		UpdateTenantSettings(c)
	})

	t.Run("Admin can update settings", func(t *testing.T) {
		input := map[string]string{
			"site_title": "New Site Title",
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("PUT", "/api/tenants/settings?role=admin", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var tenant models.Tenant
		database.DB.First(&tenant, "id = ?", tenantID)
		assert.Equal(t, "New Site Title", tenant.SiteTitle)
	})

	t.Run("Regular user cannot update settings", func(t *testing.T) {
		input := map[string]string{
			"site_title": "Hacker Site Title",
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("PUT", "/api/tenants/settings?role=user", bytes.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)

		var tenant models.Tenant
		database.DB.First(&tenant, "id = ?", tenantID)
		assert.Equal(t, "New Site Title", tenant.SiteTitle) // Should still be from previous test
	})

	t.Run("Admin can update price plans without dispatch side effects", func(t *testing.T) {
		input := map[string]interface{}{
			"price_plans": map[string]TenantPricePlan{
				"standard": {
					Note: "默认方案",
					Currencies: map[string]TenantCurrencyPriceRule{
						"rmb": {
							Price:    6.5,
							Rounding: &TenantPriceRoundingRule{Mode: "floor", Unit: 1},
							DiscountRules: []TenantSizeDiscountRule{
								{MinQuantity: 3, DiscountRate: 0.9},
								{MinQuantity: 5, DiscountRate: 0.75},
							},
						},
						"usd": {
							Price: 1.25,
							DiscountRules: []TenantSizeDiscountRule{
								{MinQuantity: 1, DiscountRate: 1},
								{MinQuantity: 3, DiscountRate: 0.85},
							},
						},
					},
				},
			},
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("PUT", "/api/tenants/settings?role=admin", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var response struct {
			PricePlans map[string]TenantPricePlan `json:"price_plans"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		if assert.Contains(t, response.PricePlans, "standard") {
			standard := response.PricePlans["standard"]
			assert.Equal(t, 6.5, standard.Currencies["CNY"].Price)
			if assert.Len(t, standard.Currencies["CNY"].DiscountRules, 3) {
				assert.Equal(t, 1, standard.Currencies["CNY"].DiscountRules[0].MinQuantity)
				assert.Equal(t, 1.0, standard.Currencies["CNY"].DiscountRules[0].DiscountRate)
			}
		}

		var tenant models.Tenant
		assert.NoError(t, database.DB.First(&tenant, "id = ?", tenantID).Error)
		pricePlans, err := tenantPricePlansMap(tenant)
		assert.NoError(t, err)
		standard := pricePlans["standard"]
		assert.Equal(t, "默认方案", standard.Note)
		assert.Equal(t, 6.5, standard.Currencies["CNY"].Price)
		assert.Equal(t, "floor", standard.Currencies["CNY"].Rounding.Mode)
		assert.Equal(t, 1.0, standard.Currencies["CNY"].Rounding.Unit)
		assert.Equal(t, 1.25, standard.Currencies["USD"].Price)
		assert.Nil(t, standard.Currencies["USD"].Rounding)
		if assert.Len(t, standard.Currencies["CNY"].DiscountRules, 3) {
			assert.Equal(t, 1, standard.Currencies["CNY"].DiscountRules[0].MinQuantity)
			assert.Equal(t, 1.0, standard.Currencies["CNY"].DiscountRules[0].DiscountRate)
			assert.Equal(t, 0.9, standard.Currencies["CNY"].DiscountRules[1].DiscountRate)
		}
	})
}

func TestDistributorManagementRequiresSuperAdmin(t *testing.T) {
	r, _, _ := setupTenantTestRouter()

	withRole := func(role string, handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_role", role)
			handler(c)
		}
	}

	r.POST("/api/tenants", withRole("admin", CreateTenant))
	r.GET("/api/tenants", withRole("accountant", ListTenants))
	r.PUT("/api/tenants/:id/features", withRole("admin", UpdateTenantFeatures))
	r.PUT("/api/tenants/:id", withRole("accountant", UpdateDistributor))

	reqBody := bytes.NewReader([]byte(`{"name":"Tenant X","slug":"tenant-x"}`))
	req, _ := http.NewRequest(http.MethodPost, "/api/tenants", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	req, _ = http.NewRequest(http.MethodGet, "/api/tenants", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	reqBody = bytes.NewReader([]byte(`{"features":{"gallery":true}}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id/features", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	reqBody = bytes.NewReader([]byte(`{"name":"Mutated Tenant"}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestDistributorManagementAllowsSuperAdmin(t *testing.T) {
	r, _, _ := setupTenantTestRouter()

	withRole := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_role", "super_admin")
			handler(c)
		}
	}

	r.POST("/api/tenants", withRole(CreateTenant))
	r.GET("/api/tenants", withRole(ListTenants))
	r.PUT("/api/tenants/:id/features", withRole(UpdateTenantFeatures))
	r.PUT("/api/tenants/:id", withRole(UpdateDistributor))

	reqBody := bytes.NewReader([]byte(`{"name":"Tenant X","slug":"tenant-x","description":"desc","region_id":"shanghai","group_id":"bund"}`))
	req, _ := http.NewRequest(http.MethodPost, "/api/tenants", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusCreated, w.Code)

	req, _ = http.NewRequest(http.MethodGet, "/api/tenants", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	reqBody = bytes.NewReader([]byte(`{"features":{"gallery":true}}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id/features", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	reqBody = bytes.NewReader([]byte(`{"name":"Renamed Tenant"}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	reqBody = bytes.NewReader([]byte(`{"slug":"tenant-renamed"}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var tenant models.Tenant
	assert.NoError(t, database.DB.First(&tenant, "id = ?", "test-tenant-id").Error)
	assert.Equal(t, "tenant-renamed", tenant.Slug)
}

func TestOperatorMQTTGroupIDsAreUniqueAcrossRegions(t *testing.T) {
	router, tenantID, _ := setupTenantTestRouter()
	router.POST("/operators", withStationActor("", "super_admin"), CreateTenant)
	router.PUT("/operators/:id", withStationActor("", "super_admin"), UpdateDistributor)
	call := func(method, path, body string, status int) {
		t.Helper()
		response := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, request)
		assert.Equal(t, status, response.Code, response.Body.String())
	}
	call(http.MethodPost, "/operators", `{"name":"East","slug":"demo-east","region_id":"cn-east","group_id":"demo"}`, http.StatusCreated)
	call(http.MethodPost, "/operators", `{"name":"South","slug":"demo-south","region_id":"cn-south","group_id":"demo"}`, http.StatusConflict)
	call(http.MethodPost, "/operators", `{"name":"South","slug":"demo-south","region_id":"cn-south","group_id":"cn-east"}`, http.StatusConflict)
	call(http.MethodPost, "/operators", `{"name":"South","slug":"demo-south","region_id":"demo","group_id":"demo-south"}`, http.StatusConflict)
	call(http.MethodPost, "/operators", `{"name":"South","slug":"demo-south","region_id":"cn-east","group_id":"demo-south"}`, http.StatusCreated)
	call(http.MethodPut, "/operators/"+tenantID, `{"region_id":"cn-south","group_id":"demo"}`, http.StatusConflict)
	call(http.MethodPut, "/operators/"+tenantID, `{"region_id":"cn-south","group_id":"demo-south-2"}`, http.StatusOK)
}

func TestListTenantsExcludesSoftDeletedUsersFromCounts(t *testing.T) {
	r, tenantID, _ := setupTenantTestRouter()
	r.GET("/api/tenants", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		ListTenants(c)
	})

	assert.NoError(t, database.DB.Create(&models.User{
		ID:       "super-admin-user-id",
		Email:    "superadmin",
		Role:     "super_admin",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Delete(&models.User{}, "id = ?", "regular-user-id").Error)
	var firstTenant models.Tenant
	assert.NoError(t, database.DB.First(&firstTenant, "id = ?", tenantID).Error)
	assert.NoError(t, database.DB.Create(&models.Tenant{ID: "second-tenant", Slug: "second-tenant", Name: "Second tenant", CreatedAt: firstTenant.CreatedAt.Add(time.Hour)}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/tenants?page=1&page_size=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Tenants []struct {
			ID        string `json:"id"`
			UserCount int64  `json:"user_count"`
		} `json:"tenants"`
		Total    int64 `json:"total"`
		Page     int   `json:"page"`
		PageSize int   `json:"page_size"`
		Pages    int   `json:"pages"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Tenants, 1)
	assert.GreaterOrEqual(t, resp.Total, int64(2))
	assert.Equal(t, 1, resp.Page)
	assert.Equal(t, 1, resp.PageSize)
	assert.GreaterOrEqual(t, resp.Pages, 2)
	for _, tenant := range resp.Tenants {
		if tenant.ID == tenantID {
			assert.EqualValues(t, 1, tenant.UserCount)
			return
		}
	}
	t.Fatalf("tenant %s not found in response: %+v", tenantID, resp.Tenants)
}

func TestDistributorManagementRejectsReservedTenantSlug(t *testing.T) {
	r, _, _ := setupTenantTestRouter()

	withRole := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_role", "super_admin")
			handler(c)
		}
	}

	r.POST("/api/tenants", withRole(CreateTenant))
	r.PUT("/api/tenants/:id", withRole(UpdateDistributor))

	reqBody := bytes.NewReader([]byte(`{"name":"API Tenant","slug":"api"}`))
	req, _ := http.NewRequest(http.MethodPost, "/api/tenants", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	reqBody = bytes.NewReader([]byte(`{"slug":"admin"}`))
	req, _ = http.NewRequest(http.MethodPut, "/api/tenants/test-tenant-id", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCreateOperatorCreatesUsernameOwnerAndUsesOperatorResponseAliases(t *testing.T) {
	r, _, _ := setupTenantTestRouter()
	r.POST("/api/operators", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		CreateTenant(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/operators", bytes.NewBufferString(`{"name":"Frame Studio","slug":"frame-studio","region_id":"shanghai","group_id":"bund","owner_username":"owner","owner_password":"secret123"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)
	var response struct {
		Operator struct {
			ID   string `json:"id"`
			Slug string `json:"slug"`
		} `json:"operator"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.NotEmpty(t, response.Operator.ID)
	assert.Equal(t, "frame-studio", response.Operator.Slug)

	var owner models.User
	assert.NoError(t, database.DB.Where("tenant_id = ?", response.Operator.ID).First(&owner).Error)
	assert.Equal(t, managedLoginEmail("owner"), owner.Email)
	assert.Equal(t, "admin", owner.Role)
	assert.NotNil(t, owner.PasswordHash)
}
