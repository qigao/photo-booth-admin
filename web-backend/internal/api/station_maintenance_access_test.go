package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestStationMaintenanceAccessToggle(t *testing.T) {
	r, tenantID := setupStationTestRouter(t)
	require.NoError(t, database.DB.AutoMigrate(&models.RolePermission{}))
	configured := models.Station{ID: "access-configured", TenantID: tenantID, Name: "Configured station", Status: "active",
		Config: []byte(`{"retro_maintenance":{"app.status":["camera"]},"retro_update_platform":"windows-x64","retro_maintenance_users":["field-a"],"other":{"value":9}}`)}
	fresh := models.Station{ID: "access-fresh", TenantID: tenantID, Name: "Fresh station", Status: "active"}
	foreign := models.Station{ID: "access-foreign", TenantID: "other-tenant", Name: "Foreign station"}
	require.NoError(t, database.DB.Create(&[]models.Station{configured, fresh, foreign}).Error)
	const path = "/stations/:id/maintenance-access"
	r.GET(path, withStationActor(tenantID, "admin"), TenantAdminMiddleware(), PermissionMiddleware("devices", false), GetStationMaintenanceAccess)
	r.PUT(path, withStationActor(tenantID, "admin"), TenantAdminMiddleware(), PermissionMiddleware("devices", true), UpdateStationMaintenanceAccess)
	r.PUT("/platform"+path, withStationActor("", "super_admin"), TenantAdminMiddleware(), PermissionMiddleware("devices", true), UpdateStationMaintenanceAccess)
	r.PUT("/stations/:id", withStationActor(tenantID, "admin"), UpdateStation)

	call := func(method, url, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(method, url, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, request)
		require.Equal(t, status, response.Code, response.Body.String())
		return response
	}
	const configuredPath = "/stations/access-configured/maintenance-access"
	const freshPath = "/stations/access-fresh/maintenance-access"
	const foreignPath = "/stations/access-foreign/maintenance-access"

	require.JSONEq(t, `{"enabled":true,"can_manage":true}`, call(http.MethodGet, configuredPath, "", http.StatusOK).Body.String())
	require.JSONEq(t, `{"enabled":false,"can_manage":true}`, call(http.MethodGet, freshPath, "", http.StatusOK).Body.String())
	call(http.MethodGet, foreignPath, "", http.StatusNotFound)
	call(http.MethodPut, configuredPath, `{}`, http.StatusBadRequest)
	call(http.MethodPut, foreignPath+"?tenant_id=other-tenant", `{"enabled":true}`, http.StatusNotFound)
	call(http.MethodPut, "/platform"+configuredPath, `{"enabled":true}`, http.StatusForbidden)

	call(http.MethodPut, configuredPath, `{"enabled":false}`, http.StatusOK)
	call(http.MethodPut, configuredPath, `{"enabled":false}`, http.StatusOK)
	require.NoError(t, database.DB.First(&configured, "id = ?", configured.ID).Error)
	require.Empty(t, stationMaintenancePolicy(configured))
	require.JSONEq(t, `{"retro_maintenance_enabled":false,"retro_maintenance":{"app.status":["camera"]},"retro_update_platform":"windows-x64","retro_maintenance_users":["field-a"],"other":{"value":9}}`, string(configured.Config))
	var auditCount int64
	require.NoError(t, database.DB.Model(&models.AuditLog{}).Where("resource = ? AND action = ?", configured.ID, "station.maintenance_access").Count(&auditCount).Error)
	require.EqualValues(t, 1, auditCount)

	call(http.MethodPut, configuredPath, `{"enabled":true}`, http.StatusOK)
	require.NoError(t, database.DB.First(&configured, "id = ?", configured.ID).Error)
	require.Equal(t, maintenancePolicy{"app.status": {"camera"}}, stationMaintenancePolicy(configured))
	call(http.MethodPut, freshPath, `{"enabled":true}`, http.StatusOK)
	require.NoError(t, database.DB.First(&fresh, "id = ?", fresh.ID).Error)
	require.Equal(t, maintenancePolicy{"os.status": {}}, stationMaintenancePolicy(fresh))
	require.JSONEq(t, `{"retro_maintenance_enabled":true}`, string(fresh.Config))
	fresh.Status = "disabled"
	require.Empty(t, stationMaintenancePolicy(fresh))

	require.NoError(t, database.DB.Create(&models.RolePermission{TenantID: tenantID, Role: "admin", Resource: "devices", CanRead: true}).Error)
	require.JSONEq(t, `{"enabled":true,"can_manage":false}`, call(http.MethodGet, configuredPath, "", http.StatusOK).Body.String())
	call(http.MethodPut, configuredPath, `{"enabled":false}`, http.StatusForbidden)
	call(http.MethodPut, "/stations/access-configured", `{"config":"{}"}`, http.StatusForbidden)
}
