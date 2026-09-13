package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestParseSupplyPageParamsValidatesBoundedWorkspaceQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	request := httptest.NewRequest("GET", "/api/v1/operator/supplies?view=history&page=2&page_size=50&q=%20%20mini%20%20&history_action=replace", nil)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = request
	params, err := parseSupplyPageParams(context)
	require.NoError(t, err)
	require.Equal(t, "history", params.view)
	require.Equal(t, 2, params.page)
	require.Equal(t, 50, params.pageSize)
	require.Equal(t, 50, params.offset)
	require.Equal(t, "mini", params.q)
	require.Equal(t, "replace", params.historyAction)

	for _, query := range []string{"page_size=15", "status=broken", "view=other", "page=0", "history_action=delete"} {
		context, _ = gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest("GET", "/api/v1/operator/supplies?"+query, nil)
		_, err = parseSupplyPageParams(context)
		require.Error(t, err, query)
	}
}

func TestSupplyWorkspaceFiltersUnknownsAndKeepsHistoryBeyondLegacyLimit(t *testing.T) {
	var available int
	devices := []gin.H{
		{"device_id": "known", "device_name": "Known", "model": "Mini", "location_name": "Lobby", "available_copies": &available, "confidence": "counted", "low": false},
		{"device_id": "unknown", "device_name": "Unknown", "model": "Mini", "location_name": "Lobby", "available_copies": (*int)(nil), "confidence": "unknown", "low": false},
		{"device_id": "uncertain", "device_name": "Uncertain", "model": "Mini", "location_name": "Back", "available_copies": &available, "confidence": "uncertain", "low": true},
	}
	require.Len(t, filterSupplyDevicesForTest(devices, "", "unknown"), 1)
	require.Len(t, filterSupplyDevicesForTest(devices, "lobby", "healthy"), 1)

	history := make([]models.SupplyHistory, 205)
	page := pageSlice(history, 9, 25)
	require.Len(t, page, 5)
}

func filterSupplyDevicesForTest(values []gin.H, query, status string) []gin.H {
	result := make([]gin.H, 0, len(values))
	for _, value := range values {
		if supplyDeviceMatches(value, query, status) {
			result = append(result, value)
		}
	}
	return result
}

func TestListSupplyRecordsPaginatesHistoryBeyondLegacyLimit(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.SupplyProfile{}, &models.SupplyInventory{}, &models.SupplyLoad{}, &models.DeviceRecord{}, &models.SupplyHistory{}))
	for index := 0; index < 205; index++ {
		require.NoError(t, db.Create(&models.SupplyHistory{TenantID: "tenant-supplies", LocationID: "lobby", Model: "Mini", Source: "device", Action: "inspect", ActorID: "operator", Reason: "count", CreatedAt: time.Date(2026, 1, 1, 0, index, 0, 0, time.UTC)}).Error)
	}

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest("GET", "/api/v1/operator/supplies?view=history&page=21&page_size=10", nil)
	context.Set("user_role", "admin")
	context.Set("tenant_id", "tenant-supplies")
	ListSupplyRecords(context)
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
	var body struct {
		History   []models.SupplyHistory `json:"history"`
		Workspace map[string]struct {
			Total int `json:"total"`
		} `json:"workspace"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Len(t, body.History, 5)
	require.Equal(t, 205, body.Workspace["history"].Total)
}

func TestListSupplyRecordsPlatformAdminCanSelectTenantScope(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.SupplyProfile{}, &models.SupplyInventory{}, &models.SupplyLoad{}, &models.DeviceRecord{}, &models.SupplyHistory{}))
	require.NoError(t, db.Create(&models.Station{ID: "dealer-a-device", TenantID: "dealer-a", Name: "Dealer A", Type: "booth"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "dealer-b-device", TenantID: "dealer-b", Name: "Dealer B", Type: "booth"}).Error)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest("GET", "/api/v1/operator/supplies?tenant_id=dealer-b", nil)
	context.Set("user_role", "super_admin")
	context.Set("tenant_id", "dealer-a")
	ListSupplyRecords(context)
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
	var body struct {
		Devices []struct {
			DeviceID   string `json:"device_id"`
			OperatorID string `json:"operator_id"`
		} `json:"devices"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Len(t, body.Devices, 1)
	require.Equal(t, "dealer-b-device", body.Devices[0].DeviceID)
	require.Equal(t, "dealer-b", body.Devices[0].OperatorID)
}
