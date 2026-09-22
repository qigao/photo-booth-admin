package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func setupPrinterJobTestRouter() (*gin.Engine, func()) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	SetPrintJobDownloadStorage(&MockStorage{Objects: map[string][]byte{
		"beijing/great-wall/users/user-a/photos/img-a.jpg": []byte("printable-image-a"),
	}})

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	database.DB = db
	originalStorage := printJobDownloadStorage
	db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.StorageAsset{},
		&models.Image{},
		&models.PrinterDevice{},
		&models.PrintOrder{},
		&models.PrintOrderItem{},
		&models.PrintJob{},
	)

	_ = db.Create(&models.Tenant{ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a"}).Error
	_ = db.Create(&models.Tenant{ID: "tenant-b", Name: "Tenant B", Slug: "tenant-b"}).Error
	_ = db.Create(&models.User{ID: "admin-a", Email: "admin-a@test", TenantID: "tenant-a", Role: "admin"}).Error
	_ = db.Create(&models.User{ID: "store-a", Email: "store-a@test", TenantID: "tenant-a", Role: "printer_store"}).Error
	_ = db.Create(&models.User{ID: "store-b", Email: "store-b@test", TenantID: "tenant-b", Role: "printer_store"}).Error
	_ = db.Create(&models.User{ID: "user-a", Email: "user-a@test", TenantID: "tenant-a", Role: "user"}).Error
	_ = db.Create(&models.Image{
		ID:         "img-a",
		UserID:     "user-a",
		TenantID:   "tenant-a",
		URL:        "/api/media/beijing/great-wall/users/user-a/photos/img-a.jpg",
		StorageKey: "beijing/great-wall/users/user-a/photos/img-a.jpg",
	}).Error
	_ = db.Create(&models.StorageAsset{
		ID:                 "asset-img-a",
		TenantID:           "tenant-a",
		OwnerType:          models.StorageAssetOwnerUser,
		OwnerID:            "user-a",
		AssetType:          models.StorageAssetTypePhoto,
		Bucket:             "default",
		StorageKey:         "beijing/great-wall/users/user-a/photos/img-a.jpg",
		ContentType:        "image/jpeg",
		SHA256:             "sha256-a",
		Status:             models.StorageAssetStatusReady,
		Visibility:         models.StorageAssetVisibilityPrivate,
		SourceResourceType: "image",
		SourceResourceID:   "img-a",
		CreatedByUserID:    "user-a",
	}).Error
	_ = db.Create(&models.PrintOrder{ID: "ord-a", UserID: "user-a", TenantID: "tenant-a", StoreID: "store-a", Status: "paid"}).Error
	_ = db.Create(&models.PrintOrderItem{ID: "item-a", PrintOrderID: "ord-a", ImageID: "img-a", Quantity: 2, Size: "4x6"}).Error
	_ = db.Create(&models.PrinterDevice{ID: "printer-a", TenantID: "tenant-a", StoreID: "store-a", Name: "A", Identifier: "printer-a", IsDefault: true}).Error
	_ = db.Create(&models.PrinterDevice{ID: "printer-b", TenantID: "tenant-b", StoreID: "store-b", Name: "B", Identifier: "printer-b", IsDefault: true}).Error
	_ = db.Create(&models.PrintJob{
		ID:               "job-a",
		TenantID:         "tenant-a",
		OrderID:          "ord-a",
		PrintOrderItemID: "item-a",
		StoreID:          "store-a",
		PrinterDeviceID:  stringPtr("printer-a"),
		ImageID:          "img-a",
		SourceURL:        "https://cdn.example.com/img-a.jpg",
		Copies:           2,
		Size:             "4x6",
		Status:           "queued",
	}).Error
	_ = db.Create(&models.PrintOrder{ID: "ord-b", UserID: "user-a", TenantID: "tenant-b", StoreID: "store-b", Status: "paid"}).Error
	_ = db.Create(&models.PrintOrderItem{ID: "item-b", PrintOrderID: "ord-b", ImageID: "img-a", Quantity: 1, Size: "4x6"}).Error
	_ = db.Create(&models.PrintJob{
		ID:               "job-b",
		TenantID:         "tenant-b",
		OrderID:          "ord-b",
		PrintOrderItemID: "item-b",
		StoreID:          "store-b",
		PrinterDeviceID:  stringPtr("printer-b"),
		ImageID:          "img-a",
		SourceURL:        "https://cdn.example.com/img-a.jpg",
		Copies:           1,
		Size:             "4x6",
		Status:           "queued",
	}).Error

	cleanup := func() {
		database.DB = originalDB
		printJobDownloadStorage = originalStorage
	}

	return r, cleanup
}

func stringPtr(value string) *string {
	return &value
}

func TestListPrintJobsScopesPrinterStoreToOwnStore(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	r.GET("/api/printer/jobs", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ListPrintJobs(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/printer/jobs", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Jobs []models.PrintJob `json:"jobs"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Jobs, 1) {
		assert.Equal(t, "job-a", resp.Jobs[0].ID)
		assert.Equal(t, "store-a", resp.Jobs[0].StoreID)
	}
}

func TestUpdatePrintJobStatusClaimsOwnStoreJob(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	r.PUT("/api/printer/jobs/:id/status", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintJobStatus(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/printer/jobs/job-a/status", bytes.NewBufferString(`{"status":"printing"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "printing", job.Status)
	if assert.NotNil(t, job.ClaimedByUserID) {
		assert.Equal(t, "store-a", *job.ClaimedByUserID)
	}
	assert.NotNil(t, job.ClaimedAt)
	assert.NotNil(t, job.StartedAt)

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "printing", device.Status)
	assert.NotNil(t, device.LastSeen)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "ord-a").Error)
	assert.Equal(t, "processing", order.Status)
}

func TestAssignPrintJobPrinterDeviceRejectsForeignStoreDevice(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	r.PUT("/api/printer/jobs/:id/device", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		AssignPrintJobPrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/printer/jobs/job-a/device", bytes.NewBufferString(`{"printer_device_id":"printer-b"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestClaimPrintJobClaimsQueuedJobForOwnDevice(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()
	t.Setenv("JWT_SECRET", "test-secret")

	r.POST("/api/printer/jobs/claim", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ClaimPrintJob(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/jobs/claim", bytes.NewBufferString(`{"printer_device_id":"printer-a"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Job      *models.PrintJob `json:"job"`
		Download map[string]any   `json:"download"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.NotNil(t, resp.Job) {
		assert.Equal(t, "job-a", resp.Job.ID)
		assert.Equal(t, "claimed", resp.Job.Status)
		if assert.NotNil(t, resp.Job.PrinterDeviceID) {
			assert.Equal(t, "printer-a", *resp.Job.PrinterDeviceID)
		}
	}
	assert.Equal(t, "backend_token", resp.Download["mode"])
	assert.Contains(t, resp.Download["url"], "/api/printer/jobs/job-a/download?token=")
	assert.Equal(t, "sha256-a", resp.Download["sha256"])

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "claimed", job.Status)
	if assert.NotNil(t, job.ClaimedByUserID) {
		assert.Equal(t, "store-a", *job.ClaimedByUserID)
	}
	assert.NotNil(t, job.ClaimedAt)

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "busy", device.Status)
	if assert.NotNil(t, device.LastSeen) {
		assert.WithinDuration(t, time.Now(), *device.LastSeen, 3*time.Second)
	}

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "ord-a").Error)
	assert.Equal(t, "processing", order.Status)
}

func TestDownloadPrintJobRedirectsToPresignedURLForClaimedDevice(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()
	t.Setenv("JWT_SECRET", "test-secret")

	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Where("id = ?", "job-a").Updates(map[string]any{
		"status":            "claimed",
		"printer_device_id": "printer-a",
	}).Error)

	token, err := signPrintJobDownloadToken("job-a", "printer-a", "tenant-a", "store-a")
	assert.NoError(t, err)

	r.GET("/api/printer/jobs/:id/download", DownloadPrintJob)

	req := httptest.NewRequest(http.MethodGet, "/api/printer/jobs/job-a/download?token="+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/users/user-a/photos/img-a.jpg", w.Header().Get("Location"))

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "downloading", job.Status)
	assert.NoError(t, database.DB.Model(&job).Update("status", "claimed").Error)
	printJobDownloadStorage.(*MockStorage).PresignedGetErr = errors.New("RustFS unavailable")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "claimed", job.Status)
}

func TestDownloadPrintJobRejectsWrongPrinterBinding(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()
	t.Setenv("JWT_SECRET", "test-secret")

	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Where("id = ?", "job-a").Updates(map[string]any{
		"status":            "claimed",
		"printer_device_id": "printer-a",
	}).Error)

	token, err := signPrintJobDownloadToken("job-a", "printer-b", "tenant-a", "store-a")
	assert.NoError(t, err)

	r.GET("/api/printer/jobs/:id/download", DownloadPrintJob)

	req := httptest.NewRequest(http.MethodGet, "/api/printer/jobs/job-a/download?token="+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestDownloadPrintJobFailsWithoutStorageKey(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()
	t.Setenv("JWT_SECRET", "test-secret")

	assert.NoError(t, database.DB.Model(&models.Image{}).Where("id = ?", "img-a").Updates(map[string]any{
		"storage_key": "",
		"url":         "https://cdn.example.com/storage-missing.jpg",
	}).Error)
	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Where("id = ?", "job-a").Updates(map[string]any{
		"status":            "claimed",
		"printer_device_id": "printer-a",
		"source_url":        "https://cdn.example.com/storage-missing.jpg",
	}).Error)

	token, err := signPrintJobDownloadToken("job-a", "printer-a", "tenant-a", "store-a")
	assert.NoError(t, err)

	r.GET("/api/printer/jobs/:id/download", DownloadPrintJob)

	req := httptest.NewRequest(http.MethodGet, "/api/printer/jobs/job-a/download?token="+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFailedDependency, w.Code)
	assert.Contains(t, w.Body.String(), "missing a storage key")

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "claimed", job.Status)
}

func TestReleasePrintJobRequeuesOwnClaim(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	now := time.Now().Add(-time.Minute)
	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Where("id = ?", "job-a").Updates(map[string]interface{}{
		"status":             "printing",
		"claimed_by_user_id": "store-a",
		"claimed_at":         now,
		"started_at":         now,
	}).Error)

	r.POST("/api/printer/jobs/:id/release", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ReleasePrintJob(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/jobs/job-a/release", bytes.NewBufferString(`{"last_error":"printer warming up"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "queued", job.Status)
	assert.Nil(t, job.ClaimedByUserID)
	assert.Nil(t, job.ClaimedAt)
	assert.Nil(t, job.StartedAt)
	assert.Nil(t, job.CompletedAt)
	if assert.NotNil(t, job.LastError) {
		assert.Equal(t, "printer warming up", *job.LastError)
	}

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "active", device.Status)
	assert.NotNil(t, device.LastSeen)
}

func TestClaimPrintJobWithoutQueuedWorkLeavesPrinterActive(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Model(&models.PrintJob{}).Where("id = ?", "job-a").Update("status", "completed").Error)

	r.POST("/api/printer/jobs/claim", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ClaimPrintJob(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/jobs/claim", bytes.NewBufferString(`{"printer_device_id":"printer-a"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Job *models.PrintJob `json:"job"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Nil(t, resp.Job)

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "active", device.Status)
	assert.NotNil(t, device.LastSeen)
}

func TestUpdatePrintJobStatusMarksOrderPrintedWhenAllJobsComplete(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	r.PUT("/api/printer/jobs/:id/status", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintJobStatus(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/printer/jobs/job-a/status", bytes.NewBufferString(`{"status":"completed"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "ord-a").Error)
	assert.Equal(t, "printed", order.Status)
}

func TestUpdatePrintJobStatusKeepsOrderProcessingUntilAllJobsComplete(t *testing.T) {
	r, cleanup := setupPrinterJobTestRouter()
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrintOrderItem{
		ID:           "item-a2",
		PrintOrderID: "ord-a",
		ImageID:      "img-a",
		Quantity:     1,
		Size:         "5x7",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintJob{
		ID:               "job-a2",
		TenantID:         "tenant-a",
		OrderID:          "ord-a",
		PrintOrderItemID: "item-a2",
		StoreID:          "store-a",
		PrinterDeviceID:  stringPtr("printer-a"),
		ImageID:          "img-a",
		SourceURL:        "https://cdn.example.com/img-a.jpg",
		Copies:           1,
		Size:             "5x7",
		Status:           "queued",
	}).Error)

	r.PUT("/api/printer/jobs/:id/status", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrintJobStatus(c)
	})

	req := httptest.NewRequest(http.MethodPut, "/api/printer/jobs/job-a/status", bytes.NewBufferString(`{"status":"completed"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "ord-a").Error)
	assert.Equal(t, "processing", order.Status)
}
