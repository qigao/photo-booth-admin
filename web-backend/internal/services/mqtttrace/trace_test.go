package mqtttrace

import (
	"encoding/json"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRecordMessagePersistsDeviceTopicMetadata(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtttrace?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrinterDevice{}, &models.DeviceTopicTrace{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.Station{
		ID: "device-a", TenantID: "tenant-a", Name: "Camera A",
	}).Error)
	// Topic 设备段使用 MQTT principal ID（base Client ID）。
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "device-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "device-a", Username: "device-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	err = RecordMessage(db, "booth/service/device-a/trident/event", models.DeviceTopicTraceDirectionInbound, []byte(`{
		"schema":"picimpact.device.v2",
		"kind":"event",
		"event_type":"device.command.applied",
		"operation_id":"operation-a",
		"correlation_id":"operation-a",
		"payload":{
			"package_id":"pkg-a",
			"order_id":"order-a",
			"job_id":"job-a"
		}
	}`))
	require.NoError(t, err)

	var trace models.DeviceTopicTrace
	require.NoError(t, db.First(&trace).Error)
	require.Equal(t, "tenant-a", trace.TenantID)
	require.Equal(t, "device-a", trace.DeviceID)
	require.Equal(t, "trident/event", trace.Kind)
	require.Equal(t, models.DeviceTopicTraceDirectionInbound, trace.Direction)
	require.Equal(t, "picimpact.device.v2", trace.Schema)
	require.Equal(t, "device.command.applied", trace.MessageKind)
	require.Equal(t, "operation-a", trace.CorrelationID)
	require.Equal(t, "operation-a", trace.OperationID)
	require.Equal(t, "pkg-a", trace.PackageID)
	require.Equal(t, "order-a", trace.OrderID)
	require.Equal(t, "job-a", trace.JobID)
	require.NotEmpty(t, trace.PayloadHash)

	var payload map[string]interface{}
	require.NoError(t, json.Unmarshal(trace.Payload, &payload))
	require.Equal(t, "event", payload["kind"])
}

func TestRecordMessageIgnoresNonDeviceTopic(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtttrace-ignore?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceTopicTrace{}))

	require.NoError(t, RecordMessage(db, "unrelated/topic", models.DeviceTopicTraceDirectionOutbound, []byte(`{"type":"ignored"}`)))

	var count int64
	require.NoError(t, db.Model(&models.DeviceTopicTrace{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestRecordMessagePersistsServiceTopicByClientID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtttrace-service?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.DeviceTopicTrace{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "client-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-a", Enabled: true,
	}).Error)

	require.NoError(t, RecordMessage(db, "booth/service/client-a/camera/event", models.DeviceTopicTraceDirectionInbound, []byte(`{"schema":"picimpact.device.v2","kind":"event"}`)))
	var trace models.DeviceTopicTrace
	require.NoError(t, db.First(&trace).Error)
	require.Equal(t, "tenant-a", trace.TenantID)
	require.Equal(t, "station-a", trace.DeviceID)
	require.Equal(t, "camera/event", trace.Kind)
}
