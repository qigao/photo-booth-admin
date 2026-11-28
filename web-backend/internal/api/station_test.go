package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupStationTestRouter(t *testing.T) (*gin.Engine, string) {
	t.Helper()
	startFlowieMock(t)
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "")
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, _ := database.NewTestConnection()
	database.DB = db
	database.ConfigDB = db
	db.AutoMigrate(&models.SystemConfig{}, &models.Tenant{}, &models.Station{}, &models.MQTTPrincipal{}, &models.StoragePrincipal{}, &models.AuditLog{}, &models.DeviceCommandOutbox{}, &models.DeviceRecord{})
	db.Exec("DELETE FROM audit_logs")
	db.Exec("DELETE FROM stations")
	db.Exec("DELETE FROM tenants")

	tenant := models.Tenant{
		ID: "t1", Slug: "t1", Name: "Tenant 1",
		RegionID: "beijing", GroupID: "great-wall",
	}
	db.Create(&tenant)

	return r, tenant.ID
}

func withStationActor(tenantID, role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_role", role)
		c.Set("user_id", "actor-1")
		c.Set("email", role+"@example.com")
		c.Next()
	}
}

func TestListStationLocationsIsScopedToOperator(t *testing.T) {
	router, tenantID := setupStationTestRouter(t)
	router.GET("/locations", withStationActor(tenantID, "admin"), ListStationLocations)
	router.GET("/platform/locations", withStationActor("", "super_admin"), ListStationLocations)
	for _, station := range []models.Station{
		{ID: "station-a", TenantID: tenantID, Location: "大厅"},
		{ID: "station-b", TenantID: tenantID, Location: " 大厅 "},
		{ID: "station-c", TenantID: tenantID, Location: " "},
		{ID: "station-d", TenantID: "other-tenant", Location: "展厅"},
	} {
		require.NoError(t, database.DB.Create(&station).Error)
	}
	dealer := httptest.NewRecorder()
	router.ServeHTTP(dealer, httptest.NewRequest(http.MethodGet, "/locations?scope=all&tenant_id=other-tenant", nil))
	require.Equal(t, http.StatusOK, dealer.Code)
	assert.JSONEq(t, `{"locations":["大厅"]}`, dealer.Body.String())
	platform := httptest.NewRecorder()
	router.ServeHTTP(platform, httptest.NewRequest(http.MethodGet, "/platform/locations?tenant_id=other-tenant", nil))
	require.Equal(t, http.StatusOK, platform.Code)
	assert.JSONEq(t, `{"locations":["展厅"]}`, platform.Body.String())
}

func TestListStations(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "admin"), ListStations)

	require.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID, Type: "booth"}).Error)
	require.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: tenantID, Type: "other"}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-station-s1",
		TenantID:   tenantID,
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "s1",
		Username:   "s1",
		Password:   "station-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncDisabled,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), database.DB, &principal))
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-list")

	req, _ := http.NewRequest("GET", "/api/tenant/stations?page=2&page_size=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Stations []models.Station `json:"stations"`
		Total    int64            `json:"total"`
		Page     int              `json:"page"`
		PageSize int              `json:"page_size"`
		Pages    int              `json:"pages"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Len(t, resp.Stations, 1)
	assert.EqualValues(t, 2, resp.Total)
	assert.Equal(t, 2, resp.Page)
	assert.Equal(t, 1, resp.PageSize)
	assert.Equal(t, 2, resp.Pages)
	if assert.NotNil(t, resp.Stations[0].MQTT) {
		assert.Empty(t, resp.Stations[0].MQTT.Username)
		assert.Empty(t, resp.Stations[0].MQTT.Password)
	}
	filtered := httptest.NewRecorder()
	r.ServeHTTP(filtered, httptest.NewRequest(http.MethodGet, "/api/tenant/stations?model=booth&page_size=1", nil))
	require.Equal(t, http.StatusOK, filtered.Code, filtered.Body.String())
	require.NoError(t, json.Unmarshal(filtered.Body.Bytes(), &resp))
	require.EqualValues(t, 1, resp.Total)
	require.Len(t, resp.Stations, 1)
	require.Equal(t, "s1", resp.Stations[0].ID)
}

func TestListStationsShowsLatestScopedOperation(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.GET("/stations", withStationActor(tenantID, "admin"), ListStations)
	require.NoError(t, database.DB.Create(&models.Station{ID: "receipt-station", TenantID: tenantID, Name: "Receipt station"}).Error)
	now := time.Now().UTC()
	for _, record := range []models.DeviceCommandOutbox{
		{MessageID: "old-receipt", OperationID: "old", TenantID: tenantID, Kind: "os.status",
			Generation: devicecommand.MaintenanceGeneration, CreatedAt: now.Add(-time.Minute), Status: models.DeviceCommandOutboxApplied},
		{MessageID: "new-receipt", OperationID: "current", TenantID: tenantID, Kind: "os.restart",
			Generation: devicecommand.MaintenanceGeneration, CreatedAt: now, Status: models.DeviceCommandOutboxApplied,
			ResultJSON: []byte(`{"result":"succeeded","completion_basis":"windows_restart_request","private":"the list must not project this"}`)},
		{MessageID: "old-tenant-receipt", OperationID: "foreign", TenantID: "previous-tenant", Kind: "os.shutdown",
			Generation: devicecommand.MaintenanceGeneration, CreatedAt: now.Add(time.Minute), Status: models.DeviceCommandOutboxApplied},
	} {
		record.DeviceID, record.Topic, record.PayloadJSON = "receipt-station", "test/topic", []byte(`{}`)
		require.NoError(t, database.DB.Create(&record).Error)
	}

	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stations?latest_operation=1", nil))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var payload struct {
		Stations []struct {
			Latest struct {
				OperationID string `json:"operation_id"`
				Status      string
				Result      map[string]string
			} `json:"latest_operation"`
		}
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	require.Len(t, payload.Stations, 1)
	require.Equal(t, "current", payload.Stations[0].Latest.OperationID)
	require.Equal(t, "succeeded", payload.Stations[0].Latest.Status)
	require.Equal(t, map[string]string{"completion_basis": "windows_restart_request"}, payload.Stations[0].Latest.Result)
}

func TestGetStation(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.GET("/api/tenant/stations/:id", withStationActor(tenantID, "admin"), GetStation)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "Lobby booth", Serial: "PB-001", TenantID: tenantID, Location: "Lobby"}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "mqtt-station-s1", TenantID: tenantID, OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "s1", Username: "s1", Password: "station-secret", Enabled: true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/s1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var station models.Station
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &station))
	assert.Equal(t, "s1", station.ID)
	assert.Equal(t, "Lobby booth", station.Name)
	assert.Equal(t, "Lobby", station.Location)
	assert.NotNil(t, station.MQTT)
	assert.Empty(t, station.MQTT.Username)
	assert.Empty(t, station.MQTT.Password)
}

func TestGetStationDataReturnsScopedPaginatedDeviceRecords(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.GET("/api/tenant/stations/:id/data", withStationActor(tenantID, "admin"), GetStationData)
	r.GET("/platform/stations/:id/data", withStationActor("", "super_admin"), GetStationData)
	r.GET("/unscoped/stations/:id/data", withStationActor("", "admin"), GetStationData)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "Lobby booth", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "foreign", Name: "Foreign booth", TenantID: "foreign-tenant"}).Error)
	for index, eventType := range []string{"device.status", "payment.confirmed", "print.completed"} {
		assert.NoError(t, database.DB.Create(&models.DeviceRecord{
			ID: "record-" + eventType, TenantID: tenantID, DeviceID: "s1", Topic: "booth/service/s1/camera/event",
			EventID: "event-" + eventType, Schema: "picimpact.device.v2", Kind: "event", Source: "device",
			Category: "camera", EventType: eventType, Status: models.DeviceRecordStatusAccepted,
			Payload: []byte(`{"event_type":"` + eventType + `","index":` + string(rune('0'+index)) + `}`),
		}).Error)
	}
	assert.NoError(t, database.DB.Create(&models.DeviceRecord{
		ID: "foreign-record", TenantID: "foreign-tenant", DeviceID: "foreign", Topic: "foreign", EventID: "foreign-event",
		Schema: "picimpact.device.v2", Kind: "event", Source: "device", Category: "camera", EventType: "device.status",
		Status: models.DeviceRecordStatusAccepted, Payload: []byte(`{"secret":"must-not-leak"}`),
	}).Error)

	request := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/s1/data?page=1&page_size=2&category=camera", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, request)

	assert.Equal(t, http.StatusOK, w.Code)
	var response struct {
		Station  models.Station        `json:"station"`
		Records  []models.DeviceRecord `json:"records"`
		Total    int64                 `json:"total"`
		Page     int                   `json:"page"`
		PageSize int                   `json:"page_size"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "s1", response.Station.ID)
	assert.Len(t, response.Records, 2)
	assert.Equal(t, int64(3), response.Total)
	assert.Equal(t, 1, response.Page)
	assert.Equal(t, 2, response.PageSize)
	for _, record := range response.Records {
		assert.Equal(t, tenantID, record.TenantID)
		assert.NotContains(t, string(record.Payload), "must-not-leak")
	}

	foreignRequest := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/foreign/data?tenant_id=foreign-tenant", nil)
	foreignResponse := httptest.NewRecorder()
	r.ServeHTTP(foreignResponse, foreignRequest)
	assert.Equal(t, http.StatusNotFound, foreignResponse.Code)

	for _, view := range []struct {
		path string
		code int
	}{
		{"/platform/stations/foreign/data?tenant_id=foreign-tenant", http.StatusOK},
		{"/platform/stations/foreign/data?tenant_id=" + tenantID, http.StatusNotFound},
		{"/unscoped/stations/foreign/data", http.StatusNotFound},
	} {
		result := httptest.NewRecorder()
		r.ServeHTTP(result, httptest.NewRequest(http.MethodGet, view.path, nil))
		assert.Equal(t, view.code, result.Code, view.path)
	}
}

func TestGetStationMQTTCredentials(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	r.GET("/api/tenant/stations/:id/mqtt-credentials", withStationActor(tenantID, "admin"), GetStationMQTTCredentials)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	principal := models.MQTTPrincipal{
		ID:         "mqtt-station-s1",
		TenantID:   tenantID,
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "s1",
		Username:   "s1",
		Password:   "station-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	assert.NoError(t, mqttsync.SyncPrincipal(context.Background(), database.DB, &principal))
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-credential-read")

	req, _ := http.NewRequest("GET", "/api/tenant/stations/s1/mqtt-credentials", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		MQTT mqttCredentialResponse `json:"mqtt"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "s1", resp.MQTT.Username)
	assert.Equal(t, "mqtt-station-s1", resp.MQTT.ClientID)
	assert.Equal(t, principal.Password, resp.MQTT.Token)
	assert.True(t, strings.HasPrefix(resp.MQTT.Token, "flw_mqtt_v1_"))
}

func TestGetStationMQTTCredentialsDoesNotRepairFlowieDrift(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	r.GET("/api/tenant/stations/:id/mqtt-credentials", withStationActor(tenantID, "admin"), GetStationMQTTCredentials)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID:         "mqtt-station-s1",
		TenantID:   tenantID,
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "s1",
		Username:   "s1",
		Password:   "station-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	req, _ := http.NewRequest("GET", "/api/tenant/stations/s1/mqtt-credentials", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		MQTT mqttCredentialResponse `json:"mqtt"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "s1", resp.MQTT.Username)
	assert.Equal(t, "mqtt-station-s1", resp.MQTT.ClientID)
	assert.Equal(t, "station-secret-2026", resp.MQTT.Token)

	var principal models.MQTTPrincipal
	assert.NoError(t, database.DB.First(&principal, "id = ?", "mqtt-station-s1").Error)
	assert.Equal(t, "station-secret-2026", principal.Password)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, principal.SyncStatus)
	assert.Nil(t, principal.LastSyncError)
}

func TestGetStationMQTTCredentialsRejectsUnsynchronizedStoredPrincipal(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.GET("/api/tenant/stations/:id/mqtt-credentials", withStationActor(tenantID, "admin"), GetStationMQTTCredentials)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	principal := models.MQTTPrincipal{
		ID: "mqtt-station-s1", TenantID: tenantID, OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "s1", Username: "s1", Password: "stale-token", Enabled: true,
		SyncStatus: models.MQTTPrincipalSyncPending,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/s1/mqtt-credentials", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusConflict, w.Code)
	var stored models.MQTTPrincipal
	assert.NoError(t, database.DB.First(&stored, "id = ?", principal.ID).Error)
	assert.Equal(t, models.MQTTPrincipalSyncPending, stored.SyncStatus)
	assert.Equal(t, "stale-token", stored.Password)
}

func TestUpdateStationDoesNotSynchronizeExistingPrincipal(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.PUT("/api/tenant/stations/:id", withStationActor(tenantID, "super_admin"), UpdateStation)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	principal := models.MQTTPrincipal{
		ID: "mqtt-station-s1", TenantID: tenantID, OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "s1", Username: "s1", Password: "stored-token", Enabled: true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}
	assert.NoError(t, database.DB.Create(&principal).Error)
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "unavailable-during-station-update")

	req := httptest.NewRequest(http.MethodPut, "/api/tenant/stations/s1", bytes.NewBufferString(`{"location":"Hall B"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var station models.Station
	assert.NoError(t, database.DB.First(&station, "id = ?", "s1").Error)
	assert.Equal(t, "Hall B", station.Location)
	var stored models.MQTTPrincipal
	assert.NoError(t, database.DB.First(&stored, "id = ?", principal.ID).Error)
	assert.Equal(t, models.MQTTPrincipalSyncSynced, stored.SyncStatus)
}

func TestCreateStation(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	r.POST("/api/tenant/stations", withStationActor(tenantID, "admin"), CreateStation)

	t.Run("Create success", func(t *testing.T) {
		input := map[string]string{
			"name":   "new-station",
			"type":   "booth",
			"config": "{}",
		}
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", "/api/tenant/stations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var station models.Station
		err := database.DB.Where("name = ?", "new-station").First(&station).Error
		assert.NoError(t, err)

		var principal models.MQTTPrincipal
		assert.NoError(t, database.DB.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerStation, station.ID).First(&principal).Error)
		assert.Equal(t, "new-station", principal.Username)
		assert.Equal(t, models.MQTTPrincipalSyncSynced, principal.SyncStatus)
		assert.NotContains(t, w.Body.String(), principal.Password)
		assert.Contains(t, w.Body.String(), `"password":""`)

	})

	t.Run("Reject invalid MQTT username", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"name": "Invalid Station", "type": "booth", "config": "{}",
		})
		req, _ := http.NewRequest("POST", "/api/tenant/stations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "device name must be")
		var count int64
		assert.NoError(t, database.DB.Model(&models.Station{}).Where("name = ?", "Invalid Station").Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("Generate client_id internally", func(t *testing.T) {
		body, _ := json.Marshal(map[string]string{
			"name": "generated-client", "type": "booth", "config": "{}",
		})
		req, _ := http.NewRequest("POST", "/api/tenant/stations", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var station models.Station
		assert.NoError(t, database.DB.Where("name = ?", "generated-client").First(&station).Error)
		var principal models.MQTTPrincipal
		assert.NoError(t, database.DB.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerStation, station.ID).First(&principal).Error)
		assert.NotEmpty(t, principal.ID)
		assert.NotEqual(t, principal.Username, principal.ID)
	})
}

func TestStationMQTTSyncRecoversCreatedStation(t *testing.T) {
	router, tenantID := setupStationTestRouter(t)
	const path = "/stations"
	router.POST(path, withStationActor(tenantID, "admin"), CreateStation)
	router.POST(path+"/:id/mqtt-sync", withStationActor(tenantID, "admin"), PermissionMiddleware("devices", true), SyncStationMQTTCredentials)
	router.POST("/foreign"+path+"/:id/mqtt-sync", withStationActor("foreign-tenant", "admin"), PermissionMiddleware("devices", true), SyncStationMQTTCredentials)
	router.POST("/readonly"+path+"/:id/mqtt-sync", withStationActor(tenantID, "operations"), PermissionMiddleware("devices", true), SyncStationMQTTCredentials)
	router.GET(path+"/:id/mqtt-credentials", withStationActor(tenantID, "admin"), GetStationMQTTCredentials)
	request := func(method, route, payload string, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		req := httptest.NewRequest(method, route, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, req)
		require.Equal(t, status, response.Code, response.Body.String())
		return response
	}

	mockURL := os.Getenv("FLOWIE_CONTROL_URL")
	t.Setenv("FLOWIE_CONTROL_URL", "")
	created := request(http.MethodPost, path, `{"name":"sync-recovery","serial":"RETRY-1","type":"booth"}`, http.StatusBadGateway)
	var partial struct {
		StationID string `json:"station_id"`
	}
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &partial))
	require.NotEmpty(t, partial.StationID)
	station := path + "/" + partial.StationID
	failed := request(http.MethodPost, station+"/mqtt-sync", "", http.StatusBadGateway)
	require.Contains(t, failed.Body.String(), `"sync_status":"error"`)
	request(http.MethodGet, station+"/mqtt-credentials", "", http.StatusConflict)
	request(http.MethodPost, "/foreign"+station+"/mqtt-sync?tenant_id="+tenantID, "", http.StatusNotFound)
	request(http.MethodPost, "/readonly"+station+"/mqtt-sync", "", http.StatusForbidden)

	t.Setenv("FLOWIE_CONTROL_URL", mockURL)
	var identity models.MQTTPrincipal
	require.NoError(t, database.DB.First(&identity, "owner_id = ?", partial.StationID).Error)
	success := request(http.MethodPost, station+"/mqtt-sync", "", http.StatusOK)
	require.NoError(t, database.DB.First(&identity, "owner_id = ?", partial.StationID).Error)
	require.NotEmpty(t, identity.Password)
	require.Equal(t, models.MQTTPrincipalSyncSynced, identity.SyncStatus)
	require.Nil(t, identity.LastSyncError)
	require.NotContains(t, success.Body.String(), identity.Password)
	require.Contains(t, success.Body.String(), `"sync_status":"synced"`)
	require.Contains(t, request(http.MethodGet, station+"/mqtt-credentials", "", http.StatusOK).Body.String(), identity.ID)
	t.Setenv("FLOWIE_CONTROL_URL", "")
	request(http.MethodPost, station+"/mqtt-sync", "", http.StatusOK)
	var unchanged models.MQTTPrincipal
	require.NoError(t, database.DB.First(&unchanged, "owner_id = ?", partial.StationID).Error)
	require.Equal(t, identity.ID, unchanged.ID)
	require.Equal(t, identity.Password, unchanged.Password)
	require.NoError(t, database.DB.Model(&identity).Update("enabled", false).Error)
	request(http.MethodPost, station+"/mqtt-sync", "", http.StatusConflict)
}

func TestCreateStationPreservesLegacySerialAndRejectsDuplicates(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.POST("/api/tenant/stations", withStationActor(tenantID, "admin"), CreateStation)

	firstBody, _ := json.Marshal(map[string]string{"name": "serial-station", "serial": "pb-001", "type": "booth"})
	firstRequest := httptest.NewRequest(http.MethodPost, "/api/tenant/stations", bytes.NewReader(firstBody))
	firstRequest.Header.Set("Content-Type", "application/json")
	firstResponse := httptest.NewRecorder()
	r.ServeHTTP(firstResponse, firstRequest)
	assert.Equal(t, http.StatusOK, firstResponse.Code)
	var station models.Station
	assert.NoError(t, database.DB.Where("name = ?", "serial-station").First(&station).Error)
	assert.Equal(t, "PB-001", station.Serial)

	duplicateBody, _ := json.Marshal(map[string]string{"name": "serial-station-copy", "serial": "PB-001", "type": "booth"})
	duplicateRequest := httptest.NewRequest(http.MethodPost, "/api/tenant/stations", bytes.NewReader(duplicateBody))
	duplicateRequest.Header.Set("Content-Type", "application/json")
	duplicateResponse := httptest.NewRecorder()
	r.ServeHTTP(duplicateResponse, duplicateRequest)
	assert.Equal(t, http.StatusConflict, duplicateResponse.Code)
}

func TestSuperAdminCreateStationUsesSelectedOperator(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	secondTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&secondTenant).Error)
	r.POST("/api/tenant/stations", withStationActor(tenantID, "super_admin"), CreateStation)

	body := bytes.NewBufferString(`{"tenant_id":"t2","name":"target-station","serial":"TARGET-001","type":"booth"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/tenant/stations", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var station models.Station
	assert.NoError(t, database.DB.Where("name = ?", "target-station").First(&station).Error)
	assert.Equal(t, secondTenant.ID, station.TenantID)
}

func TestStationPrintSettingsUseLegacyRevisionedContract(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	r.GET("/api/tenant/stations/:id/print-settings", withStationActor(tenantID, "admin"), GetStationPrintSettings)
	r.PUT("/api/tenant/stations/:id/print-settings", withStationActor(tenantID, "admin"), UpdateStationPrintSettings)
	assert.NoError(t, database.DB.AutoMigrate(&models.DevicePrintSetting{}))
	assert.NoError(t, database.DB.Create(&models.Station{ID: "print-settings-station", Name: "Print Settings", TenantID: tenantID}).Error)

	read := httptest.NewRecorder()
	r.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/api/tenant/stations/print-settings-station/print-settings", nil))
	assert.Equal(t, http.StatusOK, read.Code)
	var initial struct {
		Settings models.DevicePrintSetting `json:"settings"`
	}
	assert.NoError(t, json.Unmarshal(read.Body.Bytes(), &initial))
	assert.Equal(t, "immediate", initial.Settings.Mode)
	assert.Equal(t, 2, initial.Settings.Copies)
	assert.False(t, initial.Settings.EnabledPrinter)
	assert.Equal(t, 0, initial.Settings.Revision)

	body := bytes.NewBufferString(`{"mode":"deferred","copies":3,"enabledPrinter":true,"expectedRevision":0}`)
	update := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/tenant/stations/print-settings-station/print-settings", body)
	request.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(update, request)
	assert.Equal(t, http.StatusOK, update.Code)
	var saved struct {
		Settings models.DevicePrintSetting `json:"settings"`
	}
	assert.NoError(t, json.Unmarshal(update.Body.Bytes(), &saved))
	assert.Equal(t, "deferred", saved.Settings.Mode)
	assert.Equal(t, 3, saved.Settings.Copies)
	assert.True(t, saved.Settings.EnabledPrinter)
	assert.Equal(t, 1, saved.Settings.Revision)

	conflict := httptest.NewRecorder()
	stale := httptest.NewRequest(http.MethodPut, "/api/tenant/stations/print-settings-station/print-settings", bytes.NewBufferString(`{"mode":"immediate","copies":1,"enabledPrinter":false,"expectedRevision":0}`))
	stale.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(conflict, stale)
	assert.Equal(t, http.StatusConflict, conflict.Code)
}

func TestListStationsScopeAllForSuperAdmin(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	secondTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&secondTenant).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: secondTenant.ID}).Error)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "super_admin"), ListStations)

	req, _ := http.NewRequest("GET", "/api/tenant/stations?scope=all", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Stations []models.Station `json:"stations"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Stations, 2)

	narrowed := httptest.NewRecorder()
	r.ServeHTTP(narrowed, httptest.NewRequest(http.MethodGet, "/api/tenant/stations?scope=tenant", nil))
	assert.Equal(t, http.StatusOK, narrowed.Code)
	resp = struct {
		Stations []models.Station `json:"stations"`
	}{}
	assert.NoError(t, json.Unmarshal(narrowed.Body.Bytes(), &resp))
	assert.Len(t, resp.Stations, 1)
	assert.Equal(t, tenantID, resp.Stations[0].TenantID)
}

func TestSuperAdminStationReadsDefaultToPlatformScope(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	secondTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&secondTenant).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: secondTenant.ID}).Error)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "super_admin"), ListStations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tenant/stations", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Stations []models.Station `json:"stations"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Stations, 2)
}

func TestSuperAdminStationReadsCanSelectOneOperator(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	secondTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&secondTenant).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: secondTenant.ID}).Error)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "super_admin"), ListStations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tenant/stations?tenant_id=t2", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Stations []models.Station `json:"stations"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Stations, 1) {
		assert.Equal(t, "s2", resp.Stations[0].ID)
		assert.Equal(t, secondTenant.ID, resp.Stations[0].TenantID)
	}
}

func TestListStationsCanLimitOverviewToDevicesWithSalesInTheLastThirtyMinutes(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	require := assert.New(t)
	require.NoError(database.DB.AutoMigrate(&models.Payment{}, &models.PrintOrder{}))
	require.NoError(database.DB.Create(&models.Station{ID: "recent-sale", Name: "Recent", TenantID: tenantID}).Error)
	require.NoError(database.DB.Create(&models.Station{ID: "old-sale", Name: "Old", TenantID: tenantID}).Error)
	require.NoError(database.DB.Create(&models.Station{ID: "pending-sale", Name: "Pending", TenantID: tenantID}).Error)

	now := time.Now().UTC()
	recentConfirmed := now.Add(-10 * time.Minute)
	oldConfirmed := now.Add(-31 * time.Minute)
	payments := []models.Payment{
		{ID: "recent-payment", OrderID: "recent-order", TenantID: tenantID, Status: "success", Amount: 28.50, Currency: "CNY", ConfirmedAt: &recentConfirmed},
		{ID: "old-payment", OrderID: "old-order", TenantID: tenantID, Status: "success", ConfirmedAt: &oldConfirmed},
		{ID: "pending-payment", OrderID: "pending-order", TenantID: tenantID, Status: "pending", ConfirmedAt: &recentConfirmed},
	}
	for index := range payments {
		require.NoError(database.DB.Create(&payments[index]).Error)
	}
	orders := []models.PrintOrder{
		{ID: "recent-order", DeviceID: "recent-sale", TenantID: tenantID, PaymentID: "recent-payment", PrintCopies: 3},
		{ID: "old-order", DeviceID: "old-sale", TenantID: tenantID, PaymentID: "old-payment"},
		{ID: "pending-order", DeviceID: "pending-sale", TenantID: tenantID, PaymentID: "pending-payment"},
	}
	for index := range orders {
		require.NoError(database.DB.Create(&orders[index]).Error)
	}

	r.GET("/api/tenant/stations", withStationActor(tenantID, "admin"), ListStations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tenant/stations?recent_sales_minutes=30", nil))

	require.Equal(http.StatusOK, w.Code)
	var response struct {
		Stations []struct {
			models.Station
			RecentSales []struct {
				Currency    string  `json:"currency"`
				Amount      float64 `json:"amount"`
				OrderCount  int64   `json:"order_count"`
				PrintCopies int64   `json:"print_copies"`
			} `json:"recent_sales"`
		} `json:"stations"`
	}
	require.NoError(json.Unmarshal(w.Body.Bytes(), &response))
	if require.Len(response.Stations, 1) {
		require.Equal("recent-sale", response.Stations[0].ID)
		if require.Len(response.Stations[0].RecentSales, 1) {
			require.Equal("CNY", response.Stations[0].RecentSales[0].Currency)
			require.Equal(28.50, response.Stations[0].RecentSales[0].Amount)
			require.Equal(int64(1), response.Stations[0].RecentSales[0].OrderCount)
			require.Equal(int64(3), response.Stations[0].RecentSales[0].PrintCopies)
		}
	}
}

func TestListStationsIncludesLatestAcceptedMQTTStatusForEveryDevice(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	require := assert.New(t)
	require.NoError(database.DB.Create(&models.Station{ID: "mqtt-station", Name: "MQTT Station", TenantID: tenantID}).Error)
	older := time.Now().UTC().Add(-5 * time.Minute)
	latest := time.Now().UTC().Add(-time.Minute)
	require.NoError(database.DB.Create(&models.DeviceRecord{ID: "old-event", TenantID: tenantID, DeviceID: "mqtt-station", Topic: "booth/status", EventID: "old-event", EventType: "device.starting", Status: models.DeviceRecordStatusAccepted, Payload: []byte(`{"message":"正在启动"}`), CreatedAt: older}).Error)
	require.NoError(database.DB.Create(&models.DeviceRecord{ID: "latest-event", TenantID: tenantID, DeviceID: "mqtt-station", Topic: "booth/status", EventID: "latest-event", Category: "runtime", EventType: "device.ready", Status: models.DeviceRecordStatusAccepted, Payload: []byte(`{"message":"设备就绪"}`), CreatedAt: latest}).Error)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "admin"), ListStations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tenant/stations", nil))

	require.Equal(http.StatusOK, w.Code)
	var response struct {
		Stations []struct {
			ID         string `json:"id"`
			MQTTStatus struct {
				Category   string    `json:"category"`
				EventType  string    `json:"event_type"`
				Message    string    `json:"message"`
				ObservedAt time.Time `json:"observed_at"`
			} `json:"mqtt_status"`
		} `json:"stations"`
	}
	require.NoError(json.Unmarshal(w.Body.Bytes(), &response))
	if require.Len(response.Stations, 1) {
		require.Equal("mqtt-station", response.Stations[0].ID)
		require.Equal("runtime", response.Stations[0].MQTTStatus.Category)
		require.Equal("device.ready", response.Stations[0].MQTTStatus.EventType)
		require.Equal("设备就绪", response.Stations[0].MQTTStatus.Message)
		require.WithinDuration(latest, response.Stations[0].MQTTStatus.ObservedAt, time.Second)
	}
}

func TestDealerStationReadsIgnoreClientTenantSelector(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	secondTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&secondTenant).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: secondTenant.ID}).Error)

	r.GET("/api/tenant/stations", withStationActor(tenantID, "admin"), ListStations)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tenant/stations?tenant_id=t2", nil))

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Stations []models.Station `json:"stations"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Stations, 1) {
		assert.Equal(t, "s1", resp.Stations[0].ID)
		assert.Equal(t, tenantID, resp.Stations[0].TenantID)
	}
}

func TestSendStationCommand(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	otherTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&otherTenant).Error)
	assert.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s2", Name: "S2", TenantID: otherTenant.ID}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedTenantID, publishedNodeID string
	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(tenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedTenantID = tenantID
		publishedNodeID = nodeID
		publishedPayload = envelope
		return nil
	}

	r.POST("/api/tenant/stations/:id/command", withStationActor(tenantID, "admin"), SendStationCommand)

	body, _ := json.Marshal(map[string]interface{}{
		"type": "restart_app",
		"payload": map[string]interface{}{
			"reason": "test",
		},
	})
	req, _ := http.NewRequest("POST", "/api/tenant/stations/s1/command", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, tenantID, publishedTenantID)
	assert.Equal(t, "s1", publishedNodeID)
	assert.Equal(t, "restart_app", publishedPayload.Type)
	assert.Equal(t, "test", publishedPayload.Payload["reason"])
	assert.NotEmpty(t, publishedPayload.OperationID)
	assert.Equal(t, publishedPayload.OperationID+":s1", publishedPayload.MessageID)

	reqOther, _ := http.NewRequest("POST", "/api/tenant/stations/s2/command", bytes.NewReader(body))
	reqOther.Header.Set("Content-Type", "application/json")
	wOther := httptest.NewRecorder()
	r.ServeHTTP(wOther, reqOther)
	assert.Equal(t, http.StatusNotFound, wOther.Code)
}

func TestGetStationCommandResultReturnsAuthoritativeOutboxResult(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)
	assert.NoError(t, database.DB.Create(&models.DeviceCommandOutbox{
		MessageID: "operation-1:s1", OperationID: "operation-1", TenantID: tenantID,
		DeviceID: "s1", Topic: "booth/groups/great-wall/devices/s1/trident/command",
		Kind: "status_app", Generation: devicecommand.MaintenanceGeneration,
		PayloadJSON: []byte(`{"schema":"picimpact.station.command.v1"}`),
		Status:      models.DeviceCommandOutboxApplied, ResultMessageID: "operation-1:s1:applied",
		ResultJSON: []byte(`{"event_type":"device.command.applied","command_type":"app.status","success":true,"target":"image_mcp","state":"running"}`),
	}).Error)

	r.GET("/api/tenant/stations/:id/commands/:operation_id", withStationActor(tenantID, "admin"), GetStationCommandResult)
	req := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/s1/commands/operation-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var response struct {
		OperationID string                 `json:"operation_id"`
		CommandType string                 `json:"command_type"`
		Status      string                 `json:"status"`
		Receipt     string                 `json:"receipt_status"`
		Result      map[string]interface{} `json:"result"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "operation-1", response.OperationID)
	assert.Equal(t, "app.status", response.CommandType)
	assert.Equal(t, models.DeviceCommandOutboxApplied, response.Status)
	assert.Equal(t, models.DeviceCommandOutboxApplied, response.Receipt)
	assert.Equal(t, "device.command.applied", response.Result["event_type"])
}

func TestGetStationCommandResultDoesNotCrossTenantBoundary(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	assert.NoError(t, database.DB.Create(&models.DeviceCommandOutbox{
		MessageID: "operation-other:s2", OperationID: "operation-other", TenantID: "tenant-other",
		DeviceID: "s2", Topic: "booth/groups/bund/devices/s2/trident/command",
		Kind: "package_sync", PayloadJSON: []byte(`{"schema":"picimpact.station.command.v1"}`),
		Status: models.DeviceCommandOutboxApplied,
	}).Error)

	r.GET("/api/tenant/stations/:id/commands/:operation_id", withStationActor(tenantID, "admin"), GetStationCommandResult)
	req := httptest.NewRequest(http.MethodGet, "/api/tenant/stations/s2/commands/operation-other", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestStationCommandTypeAllowlistCoversTridentCommands(t *testing.T) {
	allowed := []string{
		"start_app",
		"stop_app",
		"restart_app",
		"status_app",
		"print",
		"config_update",
		"photo_templates.delete",
		"screensaver.list",
		"screensaver.delete",
		"background.list",
		"background.delete",
	}

	for _, commandType := range allowed {
		assert.True(t, isValidStationCommandType(commandType), commandType)
	}

	for _, removed := range []string{
		"package_sync", "photo_templates.sync",
		"start", "stop", "restart", "reboot_app", "status", "process", "upgrade",
		"command", "photo_templates.list", "photo_templates.enable", "photo_templates.disable",
	} {
		assert.False(t, isValidStationCommandType(removed), removed)
	}
}

func TestBroadcastStationCommandSuperAdminOverride(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	assert.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))

	originalBroadcast := broadcastStationCommand
	defer func() { broadcastStationCommand = originalBroadcast }()

	var publishedTenantID string
	var publishedOperationID, publishedType string
	var publishedPayload map[string]interface{}
	broadcastStationCommand = func(targetTenantID, operationID, commandType string, payload map[string]interface{}) error {
		publishedTenantID = targetTenantID
		publishedOperationID = operationID
		publishedType = commandType
		publishedPayload = payload
		return nil
	}

	r.POST("/api/tenant/stations/commands/broadcast", withStationActor(tenantID, "super_admin"), BroadcastStationCommand)

	body, _ := json.Marshal(map[string]interface{}{
		"tenant_id": tenantID,
		"type":      "config_update",
		"payload": map[string]interface{}{
			"message": "hello",
		},
	})
	req, _ := http.NewRequest("POST", "/api/tenant/stations/commands/broadcast", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, tenantID, publishedTenantID)
	assert.Equal(t, "config_update", publishedType)
	assert.Equal(t, "hello", publishedPayload["message"])
	assert.NotEmpty(t, publishedOperationID)
}

func TestSendStationCommandHandlesDispatchFailure(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	assert.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()
	publishStationCommand = func(tenantID, nodeID string, envelope devicecommand.Envelope) error {
		return errors.New("broker unavailable")
	}

	r.POST("/api/tenant/stations/:id/command", withStationActor(tenantID, "admin"), SendStationCommand)

	body, _ := json.Marshal(map[string]interface{}{"type": "restart_app"})
	req, _ := http.NewRequest("POST", "/api/tenant/stations/s1/command", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadGateway, w.Code)
}

func TestSendStationPricingCommandUsesPersistedPlan(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)

	stored, err := marshalTenantPricePlans(map[string]TenantPricePlan{
		"standard": {
			Note: "数据库方案",
			Currencies: map[string]TenantCurrencyPriceRule{
				"CNY": {
					Price: 9,
					DiscountRules: []TenantSizeDiscountRule{
						{MinQuantity: 1, DiscountRate: 1},
						{MinQuantity: 3, DiscountRate: 0.8},
					},
				},
			},
		},
	})
	assert.NoError(t, err)
	assert.NoError(t, database.DB.Model(&models.Tenant{}).Where("id = ?", tenantID).Update("price_plans", stored).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()
	var published devicecommand.Envelope
	publishStationCommand = func(_ string, _ string, envelope devicecommand.Envelope) error {
		published = envelope
		return nil
	}

	r.POST("/api/tenant/stations/:id/command", withStationActor(tenantID, "admin"), SendStationCommand)
	body := []byte(`{"type":"config_update","payload":{"id":"pricing-1","config_scope":"pricing","active_plan":"standard","price_plan":{"note":"前端模板","currencies":{"CNY":{"price":5,"discount_rules":[{"min_quantity":1,"discount_rate":1}]}}}}}`)
	req := httptest.NewRequest(http.MethodPost, "/api/tenant/stations/s1/command", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	rawPayload, err := json.Marshal(published.Payload)
	assert.NoError(t, err)
	var payload struct {
		ActivePlan string          `json:"active_plan"`
		PricePlan  TenantPricePlan `json:"price_plan"`
	}
	assert.NoError(t, json.Unmarshal(rawPayload, &payload))
	assert.Equal(t, "standard", payload.ActivePlan)
	assert.Equal(t, "数据库方案", payload.PricePlan.Note)
	assert.Equal(t, 9.0, payload.PricePlan.Currencies["CNY"].Price)
}

func TestSendStationPricingCommandRejectsUnsavedPlan(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()
	published := false
	publishStationCommand = func(_ string, _ string, _ devicecommand.Envelope) error {
		published = true
		return nil
	}

	r.POST("/api/tenant/stations/:id/command", withStationActor(tenantID, "admin"), SendStationCommand)
	body := []byte(`{"type":"config_update","payload":{"id":"pricing-1","config_scope":"pricing","active_plan":"standard","price_plan":{"note":"默认模板","currencies":{"CNY":{"price":5,"discount_rules":[{"min_quantity":1,"discount_rate":1}]}}}}}`)
	req := httptest.NewRequest(http.MethodPost, "/api/tenant/stations/s1/command", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.False(t, published)
}

func TestStationHandlersRejectNonAdminRoles(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	assert.NoError(t, database.DB.Create(&models.Station{ID: "s1", Name: "S1", TenantID: tenantID}).Error)

	body, _ := json.Marshal(map[string]interface{}{
		"name":   "User Created Station",
		"type":   "booth",
		"config": "{}",
	})
	commandBody, _ := json.Marshal(map[string]interface{}{"type": "restart_app"})

	type scenario struct {
		role    string
		path    string
		method  string
		body    []byte
		handler gin.HandlerFunc
	}

	scenarios := []scenario{
		{role: "user", path: "/api/tenant/stations/list", method: http.MethodGet, handler: ListStations},
		{role: "accountant", path: "/api/tenant/stations/create", method: http.MethodPost, body: body, handler: CreateStation},
		{role: "printer_store", path: "/api/tenant/stations/s1/update", method: http.MethodPut, body: []byte(`{"name":"Nope"}`), handler: UpdateStation},
		{role: "user", path: "/api/tenant/stations/s1/delete", method: http.MethodDelete, handler: DeleteStation},
		{role: "accountant", path: "/api/tenant/stations/s1/command", method: http.MethodPost, body: commandBody, handler: SendStationCommand},
		{role: "printer_store", path: "/api/tenant/stations/commands/broadcast", method: http.MethodPost, body: commandBody, handler: BroadcastStationCommand},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.role+" "+scenario.method+" "+scenario.path, func(t *testing.T) {
			r.Handle(scenario.method, scenario.path, withStationActor(tenantID, scenario.role), scenario.handler)

			req, _ := http.NewRequest(scenario.method, scenario.path, bytes.NewReader(scenario.body))
			if len(scenario.body) > 0 {
				req.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusForbidden, w.Code)
		})
	}
}

func TestUpdateAndDeleteStationRejectCrossTenantAdminAccess(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)

	otherTenant := models.Tenant{ID: "t2", Slug: "t2", Name: "Tenant 2", RegionID: "shanghai", GroupID: "bund"}
	assert.NoError(t, database.DB.Create(&otherTenant).Error)
	assert.NoError(t, database.DB.Create(&models.Station{ID: "s-other", Name: "Other", TenantID: otherTenant.ID}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID:         "mqtt-s-other",
		TenantID:   otherTenant.ID,
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "s-other",
		Username:   "s-other",
		Password:   "other-secret-2026",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncDisabled,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.StoragePrincipal{
		ID:                  "storage-s-other",
		TenantID:            otherTenant.ID,
		OwnerType:           models.StoragePrincipalOwnerStation,
		OwnerID:             "s-other",
		AccessKey:           "s-other",
		SecretKeyCiphertext: "other-secret",
		SyncStatus:          models.StoragePrincipalSyncDisabled,
	}).Error)

	r.PUT("/api/tenant/stations/:id", withStationActor(tenantID, "admin"), UpdateStation)
	r.DELETE("/api/tenant/stations/:id", withStationActor(tenantID, "admin"), DeleteStation)

	req, _ := http.NewRequest(http.MethodPut, "/api/tenant/stations/s-other", bytes.NewReader([]byte(`{"name":"Mutated"}`)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	var untouched models.Station
	assert.NoError(t, database.DB.First(&untouched, "id = ?", "s-other").Error)
	assert.Equal(t, "Other", untouched.Name)

	req, _ = http.NewRequest(http.MethodDelete, "/api/tenant/stations/s-other", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	var count int64
	assert.NoError(t, database.DB.Model(&models.Station{}).Where("id = ?", "s-other").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.NoError(t, database.DB.Model(&models.MQTTPrincipal{}).Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerStation, "s-other").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.NoError(t, database.DB.Model(&models.StoragePrincipal{}).Where("owner_type = ? AND owner_id = ?", models.StoragePrincipalOwnerStation, "s-other").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}
