package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupMQTTServiceAccountConfigRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	configDB, err := database.NewTestConnection()
	require.NoError(t, err)
	mainDB, err := database.NewTestConnection()
	require.NoError(t, err)
	database.ConfigDB = configDB
	database.DB = mainDB
	require.NoError(t, configDB.AutoMigrate(&models.SystemConfig{}))
	require.NoError(t, mainDB.AutoMigrate(&models.MQTTPrincipal{}))
	require.NoError(t, mqttsync.SetDeviceACLTemplateOverride(""))
	t.Cleanup(func() {
		require.NoError(t, mqttsync.SetDeviceACLTemplateOverride(""))
	})

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("X-Test-Role"))
		c.Set("tenant_id", c.GetHeader("X-Test-Operator"))
		c.Next()
	})
	group := r.Group("/api/mqtt/service-account")
	group.Use(SuperAdminMiddleware())
	group.PUT("/broker", UpdateMQTTBroker)
	group.GET("/acl-template", GetMQTTDeviceACLTemplate)
	group.PUT("/acl-template", UpdateMQTTDeviceACLTemplate)
	group.POST("/acl-template/dry-run", DryRunMQTTDeviceACLTemplate)
	group.POST("/acl-template/sync", SyncMQTTDeviceACLTemplate)
	group.GET("/policy", GetMQTTServiceAccountPolicy)
	group.PUT("/policy", UpdateMQTTServiceAccountPolicy)
	group.POST("/policy/dry-run", DryRunMQTTServiceAccountPolicy)
	return r
}

func TestUpdateBrokerRequiresPlatformAdmin(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	require.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	for _, test := range []struct {
		role     string
		endpoint string
		status   int
	}{
		{"admin", "mqtts://broker.example.test:8883", http.StatusForbidden},
		{"super_admin", "tcp://broker.example.test:1883", http.StatusBadRequest},
		{"super_admin", "mqtts://broker.example.test:8883", http.StatusNoContent},
	} {
		req := httptest.NewRequest(http.MethodPut, "/api/mqtt/service-account/broker", strings.NewReader(`{"endpoint":"`+test.endpoint+`"}`))
		req.Header.Set("X-Test-Role", test.role)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		require.Equal(t, test.status, response.Code, response.Body.String())
	}
}

func TestMQTTServiceAccountPolicyCanBeEditedWithoutFrontendDefaults(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	flowieconfig.UseEnvironmentDefaults()
	t.Setenv("PICIMPACT_DOMAIN", "booth")

	getReq := httptest.NewRequest(http.MethodGet, "/api/mqtt/service-account/policy", nil)
	getReq.Header.Set("X-Test-Role", "super_admin")
	getW := httptest.NewRecorder()
	r.ServeHTTP(getW, getReq)
	require.Equal(t, http.StatusOK, getW.Code, getW.Body.String())
	require.Contains(t, getW.Body.String(), `"source":"built_in"`)
	require.Contains(t, getW.Body.String(), `"booth/service/+/camera/event"`)

	candidate := `{"subscribe_topic_filters":["{{.Domain}}/service/+/trident/event"],"publish_topic_filters":["{{.Domain}}/groups/+/devices/+/trident/command"]}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/mqtt/service-account/policy", strings.NewReader(candidate))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("X-Test-Role", "super_admin")
	putW := httptest.NewRecorder()
	r.ServeHTTP(putW, putReq)
	require.Equal(t, http.StatusOK, putW.Code, putW.Body.String())
	require.Contains(t, putW.Body.String(), `"source":"super_admin"`)
	require.Contains(t, putW.Body.String(), `"booth/service/+/trident/event"`)
	require.NotEmpty(t, database.GetConfigValue(mqttsync.BackendServicePolicyConfigKey))

	invalid := `{"subscribe_topic_filters":["{{.Domain}}/groups/#/devices"],"publish_topic_filters":["{{.Domain}}/groups/+/devices/+/trident/command"]}`
	dryReq := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/policy/dry-run", strings.NewReader(invalid))
	dryReq.Header.Set("Content-Type", "application/json")
	dryReq.Header.Set("X-Test-Role", "super_admin")
	dryW := httptest.NewRecorder()
	r.ServeHTTP(dryW, dryReq)
	require.Equal(t, http.StatusBadRequest, dryW.Code, dryW.Body.String())
	require.Contains(t, dryW.Body.String(), "invalid subscribe topic filter")
	require.Contains(t, database.GetConfigValue(mqttsync.BackendServicePolicyConfigKey), "trident/event")
}

func TestMQTTDeviceACLTemplateSuperAdminAPI(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", "")
	for _, principal := range []models.MQTTPrincipal{
		{ID: "station-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
		{ID: "printer-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "printer-a", Username: "printer-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
		{ID: "other-station-principal", TenantID: "tenant-b", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-b", Username: "station-b", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
		{ID: "user-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerUser, OwnerID: "user-a", Username: "user-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
	} {
		require.NoError(t, database.DB.Create(&principal).Error)
	}

	templateText := `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`
	body, err := json.Marshal(map[string]string{"template": templateText})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/mqtt/service-account/acl-template", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Role", "super_admin")
	req.Header.Set("X-Test-Operator", "tenant-a")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, templateText, database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey))
	require.Equal(t, templateText, mqttsync.DeviceACLTemplateOverride())

	var station, printer, otherStation, user models.MQTTPrincipal
	require.NoError(t, database.DB.First(&station, "id = ?", "station-principal").Error)
	require.NoError(t, database.DB.First(&printer, "id = ?", "printer-principal").Error)
	require.NoError(t, database.DB.First(&otherStation, "id = ?", "other-station-principal").Error)
	require.NoError(t, database.DB.First(&user, "id = ?", "user-principal").Error)
	require.Equal(t, models.MQTTPrincipalSyncPending, station.SyncStatus)
	require.Equal(t, models.MQTTPrincipalSyncPending, printer.SyncStatus)
	require.Equal(t, models.MQTTPrincipalSyncPending, otherStation.SyncStatus)
	require.Equal(t, models.MQTTPrincipalSyncSynced, user.SyncStatus)

	getReq := httptest.NewRequest(http.MethodGet, "/api/mqtt/service-account/acl-template", nil)
	getReq.Header.Set("X-Test-Role", "super_admin")
	getReq.Header.Set("X-Test-Operator", "tenant-b")
	getW := httptest.NewRecorder()
	r.ServeHTTP(getW, getReq)
	require.Equal(t, http.StatusOK, getW.Code)
	require.Contains(t, getW.Body.String(), `"source":"super_admin"`)
	require.Contains(t, getW.Body.String(), `"pending_principals":3`)
	var visible struct {
		Settings mqttDeviceACLTemplateSettings `json:"acl_template"`
	}
	require.NoError(t, json.Unmarshal(getW.Body.Bytes(), &visible))
	require.Equal(t, templateText, visible.Settings.StationTemplate)
	require.Equal(t, templateText, visible.Settings.PrinterTemplate)

	clearBody, err := json.Marshal(map[string]string{"template": ""})
	require.NoError(t, err)
	clearReq := httptest.NewRequest(http.MethodPut, "/api/mqtt/service-account/acl-template", bytes.NewReader(clearBody))
	clearReq.Header.Set("Content-Type", "application/json")
	clearReq.Header.Set("X-Test-Role", "super_admin")
	clearW := httptest.NewRecorder()
	r.ServeHTTP(clearW, clearReq)
	require.Equal(t, http.StatusOK, clearW.Code, clearW.Body.String())
	require.Empty(t, database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey))
	require.Empty(t, mqttsync.DeviceACLTemplateOverride())
	require.Contains(t, clearW.Body.String(), `"source":"built_in"`)

	forbiddenReq := httptest.NewRequest(http.MethodGet, "/api/mqtt/service-account/acl-template", nil)
	forbiddenReq.Header.Set("X-Test-Role", "admin")
	forbiddenW := httptest.NewRecorder()
	r.ServeHTTP(forbiddenW, forbiddenReq)
	require.Equal(t, http.StatusForbidden, forbiddenW.Code)
}

func TestMQTTDeviceACLTemplateRejectsInvalidDocumentWithoutChangingStoredValue(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	current := `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`
	require.NoError(t, database.ConfigDB.Create(&models.SystemConfig{Key: mqttsync.DeviceACLTemplateConfigKey, Value: current}).Error)
	require.NoError(t, mqttsync.SetDeviceACLTemplateOverride(current))

	body, err := json.Marshal(map[string]string{"template": "user {{.Username}} allow {\r\n  publish topic invalid\r\n}"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPut, "/api/mqtt/service-account/acl-template", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Equal(t, current, database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey))
	require.Equal(t, current, mqttsync.DeviceACLTemplateOverride())
}

func TestMQTTDeviceACLTemplateSyncWithNoDevicePrincipals(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/acl-template/sync", nil)
	req.Header.Set("X-Test-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, `{"result":{"total":0,"synced":0,"failed":0,"failures":[]}}`, w.Body.String())
}

func TestMQTTDeviceACLTemplateDryRunReturnsSemanticDiagnosticsWithoutSaving(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	body, err := json.Marshal(map[string]string{"template": "user {{.Username}} allow {\r\n  publish topic invalid\r\n}"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/acl-template/dry-run", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"valid":false`)
	require.Contains(t, w.Body.String(), `"validation_level":"local"`)
	require.Contains(t, w.Body.String(), `"code":"template_invalid"`)
	require.Empty(t, database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey))
	require.Empty(t, mqttsync.DeviceACLTemplateOverride())

	missingReq := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/acl-template/dry-run", strings.NewReader(`{}`))
	missingReq.Header.Set("Content-Type", "application/json")
	missingReq.Header.Set("X-Test-Role", "super_admin")
	missingW := httptest.NewRecorder()
	r.ServeHTTP(missingW, missingReq)
	require.Equal(t, http.StatusBadRequest, missingW.Code)
}

func TestMQTTDeviceACLTemplateDryRunRequiresFlowieForEnabledDevices(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	require.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "station-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-a", Enabled: true,
	}).Error)
	body, err := json.Marshal(map[string]string{"template": `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/acl-template/dry-run", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "Flowie management RPC is unavailable")
}

func setupMQTTServiceAccountConfigTest(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	flowieconfig.UseEnvironmentDefaults()

	previousDB := database.DB
	previousConfigDB := database.ConfigDB
	t.Cleanup(func() {
		flowieconfig.UseEnvironmentDefaults()
		database.DB = previousDB
		database.ConfigDB = previousConfigDB
	})

	mainDB, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, mainDB.AutoMigrate(&models.Tenant{}, &models.AuditLog{}))
	database.DB = mainDB

	configDB, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, configDB.AutoMigrate(&models.SystemConfig{}))
	database.ConfigDB = configDB

	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("MQTT_USER", "picimpact-backend")
	t.Setenv("MQTT_CLIENT_ID", "picimpact-backend-runtime")
	t.Setenv("MQTT_PASSWORD", "backend-mqtt-password")
	t.Setenv("FLOWIE_AUTH_SERVICE_ID", "")
	t.Setenv("FLOWIE_AUTH_SERVICE_DOMAIN", "")
	t.Setenv("FLOWIE_AUTH_SERVICE_TOKEN", "")

	router := gin.New()
	router.GET("/mqtt/service-account", GetMQTTServiceAccountStatus)
	router.PUT("/mqtt/service-account/config", func(c *gin.Context) {
		c.Set("user_id", "super-user")
		c.Set("email", "super@example.test")
		UpdateFlowieManagementConfig(c)
	})
	return router
}

func TestUpdateFlowieManagementConfigPersistsAndReturnsOnlyMaskedState(t *testing.T) {
	router := setupMQTTServiceAccountConfigTest(t)
	requestBody := `{"control_endpoint":"https://mqtt.dev.my-photo.xyz","management_rpc_endpoint":"https://mqtt.dev.my-photo.xyz/private/management/rpc","business_domain":"warehouse","management_principal":"warehouse-control","management_password":"new-management-password"}`
	req := httptest.NewRequest(http.MethodPut, "/mqtt/service-account/config", strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, req)

	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), "new-management-password")
	var payload struct {
		ManagementConfig struct {
			ControlEndpoint              string `json:"control_endpoint"`
			ManagementRPCEndpoint        string `json:"management_rpc_endpoint"`
			BusinessDomain               string `json:"business_domain"`
			ManagementPrincipal          string `json:"management_principal"`
			ManagementPasswordConfigured bool   `json:"management_password_configured"`
		} `json:"management_config"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	require.Equal(t, "https://mqtt.dev.my-photo.xyz", payload.ManagementConfig.ControlEndpoint)
	require.Equal(t, "https://mqtt.dev.my-photo.xyz/private/management/rpc", payload.ManagementConfig.ManagementRPCEndpoint)
	require.Equal(t, "warehouse", payload.ManagementConfig.BusinessDomain)
	require.Equal(t, "warehouse-control", payload.ManagementConfig.ManagementPrincipal)
	require.True(t, payload.ManagementConfig.ManagementPasswordConfigured)

	stored, err := flowieconfig.Load(database.ConfigDB)
	require.NoError(t, err)
	require.Equal(t, "https://mqtt.dev.my-photo.xyz", stored.ControlEndpoint)
	require.Equal(t, "https://mqtt.dev.my-photo.xyz/private/management/rpc", stored.ManagementRPCEndpoint)
	require.Equal(t, "new-management-password", stored.ManagementPassword)

	var audit models.AuditLog
	require.NoError(t, database.DB.First(&audit, "action = ?", "flowie_management_config_updated").Error)
	require.NotContains(t, audit.Metadata, "new-management-password")
	require.JSONEq(t, `{"control_endpoint":"https://mqtt.dev.my-photo.xyz","management_rpc_endpoint":"https://mqtt.dev.my-photo.xyz/private/management/rpc","business_domain":"warehouse","management_principal":"warehouse-control","password_changed":true}`, audit.Metadata)
}

func TestUpdateFlowieManagementConfigRejectsInsecureControlEndpoint(t *testing.T) {
	router := setupMQTTServiceAccountConfigTest(t)
	requestBody := `{"control_endpoint":"http://mqtt.dev.my-photo.xyz","business_domain":"warehouse","management_principal":"warehouse-control","management_password":"new-management-password"}`
	req := httptest.NewRequest(http.MethodPut, "/mqtt/service-account/config", strings.NewReader(requestBody))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, req)

	require.Equal(t, http.StatusBadRequest, response.Code)
	var count int64
	require.NoError(t, database.ConfigDB.Model(&models.SystemConfig{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestUpdateFlowieManagementConfigRejectsShortPasswordWithoutPartialWrite(t *testing.T) {
	router := setupMQTTServiceAccountConfigTest(t)
	requestBody := `{"business_domain":"warehouse","management_principal":"warehouse-control","management_password":"too-short"}`
	req := httptest.NewRequest(http.MethodPut, "/mqtt/service-account/config", bytes.NewBufferString(requestBody))
	req.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, req)

	require.Equal(t, http.StatusBadRequest, response.Code)
	var count int64
	require.NoError(t, database.ConfigDB.Model(&models.SystemConfig{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestGetMQTTServiceAccountStatusNeverReturnsManagementPassword(t *testing.T) {
	router := setupMQTTServiceAccountConfigTest(t)
	_, err := flowieconfig.Save(database.ConfigDB, flowieconfig.Update{
		ControlEndpoint:       "https://mqtt.dev.my-photo.xyz",
		ManagementRPCEndpoint: "https://mqtt.dev.my-photo.xyz/private/management/rpc",
		BusinessDomain:        "warehouse",
		ManagementPrincipal:   "warehouse-control",
		ManagementPassword:    "never-return-this-password",
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/mqtt/service-account", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)

	require.Equal(t, http.StatusOK, response.Code)
	require.NotContains(t, response.Body.String(), "never-return-this-password")
	require.Contains(t, response.Body.String(), `"control_endpoint":"https://mqtt.dev.my-photo.xyz"`)
	require.Contains(t, response.Body.String(), `"management_rpc_endpoint":"https://mqtt.dev.my-photo.xyz/private/management/rpc"`)
	require.Contains(t, response.Body.String(), `"business_domain":"warehouse"`)
	require.Contains(t, response.Body.String(), `"management_password_configured":true`)
}
