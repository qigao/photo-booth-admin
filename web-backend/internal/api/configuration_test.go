package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupConfigurationTestDB(t *testing.T) (*gin.Engine, *models.Station) {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.DB = db
	database.ConfigDB = db
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.Station{}, &models.AuditLog{}, &models.DeviceCommandOutbox{},
		&models.ConfigurationDraft{}, &models.ConfigurationVersion{}, &models.ConfigurationBinding{}, &models.ConfigurationDeployment{},
	))
	require.NoError(t, db.Create(&models.Tenant{ID: "operator-a", Slug: "operator-a", Name: "Operator A", GroupID: "group-a"}).Error)
	station := &models.Station{ID: "device-a", TenantID: "operator-a", Name: "Device A", Location: "shop-a", Type: "booth"}
	require.NoError(t, db.Create(station).Error)
	return gin.Default(), station
}

func configurationContext(c *gin.Context) {
	c.Set("user_id", "admin-a")
	c.Set("user_role", "admin")
	c.Set("tenant_id", "operator-a")
}

func TestListConfigurationKeepsModelQueriesIsolated(t *testing.T) {
	r, station := setupConfigurationTestDB(t)
	r.GET("/api/v1/operator/configuration", func(c *gin.Context) {
		configurationContext(c)
		ListConfiguration(c)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/operator/configuration?source=device", nil)
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body struct {
		Devices []models.Station `json:"devices"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Devices, 1)
	require.Equal(t, station.ID, body.Devices[0].ID)
}

func TestSaveConfigurationDraftRequiresRevisionForExistingDraft(t *testing.T) {
	r, _ := setupConfigurationTestDB(t)
	r.POST("/api/v1/operator/configuration/drafts", func(c *gin.Context) { configurationContext(c); SaveConfigurationDraft(c) })

	body := []byte(`{"source":"device","config":{"currency":"CNY","packages":[]},"reason":"initial"}`)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/operator/configuration/drafts", bytes.NewReader(body))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
	var first models.ConfigurationDraft
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &first))
	require.Equal(t, 1, first.Revision)

	conflictBody := []byte(`{"id":"` + first.ID + `","revision":0,"source":"device","config":{"currency":"CNY","packages":[]},"reason":"stale"}`)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/operator/configuration/drafts", bytes.NewReader(conflictBody))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code)
}

func TestPublishConfigurationDraftCreatesImmutableBindingAndDispatchesMQTTConfigUpdate(t *testing.T) {
	r, station := setupConfigurationTestDB(t)
	var envelopes []map[string]any
	previous := publishStationCommand
	publishStationCommand = func(tenantID, nodeID string, envelope devicecommand.Envelope) error {
		envelopes = append(envelopes, map[string]any{"tenant_id": tenantID, "device_id": nodeID, "envelope": envelope})
		return nil
	}
	t.Cleanup(func() { publishStationCommand = previous })

	r.POST("/api/v1/operator/configuration/drafts", func(c *gin.Context) { configurationContext(c); SaveConfigurationDraft(c) })
	r.POST("/api/v1/operator/configuration/drafts/:id/publish", func(c *gin.Context) { configurationContext(c); PublishConfigurationDraft(c) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/operator/configuration/drafts", bytes.NewBufferString(`{"source":"device","config":{"currency":"CNY","packages":[{"id":"standard","name":"Standard","price_minor":500,"copies":1}],"capture_countdown_seconds":5,"print_enabled":true},"reason":"publish baseline"}`))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
	var draft models.ConfigurationDraft
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &draft))

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/operator/configuration/drafts/"+draft.ID+"/publish", bytes.NewBufferString(`{"revision":1}`))
	r.ServeHTTP(w, req)
	require.Equalf(t, http.StatusOK, w.Code, "response: %s", w.Body.String())

	var version models.ConfigurationVersion
	require.NoError(t, database.DB.First(&version).Error)
	var binding models.ConfigurationBinding
	require.NoError(t, database.DB.First(&binding).Error)
	require.Equal(t, version.ID, binding.VersionID)
	var deployment models.ConfigurationDeployment
	require.NoError(t, database.DB.Where("device_id = ?", station.ID).First(&deployment).Error)
	require.Equal(t, version.ID, deployment.VersionID)
	require.Equal(t, models.ConfigurationDeploymentSent, deployment.Status)
	require.Len(t, envelopes, 1)
	require.Equal(t, "config_update", envelopes[0]["envelope"].(devicecommand.Envelope).Type)
}

func TestConfigurationDeploymentOnlyConfirmsFromDeviceEvents(t *testing.T) {
	_, station := setupConfigurationTestDB(t)
	deployment := &models.ConfigurationDeployment{TenantID: station.TenantID, DeviceID: station.ID, Source: models.ConfigurationSourceDevice, VersionID: "version-a", BindingVersionID: "version-a", Kind: "publish", Status: models.ConfigurationDeploymentSent, OperationID: "operation-a"}
	require.NoError(t, database.DB.Create(deployment).Error)
	command := models.DeviceCommandOutbox{TenantID: station.TenantID, DeviceID: station.ID, Kind: "config_update", OperationID: deployment.OperationID, MessageID: "operation-a:" + station.ID, CorrelationID: deployment.OperationID, AggregateID: deployment.OperationID, Generation: "station-command-v1", AggregateSequence: 1, Topic: "topic", PayloadJSON: []byte(`{"config_version_id":"version-a"}`), ExpiresAt: time.Now().Add(time.Hour)}
	require.NoError(t, database.DB.Create(&command).Error)
	require.NoError(t, reconcileConfigurationDeploymentTx(database.DB, command, "syncing", "result-a", ""))
	var saved models.ConfigurationDeployment
	require.NoError(t, database.DB.First(&saved, "id = ?", deployment.ID).Error)
	require.Equal(t, models.ConfigurationDeploymentAcknowledged, saved.Status)
	require.NoError(t, reconcileConfigurationDeploymentTx(database.DB, command, "applied", "result-b", "applied by firmware"))
	require.NoError(t, database.DB.First(&saved, "id = ?", deployment.ID).Error)
	require.Equal(t, models.ConfigurationDeploymentApplied, saved.Status)
	require.NoError(t, reconcileConfigurationDeploymentTx(database.DB, command, "failed", "result-c", "late failure"))
	require.NoError(t, database.DB.First(&saved, "id = ?", deployment.ID).Error)
	require.Equal(t, models.ConfigurationDeploymentApplied, saved.Status)
}
