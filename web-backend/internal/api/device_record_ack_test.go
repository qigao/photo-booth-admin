package api

import (
	"errors"
	"fmt"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/stretchr/testify/require"
)

type publishedDeviceRecordACK struct {
	topic   string
	payload mqttprotocol.Envelope
}

func setupDeviceRecordAckTestDB(t *testing.T) {
	t.Helper()

	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.DB = db
	database.ConfigDB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrinterDevice{}, &models.DeviceRecord{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.Station{
		ID: "camera-a", TenantID: "tenant-a", Name: "Camera A",
	}).Error)
	require.NoError(t, db.Create(&models.Station{
		ID: "trident-a", TenantID: "tenant-a", Name: "Trident A",
	}).Error)
	// Topic 设备段使用 MQTT principal ID（base Client ID）。
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "camera-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "camera-a", Username: "camera-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "trident-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "trident-a", Username: "trident-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
}

func stubDeviceRecordACKPublisher(t *testing.T, published *[]publishedDeviceRecordACK, errOnCall int) {
	t.Helper()

	previous := publishDeviceRecordACK
	calls := 0
	publishDeviceRecordACK = func(topic string, payload interface{}) error {
		calls++
		if errOnCall > 0 && calls == errOnCall {
			return errors.New("mqtt publish failed")
		}
		ack, ok := payload.(mqttprotocol.Envelope)
		require.True(t, ok)
		*published = append(*published, publishedDeviceRecordACK{
			topic:   topic,
			payload: ack,
		})
		return nil
	}
	t.Cleanup(func() {
		publishDeviceRecordACK = previous
	})
}

func TestHandleDeviceRecordMessageStoresCameraRecordAndPublishesPaymentACK(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/camera-a/camera/event",
		[]byte(`{"version":3,"id":"camera-a:checkout_start:1780000000:7f2c","kind":"action","name":"checkout.start","time":1780000000,"data":{"session_id":"sess-a","category":"camera.user"}}`),
	)
	require.NoError(t, err)

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Count(&count).Error)
	require.Equal(t, int64(1), count)

	var record models.DeviceRecord
	require.NoError(t, database.DB.First(&record, "event_id = ?", "camera-a:checkout_start:1780000000:7f2c").Error)
	require.Equal(t, "tenant-a", record.TenantID)
	require.Equal(t, "camera-a", record.DeviceID)
	require.Equal(t, "camera.user", record.Category)
	require.Equal(t, "checkout.start", record.EventType)
	require.True(t, record.AckRequired)
	require.Equal(t, "booth/groups/great-wall/devices/camera-a/camera/command", record.AckTopic)

	require.Len(t, published, 1)
	require.Equal(t, "booth/groups/great-wall/devices/camera-a/camera/command", published[0].topic)
	require.Equal(t, 3, published[0].payload.Version)
	require.Equal(t, "ack", published[0].payload.Kind)
	require.Equal(t, "camera-a:checkout_start:1780000000:7f2c", published[0].payload.ReplyTo)
	require.NotEmpty(t, published[0].payload.ID)
	require.Equal(t, record.ID, published[0].payload.Data["server_record_id"])
}

func TestHandleDeviceRecordMessageEnforcesACKForCriticalEvents(t *testing.T) {
	tests := []struct {
		eventType string
		wantACK   bool
	}{
		{eventType: "order.completed", wantACK: true},
		{eventType: "payment.applied", wantACK: true},
		{eventType: "refund.completed", wantACK: true},
		{eventType: "print.completed", wantACK: true},
		{eventType: "device.command.rejected", wantACK: true},
		{eventType: "camera.fault", wantACK: true},
		{eventType: "station.status", wantACK: true},
	}
	for index, test := range tests {
		t.Run(test.eventType, func(t *testing.T) {
			setupDeviceRecordAckTestDB(t)
			var published []publishedDeviceRecordACK
			stubDeviceRecordACKPublisher(t, &published, 0)
			eventID := fmt.Sprintf("event-critical-%d", index)
			payload := []byte(fmt.Sprintf(
				`{"version":3,"kind":"event","name":%q,"id":%q,"time":1780000000,"data":{}}`,
				test.eventType, eventID,
			))

			require.NoError(t, handleDeviceRecordMessage("booth/service/camera-a/camera/event", payload))
			var record models.DeviceRecord
			require.NoError(t, database.DB.First(&record, "event_id = ?", eventID).Error)
			require.Equal(t, test.wantACK, record.AckRequired)
			if test.wantACK {
				require.Len(t, published, 1)
				require.Equal(t, eventID, published[0].payload.ReplyTo)
			} else {
				require.Empty(t, published)
			}
		})
	}
}

func TestHandleDeviceRecordMessageAcceptsClientIDWhenOwnerIDDiffers(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	require.NoError(t, database.DB.Create(&models.Station{
		ID: "station-record-a", TenantID: "tenant-a", Name: "Station Record A",
	}).Error)
	require.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "client-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-record-a", Username: "station-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/client-a/camera/event",
		[]byte(`{"version":3,"id":"service-event-a","kind":"action","name":"checkout.start","time":1780000000,"data":{"subject":{"station_id":"client-a"}}}`),
	)
	require.NoError(t, err)

	var record models.DeviceRecord
	require.NoError(t, database.DB.First(&record, "event_id = ?", "service-event-a").Error)
	require.Equal(t, "tenant-a", record.TenantID)
	require.Equal(t, "station-record-a", record.DeviceID)
	require.Equal(t, "booth/service/client-a/camera/event", record.Topic)
	require.Equal(t, "booth/groups/great-wall/devices/client-a/camera/command", record.AckTopic)
	require.Len(t, published, 1)
	require.Equal(t, record.AckTopic, published[0].topic)
}

func TestHandleDeviceRecordMessageDuplicateEventIDDoesNotInsertAgainButACKs(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	payload := []byte(`{"version":3,"id":"event-duplicate","kind":"action","name":"checkout.start","time":1780000000,"data":{"category":"camera.user"}}`)

	require.NoError(t, handleDeviceRecordMessage("booth/service/camera-a/camera/event", payload))
	require.NoError(t, handleDeviceRecordMessage("booth/service/camera-a/camera/event", payload))

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Where("event_id = ?", "event-duplicate").Count(&count).Error)
	require.Equal(t, int64(1), count)
	require.Len(t, published, 2)
	require.Equal(t, published[0].payload.Data["server_record_id"], published[1].payload.Data["server_record_id"])
}

func TestHandleDeviceRecordMessageRejectsConflictingReplayWithoutSecondACK(t *testing.T) {
	tests := []struct {
		name          string
		prepare       func(t *testing.T)
		secondTopic   string
		secondPayload []byte
	}{
		{
			name:          "different payload",
			secondTopic:   "booth/service/camera-a/camera/event",
			secondPayload: []byte(`{"version":3,"id":"event-conflict","kind":"event","name":"camera.error","time":1780000000,"data":{}}`),
		},
		{
			name:          "different device",
			secondTopic:   "booth/service/trident-a/trident/event",
			secondPayload: []byte(`{"version":3,"id":"event-conflict","kind":"event","name":"camera.event","time":1780000000,"data":{}}`),
		},
		{
			name: "different tenant",
			prepare: func(t *testing.T) {
				require.NoError(t, database.DB.Create(&models.Tenant{
					ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B", RegionID: "shanghai", GroupID: "bund",
				}).Error)
				require.NoError(t, database.DB.Create(&models.Station{
					ID: "camera-b", TenantID: "tenant-b", Name: "Camera B",
				}).Error)
				require.NoError(t, database.DB.Create(&models.MQTTPrincipal{
					ID: "camera-b", TenantID: "tenant-b", OwnerType: models.MQTTPrincipalOwnerStation,
					OwnerID: "camera-b", Username: "camera-b", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
				}).Error)
			},
			secondTopic:   "booth/service/camera-b/camera/event",
			secondPayload: []byte(`{"version":3,"id":"event-conflict","kind":"event","name":"camera.event","time":1780000000,"data":{}}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupDeviceRecordAckTestDB(t)
			if tt.prepare != nil {
				tt.prepare(t)
			}
			var published []publishedDeviceRecordACK
			stubDeviceRecordACKPublisher(t, &published, 0)

			firstPayload := []byte(`{"version":3,"id":"event-conflict","kind":"event","name":"camera.event","time":1780000000,"data":{}}`)
			require.NoError(t, handleDeviceRecordMessage(
				"booth/service/camera-a/camera/event", firstPayload))

			err := handleDeviceRecordMessage(tt.secondTopic, tt.secondPayload)
			require.Error(t, err)
			require.Contains(t, err.Error(), "conflict")
			require.Len(t, published, 1)

			var count int64
			require.NoError(t, database.DB.Model(&models.DeviceRecord{}).
				Where("event_id = ?", "event-conflict").Count(&count).Error)
			require.Equal(t, int64(1), count)
		})
	}
}

func TestHandleDeviceRecordMessageACKPublishFailureAllowsDuplicateRetryACK(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 1)

	payload := []byte(`{"version":3,"id":"event-ack-lost","kind":"action","name":"checkout.start","time":1780000000,"data":{"category":"camera.user"}}`)

	require.Error(t, handleDeviceRecordMessage("booth/service/camera-a/camera/event", payload))
	require.NoError(t, handleDeviceRecordMessage("booth/service/camera-a/camera/event", payload))

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Where("event_id = ?", "event-ack-lost").Count(&count).Error)
	require.Equal(t, int64(1), count)
	require.Len(t, published, 1)
	require.Equal(t, "booth/groups/great-wall/devices/camera-a/camera/command", published[0].topic)
}

func TestHandleDeviceRecordMessageRejectsMissingEventID(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/camera-a/camera/event",
		[]byte(`{"version":3,"id":"","kind":"event","name":"camera.event","time":1780000000,"data":{}}`),
	)
	require.Error(t, err)

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Count(&count).Error)
	require.Equal(t, int64(0), count)
	require.Empty(t, published)
}

func TestHandleDeviceRecordMessageRoutesTridentACKToCommandTopic(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/trident-a/trident/event",
		[]byte(`{"version":3,"id":"order-a:order.completed:station_status:booth/groups/great-wall/devices/trident-a/process","kind":"event","name":"order.completed","time":1780000000,"data":{"order_id":"order-a","category":"order.delivery"}}`),
	)
	require.NoError(t, err)

	require.Len(t, published, 1)
	require.Equal(t, "booth/groups/great-wall/devices/trident-a/trident/command", published[0].topic)
	require.Equal(t, "order-a:order.completed:station_status:booth/groups/great-wall/devices/trident-a/process", published[0].payload.ReplyTo)
}

func TestHandleDeviceRecordMessageRejectsPayloadIdentityMismatch(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/camera-a/camera/event",
		[]byte(`{"version":3,"id":"event-mismatch","kind":"event","name":"camera.event","time":1780000000,"data":{"subject":{"station_id":"camera-b"}}}`),
	)
	require.Error(t, err)

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Count(&count).Error)
	require.Equal(t, int64(0), count)
	require.Empty(t, published)
}

func TestHandleDeviceRecordMessageRejectsLegacyNestedEventShape(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/camera-a/camera/event",
		[]byte(`{
			"schema":"picimpact.device.v2",
			"kind":"status",
			"event_id":"event-legacy",
			"ack_required":"yes",
			"payload":{"details":{"event":"checkout_start"}}
		}`),
	)
	require.ErrorContains(t, err, "unknown field")

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Count(&count).Error)
	require.Zero(t, count)
	require.Empty(t, published)
}

func TestHandleDeviceRecordMessageRejectsNonStringEventID(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := handleDeviceRecordMessage(
		"booth/service/camera-a/camera/event",
		[]byte(`{"version":3,"id":42,"kind":"event","name":"camera.event","time":1780000000,"data":{}}`),
	)
	require.Error(t, err)

	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Count(&count).Error)
	require.Zero(t, count)
	require.Empty(t, published)
}
