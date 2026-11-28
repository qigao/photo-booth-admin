package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupStationRuntimeTestDB(t *testing.T) {
	t.Helper()

	db, err := database.NewTestConnection()
	if err != nil {
		t.Fatalf("failed to create test db: %v", err)
	}
	database.DB = db
	database.ConfigDB = db

	assert.NoError(t, db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.Station{},
		&models.MediaPackage{},
		&models.MediaPackageDispatch{},
		&models.SoftwareUpload{},
		&models.PrintOrder{},
		&models.PrintOrderItem{},
		&models.Payment{},
		&models.PrintJob{},
		&models.PrinterDevice{},
		&models.SystemConfig{},
		&models.MQTTPrincipal{},
		&models.DeviceCommandOutbox{},
		&models.PaymentLog{},
	))
	assert.NoError(t, deviceoutbox.Configure(db, func(context.Context, string, []byte) error { return nil }, deviceoutbox.Options{
		MaxPendingCommands: 100,
		TTL:                time.Hour,
	}))

	assert.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "admin-a", Email: "admin-a@example.com", TenantID: "tenant-a", Role: "admin"}).Error)
	// Topic 设备段使用 MQTT principal ID（base Client ID）。
	assert.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "station-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
}

func TestProcessStationStatusEventUpdatesPrintRecordsFromOrderLifecycle(t *testing.T) {
	setupStationRuntimeTestDB(t)

	printerDeviceID := "station-a"
	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       printerDeviceID,
		Name:     "Station A",
		TenantID: "tenant-a",
		Status:   "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:              "order-a",
		TenantID:        "tenant-a",
		StoreID:         "store-a",
		PrinterDeviceID: &printerDeviceID,
		Status:          "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrderItem{
		ID:           "item-a",
		PrintOrderID: "order-a",
		ImageID:      "image-a",
		Quantity:     1,
		Size:         "4x6",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintJob{
		ID:               "job-a",
		TenantID:         "tenant-a",
		OrderID:          "order-a",
		PrintOrderItemID: "item-a",
		StoreID:          "store-a",
		PrinterDeviceID:  &printerDeviceID,
		ImageID:          "image-a",
		Status:           "queued",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{
			"schema":"picimpact.device.v2",
			"kind":"event",
			"status":"active",
			"timestamp":1710000400,
			"category":"order.delivery",
			"event_type":"order.completed",
			"correlation":{
				"order_id":"order-a"
			},
			"data":{
				"result":"success"
			}
		}`),
	)
	assert.NoError(t, err)

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-a").Error)
	assert.Equal(t, "completed", job.Status)
	assert.NotNil(t, job.CompletedAt)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-a").Error)
	assert.Equal(t, "printed", order.Status)
}

func TestProcessStationStatusEventResolvesServiceTopicByClientID(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "offline",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"station.status","status":"online"}`),
	)
	assert.NoError(t, err)

	var station models.Station
	assert.NoError(t, database.DB.First(&station, "id = ?", "station-a").Error)
	assert.Equal(t, "online", station.Status)
	assert.NotNil(t, station.LastSeen)
}

func TestProcessStationStatusEventRejectsCrossStationOrderLifecycle(t *testing.T) {
	setupStationRuntimeTestDB(t)

	printerDeviceID := "station-b"
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-cross", TenantID: "tenant-a", DeviceID: "station-b", StoreID: "store-a",
		PrinterDeviceID: &printerDeviceID, Status: "paid",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrderItem{
		ID: "item-cross", PrintOrderID: "order-cross", ImageID: "image-a", Quantity: 1, Size: "4x6",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintJob{
		ID: "job-cross", TenantID: "tenant-a", OrderID: "order-cross", PrintOrderItemID: "item-cross",
		StoreID: "store-a", PrinterDeviceID: &printerDeviceID, ImageID: "image-a", Status: "queued",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{
			"schema":"picimpact.device.v2","kind":"event","category":"order.delivery","event_type":"order.completed",
			"correlation":{"order_id":"order-cross"},"data":{"result":"success"}
		}`),
	)
	assert.Error(t, err)

	var job models.PrintJob
	assert.NoError(t, database.DB.First(&job, "id = ?", "job-cross").Error)
	assert.Equal(t, "queued", job.Status)
	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-cross").Error)
	assert.Equal(t, "paid", order.Status)
}

func TestProcessStationStatusEventDoesNotAcceptDevicePaymentAsAuthoritative(t *testing.T) {
	setupStationRuntimeTestDB(t)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: "tenant-a",
		Status:   "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID:       "order-a",
		TenantID: "tenant-a",
		DeviceID: "station-a",
		StoreID:  "store-a",
		Status:   "created",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID:       "payment-a",
		OrderID:  "order-a",
		TenantID: "tenant-a",
		Provider: "alipay",
		Amount:   19.99,
		Status:   "pending",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/camera/event",
		[]byte(`{
			"schema":"picimpact.device.v2",
			"kind":"event",
			"event_type":"payment_update",
			"status":"paid",
			"timestamp":1710000500,
			"data":{
				"payment_id":"payment-a",
				"order_id":"order-a",
				"provider":"alipay",
				"transaction_id":"txn-a"
			}
		}`),
	)
	assert.NoError(t, err)

	var payment models.Payment
	assert.NoError(t, database.DB.First(&payment, "id = ?", "payment-a").Error)
	assert.Equal(t, "pending", payment.Status)
	assert.Empty(t, payment.ExternalID)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-a").Error)
	assert.Equal(t, "created", order.Status)

	var station models.Station
	assert.NoError(t, database.DB.First(&station, "id = ?", "station-a").Error)
	assert.Equal(t, "online", station.Status)
}

func TestProcessAndAckStationEventDoesNotACKWhenDomainProcessingFails(t *testing.T) {
	setupDeviceRecordAckTestDB(t)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	err := processAndAckStationEvent(
		"booth/service/camera-a/camera/event",
		[]byte(`{"version":3,"id":"bad-order","kind":"command","name":"order.create","time":1780000000,"expires_at":4102444800,"data":{"order_id":"order-a","amount":1,"currency":"CNY","photo_count":1,"photo_ids":["photo-a"]}}`),
	)
	assert.Error(t, err)
	assert.Empty(t, published)

	var record models.DeviceRecord
	assert.NoError(t, database.DB.First(&record, "event_id = ?", "bad-order").Error)
}

func TestProcessStationStatusEventRejectsUnsupportedSchema(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{"schema":"unsupported.device.v1","kind":"event","event_type":"device.command.applied"}`),
	)

	assert.ErrorContains(t, err, "unsupported internal runtime schema")
}

func TestProcessStationStatusEventRejectsRootTypeAlias(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","type":"order.add_request"}`),
	)

	assert.ErrorContains(t, err, "event_type")
}

func TestProcessStationStatusEventClosesCanonicalStationCommandByCausation(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackageDispatch{
		ID: "dispatch-canonical", MediaPackageID: "pkg-a", StationID: "station-a",
		TenantID: "tenant-a", RequestedByUserID: "admin-a", Status: "sent",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "dispatch-canonical:station-a", OperationID: "dispatch-canonical",
		TenantID: "tenant-a", DeviceID: "station-a",
		Topic: "booth/groups/great-wall/devices/station-a/trident/command",
		Kind:  "package_sync", PayloadJSON: []byte(`{"schema":"picimpact.station.command.v1"}`),
		CorrelationID: "dispatch-canonical", CausationID: "dispatch-canonical",
		AggregateID: "dispatch-canonical", Generation: "station-command-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	err = processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{
			"schema":"picimpact.device.v2","kind":"event","event_type":"device.command.applied",
			"status":"active","message_id":"dispatch-canonical:station-a:applied",
			"operation_id":"dispatch-canonical","correlation_id":"dispatch-canonical",
			"causation_id":"dispatch-canonical:station-a","aggregate_id":"dispatch-canonical",
			"generation":"station-command-v1","aggregate_sequence":1,
			"payload":{"command_type":"package_sync","result":"success"}
		}`),
	)
	assert.NoError(t, err)

	var command models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&command, "message_id = ?", "dispatch-canonical:station-a").Error)
	assert.Equal(t, models.DeviceCommandOutboxApplied, command.Status)
	assert.Equal(t, "dispatch-canonical:station-a:applied", command.ResultMessageID)
	var dispatch models.MediaPackageDispatch
	assert.NoError(t, database.DB.First(&dispatch, "id = ?", "dispatch-canonical").Error)
	assert.Equal(t, "applied", dispatch.Status)
}

func TestProcessStationStatusEventStoresRejectedCommandAsFailed(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "operation-rejected:station-a", OperationID: "operation-rejected",
		TenantID: "tenant-a", DeviceID: "station-a",
		Topic: "booth/groups/great-wall/devices/station-a/trident/command",
		Kind:  "package_sync", PayloadJSON: []byte(`{"schema":"picimpact.station.command.v1"}`),
		CorrelationID: "operation-rejected", CausationID: "operation-rejected",
		AggregateID: "operation-rejected", Generation: "station-command-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	err = processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{
			"schema":"picimpact.device.v2","kind":"event","event_type":"device.command.rejected",
			"status":"warning","message_id":"operation-rejected:station-a:rejected",
			"operation_id":"operation-rejected","correlation_id":"operation-rejected",
			"causation_id":"operation-rejected:station-a","aggregate_id":"operation-rejected",
			"generation":"station-command-v1","aggregate_sequence":1,
			"payload":{"command_type":"package_sync","success":false,"result":"failed","error":"checksum mismatch"}
		}`),
	)
	assert.NoError(t, err)

	var command models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&command, "message_id = ?", "operation-rejected:station-a").Error)
	assert.Equal(t, models.DeviceCommandOutboxFailed, command.Status)
	assert.Equal(t, "operation-rejected:station-a:rejected", command.ResultMessageID)
	assert.Equal(t, "checksum mismatch", command.LastError)
	assert.JSONEq(t, `{"event_type":"device.command.rejected","command_type":"package_sync","success":false,"result":"failed","error":"checksum mismatch","kind":"event","status":"warning","message_id":"operation-rejected:station-a:rejected","operation_id":"operation-rejected","correlation_id":"operation-rejected","causation_id":"operation-rejected:station-a","aggregate_id":"operation-rejected","generation":"station-command-v1","aggregate_sequence":1,"type":"package_sync"}`, string(command.ResultJSON))
}

func TestProcessStationStatusEventDoesNotPromoteProcessErrorToStationError(t *testing.T) {
	setupStationRuntimeTestDB(t)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: "tenant-a",
		Status:   "online",
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-a/trident/event",
		[]byte(`{
			"schema":"picimpact.device.v2",
			"kind":"event",
			"event_type":"worker.process",
			"source":"trident",
			"status":"error",
			"timestamp":1710000200,
			"data":{
				"process_name":"Retro.exe",
				"message":"process not running"
			}
		}`),
	)
	assert.NoError(t, err)

	var station models.Station
	assert.NoError(t, database.DB.First(&station, "id = ?", "station-a").Error)
	assert.Equal(t, "online", station.Status)
	if assert.NotNil(t, station.LastSeen) {
		assert.True(t, station.LastSeen.Equal(time.Unix(1710000200, 0)))
	}
}

func TestProcessStationStatusEventOrderAddRequestCreatesOrderAndPublishesReady(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.PaymentConfig{}))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-alipay", TenantID: "tenant-a", GatewayType: "alipay", AccountName: "Alipay Test",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(provider string, _ *models.PaymentConfig, orderID string, amount float64, _ string) (string, error) {
		return "https://qr.alipay.com/" + orderID, nil
	}

	const payload = `{
		"schema":"picimpact.device.v2",
		"kind":"event",
		"status":"active",
		"timestamp":1776600000,
		"event_type":"order.add_request",
		"data":{"order_id":"order-device-1","amount":5.0,"photo_count":2,"currency":"CNY"}
	}`

	err := processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(payload))
	assert.NoError(t, err)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-device-1").Error)
	assert.Equal(t, "station-a", order.DeviceID)
	assert.Equal(t, "created", order.Status)
	assert.Equal(t, 5.0, order.TotalAmount)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "order_id = ?", "order-device-1").Error)
	assert.Equal(t, "alipay", paymentRec.Provider)
	assert.Equal(t, "pending", paymentRec.Status)
	assert.Equal(t, "https://qr.alipay.com/"+paymentRec.ID, paymentRec.QrURL)

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-device-1:ready").Error)
	assert.Equal(t, "booth/groups/great-wall/devices/station-a/camera/command", outbox.Topic)
	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
	assert.Equal(t, "order.ready", envelope["type"])
	businessPayload := envelope["payload"].(map[string]interface{})
	assert.Equal(t, "order-device-1", businessPayload["order_id"])
	assert.Equal(t, 5.0, businessPayload["amount"])
	assert.Equal(t, "CNY", businessPayload["currency"])
	qrCodes, ok := businessPayload["qr_codes"].([]interface{})
	if assert.True(t, ok) {
		assert.Len(t, qrCodes, 1)
		qrCode := qrCodes[0].(map[string]interface{})
		assert.Equal(t, "alipay", qrCode["provider"])
		assert.Equal(t, "https://qr.alipay.com/"+paymentRec.ID, qrCode["url"])
	}

	// Idempotent re-delivery: same event must not create duplicate order/payment
	err = processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(payload))
	assert.NoError(t, err)
	var orderCount, paymentCount, outboxCount int64
	assert.NoError(t, database.DB.Model(&models.PrintOrder{}).Where("id = ?", "order-device-1").Count(&orderCount).Error)
	assert.NoError(t, database.DB.Model(&models.Payment{}).Where("order_id = ?", "order-device-1").Count(&paymentCount).Error)
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Where("message_id = ?", "order:order-device-1:ready").Count(&outboxCount).Error)
	assert.Equal(t, int64(1), orderCount)
	assert.Equal(t, int64(1), paymentCount)
	assert.Equal(t, int64(1), outboxCount)
}

func TestExistingOrderRetryBackfillsDummyPaymentQRCode(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.PaymentConfig{}))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-dummy-retry", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy Retry",
		IsEnabled: true, IsProduction: false,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-dummy-retry", DeviceID: "station-a", TenantID: "tenant-a", Status: "created", TotalAmount: 8,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Payment{
		ID: "payment-dummy-retry", OrderID: "order-dummy-retry", TenantID: "tenant-a", Provider: paymentProviderDummy,
		PaymentConfigID: "pc-dummy-retry", Amount: 8, Currency: "CNY", Status: "pending",
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(provider string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		return "https://pay.example/" + provider + "/" + paymentID, nil
	}

	err := processRuntimeSnapshot(
		"booth/service/station-a/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request","data":{"order_id":"order-dummy-retry","amount":8,"currency":"CNY"}}`),
	)
	assert.NoError(t, err)

	var paymentRec models.Payment
	assert.NoError(t, database.DB.First(&paymentRec, "id = ?", "payment-dummy-retry").Error)
	assert.Equal(t, "https://pay.example/dummy/payment-dummy-retry", paymentRec.QrURL)

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-dummy-retry:ready").Error)
	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
	qrCodes := envelope["payload"].(map[string]interface{})["qr_codes"].([]interface{})
	require.Len(t, qrCodes, 1)
	assert.Equal(t, "https://pay.example/dummy/payment-dummy-retry", qrCodes[0].(map[string]interface{})["url"])
}

func TestProcessStationStatusEventPaymentAppliedClosesMatchingDeviceCommand(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "payment:payment-a:success", OperationID: "payment:payment-a",
		TenantID: "tenant-a", DeviceID: "station-a",
		Topic: "booth/groups/great-wall/devices/station-a/camera/command",
		Kind:  "payment_update", PayloadJSON: []byte(`{"type":"payment_update"}`),
		CorrelationID: "order-a", CausationID: "provider:alipay:tx-a",
		AggregateID: "payment-a", Generation: "payment-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	const applied = `{
		"schema":"picimpact.device.v2","kind":"event","event_type":"payment.complete.applied",
		"message_id":"payment:payment-a:success:payment.complete.applied",
		"operation_id":"payment:payment-a","correlation_id":"order-a",
		"causation_id":"payment:payment-a:success","aggregate_id":"order-a"
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(applied)))

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "payment:payment-a:success").Error)
	assert.Equal(t, models.DeviceCommandOutboxApplied, outbox.Status)
	assert.Equal(t, "payment:payment-a:success:payment.complete.applied", outbox.ResultMessageID)
	assert.NotNil(t, outbox.AppliedAt)

	// Exactly the same result event is an idempotent replay.
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(applied)))
}

func TestProcessStationStatusEventPaymentFailureClosesMatchingDeviceCommand(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "payment:payment-a:failed", OperationID: "payment:payment-a",
		TenantID: "tenant-a", DeviceID: "station-a",
		Topic: "booth/groups/great-wall/devices/station-a/camera/command",
		Kind:  "payment_update", PayloadJSON: []byte(`{"type":"payment_update"}`),
		CorrelationID: "order-a", CausationID: "provider:alipay:tx-a",
		AggregateID: "payment-a", Generation: "payment-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	const rejected = `{
		"schema":"picimpact.device.v2","kind":"event","event_type":"payment.failed",
		"message_id":"payment:payment-a:failed:payment.failed",
		"operation_id":"payment:payment-a","correlation_id":"order-a",
		"causation_id":"payment:payment-a:failed","aggregate_id":"order-a"
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(rejected)))

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "payment:payment-a:failed").Error)
	assert.Equal(t, models.DeviceCommandOutboxApplied, outbox.Status)
	assert.Equal(t, "payment:payment-a:failed:payment.failed", outbox.ResultMessageID)
}

func TestProcessStationStatusEventOrderReadyAppliedClosesMatchingDeviceCommand(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "order:order-a:ready", OperationID: "order:order-a:checkout",
		TenantID: "tenant-a", DeviceID: "station-a",
		Topic: "booth/groups/great-wall/devices/station-a/camera/command",
		Kind:  "order.ready", PayloadJSON: []byte(`{"type":"order.ready"}`),
		CorrelationID: "order-a", CausationID: "order-add-a",
		AggregateID: "order-a", Generation: "order-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	const applied = `{
		"schema":"picimpact.device.v2","kind":"event","event_type":"order.ready.applied",
		"message_id":"order:order-a:ready:order.ready.applied",
		"operation_id":"order-a:checkout","correlation_id":"order-a",
		"causation_id":"order:order-a:ready","aggregate_id":"order-a","order_id":"order-a"
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(applied)))

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-a:ready").Error)
	assert.Equal(t, models.DeviceCommandOutboxApplied, outbox.Status)
	assert.Equal(t, "order:order-a:ready:order.ready.applied", outbox.ResultMessageID)
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", []byte(applied)))
}

func TestProcessStationStatusEventPaymentAppliedRejectsWrongDeviceOwner(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	_, err := deviceoutbox.Enqueue(database.DB, deviceoutbox.Message{
		MessageID: "payment:payment-other:success", OperationID: "payment:payment-other",
		TenantID: "tenant-a", DeviceID: "station-other",
		Topic: "booth/groups/great-wall/devices/station-other/camera/command",
		Kind:  "payment_update", PayloadJSON: []byte(`{"type":"payment_update"}`),
		CorrelationID: "order-other", CausationID: "provider:alipay:tx-other",
		AggregateID: "payment-other", Generation: "payment-v1", AggregateSequence: 1,
	})
	assert.NoError(t, err)

	err = processRuntimeSnapshot(
		"booth/service/station-a/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"payment.complete.applied","message_id":"result-other","causation_id":"payment:payment-other:success"}`))
	assert.ErrorContains(t, err, "owner")

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "payment:payment-other:success").Error)
	assert.Equal(t, models.DeviceCommandOutboxPending, outbox.Status)
}

func TestOrderReadyCanonicalEnvelopeIsStableAcrossReplay(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.PaymentConfig{}))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-canonical", TenantID: "tenant-a", GatewayType: "alipay", AccountName: "Alipay",
		IsEnabled: true,
	}).Error)
	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(_ string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		return "https://pay.example/" + paymentID, nil
	}

	payload := []byte(`{
		"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request","message_id":"order-add-1",
		"operation_id":"order-a:checkout","correlation_id":"order-a","aggregate_id":"order-a",
		"data":{"order_id":"order-a","amount":12.5,"currency":"CNY","photo_count":1}
	}`)
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", payload))
	var first models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&first, "message_id = ?", "order:order-a:ready").Error)
	firstPayload := append([]byte(nil), first.PayloadJSON...)

	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-a/camera/event", payload))
	var count int64
	assert.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", "order:order-a:ready").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	var replay models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&replay, "message_id = ?", "order:order-a:ready").Error)
	assert.Equal(t, string(firstPayload), string(replay.PayloadJSON))

	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(first.PayloadJSON, &envelope))
	assert.Equal(t, "picimpact.order.v1", envelope["schema"])
	assert.Equal(t, "command", envelope["kind"])
	assert.Equal(t, "order.ready", envelope["type"])
	assert.Equal(t, "order:order-a:ready", envelope["message_id"])
	assert.Equal(t, "order-a:checkout", envelope["operation_id"])
	assert.Equal(t, "order-a", envelope["correlation_id"])
	assert.Equal(t, "order-add-1", envelope["causation_id"])
	assert.Equal(t, "order-a", envelope["aggregate_id"])
	assert.Equal(t, "order-v1", envelope["generation"])
	assert.Equal(t, float64(1), envelope["aggregate_sequence"])
	data := envelope["payload"].(map[string]interface{})
	assert.Equal(t, "order-a", data["order_id"])
	assert.Equal(t, 12.5, data["amount"])
}

func TestProcessStationStatusEventOrderAddRequestUsesMergedFieldsAndStationOwner(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.PaymentConfig{}))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-record-42", Name: "Station With Separate MQTT Username", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "mqtt-station-record-42", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-record-42", Username: "camera-kiosk-42", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-order-fields", TenantID: "tenant-a", GatewayType: "alipay", AccountName: "Alipay Test",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(_ string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		return "https://qr.alipay.com/" + paymentID, nil
	}

	const payload = `{
		"schema":"picimpact.device.v2",
		"kind":"event",
		"status":"active",
		"timestamp":1776600000,
		"event_type":"order.add_request",
		"payload":{"currency":"CNY"},
		"data":{"order_id":"order-fields-1","amount":7.5,"photo_count":2}
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/mqtt-station-record-42/camera/event", []byte(payload)))

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-fields-1").Error)
	assert.Equal(t, "station-record-42", order.DeviceID)
	assert.Equal(t, 7.5, order.TotalAmount)

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-fields-1:ready").Error)
	assert.Equal(t, "booth/groups/great-wall/devices/mqtt-station-record-42/camera/command", outbox.Topic)
	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
	assert.Equal(t, "order.ready", envelope["type"])
	businessPayload := envelope["payload"].(map[string]interface{})
	assert.Equal(t, "order-fields-1", businessPayload["order_id"])
	assert.Equal(t, "CNY", businessPayload["currency"])
}

func TestBusinessMQTTOrderPreservesIdentityAndAcknowledgesWithoutUpdatingFleetState(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}, &models.PaymentConfig{}))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-payment", Name: "Station Payment", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "client-payment", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-payment", Username: "payment-camera", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-payment-dummy", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy Test",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(_ string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		return "https://pay.example/dummy/" + paymentID, nil
	}
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)

	const topic = "booth/service/client-payment/camera/event"
	const payload = `{"version": 3, "id": "payment-order-add-1", "kind": "command", "name": "order.create", "time": 1780000000, "expires_at": 4102444800, "data": {"order_id": "order-payment-1", "amount": 9.5, "currency": "CNY", "photo_count": 2}}`
	require.False(t, acceptBusinessMQTTPayload([]byte(`{"version":3,"id":"fleet-heartbeat","kind":"telemetry","name":"device.heartbeat","time":1780000000,"data":{}}`)))
	require.True(t, acceptBusinessMQTTPayload([]byte(payload)))
	handleBusinessMQTTMessage(topic, []byte(payload))
	var station models.Station
	require.NoError(t, database.DB.First(&station, "id = ?", "station-payment").Error)
	require.Nil(t, station.LastSeen)
	var heartbeats int64
	require.NoError(t, database.DB.Model(&models.DeviceRecord{}).Where("event_id = ?", "fleet-heartbeat").Count(&heartbeats).Error)
	require.Zero(t, heartbeats)

	var order models.PrintOrder
	assert.NoError(t, database.DB.First(&order, "id = ?", "order-payment-1").Error)
	assert.Equal(t, "station-payment", order.DeviceID)

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-payment-1:ready").Error)
	assert.Equal(t, "booth/groups/great-wall/devices/client-payment/camera/command", outbox.Topic)
	wire, err := mqttprotocol.EncodeOutbound(outbox.PayloadJSON, outbox.CreatedAt, outbox.ExpiresAt)
	require.NoError(t, err)
	require.NoError(t, BusinessMQTTDispatch(wire))
	require.Error(t, BusinessMQTTDispatch([]byte(`{"version":3,"id":"maint","kind":"command","name":"os.status","time":1780000000,"expires_at":4102444800,"data":{}}`)))

	var record models.DeviceRecord
	assert.NoError(t, database.DB.First(&record, "event_id = ?", "payment-order-add-1").Error)
	assert.Equal(t, "station-payment", record.DeviceID)
	require.Len(t, published, 1)
	require.Equal(t, "booth/groups/great-wall/devices/client-payment/camera/command", published[0].topic)
	require.Equal(t, "ack", published[0].payload.Kind)
}

func TestOrderCreateFailureIsDurableAndCannotBecomePurchaseOnRedelivery(t *testing.T) {
	setupStationRuntimeTestDB(t)
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}, &models.PaymentConfig{}))
	require.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	var published []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &published, 0)
	const payload = `{"version":3,"id":"order:unavailable:create","kind":"command","name":"order.create","time":1780000000,"expires_at":4102444800,"data":{"order_id":"unavailable","amount":9.5,"currency":"CNY","photo_count":2}}`
	err := processAndAckStationEvent("booth/service/station-a/camera/event", []byte(payload))
	require.ErrorIs(t, err, errNoDevicePaymentChannel)
	var outbox models.DeviceCommandOutbox
	require.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:unavailable:create:failed").Error)
	require.Equal(t, "order.failed", outbox.Kind)
	require.Equal(t, "tenant-a", outbox.TenantID)
	require.Equal(t, "booth/groups/great-wall/devices/station-a/camera/command", outbox.Topic)
	wire, err := mqttprotocol.EncodeOutbound(outbox.PayloadJSON, outbox.CreatedAt, outbox.CreatedAt.Add(time.Hour))
	require.NoError(t, err)
	result, err := mqttprotocol.Decode(wire)
	require.NoError(t, err)
	require.Equal(t, "result", result.Kind)
	require.Equal(t, "order.create", result.Name)
	require.Equal(t, "order:unavailable:create", result.ReplyTo)
	require.Equal(t, "failed", result.Data["status"])
	require.Equal(t, "unavailable", result.Data["order_id"])
	require.NotNil(t, result.Error)
	require.Equal(t, "NO_PAYMENT_CHANNEL", result.Error.Code)

	// Enabling a channel later does not change the result of this command.
	require.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "dummy-after-failure", TenantID: "tenant-a", GatewayType: "dummy",
		AccountName: "Dummy", IsEnabled: true,
	}).Error)
	require.NoError(t, processAndAckStationEvent("booth/service/station-a/camera/event", []byte(payload)))
	for _, model := range []interface{}{&models.PrintOrder{}, &models.Payment{}} {
		var count int64
		require.NoError(t, database.DB.Model(model).Count(&count).Error)
		require.Zero(t, count)
	}
	var count int64
	require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.Len(t, published, 1)
	require.Equal(t, "ack", published[0].payload.Kind)
}

func TestOrderCreateFailureDoesNotExposeInternalErrors(t *testing.T) {
	setupStationRuntimeTestDB(t)
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}, &models.PaymentConfig{}))
	require.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	// Force a database failure after accepting an otherwise valid command.
	require.NoError(t, database.DB.Migrator().DropTable(&models.PaymentConfig{}))
	const payload = `{"version":3,"id":"order:internal:create","kind":"command","name":"order.create","time":1780000000,"expires_at":4102444800,"data":{"order_id":"internal","amount":9.5,"currency":"CNY","photo_count":1}}`
	require.Error(t, processAndAckStationEvent("booth/service/station-a/camera/event", []byte(payload)))
	var outbox models.DeviceCommandOutbox
	require.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:internal:create:failed").Error)
	wire, err := mqttprotocol.EncodeOutbound(outbox.PayloadJSON, outbox.CreatedAt, outbox.CreatedAt.Add(time.Hour))
	require.NoError(t, err)
	result, err := mqttprotocol.Decode(wire)
	require.NoError(t, err)
	require.Equal(t, "ORDER_CREATE_FAILED", result.Error.Code)
	require.Equal(t, "Unable to prepare checkout. Please try again.", result.Error.Message)
	require.NotContains(t, string(wire), "payment_configs")
}

func TestOrderAddRequestAutomaticallyCompletesDummyPayment(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(
		&models.PaymentConfig{},
		&models.PaymentLog{},
		&models.AuditLog{},
	))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-dummy-auto", Name: "Station Dummy Auto", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "client-dummy-auto", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-dummy-auto", Username: "dummy-auto-camera", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-dummy-auto", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy Auto",
		IsEnabled: true, IsProduction: false,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-dummy-secondary", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy Secondary",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(_ string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		return "https://pay.example/dummy/" + paymentID, nil
	}

	const payload = `{
		"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request",
		"message_id":"dummy-auto-add-1","operation_id":"dummy-auto-checkout-1",
		"data":{"order_id":"order-dummy-auto-1","amount":9.5,"currency":"CNY","photo_count":2}
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/client-dummy-auto/camera/event", []byte(payload)))
	assert.NoError(t, autoCompleteDummyDevicePayments("order-dummy-auto-1", "tenant-a"))

	var payments []models.Payment
	require.NoError(t, database.DB.Where("order_id = ?", "order-dummy-auto-1").Order("payment_config_id").Find(&payments).Error)
	require.Len(t, payments, 2)
	assert.Equal(t, []string{"pc-dummy-auto", "pc-dummy-secondary"}, []string{
		payments[0].PaymentConfigID,
		payments[1].PaymentConfigID,
	})
	statuses := map[string]int{}
	var completedPayment models.Payment
	for _, payment := range payments {
		assert.Equal(t, paymentProviderDummy, payment.Provider)
		statuses[payment.Status]++
		if payment.Status == "success" {
			completedPayment = payment
			assert.True(t, strings.HasPrefix(payment.ExternalID, "SIMULATED_"))
		}
	}
	assert.Equal(t, map[string]int{"closed": 1, "success": 1}, statuses)

	var order models.PrintOrder
	require.NoError(t, database.DB.First(&order, "id = ?", "order-dummy-auto-1").Error)
	assert.Equal(t, "paid", order.Status)

	var outboxes []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Order("created_at ASC").Find(&outboxes).Error)
	require.Len(t, outboxes, 2)
	assert.Equal(t, "order.ready", outboxes[0].Kind)
	assert.Equal(t, "payment_update", outboxes[1].Kind)
	assert.Equal(t, "booth/groups/great-wall/devices/client-dummy-auto/camera/command", outboxes[1].Topic)
	assert.Equal(t, "payment:"+completedPayment.ID+":success", outboxes[1].MessageID)

	var readyEnvelope map[string]interface{}
	require.NoError(t, json.Unmarshal(outboxes[0].PayloadJSON, &readyEnvelope))
	readyPayload := readyEnvelope["payload"].(map[string]interface{})
	qrCodes := readyPayload["qr_codes"].([]interface{})
	require.Len(t, qrCodes, 2)
	accountIDs := make([]string, 0, len(qrCodes))
	for _, item := range qrCodes {
		accountIDs = append(accountIDs, item.(map[string]interface{})["account_id"].(string))
	}
	assert.ElementsMatch(t, []string{"pc-dummy-auto", "pc-dummy-secondary"}, accountIDs)
}

func TestOrderAddRequestSkipsEmptyReadyWhenDummyQRCodeIsUnavailable(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(
		&models.PaymentConfig{},
		&models.PaymentLog{},
		&models.AuditLog{},
	))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-dummy-empty", Name: "Station Dummy Empty", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "client-dummy-empty", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-dummy-empty", Username: "dummy-empty-camera", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-dummy-empty", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy Empty",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(string, *models.PaymentConfig, string, float64, string) (string, error) {
		return "", nil
	}

	err := processRuntimeSnapshot(
		"booth/service/client-dummy-empty/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request","data":{"order_id":"order-dummy-empty-1","amount":9.5,"currency":"CNY"}}`),
	)
	assert.NoError(t, err)

	var outboxes []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Where("correlation_id = ?", "order-dummy-empty-1").Order("created_at ASC").Find(&outboxes).Error)
	require.Len(t, outboxes, 1)
	assert.Equal(t, "payment_update", outboxes[0].Kind)
	assert.NotContains(t, string(outboxes[0].PayloadJSON), `"type":"order.ready"`)

	var payment models.Payment
	require.NoError(t, database.DB.Where("order_id = ?", "order-dummy-empty-1").First(&payment).Error)
	assert.Equal(t, "success", payment.Status)
}

func TestOrderAddRequestKeepsRealQRCodeWhenDummyQRCodeIsUnavailable(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(
		&models.PaymentConfig{},
		&models.PaymentLog{},
		&models.AuditLog{},
	))
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-alipay-dummy", Name: "Station Alipay Dummy", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "client-alipay-dummy", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-alipay-dummy", Username: "alipay-dummy-camera", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-alipay-real", TenantID: "tenant-a", GatewayType: "alipay", AccountName: "Alipay",
		IsEnabled: true, IsProduction: true,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PaymentConfig{
		ID: "pc-dummy-empty-with-real", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "Dummy",
		IsEnabled: true, IsProduction: false,
	}).Error)

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(provider string, _ *models.PaymentConfig, paymentID string, _ float64, _ string) (string, error) {
		if provider == paymentProviderAlipay {
			return "https://pay.example/alipay/" + paymentID, nil
		}
		return "", nil
	}

	err := processRuntimeSnapshot(
		"booth/service/client-alipay-dummy/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request","data":{"order_id":"order-alipay-dummy-1","amount":9.5,"currency":"CNY"}}`),
	)
	assert.NoError(t, err)

	var outboxes []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Where("correlation_id = ?", "order-alipay-dummy-1").Order("created_at ASC").Find(&outboxes).Error)
	require.Len(t, outboxes, 2)
	assert.Equal(t, "order.ready", outboxes[0].Kind)
	assert.Equal(t, "payment_update", outboxes[1].Kind)

	var readyEnvelope map[string]interface{}
	require.NoError(t, json.Unmarshal(outboxes[0].PayloadJSON, &readyEnvelope))
	readyPayload := readyEnvelope["payload"].(map[string]interface{})
	qrCodes := readyPayload["qr_codes"].([]interface{})
	require.Len(t, qrCodes, 1)
	assert.Equal(t, paymentProviderAlipay, qrCodes[0].(map[string]interface{})["provider"])
	assert.NotEmpty(t, qrCodes[0].(map[string]interface{})["url"])
}

func TestProcessStationStatusEventOrderAddRequestRejectsExistingOrderFromAnotherStation(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-b", Name: "Station B", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "station-b", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-b", Username: "station-b", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.PrintOrder{
		ID: "order-owned-a", DeviceID: "station-a", TenantID: "tenant-a", Status: "created", TotalAmount: 8,
	}).Error)

	err := processRuntimeSnapshot(
		"booth/service/station-b/camera/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"order.add_request","message_id":"wrong-owner-request","data":{"order_id":"order-owned-a","amount":8,"currency":"CNY"}}`))
	assert.ErrorContains(t, err, "owner")

	var outboxes []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Find(&outboxes).Error)
	require.Len(t, outboxes, 1)
	assert.Equal(t, "order.failed", outboxes[0].Kind)
	assert.Equal(t, "station-b", outboxes[0].DeviceID)
	assert.Equal(t, "booth/groups/great-wall/devices/station-b/camera/command", outboxes[0].Topic)
	assert.NotContains(t, string(outboxes[0].PayloadJSON), "station-a")
	assert.NotContains(t, string(outboxes[0].PayloadJSON), "qr_codes")
}

func TestOrderAddRequestPublishesOnePaymentLinkPerConfiguredChannel(t *testing.T) {
	setupStationRuntimeTestDB(t)
	assert.NoError(t, database.DB.AutoMigrate(&models.PaymentConfig{}))
	assert.NoError(t, database.DB.Model(&models.Tenant{}).
		Where("id = ?", "tenant-a").
		Update("active_payment_environment", paymentEnvironmentSandbox).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID: "station-multi", Name: "Station Multi", TenantID: "tenant-a", Status: "online",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MQTTPrincipal{
		ID: "station-multi", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-multi", Username: "station-multi", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	// 四个支付渠道都必须各自产生一个下发链接；PayPal 的 URL 是买家审批链接。
	for _, cfg := range []models.PaymentConfig{
		{ID: "pc-alipay", TenantID: "tenant-a", GatewayType: "alipay", AccountName: "Alipay", IsEnabled: true, IsProduction: true},
		{ID: "pc-wechat", TenantID: "tenant-a", GatewayType: "wechat", AccountName: "Wechat", IsEnabled: true, IsProduction: true},
		{ID: "pc-paypal", TenantID: "tenant-a", GatewayType: "paypal", AccountName: "PayPal", IsEnabled: true, IsProduction: true},
		{ID: "pc-dummy", TenantID: "tenant-a", GatewayType: "dummy", AccountName: "模拟预付", IsEnabled: true, IsProduction: false},
	} {
		assert.NoError(t, database.DB.Create(&cfg).Error)
	}

	originalCreateQR := createDevicePaymentQRCode
	defer func() { createDevicePaymentQRCode = originalCreateQR }()
	createDevicePaymentQRCode = func(provider string, _ *models.PaymentConfig, orderID string, amount float64, _ string) (string, error) {
		return "https://pay.example/" + provider + "/" + orderID, nil
	}

	const payload = `{
		"schema":"picimpact.device.v2",
		"kind":"event",
		"status":"active",
		"timestamp":1776600000,
		"event_type":"order.add_request",
		"data":{"order_id":"order-multi-1","amount":12.5,"photo_count":3,"currency":"CNY"}
	}`
	assert.NoError(t, processRuntimeSnapshot(
		"booth/service/station-multi/camera/event", []byte(payload)))

	var payments []models.Payment
	assert.NoError(t, database.DB.Where("order_id = ?", "order-multi-1").Order("provider").Find(&payments).Error)
	providers := make([]string, 0, len(payments))
	statuses := make(map[string]string, len(payments))
	for _, pr := range payments {
		providers = append(providers, pr.Provider)
		statuses[pr.Provider] = pr.Status
	}
	assert.Equal(t, []string{"alipay", "dummy", "paypal", "wechat"}, providers)
	assert.Equal(t, "success", statuses["dummy"])
	assert.Equal(t, "closed", statuses["alipay"])
	assert.Equal(t, "closed", statuses["paypal"])
	assert.Equal(t, "closed", statuses["wechat"])

	var outbox models.DeviceCommandOutbox
	assert.NoError(t, database.DB.First(&outbox, "message_id = ?", "order:order-multi-1:ready").Error)
	var envelope map[string]interface{}
	assert.NoError(t, json.Unmarshal(outbox.PayloadJSON, &envelope))
	assert.Equal(t, "order.ready", envelope["type"])
	businessPayload := envelope["payload"].(map[string]interface{})
	qrCodes, ok := businessPayload["qr_codes"].([]interface{})
	if assert.True(t, ok) {
		assert.Len(t, qrCodes, 4)
		got := map[string]string{}
		for _, qr := range qrCodes {
			qrCode := qr.(map[string]interface{})
			got[qrCode["provider"].(string)] = qrCode["url"].(string)
		}
		assert.Contains(t, got, "alipay")
		assert.Contains(t, got, "wechat")
		assert.Contains(t, got, "paypal")
		assert.Contains(t, got, "dummy")
		for provider, url := range got {
			assert.True(t, strings.HasPrefix(url, "https://pay.example/"+provider+"/"), "url %s should carry provider %s", url, provider)
		}
	}
}
