package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/stretchr/testify/require"
)

func setupPrintFulfillmentTest(t *testing.T, paymentStatus string) resourcescope.DeviceOwner {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.DB = db
	database.ConfigDB = db
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.Station{}, &models.PrinterDevice{}, &models.MQTTPrincipal{},
		&models.PrintOrder{}, &models.Payment{}, &models.PrintFulfillment{}, &models.PrintCompensation{},
		&models.DeviceCommandOutbox{},
	))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.Station{
		ID: "camera-a", TenantID: "tenant-a", Name: "Camera A",
	}).Error)
	require.NoError(t, db.Create(&models.PrinterDevice{
		ID: "printer-a", TenantID: "tenant-a", StoreID: "store-a", Name: "Printer A", Identifier: "printer-a",
	}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "camera-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "camera-a", Username: "camera-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "printer-principal", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter,
		OwnerID: "printer-a", Username: "printer-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)
	printerID := "printer-a"
	require.NoError(t, db.Create(&models.PrintOrder{
		ID: "order-a", TenantID: "tenant-a", DeviceID: "camera-a", StoreID: "store-a",
		PrinterDeviceID: &printerID, PaymentID: "payment-a", Status: "paid", TotalAmount: 12.5,
	}).Error)
	require.NoError(t, db.Create(&models.Payment{
		ID: "payment-a", TenantID: "tenant-a", OrderID: "order-a", Provider: "alipay",
		Amount: 12.5, Currency: "CNY", Status: paymentStatus,
	}).Error)
	require.NoError(t, deviceoutbox.Configure(db, func(context.Context, string, []byte) error { return nil }, deviceoutbox.Options{
		MaxPendingCommands: 10,
		TTL:                time.Hour,
	}))
	return resourcescope.DeviceOwner{
		TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "camera-a",
		DeviceName: "camera-a", Scope: resourcescope.Scope{RegionID: "beijing", GroupID: "great-wall"},
	}
}

func validCameraFailureDetails() map[string]interface{} {
	return map[string]interface{}{
		"event_type": "print.observed.failed", "message_id": "camera-failure-1",
		"operation_id": "order-a:print", "correlation_id": "order-a",
		"causation_id": "payment-a:accepted", "aggregate_id": "order-a", "order_id": "order-a",
		"reason": "camera printer offline",
		"manifest": map[string]interface{}{
			"schema": "image_mcp.order.v1", "order_id": "order-a",
			"photos": []interface{}{map[string]interface{}{
				"stored_name": "photo-a.png", "download_url": "/files/photo-a.png",
				"paper_size": "5x7", "orientation": "portrait", "quantity": float64(2),
			}},
		},
	}
}

func TestCameraPrintFailureCreatesOneCanonicalFulfillmentCommand(t *testing.T) {
	owner := setupPrintFulfillmentTest(t, "success")
	event := stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"}

	require.NoError(t, handleCameraPrintFailure(owner, event, validCameraFailureDetails()))
	require.NoError(t, handleCameraPrintFailure(owner, event, validCameraFailureDetails()))

	var fulfillments []models.PrintFulfillment
	require.NoError(t, database.DB.Find(&fulfillments).Error)
	require.Len(t, fulfillments, 1)
	require.Equal(t, models.PrintFulfillmentPending, fulfillments[0].Status)
	require.Equal(t, "order-a:trident:1", fulfillments[0].ID)
	require.Equal(t, "order-a:fulfillment:1", fulfillments[0].CommandMessageID)
	require.Equal(t, "camera-failure-1", fulfillments[0].SourceEventID)
	require.Equal(t, "printer-a", fulfillments[0].TargetDeviceID)

	var commands []models.DeviceCommandOutbox
	require.NoError(t, database.DB.Find(&commands).Error)
	require.Len(t, commands, 1)
	require.Equal(t, "order-a:fulfillment:1", commands[0].MessageID)
	require.Equal(t, "booth/groups/great-wall/devices/printer-principal/trident/command", commands[0].Topic)

	var envelope map[string]interface{}
	require.NoError(t, json.Unmarshal(commands[0].PayloadJSON, &envelope))
	require.Equal(t, "retro.print.fulfillment.v1", envelope["schema"])
	require.Equal(t, "command", envelope["kind"])
	require.Equal(t, "print.fulfillment.requested", envelope["type"])
	require.Equal(t, "order-a:fulfillment:1", envelope["message_id"])
	require.Equal(t, "order-a:print", envelope["operation_id"])
	require.Equal(t, "order-a", envelope["correlation_id"])
	require.Equal(t, "camera-failure-1", envelope["causation_id"])
	require.Equal(t, "order-a", envelope["aggregate_id"])
	require.Equal(t, "fulfillment-v1", envelope["generation"])
	require.Equal(t, float64(1), envelope["aggregate_sequence"])
	payload := envelope["payload"].(map[string]interface{})
	require.Equal(t, "order-a:trident:1", payload["fulfillment_attempt_id"])
	manifest := payload["manifest"].(map[string]interface{})
	_, hasRemovedResultSwitch := manifest["report_print_result"]
	require.False(t, hasRemovedResultSwitch)
}

func TestCameraPrintFailureRejectsUntrustedOrderOrManifest(t *testing.T) {
	tests := []struct {
		name          string
		paymentStatus string
		mutateOwner   func(*resourcescope.DeviceOwner)
		mutateDetails func(map[string]interface{})
	}{
		{name: "payment not successful", paymentStatus: "pending"},
		{name: "wrong camera owner", paymentStatus: "success", mutateOwner: func(owner *resourcescope.DeviceOwner) { owner.OwnerID = "camera-other" }},
		{name: "missing stored name", paymentStatus: "success", mutateDetails: func(details map[string]interface{}) {
			photo := details["manifest"].(map[string]interface{})["photos"].([]interface{})[0].(map[string]interface{})
			delete(photo, "stored_name")
		}},
		{name: "contains local path", paymentStatus: "success", mutateDetails: func(details map[string]interface{}) {
			photo := details["manifest"].(map[string]interface{})["photos"].([]interface{})[0].(map[string]interface{})
			photo["local_path"] = `C:\\camera\\photo-a.png`
		}},
		{name: "contains removed result switch", paymentStatus: "success", mutateDetails: func(details map[string]interface{}) {
			details["manifest"].(map[string]interface{})["report_print_result"] = true
		}},
		{name: "contains server path", paymentStatus: "success", mutateDetails: func(details map[string]interface{}) {
			photo := details["manifest"].(map[string]interface{})["photos"].([]interface{})[0].(map[string]interface{})
			photo["server_path"] = `C:\\generated\\photo-a.png`
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner := setupPrintFulfillmentTest(t, tt.paymentStatus)
			if tt.mutateOwner != nil {
				tt.mutateOwner(&owner)
			}
			details := validCameraFailureDetails()
			if tt.mutateDetails != nil {
				tt.mutateDetails(details)
			}

			err := handleCameraPrintFailure(owner,
				stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"}, details)
			require.Error(t, err)

			var fulfillmentCount, commandCount int64
			require.NoError(t, database.DB.Model(&models.PrintFulfillment{}).Count(&fulfillmentCount).Error)
			require.NoError(t, database.DB.Model(&models.DeviceCommandOutbox{}).Count(&commandCount).Error)
			require.Equal(t, int64(0), fulfillmentCount)
			require.Equal(t, int64(0), commandCount)
		})
	}
}

func targetPrinterOwner() resourcescope.DeviceOwner {
	return resourcescope.DeviceOwner{
		TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "printer-a",
		DeviceName: "printer-a", Scope: resourcescope.Scope{RegionID: "beijing", GroupID: "great-wall"},
	}
}

func TestPrintFulfillmentResultTransitionsAndClosesOutbox(t *testing.T) {
	tests := []struct {
		eventType       string
		wantStatus      string
		wantOrderStatus string
	}{
		{eventType: "print.invoke.accepted", wantStatus: models.PrintFulfillmentCompleted, wantOrderStatus: "printed"},
		{eventType: "print.invoke.rejected", wantStatus: models.PrintFulfillmentFailed, wantOrderStatus: "paid"},
		{eventType: "print.invoke.uncertain", wantStatus: models.PrintFulfillmentUncertain, wantOrderStatus: "paid"},
	}

	for _, tt := range tests {
		t.Run(tt.eventType, func(t *testing.T) {
			cameraOwner := setupPrintFulfillmentTest(t, "success")
			require.NoError(t, handleCameraPrintFailure(cameraOwner,
				stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"},
				validCameraFailureDetails()))
			require.NoError(t, MarkPrintFulfillmentDispatched(database.DB, "order-a:fulfillment:1"))

			details := map[string]interface{}{
				"event_type": tt.eventType, "message_id": "result-1",
				"causation_id": "order-a:fulfillment:1", "order_id": "order-a",
				"result": "accepted",
			}
			require.NoError(t, reconcilePrintFulfillmentReport(targetPrinterOwner(), details))
			require.NoError(t, reconcilePrintFulfillmentReport(targetPrinterOwner(), details))

			var fulfillment models.PrintFulfillment
			require.NoError(t, database.DB.First(&fulfillment, "id = ?", "order-a:trident:1").Error)
			require.Equal(t, tt.wantStatus, fulfillment.Status)
			require.Equal(t, "result-1", fulfillment.ResultMessageID)

			var order models.PrintOrder
			require.NoError(t, database.DB.First(&order, "id = ?", "order-a").Error)
			require.Equal(t, tt.wantOrderStatus, order.Status)

			var command models.DeviceCommandOutbox
			require.NoError(t, database.DB.First(&command, "message_id = ?", "order-a:fulfillment:1").Error)
			require.Equal(t, models.DeviceCommandOutboxApplied, command.Status)
			require.Equal(t, "result-1", command.ResultMessageID)
		})
	}
}

func TestMarkPrintFulfillmentFailedClosesOpenAttempt(t *testing.T) {
	cameraOwner := setupPrintFulfillmentTest(t, "success")
	require.NoError(t, handleCameraPrintFailure(cameraOwner,
		stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"},
		validCameraFailureDetails()))

	require.NoError(t, MarkPrintFulfillmentFailed(
		database.DB, "order-a:fulfillment:1", deviceoutbox.CommandExpiredError))

	var fulfillment models.PrintFulfillment
	require.NoError(t, database.DB.First(&fulfillment, "id = ?", "order-a:trident:1").Error)
	require.Equal(t, models.PrintFulfillmentFailed, fulfillment.Status)
	require.Equal(t, deviceoutbox.CommandExpiredError, fulfillment.LastError)
	require.NotNil(t, fulfillment.CompletedAt)
}

func TestPrintFulfillmentRejectsWrongCausationStationAndStaleTerminalResult(t *testing.T) {
	tests := []struct {
		name    string
		owner   resourcescope.DeviceOwner
		details map[string]interface{}
	}{
		{
			name:  "wrong causation",
			owner: targetPrinterOwner(),
			details: map[string]interface{}{
				"event_type": "print.invoke.accepted", "message_id": "result-wrong-cause",
				"causation_id": "unknown-command", "order_id": "order-a",
			},
		},
		{
			name: "wrong station",
			owner: resourcescope.DeviceOwner{
				TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "printer-other",
			},
			details: map[string]interface{}{
				"event_type": "print.invoke.accepted", "message_id": "result-wrong-station",
				"causation_id": "order-a:fulfillment:1", "order_id": "order-a",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cameraOwner := setupPrintFulfillmentTest(t, "success")
			require.NoError(t, handleCameraPrintFailure(cameraOwner,
				stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"},
				validCameraFailureDetails()))
			require.NoError(t, MarkPrintFulfillmentDispatched(database.DB, "order-a:fulfillment:1"))

			require.Error(t, reconcilePrintFulfillmentReport(tt.owner, tt.details))
			var fulfillment models.PrintFulfillment
			require.NoError(t, database.DB.First(&fulfillment, "id = ?", "order-a:trident:1").Error)
			require.Equal(t, models.PrintFulfillmentDispatched, fulfillment.Status)
		})
	}

	cameraOwner := setupPrintFulfillmentTest(t, "success")
	require.NoError(t, handleCameraPrintFailure(cameraOwner,
		stationStatusPayload{Schema: "picimpact.device.v2", EventType: "print.observed.failed"},
		validCameraFailureDetails()))
	require.NoError(t, MarkPrintFulfillmentDispatched(database.DB, "order-a:fulfillment:1"))
	require.NoError(t, reconcilePrintFulfillmentReport(targetPrinterOwner(), map[string]interface{}{
		"event_type": "print.invoke.accepted", "message_id": "result-terminal",
		"causation_id": "order-a:fulfillment:1", "order_id": "order-a",
	}))
	require.Error(t, reconcilePrintFulfillmentReport(targetPrinterOwner(), map[string]interface{}{
		"event_type": "print.invoke.rejected", "message_id": "result-late",
		"causation_id": "order-a:fulfillment:1", "order_id": "order-a",
	}))
}
