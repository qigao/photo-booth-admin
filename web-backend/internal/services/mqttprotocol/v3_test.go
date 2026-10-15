package mqttprotocol

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestV3KindsAndStrictEnvelope(t *testing.T) {
	for _, kind := range []string{"action", "command", "result", "event", "telemetry", "ack"} {
		e := Envelope{Version: 3, ID: "message-1", Kind: kind, Name: "photo.capture", Time: 1780000000, Data: map[string]interface{}{}}
		if kind == "command" {
			e.Name = "print.submit"
			e.ExpiresAt = e.Time + 600
			e.Data = map[string]interface{}{"order_id": "order-1", "image_ids": []string{"photo-1"}}
		}
		if kind == "result" {
			e.Name = "print.submit"
			e.ReplyTo = "command-1"
			e.Data["status"] = "succeeded"
		}
		if kind == "event" {
			e.Name = "photo.captured"
		}
		if kind == "telemetry" {
			e.Name = "device.heartbeat"
		}
		if kind == "ack" {
			e.Name = ""
			e.ReplyTo = "event-1"
		}
		raw, err := Encode(e)
		require.NoError(t, err)
		decoded, err := Decode(raw)
		require.NoError(t, err)
		require.Equal(t, e.ID, decoded.ID)
	}
	for _, raw := range []string{
		`{"schema":"picimpact.device.v2","kind":"event"}`,
		`{"version":4,"id":"m","kind":"event","name":"photo.captured","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"command","name":"print.submit","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"result","name":"print.submit","time":1,"data":{"status":"succeeded"}}`,
		`{"version":3,"id":"m","kind":"result","name":"print.submit","reply_to":"c","time":1,"data":{"status":"uncertain"}}`,
		`{"version":3,"id":"m","kind":"event","name":"photo.captured","reply_to":"c","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"event","name":"photo.captured","time":1,"data":{},"payload":{}}`,
		`{"version":3,"id":"m","kind":"ack","name":"ack","reply_to":"c","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"event","name":"unknown.fact","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"telemetry","name":"photo.captured","time":1,"data":{}}`,
		`{"version":3,"id":"m","kind":"event","name":"photo.captured","time":1,"expires_at":0,"data":{}}`,
	} {
		_, err := Decode([]byte(raw))
		require.Error(t, err, raw)
	}
}

func TestV3ValidatesSideEffectCommandData(t *testing.T) {
	base := Envelope{Version: 3, ID: "order:order-1:create", Kind: "command", Name: "order.create",
		Time: 1780000000, ExpiresAt: 1780000600, Data: map[string]interface{}{
			"order_id": "order-1", "amount": 12.5, "currency": "CNY", "photo_count": 2,
			"photo_ids": []interface{}{"photo-1", "photo-1"},
		}}
	require.NoError(t, base.Validate())

	invalidCount := base
	invalidCount.Data = map[string]interface{}{
		"order_id": "order-1", "amount": 12.5, "currency": "CNY", "photo_count": 2,
		"photo_ids": []interface{}{"photo-1"},
	}
	require.ErrorContains(t, invalidCount.Validate(), "photo_ids must match photo_count")

	printCommand := Envelope{Version: 3, ID: "print-1", Kind: "command", Name: "print.submit",
		Time: 1780000000, ExpiresAt: 1780000600,
		Data: map[string]interface{}{"order_id": "order-1", "image_ids": []interface{}{"photo-1", "photo-1"}}}
	require.NoError(t, printCommand.Validate())
	printCommand.Data["image_ids"] = []interface{}{}
	require.ErrorContains(t, printCommand.Validate(), "image_ids must be a non-empty array")
}
func TestV3DispatchIsStableAndOrderResultReferencesActualRequest(t *testing.T) {
	created := time.Unix(1780000000, 0)
	deadline := created.Add(10 * time.Minute)
	raw := []byte(`{"schema":"picimpact.station.command.v1","type":"print","message_id":"print-1","correlation_id":"order-1","payload":{"source":"payment","order_id":"order-1","image_ids":["camera-a","camera-a"]}}`)
	first, err := EncodeOutbound(raw, created, deadline)
	require.NoError(t, err)
	second, err := EncodeOutbound(raw, created, deadline)
	require.NoError(t, err)
	require.Equal(t, string(first), string(second))
	wire, err := Decode(first)
	require.NoError(t, err)
	require.Equal(t, "print.submit", wire.Name)
	require.Equal(t, deadline.Unix(), wire.ExpiresAt)
	var root map[string]interface{}
	require.NoError(t, json.Unmarshal(first, &root))
	require.NotContains(t, root, "schema")
	require.NotContains(t, root, "operation_id")
	order, err := EncodeOutbound([]byte(`{"schema":"picimpact.order.v1","message_id":"order-1:ready","causation_id":"actual-command-id","payload":{"order_id":"order-1","status":"ready"}}`), created, deadline)
	require.NoError(t, err)
	result, err := Decode(order)
	require.NoError(t, err)
	require.Equal(t, "result", result.Kind)
	require.Equal(t, "actual-command-id", result.ReplyTo)
	require.Equal(t, "succeeded", result.Data["status"])
}
func TestV3OrderFailureCarriesErrorAndActualRequest(t *testing.T) {
	created := time.Unix(1780000000, 0)
	raw := []byte(`{"schema":"picimpact.order.v1","type":"order.failed","message_id":"command-1:failed","causation_id":"command-1","payload":{"order_id":"order-1","status":"failed"},"error":{"code":"NO_PAYMENT_CHANNEL","message":"No payment channel is configured for this station."}}`)
	first, err := EncodeOutbound(raw, created, created.Add(time.Minute))
	require.NoError(t, err)
	second, err := EncodeOutbound(raw, created, created.Add(time.Minute))
	require.NoError(t, err)
	require.Equal(t, first, second)
	result, err := Decode(first)
	require.NoError(t, err)
	require.Equal(t, "order.create", result.Name)
	require.Equal(t, "command-1", result.ReplyTo)
	require.Equal(t, "failed", result.Data["status"])
	require.Equal(t, "NO_PAYMENT_CHANNEL", result.Error.Code)
	_, err = EncodeOutbound([]byte(`{"schema":"picimpact.order.v1","type":"order.failed","message_id":"command-1:failed","causation_id":"command-1","payload":{"order_id":"order-1"}}`), created, created.Add(time.Minute))
	require.Error(t, err)
}

func TestV3RejectsRemovedCommandsBeforePublish(t *testing.T) {
	for _, kind := range []string{"package_sync", "photo_templates.sync"} {
		_, err := EncodeOutbound([]byte(`{"schema":"picimpact.station.command.v1","type":"`+kind+`","message_id":"m","payload":{}}`), time.Unix(1, 0), time.Unix(600, 0))
		require.Error(t, err)
	}
}
