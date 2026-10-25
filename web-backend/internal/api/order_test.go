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
	"github.com/stretchr/testify/require"
)

func setupOrderTestRouter() (*gin.Engine, func()) {
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.MQTTPrincipal{},
		&models.Image{},
		&models.Album{},
		&models.Station{},
		&models.PrinterDevice{},
		&models.DevicePrintSetting{},
		&models.PrintOrder{},
		&models.PrintOrderItem{},
		&models.PrintJob{},
		&models.PrintFulfillment{},
		&models.PrintCompensation{},
		&models.AuditLog{},
	)
	db.Exec("CREATE TABLE IF NOT EXISTS album_images (album_id text NOT NULL, image_id text NOT NULL, PRIMARY KEY (album_id, image_id))")
	db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))")
	_ = db.Create(&models.Tenant{
		ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error
	_ = db.Create(&models.Tenant{
		ID: "tenant-b", Name: "Tenant B", Slug: "tenant-b",
		RegionID: "shanghai", GroupID: "bund",
	}).Error

	cleanup := func() {
		database.DB = originalDB
	}

	return r, cleanup
}

func TestListPrinterStoresScopesToTenant(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()
	startFlowieMock(t)

	r.GET("/api/orders/stores", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		ListPrinterStores(c)
	})

	database.DB.Create(&models.User{ID: "store-a", Email: "a@store.test", Role: "printer_store", TenantID: "tenant-a"})
	database.DB.Create(&models.User{ID: "store-b", Email: "b@store.test", Role: "printer_store", TenantID: "tenant-b"})

	req := httptest.NewRequest("GET", "/api/orders/stores", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Stores []struct {
			ID string `json:"id"`
		} `json:"stores"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Len(t, resp.Stores, 1)
	assert.Equal(t, "store-a", resp.Stores[0].ID)
}

func TestListPrinterStoresRejectsPrinterStoreRole(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.GET("/api/orders/stores", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ListPrinterStores(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/orders/stores", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestOrderImageViewURLUsesOrderAccessBoundary(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	handler := NewImageHandler(&MockStorage{Objects: map[string][]byte{}})
	r.GET("/api/orders/:id/items/:imageId/view-url", func(c *gin.Context) {
		c.Set("user_id", c.GetHeader("X-Test-User"))
		c.Set("user_role", c.GetHeader("X-Test-Role"))
		c.Set("tenant_id", c.GetHeader("X-Test-Tenant"))
		handler.GetOrderImageViewURL(c)
	})

	title := "Order portrait"
	require.NoError(t, database.DB.Create(&models.Image{ID: "image-a", UserID: "customer-a", TenantID: "tenant-a", Title: &title, URL: "https://legacy.invalid/image-a", StorageKey: "tenant-a/orders/image-a.jpg"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-a", UserID: "customer-a", StoreID: "store-a", TenantID: "tenant-a", Status: "paid"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrderItem{ID: "item-a", PrintOrderID: "order-a", ImageID: "image-a", Quantity: 1, Size: "4x6"}).Error)

	tests := []struct {
		name, role, userID, tenantID string
		wantStatus                   int
	}{
		{name: "tenant admin", role: "admin", userID: "admin-a", tenantID: "tenant-a", wantStatus: http.StatusOK},
		{name: "assigned printer store", role: "printer_store", userID: "store-a", tenantID: "tenant-a", wantStatus: http.StatusOK},
		{name: "order owner", role: "user", userID: "customer-a", tenantID: "tenant-a", wantStatus: http.StatusOK},
		{name: "other printer store", role: "printer_store", userID: "store-b", tenantID: "tenant-a", wantStatus: http.StatusNotFound},
		{name: "other tenant admin", role: "admin", userID: "admin-b", tenantID: "tenant-b", wantStatus: http.StatusNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/orders/order-a/items/image-a/view-url", nil)
			req.Header.Set("X-Test-Role", tc.role)
			req.Header.Set("X-Test-User", tc.userID)
			req.Header.Set("X-Test-Tenant", tc.tenantID)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			assert.Equal(t, tc.wantStatus, w.Code)
			if tc.wantStatus == http.StatusOK {
				assert.Contains(t, w.Body.String(), `"url":"http://mock.com/presigned-get/tenant-a/orders/image-a.jpg"`)
				assert.Contains(t, w.Body.String(), `"original_ready":true`)
			}
		})
	}

	require.NoError(t, database.DB.Create(&models.Image{ID: "image-thumbnail", UserID: "customer-a", TenantID: "tenant-a", Title: &title, URL: "", StorageKey: "", ThumbnailStorageKey: "tenant-a/orders/image-thumbnail.jpg"}).Error)
	require.NoError(t, database.DB.Create(&models.PrintOrderItem{ID: "item-thumbnail", PrintOrderID: "order-a", ImageID: "image-thumbnail", Quantity: 1, Size: "4x6"}).Error)
	req := httptest.NewRequest(http.MethodGet, "/api/orders/order-a/items/image-thumbnail/view-url", nil)
	req.Header.Set("X-Test-Role", "admin")
	req.Header.Set("X-Test-User", "admin-a")
	req.Header.Set("X-Test-Tenant", "tenant-a")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"url":"http://mock.com/presigned-get/tenant-a/orders/image-thumbnail.jpg"`)
	assert.Contains(t, w.Body.String(), `"original_ready":false`)
}

func TestCreatePrintOrderRejectsForeignResources(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	title := "Image"
	database.DB.Create(&models.User{ID: "user-1", Email: "user1@test", Role: "user", TenantID: "tenant-a"})
	database.DB.Create(&models.User{ID: "store-a", Email: "store-a@test", Role: "printer_store", TenantID: "tenant-a"})
	database.DB.Create(&models.User{ID: "store-b", Email: "store-b@test", Role: "printer_store", TenantID: "tenant-b"})
	database.DB.Create(&models.Image{ID: "img-a", UserID: "user-1", TenantID: "tenant-a", Title: &title, URL: "http://img", StorageKey: "beijing/great-wall/users/user-1/photos/img-a.jpg"})
	database.DB.Create(&models.Image{ID: "img-b", UserID: "user-2", TenantID: "tenant-b", Title: &title, URL: "http://img", StorageKey: "shanghai/bund/users/user-2/photos/img-b.jpg"})

	t.Run("Rejects store from another tenant", func(t *testing.T) {
		reqBody := map[string]interface{}{
			"items": []map[string]interface{}{
				{"image_id": "img-a", "quantity": 1, "size": "4x6"},
			},
			"shipping_address": "123 Street",
			"store_id":         "store-b",
		}
		body, _ := json.Marshal(reqBody)
		req := httptest.NewRequest("POST", "/api/orders", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("Rejects images outside user scope", func(t *testing.T) {
		reqBody := map[string]interface{}{
			"items": []map[string]interface{}{
				{"image_id": "img-b", "quantity": 1, "size": "4x6"},
			},
			"shipping_address": "123 Street",
			"store_id":         "store-a",
		}
		body, _ := json.Marshal(reqBody)
		req := httptest.NewRequest("POST", "/api/orders", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestCreatePrintOrderAssignsDefaultPrinterDevice(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-1", Email: "user1@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-a", Email: "store-a@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-a", UserID: "user-1", TenantID: "tenant-a", Title: &title, URL: "http://img", StorageKey: "beijing/great-wall/users/user-1/photos/img-a.jpg"}).Error)
	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-a",
		TenantID:   "tenant-a",
		StoreID:    "store-a",
		Name:       "Front Counter Printer",
		Identifier: "printer-a",
		Status:     "active",
		IsDefault:  true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.DevicePrintSetting{DeviceID: "printer-a", TenantID: "tenant-a", Mode: "deferred", Copies: 3, EnabledPrinter: true, Revision: 4}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-a", "quantity": 1, "size": "4x6"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-a",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest("POST", "/api/orders", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusCreated, w.Code)

	var created models.PrintOrder
	assert.NoError(t, database.DB.Preload("PrinterDevice").First(&created, "store_id = ?", "store-a").Error)
	if assert.NotNil(t, created.PrinterDeviceID) {
		assert.Equal(t, "printer-a", *created.PrinterDeviceID)
	}
	assert.Equal(t, "deferred", created.PrintMode)
	assert.Equal(t, 3, created.PrintCopies)
	assert.Equal(t, 4, created.PrintSettingsRevision)
	assert.Equal(t, 5.0, created.TotalAmount)

	var jobs []models.PrintJob
	assert.NoError(t, database.DB.Where("order_id = ?", created.ID).Find(&jobs).Error)
	if assert.Len(t, jobs, 1) {
		assert.Equal(t, "printer-a", *jobs[0].PrinterDeviceID)
		assert.Equal(t, "queued", jobs[0].Status)
		assert.Equal(t, "", jobs[0].SourceURL)
	}
}

func TestCreatePrintOrderFailsWhenImageStorageKeyMissing(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-missing-storage")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-missing-storage", Email: "user-missing-storage@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-missing-storage", Email: "store-missing-storage@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:         "img-missing-storage",
		UserID:     "user-missing-storage",
		TenantID:   "tenant-a",
		Title:      &title,
		URL:        "http://img-missing-storage",
		StorageKey: "",
	}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-missing-storage", "quantity": 1, "size": "4x6"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-missing-storage",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/orders", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFailedDependency, w.Code)
	assert.Contains(t, w.Body.String(), "missing storage keys")

	var orderCount int64
	assert.NoError(t, database.DB.Model(&models.PrintOrder{}).Count(&orderCount).Error)
	assert.Equal(t, int64(0), orderCount)

	var jobCount int64
	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Count(&jobCount).Error)
	assert.Equal(t, int64(0), jobCount)
}

func TestCreatePrintOrderUsesTenantSizePricing(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-priced")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	customPricing, err := marshalTenantSizePricing(map[string]float64{
		"4x6":  6.5,
		"5x7":  9,
		"12in": 18,
	})
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Model(&models.Tenant{}).Where("id = ?", "tenant-a").Update("size_pricing", customPricing).Error)

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-priced", Email: "user-priced@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-priced", Email: "store-priced@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-priced-a", UserID: "user-priced", TenantID: "tenant-a", Title: &title, URL: "http://img-priced-a", StorageKey: "beijing/great-wall/users/user-priced/photos/img-priced-a.jpg"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-priced-b", UserID: "user-priced", TenantID: "tenant-a", Title: &title, URL: "http://img-priced-b", StorageKey: "beijing/great-wall/users/user-priced/photos/img-priced-b.jpg"}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-priced-a", "quantity": 2, "size": "4x6"},
			{"image_id": "img-priced-b", "quantity": 1, "size": "5x7"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-priced",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/orders", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusCreated, w.Code)

	var created models.PrintOrder
	assert.NoError(t, database.DB.Preload("Items").First(&created, "store_id = ?", "store-priced").Error)
	assert.Equal(t, 22.0, created.TotalAmount)
}

func TestCreatePrintOrderAppliesTenantSizeDiscountRules(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-discounted")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	customPricing, err := marshalTenantSizePricing(map[string]float64{
		"4x6":  10,
		"5x7":  8,
		"12in": 20,
	})
	assert.NoError(t, err)
	customDiscountRules, err := marshalTenantSizeDiscountRules(map[string][]TenantSizeDiscountRule{
		"4x6": {
			{MinQuantity: 1, DiscountRate: 1},
			{MinQuantity: 3, DiscountRate: 0.95},
			{MinQuantity: 5, DiscountRate: 0.8},
		},
		"5x7": {
			{MinQuantity: 1, DiscountRate: 1},
			{MinQuantity: 3, DiscountRate: 0.9},
			{MinQuantity: 5, DiscountRate: 0.75},
		},
		"12in": {
			{MinQuantity: 1, DiscountRate: 1},
			{MinQuantity: 3, DiscountRate: 0.88},
			{MinQuantity: 5, DiscountRate: 0.7},
		},
	})
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Model(&models.Tenant{}).Where("id = ?", "tenant-a").Updates(map[string]interface{}{
		"size_pricing":        customPricing,
		"size_discount_rules": customDiscountRules,
	}).Error)

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-discounted", Email: "user-discounted@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-discounted", Email: "store-discounted@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-discount-a", UserID: "user-discounted", TenantID: "tenant-a", Title: &title, URL: "http://img-discount-a", StorageKey: "beijing/great-wall/users/user-discounted/photos/img-discount-a.jpg"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-discount-b", UserID: "user-discounted", TenantID: "tenant-a", Title: &title, URL: "http://img-discount-b", StorageKey: "beijing/great-wall/users/user-discounted/photos/img-discount-b.jpg"}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-discount-a", "quantity": 3, "size": "4x6"},
			{"image_id": "img-discount-b", "quantity": 5, "size": "5x7"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-discounted",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/orders", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusCreated, w.Code)

	var created models.PrintOrder
	assert.NoError(t, database.DB.Preload("Items").First(&created, "store_id = ?", "store-discounted").Error)
	assert.Equal(t, 58.5, created.TotalAmount)
}

func TestCreatePrintOrderRejectsUnsupportedSize(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.POST("/api/orders", func(c *gin.Context) {
		c.Set("user_id", "user-unsupported-size")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		CreatePrintOrder(c)
	})

	customPricing, err := marshalTenantSizePricing(map[string]float64{
		"4x6": 6.5,
	})
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Model(&models.Tenant{}).Where("id = ?", "tenant-a").Update("size_pricing", customPricing).Error)

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-unsupported-size", Email: "user-unsupported-size@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-unsupported-size", Email: "store-unsupported-size@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-unsupported-size", UserID: "user-unsupported-size", TenantID: "tenant-a", Title: &title, URL: "http://img-unsupported-size", StorageKey: "beijing/great-wall/users/user-unsupported-size/photos/img-unsupported-size.jpg"}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-unsupported-size", "quantity": 1, "size": "12in"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-unsupported-size",
	}
	body, _ := json.Marshal(reqBody)
	req := httptest.NewRequest(http.MethodPost, "/api/orders", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "Unsupported print size")
}

func TestGetPrintOrderRestrictsPrinterStoreToAssignedOrders(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.GET("/api/orders/:id", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		GetPrintOrder(c)
	})

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-printer-a",
		UserID:   "user-1",
		TenantID: "tenant-a",
		StoreID:  "store-b",
		Status:   "created",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/orders/order-printer-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetPrintOrderIncludesFulfillmentHistory(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()
	assert.NoError(t, database.DB.AutoMigrate(&models.PrintFulfillment{}))

	r.GET("/api/orders/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		GetPrintOrder(c)
	})
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-with-fulfillment", TenantID: "tenant-a", Status: "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintFulfillment{
		ID: "order-with-fulfillment:trident:1", TenantID: "tenant-a", OrderID: "order-with-fulfillment",
		SourceDeviceID: "camera-a", TargetDeviceID: "printer-a", TargetOwnerType: models.MQTTPrincipalOwnerPrinter,
		SourceEventID: "source-1", CommandMessageID: "command-1", OperationID: "order-with-fulfillment:print",
		Generation: printFulfillmentGeneration, AggregateSequence: 1, Status: models.PrintFulfillmentCompleted,
		Manifest: []byte(`{"schema":"image_mcp.order.v1","order_id":"order-with-fulfillment"}`),
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/orders/order-with-fulfillment", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var response map[string]interface{}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	fulfillments, ok := response["print_fulfillments"].([]interface{})
	if assert.True(t, ok) {
		assert.Len(t, fulfillments, 1)
		assert.Equal(t, "order-with-fulfillment:trident:1", fulfillments[0].(map[string]interface{})["id"])
	}
}

func TestGetPrintOrderRejectsAccountant(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.GET("/api/orders/:id", func(c *gin.Context) {
		c.Set("user_id", "acct-a")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		GetPrintOrder(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/orders/order-any", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCreatePrintOrderRestrictsOperatorsToOwnImages(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	title := "Image"
	assert.NoError(t, database.DB.Create(&models.User{ID: "tenant-admin-own-scope", Email: "admin-own-scope@test", Role: "admin", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "store-own-scope", Email: "store-own-scope@test", Role: "printer_store", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.User{ID: "user-own-scope", Email: "user-own-scope@test", Role: "user", TenantID: "tenant-a"}).Error)
	assert.NoError(t, database.DB.Create(&models.Image{ID: "img-user-own-scope", UserID: "user-own-scope", TenantID: "tenant-a", Title: &title, URL: "http://img-user-own-scope", StorageKey: "beijing/great-wall/users/user-own-scope/photos/img-user-own-scope.jpg"}).Error)

	reqBody := map[string]interface{}{
		"items": []map[string]interface{}{
			{"image_id": "img-user-own-scope", "quantity": 1, "size": "4x6"},
		},
		"shipping_address": "123 Street",
		"store_id":         "store-own-scope",
	}
	body, _ := json.Marshal(reqBody)

	t.Run("admin cannot order another user's image", func(t *testing.T) {
		r.POST("/api/orders/admin", func(c *gin.Context) {
			c.Set("user_id", "tenant-admin-own-scope")
			c.Set("user_role", "admin")
			c.Set("tenant_id", "tenant-a")
			CreatePrintOrder(c)
		})

		req := httptest.NewRequest(http.MethodPost, "/api/orders/admin", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("printer store cannot order another user's image", func(t *testing.T) {
		r.POST("/api/orders/store", func(c *gin.Context) {
			c.Set("user_id", "store-own-scope")
			c.Set("user_role", "printer_store")
			c.Set("tenant_id", "tenant-a")
			CreatePrintOrder(c)
		})

		req := httptest.NewRequest(http.MethodPost, "/api/orders/store", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestListPrintOrdersScopesByRole(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-user-a1",
		UserID:   "user-a1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-user-a2",
		UserID:   "user-a2",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "processing",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-user-b1",
		UserID:   "user-b1",
		TenantID: "tenant-b",
		StoreID:  "store-b",
		Status:   "created",
	}).Error)

	r.GET("/api/orders/user", func(c *gin.Context) {
		c.Set("user_id", "user-a1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		ListPrintOrders(c)
	})
	r.GET("/api/orders/admin", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		ListPrintOrders(c)
	})
	r.GET("/api/orders/printer", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ListPrintOrders(c)
	})
	r.GET("/api/orders/super", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		ListPrintOrders(c)
	})

	t.Run("user sees only own orders", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/orders/user", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Orders []models.PrintOrder `json:"orders"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		if assert.Len(t, resp.Orders, 1) {
			assert.Equal(t, "order-user-a1", resp.Orders[0].ID)
		}
	})

	t.Run("admin sees all tenant orders", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/orders/admin", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Orders []models.PrintOrder `json:"orders"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		if assert.Len(t, resp.Orders, 2) {
			assert.ElementsMatch(t, []string{"order-user-a1", "order-user-a2"}, []string{resp.Orders[0].ID, resp.Orders[1].ID})
		}
	})

	t.Run("printer store sees only assigned tenant orders", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/orders/printer", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Orders []models.PrintOrder `json:"orders"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		if assert.Len(t, resp.Orders, 2) {
			assert.ElementsMatch(t, []string{"order-user-a1", "order-user-a2"}, []string{resp.Orders[0].ID, resp.Orders[1].ID})
		}
	})

	t.Run("super admin can scope to target tenant", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/orders/super?tenant_id=tenant-b", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Orders []models.PrintOrder `json:"orders"`
		}
		assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		if assert.Len(t, resp.Orders, 1) {
			assert.Equal(t, "order-user-b1", resp.Orders[0].ID)
		}
	})
}

func TestListPrintOrdersRejectsAccountant(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.GET("/api/orders/accountant", func(c *gin.Context) {
		c.Set("user_id", "acct-a")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		ListPrintOrders(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/orders/accountant", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGetPrintOrderSuperAdminHonorsSelectedTenant(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.GET("/api/orders/:id", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		GetPrintOrder(c)
	})
	assert.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-detail-a", TenantID: "tenant-a", Status: "paid"}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-detail-b", TenantID: "tenant-b", Status: "paid"}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/orders/order-detail-b?tenant_id=tenant-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	req = httptest.NewRequest(http.MethodGet, "/api/orders/order-detail-b?tenant_id=tenant-b", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestListPrintOrdersFiltersOverviewScope(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()
	require.NoError(t, database.DB.AutoMigrate(&models.Payment{}))

	dayStart := time.Date(2026, 9, 12, 16, 0, 0, 0, time.UTC)
	dayEnd := dayStart.Add(24 * time.Hour)
	stationA := models.Station{ID: "overview-order-device-a", TenantID: "tenant-a", Name: "Shop A booth", Location: "shop-a"}
	stationB := models.Station{ID: "overview-order-device-b", TenantID: "tenant-a", Name: "Shop B booth", Location: "shop-b"}
	require.NoError(t, database.DB.Create(&stationA).Error)
	require.NoError(t, database.DB.Create(&stationB).Error)
	createOrder := func(id, deviceID, paymentID string, createdAt time.Time) {
		require.NoError(t, database.DB.Create(&models.PrintOrder{ID: id, TenantID: "tenant-a", DeviceID: deviceID, PaymentID: paymentID, Status: "paid", CreatedAt: createdAt, UpdatedAt: createdAt}).Error)
	}
	createPayment := func(id, orderID, currency, environment string, createdAt time.Time) {
		require.NoError(t, database.DB.Create(&models.Payment{ID: id, OrderID: orderID, TenantID: "tenant-a", Provider: "paypal", Currency: currency, PaymentEnvironment: environment, Amount: 10, Status: "success", CreatedAt: createdAt, UpdatedAt: createdAt}).Error)
	}
	inside := dayStart.Add(2 * time.Hour)
	createOrder("overview-order-include", stationA.ID, "overview-payment-include", inside)
	createPayment("overview-payment-include", "overview-order-include", "USD", "production", inside)
	createOrder("overview-order-source", stationA.ID, "overview-payment-source", inside)
	createPayment("overview-payment-source", "overview-order-source", "USD", "sandbox", inside)
	createOrder("overview-order-location", stationB.ID, "overview-payment-location", inside)
	createPayment("overview-payment-location", "overview-order-location", "USD", "production", inside)
	createOrder("overview-order-currency", stationA.ID, "overview-payment-currency", inside)
	createPayment("overview-payment-currency", "overview-order-currency", "CNY", "production", inside)
	outside := dayEnd.Add(time.Hour)
	createOrder("overview-order-time", stationA.ID, "overview-payment-time", outside)
	createPayment("overview-payment-time", "overview-order-time", "USD", "production", outside)

	r.GET("/api/orders/admin-scope", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		ListPrintOrders(c)
	})
	request := httptest.NewRequest(http.MethodGet, "/api/orders/admin-scope?page=1&page_size=20&location_id=shop-a&start_at=2026-09-12T16:00:00Z&end_at=2026-09-13T16:00:00Z&currency=USD&source=channel", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	assert.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Total  int                 `json:"total"`
		Orders []models.PrintOrder `json:"orders"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, 1, body.Total)
	if assert.Len(t, body.Orders, 1) {
		assert.Equal(t, "overview-order-include", body.Orders[0].ID)
	}
}

func TestUpdatePrintOrderStatusEnforcesRoleAndScope(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-status-a",
		UserID:   "user-a1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-status-b",
		UserID:   "user-b1",
		TenantID: "tenant-b",
		StoreID:  "store-b",
		Status:   "created",
	}).Error)

	r.PUT("/api/orders/user/:id/status", func(c *gin.Context) {
		c.Set("user_id", "user-a1")
		c.Set("user_role", "user")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintOrderStatus(c)
	})
	r.PUT("/api/orders/accountant/:id/status", func(c *gin.Context) {
		c.Set("user_id", "acct-a")
		c.Set("user_role", "accountant")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintOrderStatus(c)
	})
	r.PUT("/api/orders/printer/:id/status", func(c *gin.Context) {
		c.Set("user_id", "store-x")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintOrderStatus(c)
	})
	r.PUT("/api/orders/admin/:id/status", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintOrderStatus(c)
	})

	body := bytes.NewReader([]byte(`{"status":"received"}`))
	req := httptest.NewRequest(http.MethodPut, "/api/orders/user/order-status-a/status", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body = bytes.NewReader([]byte(`{"status":"received"}`))
	req = httptest.NewRequest(http.MethodPut, "/api/orders/accountant/order-status-a/status", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body = bytes.NewReader([]byte(`{"status":"received"}`))
	req = httptest.NewRequest(http.MethodPut, "/api/orders/printer/order-status-a/status", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	body = bytes.NewReader([]byte(`{"status":"received"}`))
	req = httptest.NewRequest(http.MethodPut, "/api/orders/admin/order-status-b/status", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdatePrintOrderStatusAllowsPaidToReceivedTransition(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-paid-transition",
		UserID:   "user-a1",
		TenantID: "tenant-a",
		StoreID:  "store-a",
		Status:   "paid",
	}).Error)

	r.PUT("/api/orders/printer/:id/status", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintOrderStatus(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/orders/printer/order-paid-transition/status", bytes.NewReader([]byte(`{"status":"received"}`)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusOK, w.Code)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-paid-transition").Error)
	assert.Equal(t, "received", order.Status)
}

func TestUpdatePrintOrderStatusSuperAdminHonorsSelectedTenant(t *testing.T) {
	r, cleanup := setupOrderTestRouter()
	defer cleanup()

	r.PUT("/api/orders/super/:id/status", func(c *gin.Context) {
		c.Set("user_id", "super-1")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		UpdatePrintOrderStatus(c)
	})
	assert.NoError(t, database.DB.Create(&models.PrintOrder{ID: "order-status-scoped", TenantID: "tenant-b", Status: "created"}).Error)
	body := bytes.NewReader([]byte(`{"status":"received"}`))
	req := httptest.NewRequest(http.MethodPut, "/api/orders/super/order-status-scoped/status?tenant_id=tenant-a", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	body = bytes.NewReader([]byte(`{"status":"received"}`))
	req = httptest.NewRequest(http.MethodPut, "/api/orders/super/order-status-scoped/status?tenant_id=tenant-b", body)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}
