package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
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
	group.POST("/acl-template/sync", SyncMQTTDeviceACLTemplate)
	group.GET("/policy", GetMQTTServiceAccountPolicy)
	group.PUT("/policy", UpdateMQTTServiceAccountPolicy)
	group.POST("/policy/dry-run", DryRunMQTTServiceAccountPolicy)
	return r
}

func TestMQTTServiceAccountPolicyCanBeEditedWithoutFrontendDefaults(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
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

func TestMQTTDeviceACLTemplateSyncWithNoDevicePrincipals(t *testing.T) {
	r := setupMQTTServiceAccountConfigRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/api/mqtt/service-account/acl-template/sync", nil)
	req.Header.Set("X-Test-Role", "super_admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.JSONEq(t, `{"result":{"total":0,"synced":0,"failed":0,"failures":[]}}`, w.Body.String())
}
