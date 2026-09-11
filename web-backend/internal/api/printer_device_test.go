package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func setupPrinterDeviceTestRouter(t *testing.T) (*gin.Engine, func()) {
	t.Helper()
	startFlowieMock(t)
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "")
	gin.SetMode(gin.TestMode)
	r := gin.New()

	db, _ := database.NewTestConnection()
	originalDB := database.DB
	originalConfigDB := database.ConfigDB
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(
		&models.SystemConfig{},
		&models.Tenant{},
		&models.User{},
		&models.MQTTPrincipal{},
		&models.StoragePrincipal{},
		&models.PrinterDevice{},
	)

	_ = db.Create(&models.Tenant{
		ID: "tenant-a", Name: "Tenant A", Slug: "tenant-a",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error
	_ = db.Create(&models.Tenant{
		ID: "tenant-b", Name: "Tenant B", Slug: "tenant-b",
		RegionID: "shanghai", GroupID: "bund",
	}).Error
	_ = db.Create(&models.User{ID: "admin-a", Email: "admin-a@test", TenantID: "tenant-a", Role: "admin"}).Error
	_ = db.Create(&models.User{ID: "store-a", Email: "store-a@test", TenantID: "tenant-a", Role: "printer_store"}).Error
	_ = db.Create(&models.User{ID: "store-b", Email: "store-b@test", TenantID: "tenant-b", Role: "printer_store"}).Error

	cleanup := func() {
		database.DB = originalDB
		database.ConfigDB = originalConfigDB
	}

	return r, cleanup
}

func TestPrinterStoreCreatesOwnPrinterDevice(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	r.POST("/api/printer/devices", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		CreatePrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/devices", bytes.NewBufferString(`{
		"tenant_id":"tenant-b",
		"store_id":"store-b",
		"name":"Counter Printer",
		"identifier":"printer-store-a",
		"is_default":true
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Log(w.Body.String())
	}
	assert.Equal(t, http.StatusCreated, w.Code)

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "identifier = ?", "printer-store-a").Error)
	assert.Equal(t, "tenant-a", device.TenantID)
	assert.Equal(t, "store-a", device.StoreID)
	assert.True(t, device.IsDefault)

	var principal models.MQTTPrincipal
	assert.NoError(t, database.DB.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerPrinter, device.ID).First(&principal).Error)
	assert.Equal(t, "tenant-tenant-a-printer-"+device.ID, principal.Username)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, principal.SyncStatus)
	assert.NotContains(t, w.Body.String(), principal.Password)

}

func TestListPrinterDevicesScopesPrinterStoreToOwnDevices(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-a",
		TenantID:   "tenant-a",
		StoreID:    "store-a",
		Name:       "Printer A",
		Identifier: "printer-a",
	}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-printer-a",
		TenantID:   "tenant-a",
		OwnerType:  models.MQTTPrincipalOwnerPrinter,
		OwnerID:    "printer-a",
		Username:   "tenant-tenant-a-printer-printer-a",
		Password:   "printer-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncDisabled,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), database.DB, &principal))
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-list")
	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-b",
		TenantID:   "tenant-b",
		StoreID:    "store-b",
		Name:       "Printer B",
		Identifier: "printer-b",
	}).Error)

	r.GET("/api/printer/devices", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		ListPrinterDevices(c)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/printer/devices", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Devices []models.PrinterDevice `json:"devices"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Devices, 1) {
		assert.Equal(t, "printer-a", resp.Devices[0].ID)
		if assert.NotNil(t, resp.Devices[0].MQTT) {
			assert.Empty(t, resp.Devices[0].MQTT.Username)
			assert.Empty(t, resp.Devices[0].MQTT.Password)
		}
	}
}

func TestAdminDefaultPrinterDeviceRemainsUniquePerStore(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-old",
		TenantID:   "tenant-a",
		StoreID:    "store-a",
		Name:       "Old Default",
		Identifier: "printer-old",
		IsDefault:  true,
	}).Error)

	r.POST("/api/printer/devices", func(c *gin.Context) {
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "tenant-a")
		CreatePrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/devices", bytes.NewBufferString(`{
		"store_id":"store-a",
		"name":"New Default",
		"identifier":"printer-new",
		"is_default":true
	}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var oldDevice models.PrinterDevice
	var newDevice models.PrinterDevice
	assert.NoError(t, database.DB.First(&oldDevice, "id = ?", "printer-old").Error)
	assert.NoError(t, database.DB.First(&newDevice, "identifier = ?", "printer-new").Error)
	assert.False(t, oldDevice.IsDefault)
	assert.True(t, newDevice.IsDefault)

	var principal models.MQTTPrincipal
	assert.NoError(t, database.DB.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerPrinter, newDevice.ID).First(&principal).Error)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, principal.SyncStatus)
}

func TestUpdatePrinterDeviceDoesNotSynchronizeExistingPrincipal(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID: "printer-a", TenantID: "tenant-a", StoreID: "store-a", Name: "Printer A", Identifier: "printer-a",
	}).Error)
	principal := models.MQTTPrincipal{
		ID: "mqtt-printer-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter,
		OwnerID: "printer-a", Username: "tenant-tenant-a-printer-printer-a", Password: "stored-token",
		Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-printer-update")

	r.PUT("/api/printer/devices/:id", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		UpdatePrinterDevice(c)
	})
	req := httptest.NewRequest(http.MethodPut, "/api/printer/devices/printer-a", bytes.NewBufferString(`{"name":"Printer Updated"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "Printer Updated", device.Name)
	var stored models.MQTTPrincipal
	assert.NoError(t, database.DB.First(&stored, "id = ?", principal.ID).Error)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, stored.SyncStatus)
}

func TestDeletePrinterDeviceRevokesMQTTPrincipal(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-a",
		TenantID:   "tenant-a",
		StoreID:    "store-a",
		Name:       "Printer A",
		Identifier: "printer-a",
	}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-printer-a",
		TenantID:   "tenant-a",
		OwnerType:  models.MQTTPrincipalOwnerPrinter,
		OwnerID:    "printer-a",
		Username:   "printer-a",
		Password:   "printer-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncDisabled,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), database.DB, &principal))

	r.DELETE("/api/printer/devices/:id", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		DeletePrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodDelete, "/api/printer/devices/printer-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var count int64
	assert.NoError(t, database.DB.Model(&models.PrinterDevice{}).Where("id = ?", "printer-a").Count(&count).Error)
	assert.EqualValues(t, 0, count)
	assert.NoError(t, database.DB.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerPrinter, "printer-a").Count(&count).Error)
	assert.EqualValues(t, 0, count)
}

func TestDeletePrinterDeviceDoesNotRevokeOutOfScopePrincipals(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-b",
		TenantID:   "tenant-b",
		StoreID:    "store-b",
		Name:       "Printer B",
		Identifier: "printer-b",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID:         "mqtt-printer-b",
		TenantID:   "tenant-b",
		OwnerType:  models.MQTTPrincipalOwnerPrinter,
		OwnerID:    "printer-b",
		Username:   "tenant-tenant-b-printer-printer-b",
		Password:   "printer-secret-b-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncDisabled,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.StoragePrincipal{
		ID:                  "storage-printer-b",
		TenantID:            "tenant-b",
		OwnerType:           models.StoragePrincipalOwnerPrinter,
		OwnerID:             "printer-b",
		AccessKey:           "tenant-tenant-b-printer-printer-b",
		SecretKeyCiphertext: "secret-b",
		SyncStatus:          models.StoragePrincipalSyncDisabled,
	}).Error)

	r.DELETE("/api/printer/devices/:id", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		DeletePrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodDelete, "/api/printer/devices/printer-b", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)

	var count int64
	assert.NoError(t, database.DB.Model(&models.PrinterDevice{}).Where("id = ?", "printer-b").Count(&count).Error)
	assert.EqualValues(t, 1, count)
	assert.NoError(t, database.DB.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerPrinter, "printer-b").Count(&count).Error)
	assert.EqualValues(t, 1, count)
	assert.NoError(t, database.DB.Model(&models.StoragePrincipal{}).Where("owner_type = ? AND owner_id = ?", models.StoragePrincipalOwnerPrinter, "printer-b").Count(&count).Error)
	assert.EqualValues(t, 1, count)
}

func TestHeartbeatPrinterDeviceUpdatesStatusAndLastSeen(t *testing.T) {
	r, cleanup := setupPrinterDeviceTestRouter(t)
	defer cleanup()

	assert.NoError(t, database.DB.Create(&models.PrinterDevice{
		ID:         "printer-a",
		TenantID:   "tenant-a",
		StoreID:    "store-a",
		Name:       "Printer A",
		Identifier: "printer-a",
		Status:     "active",
	}).Error)

	r.POST("/api/printer/devices/:id/heartbeat", func(c *gin.Context) {
		c.Set("user_id", "store-a")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "tenant-a")
		HeartbeatPrinterDevice(c)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/printer/devices/printer-a/heartbeat", bytes.NewBufferString(`{"status":"printing"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var device models.PrinterDevice
	assert.NoError(t, database.DB.First(&device, "id = ?", "printer-a").Error)
	assert.Equal(t, "printing", device.Status)
	if assert.NotNil(t, device.LastSeen) {
		assert.WithinDuration(t, time.Now(), *device.LastSeen, 3*time.Second)
	}
}
