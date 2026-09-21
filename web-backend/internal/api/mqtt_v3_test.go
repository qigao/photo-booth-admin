package api

import (
	"encoding/json"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestV3PaidPrintResultUncertainIsTerminalAndRejectsConflicts(t *testing.T) {
	payment := setupPaidSelection(t)
	_, err := applyPaymentStatusUpdate(&payment, "alipay", "success", "verified", "txn-v3", "", "", "notice-v3")
	require.NoError(t, err)
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}, &models.MediaPackageDispatch{}))
	var command models.DeviceCommandOutbox
	require.NoError(t, database.DB.Where("kind=?", "print").First(&command).Error)
	encoded, err := mqttprotocol.EncodeOutbound(command.PayloadJSON, command.CreatedAt, command.ExpiresAt)
	require.NoError(t, err)
	request, err := mqttprotocol.Decode(encoded)
	require.NoError(t, err)
	require.Equal(t, "print.submit", request.Name)
	wire := mqttprotocol.Envelope{Version: 3, ID: "uncertain-v3", Kind: "result", Name: request.Name, ReplyTo: request.ID, TraceID: request.TraceID, Time: time.Now().Unix(), Data: map[string]interface{}{"status": "uncertain", "order_id": "order-a"}, Error: &mqttprotocol.Error{Code: "uncertain", Message: "inspect printer queue"}}
	raw, err := mqttprotocol.Encode(wire)
	require.NoError(t, err)
	var acks []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &acks, 0)
	topic := "booth/service/camera-principal/trident/event"
	require.NoError(t, processAndAckStationEvent(topic, raw))
	require.NoError(t, processAndAckStationEvent(topic, raw))
	require.Len(t, acks, 2)
	require.Equal(t, wire.ID, acks[0].payload.ReplyTo)
	require.NoError(t, database.DB.First(&command, "message_id=?", request.ID).Error)
	require.Equal(t, models.DeviceCommandOutboxUncertain, command.Status)
	// Late accepted is a separate result and cannot reopen a terminal command.
	wire.ID = "accepted-v3"
	wire.Data["status"] = "accepted"
	wire.Error = nil
	raw, err = mqttprotocol.Encode(wire)
	require.NoError(t, err)
	require.NoError(t, processAndAckStationEvent(topic, raw))
	require.NoError(t, database.DB.First(&command, "message_id=?", request.ID).Error)
	require.Equal(t, models.DeviceCommandOutboxUncertain, command.Status)
	wire.ID = "conflicting-v3"
	wire.Data["status"] = "succeeded"
	raw, err = mqttprotocol.Encode(wire)
	require.NoError(t, err)
	require.Error(t, processAndAckStationEvent(topic, raw))
	require.Len(t, acks, 3)
}
func TestV3RejectsLegacyMutationNamesAndForgedResults(t *testing.T) {
	setupStationRuntimeTestDB(t)
	for _, name := range []string{"order.add_request", "payment.completed", "device.command.applied", "print.invoke.accepted"} {
		raw, err := json.Marshal(mqttprotocol.Envelope{Version: 3, ID: "forged-" + name, Kind: "event", Name: name, Time: 1780000000, Data: map[string]interface{}{}})
		require.NoError(t, err)
		_, err = decodeRuntimeV3("booth/service/station-a/camera/event", raw)
		require.Error(t, err)
	}
}
