package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPlatformAlertRuleManagement(t *testing.T) {
	setupOperationLifecycleTest(t)
	require.NoError(t, database.DB.AutoMigrate(&models.AlertRule{}, &models.Tenant{}))
	require.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-a", Slug: "fixture", Name: "Fixture operator"}).Error)
	router := gin.New()
	rules := router.Group("/alert-rules", func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("Test-Role"))
		c.Set("user_id", "platform-test-user")
	}, SuperAdminMiddleware())
	rules.GET("", ListAlertRules)
	rules.POST("", SaveAlertRule)
	rules.PUT("/:id", UpdateAlertRule)
	rules.DELETE("/:id", DeleteAlertRule)
	call := func(role, method, path, body string, status int, response any) {
		t.Helper()
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Test-Role", role)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		require.Equal(t, status, recorder.Code, recorder.Body.String())
		if response != nil {
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), response))
		}
	}
	const path = "/alert-rules"
	const platform = "super_admin"
	const disabled = `{"name":"Draft","content":"rule draft","enabled":false}`
	const enabled = `{"name":"Live","content":"rule live","enabled":true}`
	var draft, published, legacy models.AlertRule
	call(platform, http.MethodPost, path, disabled, http.StatusCreated, &draft)
	call(platform, http.MethodPost, path, enabled, http.StatusCreated, &published)
	call(platform, http.MethodPost, path+"?tenant_id=tenant-a", enabled, http.StatusCreated, &legacy)
	require.NotEqual(t, draft.ID, published.ID)
	require.Empty(t, draft.TenantID)
	require.False(t, draft.Enabled)
	require.Equal(t, 1, draft.Version)
	require.Equal(t, "tenant-a", legacy.TenantID)

	type history struct {
		Total int `json:"total"`
		Items []struct {
			models.AlertRule
			TenantName string `json:"tenant_name"`
		} `json:"items"`
	}
	var page history
	call(platform, http.MethodGet, path+"?page=2&page_size=1", "", http.StatusOK, &page)
	require.Equal(t, 3, page.Total)
	require.Len(t, page.Items, 1)
	call(platform, http.MethodGet, path+"?tenant_id=tenant-a", "", http.StatusOK, &page)
	require.Equal(t, 1, page.Total)
	require.Equal(t, "Fixture operator", page.Items[0].TenantName)
	draftPath := path + "/" + draft.ID
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		call("admin", method, path+"?tenant_id=tenant-a", enabled, http.StatusForbidden, nil)
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		call("admin", method, draftPath, enabled, http.StatusForbidden, nil)
	}
	const update = `{"name":"Enabled draft","content":"rule draft","enabled":true,"version":1}`
	call(platform, http.MethodPut, draftPath, update, http.StatusOK, &draft)
	require.True(t, draft.Enabled)
	require.Equal(t, 2, draft.Version)
	require.Equal(t, "Enabled draft", draft.Name)
	call(platform, http.MethodPut, draftPath, update, http.StatusConflict, nil)
	call(platform, http.MethodDelete, draftPath, "", http.StatusNoContent, nil)
	call(platform, http.MethodGet, path, "", http.StatusOK, &page)
	require.Equal(t, 2, page.Total)
}

func TestPlatformAlertRulesEvaluateAllDistinctKindsAcrossOperators(t *testing.T) {
	setupOperationLifecycleTest(t)
	require.NoError(t, database.DB.AutoMigrate(&models.AlertRule{}))
	makeRule := func(tenant, kind, reason string, enabled bool) models.AlertRule {
		return models.AlertRule{TenantID: tenant, Name: reason, Enabled: enabled,
			Content: fmt.Sprintf(`rule Match "Fixture" salience 10 {
				when MF.Status == "error"
				then MF.Alert = true; MF.AlertKind = %q; MF.AlertReason = %q; Retract("Match");
			}`, kind, reason)}
	}
	records := []models.AlertRule{
		makeRule("", "device_fault", "platform fault", true),
		makeRule("", "hardware_fault", "platform hardware", true),
		makeRule("", "disabled", "disabled rule", false),
		makeRule("tenant-a", "device_fault", "operator fault", true),
		makeRule("tenant-a", "local_fault", "operator only", true),
	}
	for i := range records {
		require.NoError(t, database.DB.Create(&records[i]).Error)
	}
	for _, tenant := range []string{"tenant-a", "tenant-b"} {
		station := models.Station{ID: tenant + "-booth", TenantID: tenant, Name: tenant + " booth", Location: "lobby"}
		require.NoError(t, database.DB.Create(&station).Error)
		owner := resourcescope.DeviceOwner{TenantID: tenant, OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: station.ID}
		for run := 0; run < 2; run++ {
			require.NoError(t, evaluateRuntimeAlert(owner, stationStatusPayload{EventType: "device.fault"}, "error", nil))
		}
		var alerts []models.OperationAlert
		require.NoError(t, database.DB.Find(&alerts, "tenant_id = ?", tenant).Error)
		reasons := map[string]string{}
		for _, alert := range alerts {
			reasons[alert.Kind] = alert.Reason
		}
		want := map[string]string{"device_fault": "platform fault", "hardware_fault": "platform hardware"}
		if tenant == "tenant-a" {
			want["device_fault"], want["local_fault"] = "operator fault", "operator only"
		}
		require.Len(t, alerts, len(want))
		require.Equal(t, want, reasons)
		var notifications int64
		require.NoError(t, database.DB.Model(&models.OperationNotification{}).Where("tenant_id = ?", tenant).Count(&notifications).Error)
		require.EqualValues(t, len(want), notifications)
	}
}
