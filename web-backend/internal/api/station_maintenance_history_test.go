package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestStationHistorySeparatesUnknownFromHeartbeatsAndTimeout(t *testing.T) {
	history := buildStationHistory([]stationHistoryPoint{
		{observed: 1130, received: 1170, meters: [3]float64{80, -1, 60}},
		{observed: 1040, received: 1040, meters: [3]float64{0, 40, -1}},
	}, 1000, 1240, 60, false, false)
	require.Equal(t, stationHistoryDuration{Online: 190, Offline: 10, Unknown: 40}, history.Summary)
	require.Equal(t, stationHistoryDuration{Online: 20, Unknown: 40}, history.Buckets[0].stationHistoryDuration)
	require.Equal(t, stationHistoryDuration{Online: 50, Offline: 10}, history.Buckets[2].stationHistoryDuration)
	require.Equal(t, 0.0, *history.Buckets[0].CPU)
	require.Nil(t, history.Buckets[0].Disk)
	require.Equal(t, 80.0, *history.Buckets[2].CPU)
	require.Equal(t, 60.0, *history.Buckets[2].Disk)
	for _, bucket := range history.Buckets {
		require.EqualValues(t, 60, bucket.Online+bucket.Offline+bucket.Unknown)
	}
	require.Equal(t, stationHistoryDuration{Offline: 60}, buildStationHistory(nil, 1000, 1060, 60, true, false).Summary)
	require.Equal(t, stationHistoryDuration{Unknown: 60}, buildStationHistory(nil, 1000, 1060, 60, false, true).Summary)
}

func TestStationMaintenanceHistoryScopesTelemetryAndOperationResults(t *testing.T) {
	previous, previousConfig := database.DB, database.ConfigDB
	setupStationRuntimeTestDB(t)
	t.Cleanup(func() { database.DB, database.ConfigDB = previous, previousConfig })
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}))
	require.NoError(t, database.DB.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Test booth",
		Config: []byte(`{"retro_maintenance_users":["field-a"]}`)}).Error)
	now := time.Now().UTC().Truncate(time.Second)
	heartbeat := func(id, tenant, topic string, observed, received time.Time) {
		t.Helper()
		raw, err := mqttprotocol.Encode(mqttprotocol.Envelope{
			ID: id, Version: 3, Kind: "telemetry", Name: "device.heartbeat", Time: observed.Unix(),
			Data: map[string]interface{}{"host": map[string]interface{}{"cpu_usage_percent": 45,
				"memory":        map[string]interface{}{"total_bytes": 1000, "available_bytes": 300},
				"delivery_disk": map[string]interface{}{"total_bytes": 1000, "available_bytes": 500}}},
		})
		require.NoError(t, err)
		require.NoError(t, database.DB.Create(&models.DeviceRecord{TenantID: tenant, DeviceID: "station-a", Topic: topic,
			EventID: id, Kind: "telemetry", EventType: "device.heartbeat", Payload: raw, CreatedAt: received}).Error)
	}
	topic := mqttprotocol.ServiceTridentEventTopic("station-a")
	start := now.Add(-15 * time.Minute)
	heartbeat("fresh", "tenant-a", topic, start, start.In(time.FixedZone("UTC+08", 8*60*60)))
	heartbeat("stale", "tenant-a", topic, now.Add(-5*time.Minute), now.Add(-10*time.Second))
	heartbeat("camera", "tenant-a", mqttprotocol.ServiceCameraEventTopic("station-a"), now.Add(-time.Minute), now.Add(-time.Minute))
	heartbeat("foreign", "tenant-b", topic, now.Add(-time.Minute), now.Add(-time.Minute))
	commandAt := now.Add(-2 * time.Minute)
	commandCompleted := commandAt.Add(time.Second)
	command := models.DeviceCommandOutbox{TenantID: "tenant-a", DeviceID: "station-a", MessageID: "os-message",
		Kind: "os.restart", Status: "applied", PayloadJSON: []byte(`{}`), Generation: devicecommand.MaintenanceGeneration,
		CreatedAt: commandAt, AppliedAt: &commandCompleted, ResultMessageID: "result-1",
		ResultJSON: []byte(`{"result":"succeeded","completion_basis":"windows_restart_request"}`)}
	require.NoError(t, database.DB.Create(&command).Error)

	const path = "/stations/station-a/maintenance/history"
	const pattern = "/stations/:id/maintenance/history"
	router := gin.New()
	for _, session := range []struct{ path, tenant, user string }{
		{"/field", "tenant-a", "field-a"}, {"/forbidden", "tenant-a", "field-b"}, {"/foreign", "tenant-b", "field-a"},
	} {
		router.GET(session.path+pattern, func(c *gin.Context) {
			c.Set("tenant_id", session.tenant)
			c.Set("user_id", session.user)
			c.Set(fieldQRContextKey, true)
		}, GetStationMaintenanceHistory)
	}
	call := func(uri string, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, uri, nil))
		require.Equal(t, status, response.Code, response.Body.String())
		return response
	}
	call("/forbidden"+path, http.StatusForbidden)
	call("/foreign"+path, http.StatusNotFound)
	call("/field"+path+"?range=90d", http.StatusBadRequest)
	response := call("/field"+path+"?range=1h", http.StatusOK)
	var history stationHistory
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &history))
	require.Len(t, history.Buckets, 60)
	require.EqualValues(t, 120, history.Summary.Online, "stale, foreign and camera telemetry must not extend availability")
	require.EqualValues(t, time.Hour/time.Second, history.Summary.Online+history.Summary.Offline+history.Summary.Unknown)
	var counted int
	for _, bucket := range history.Buckets {
		if bucket.CPU == nil {
			continue
		}
		counted++
		require.Equal(t, 45.0, *bucket.CPU)
		require.Equal(t, 70.0, *bucket.RAM)
		require.Equal(t, 50.0, *bucket.Disk)
	}
	require.Equal(t, 1, counted)
	require.Len(t, history.Events, 2)
	require.Equal(t, "windows_restart_request", history.Events[0].Basis)
	require.Equal(t, "submitted", history.Events[1].Status)
	require.NoError(t, database.DB.Create(&models.DeviceRecord{TenantID: "tenant-a", DeviceID: "station-a", Topic: topic,
		EventID: "invalid-record", Kind: "telemetry", EventType: "device.heartbeat", Payload: []byte(`{}`), CreatedAt: start}).Error)
	call("/field"+path+"?range=1h", http.StatusInternalServerError)
}
