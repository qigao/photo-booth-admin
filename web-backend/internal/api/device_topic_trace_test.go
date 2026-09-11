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
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
)

func setupDeviceTopicTraceTest(t *testing.T) *gin.Engine {
	t.Helper()

	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)

	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() {
		database.DB = originalDB
	})

	require.NoError(t, db.AutoMigrate(&models.DeviceTopicTrace{}))

	r := gin.New()
	r.GET("/api/mqtt/traces", func(c *gin.Context) {
		c.Set("user_role", c.DefaultQuery("role", "admin"))
		c.Set("tenant_id", c.DefaultQuery("actor_tenant_id", "tenant-a"))
		c.Set("user_id", c.DefaultQuery("actor_user_id", "store-a"))
		ListDeviceTopicTraces(c)
	})
	return r
}

func TestListDeviceTopicTracesFiltersByDeviceKindAndTime(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)

	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:          "trace-a",
		TenantID:    "tenant-a",
		DeviceID:    "device-a",
		Topic:       "booth/service/device-a/trident/event",
		Kind:        "trident/event",
		Direction:   models.DeviceTopicTraceDirectionInbound,
		MessageKind: "device.command.applied",
		Payload:     datatypes.JSON([]byte(`{"kind":"event","event_type":"device.command.applied"}`)),
		CreatedAt:   time.Date(2026, 4, 26, 10, 0, 0, 0, time.UTC),
	}).Error)
	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:        "trace-b",
		TenantID:  "tenant-a",
		DeviceID:  "device-b",
		Topic:     "booth/service/device-b/camera/event",
		Kind:      "camera/event",
		Direction: models.DeviceTopicTraceDirectionInbound,
		Payload:   datatypes.JSON([]byte(`{"status":"online"}`)),
		CreatedAt: time.Date(2026, 4, 25, 10, 0, 0, 0, time.UTC),
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces?device_id=device-a&kind=trident%2Fevent&from=2026-04-26T00:00:00Z&to=2026-04-26T23:59:59Z", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Traces []models.DeviceTopicTrace `json:"traces"`
		Total  int64                     `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.EqualValues(t, 1, resp.Total)
	require.Len(t, resp.Traces, 1)
	require.Equal(t, "trace-a", resp.Traces[0].ID)
}

func TestListDeviceTopicTracesFiltersExactOperationID(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)

	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:            "trace-operation",
		TenantID:      "tenant-a",
		DeviceID:      "device-a",
		Topic:         "booth/groups/great-wall/devices/device-a/trident/command",
		Kind:          "trident/command",
		Direction:     models.DeviceTopicTraceDirectionOutbound,
		MessageKind:   "package_sync",
		OperationID:   "operation-a",
		CorrelationID: "operation-a",
		Payload:       datatypes.JSON([]byte(`{"schema":"picimpact.station.command.v1","kind":"command","type":"package_sync","operation_id":"operation-a"}`)),
		CreatedAt:     time.Now(),
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces?operation_id=operation-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Traces []models.DeviceTopicTrace `json:"traces"`
		Total  int64                     `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.EqualValues(t, 1, resp.Total)
	require.Len(t, resp.Traces, 1)
	require.Equal(t, "trace-operation", resp.Traces[0].ID)
}

func TestListDeviceTopicTracesFiltersCameraCommands(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)

	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:          "trace-payment",
		TenantID:    "tenant-a",
		DeviceID:    "device-a",
		Topic:       "booth/groups/great-wall/devices/device-a/camera/command",
		Kind:        "camera/command",
		Direction:   models.DeviceTopicTraceDirectionOutbound,
		MessageKind: "payment_update",
		Payload:     datatypes.JSON([]byte(`{"type":"payment_update","status":"paid"}`)),
		CreatedAt:   time.Now(),
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces?kind=camera%2Fcommand&direction=outbound", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Traces []models.DeviceTopicTrace `json:"traces"`
		Total  int64                     `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.EqualValues(t, 1, resp.Total)
	require.Len(t, resp.Traces, 1)
	require.Equal(t, "trace-payment", resp.Traces[0].ID)
}

func TestListDeviceTopicTracesRejectsPrinterStore(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)

	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:        "trace-owned",
		TenantID:  "tenant-a",
		DeviceID:  "printer-a",
		Topic:     "booth/groups/great-wall/devices/printer-a/trident/command",
		Kind:      "trident/command",
		Direction: models.DeviceTopicTraceDirectionOutbound,
		Payload:   datatypes.JSON([]byte(`{"type":"print"}`)),
		CreatedAt: time.Now(),
	}).Error)
	require.NoError(t, database.DB.Create(&models.DeviceTopicTrace{
		ID:        "trace-other",
		TenantID:  "tenant-a",
		DeviceID:  "printer-b",
		Topic:     "booth/groups/great-wall/devices/printer-b/trident/command",
		Kind:      "trident/command",
		Direction: models.DeviceTopicTraceDirectionOutbound,
		Payload:   datatypes.JSON([]byte(`{"type":"print"}`)),
		CreatedAt: time.Now(),
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces?role=printer_store&actor_user_id=store-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestListDeviceTopicTracesDefaultIncludesInboundAndPublishedMessages(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)
	for _, trace := range []models.DeviceTopicTrace{
		{
			ID: "trace-inbound", TenantID: "tenant-a", DeviceID: "device-a",
			Topic: "booth/service/device-a/camera/event", Kind: "camera/event",
			Direction: models.DeviceTopicTraceDirectionInbound, Payload: datatypes.JSON([]byte(`{"type":"photo.completed"}`)), CreatedAt: time.Now(),
		},
		{
			ID: "trace-outbound", TenantID: "tenant-a", DeviceID: "device-a",
			Topic: "booth/groups/great-wall/devices/device-a/camera/command", Kind: "camera/command",
			Direction: models.DeviceTopicTraceDirectionOutbound, Payload: datatypes.JSON([]byte(`{"type":"payment_update"}`)), CreatedAt: time.Now().Add(time.Second),
		},
	} {
		require.NoError(t, database.DB.Create(&trace).Error)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		Traces []models.DeviceTopicTrace `json:"traces"`
		Total  int64                     `json:"total"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.EqualValues(t, 2, resp.Total)
	require.Len(t, resp.Traces, 2)
	require.Equal(t, models.DeviceTopicTraceDirectionOutbound, resp.Traces[0].Direction)
	require.Equal(t, models.DeviceTopicTraceDirectionInbound, resp.Traces[1].Direction)
}

func TestListDeviceTopicTracesRejectsSuperAdmin(t *testing.T) {
	r := setupDeviceTopicTraceTest(t)

	req := httptest.NewRequest(http.MethodGet, "/api/mqtt/traces?role=super_admin&tenant_id=tenant-a", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusForbidden, w.Code)
}
