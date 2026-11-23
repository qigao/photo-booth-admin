package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
)

// Normalize at the protocol boundary; existing domain handlers keep their local
// operation metadata. No v1/v2 network decoder is retained.
func decodeRuntimeV3(topic string, payload []byte) (stationStatusPayload, error) {
	var event stationStatusPayload
	wire, err := mqttprotocol.Decode(payload)
	if err != nil {
		return event, err
	}
	parsed, owner, ok, err := resolveInboundDeviceEvent(topic)
	if err != nil {
		return event, err
	}
	if !ok {
		return event, errors.New("invalid device topic")
	}
	camera := parsed.Suffix == mqttprotocol.SuffixCameraEvent
	name := wire.Name
	event = stationStatusPayload{Schema: "picimpact.device.v2", Kind: "event", EventType: name, Timestamp: wire.Time,
		MessageID: wire.ID, OperationID: wire.ID, CorrelationID: wire.TraceID, Data: wire.Data}
	event.Status, _ = wire.Data["device_status"].(string)
	if event.Status == "" {
		event.Status = "active"
	}
	if camera {
		event.Source = "camera"
	} else {
		event.Source = "trident"
	}
	switch wire.Kind {
	case "command":
		if !camera || name != "order.create" {
			return event, errors.New("unsupported device command")
		}
		event.EventType = "order.add_request"
	case "action":
		if !camera {
			return event, errors.New("actions require Camera")
		}
		switch name {
		case "photo.capture", "photo.select", "photo.deselect", "checkout.start":
		default:
			return event, errors.New("unknown Camera action")
		}
	case "result":
		if camera {
			return event, errors.New("Camera does not execute backend commands")
		}
		var command models.DeviceCommandOutbox
		if err := database.DB.First(&command, "message_id = ?", wire.ReplyTo).Error; err != nil {
			return event, err
		}
		if command.TenantID != owner.TenantID || command.DeviceID != owner.OwnerID {
			return event, errors.New("result owner mismatch")
		}
		if mqttprotocol.CommandName(command.Kind) != name || (wire.TraceID != "" && wire.TraceID != command.CorrelationID) {
			return event, errors.New("result command name/trace mismatch")
		}
		event.OperationID = command.OperationID
		event.CorrelationID = command.CorrelationID
		event.CausationID = command.MessageID
		event.AggregateID = command.AggregateID
		event.Generation = command.Generation
		event.AggregateSequence = command.AggregateSequence
		status, _ := wire.Data["status"].(string)
		suffix := status
		if status == "succeeded" {
			suffix = "applied"
		}
		event.EventType = "device.command." + suffix
		event.Data["command_type"] = command.Kind
		event.Data["result"] = status
		if wire.Error != nil {
			event.Data["error"] = wire.Error.Message
			event.Data["error_code"] = wire.Error.Code
		}
	case "event":
		if camera && name == "maintenance.fault" {
			return event, errors.New("maintenance faults require Trident")
		}
		if strings.HasPrefix(name, "device.command.") || name == "order.add_request" || strings.HasPrefix(name, "print.invoke.") || strings.HasPrefix(name, "print.observed.") || strings.HasPrefix(name, "refund.") {
			return event, errors.New("legacy mutation event is not a v3 event")
		}
		if camera && strings.HasPrefix(name, "print.") {
			return event, errors.New("Camera cannot publish print facts")
		}
		if name == "print.completed" && wire.Data["completion_basis"] != "spooler_submission" {
			return event, errors.New("unsupported print completion basis")
		}
		if strings.HasPrefix(name, "payment.") && name != "payment.applied" && name != "payment.failure_applied" {
			return event, errors.New("devices cannot publish authoritative payment facts")
		}
		if camera {
			switch name {
			case "order.ready_applied":
				event.EventType = "order.ready.applied"
			case "payment.applied":
				event.EventType = "payment.complete.applied"
			case "payment.failure_applied":
				event.EventType = "payment.failed"
			}
		} else if name == "photo.prepare" || name == "photo.thumbnail_uploaded" || name == "photo.original_uploaded" {
			event.AggregateID, _ = wire.Data["order_id"].(string)
		}
	case "telemetry":
		if name != "device.heartbeat" && name != "payment.observed" && name != "ui.transition" {
			return event, errors.New("unknown telemetry name")
		}
		if name == "device.heartbeat" {
			event.EventType = "heartbeat"
		}
	case "ack":
		return event, errors.New("device ACK unsupported: devices do not durably consume backend records")
	default:
		return event, fmt.Errorf("unsupported v3 kind %q", wire.Kind)
	}
	if camera && (name == "order.ready_applied" || name == "payment.applied" || name == "payment.failure_applied") {
		applied, _ := wire.Data["applied_id"].(string)
		if applied == "" {
			return event, errors.New("applied fact id required")
		}
		var command models.DeviceCommandOutbox
		if err := database.DB.First(&command, "message_id = ?", applied).Error; err != nil {
			return event, err
		}
		if command.TenantID != owner.TenantID || command.DeviceID != owner.OwnerID {
			return event, errors.New("applied fact owner mismatch")
		}
		expected := "payment_update"
		if name == "order.ready_applied" {
			expected = "order.ready"
		}
		if command.Kind != expected {
			return event, errors.New("applied fact kind mismatch")
		}
		event.CausationID = applied
		event.OperationID = command.OperationID
		event.CorrelationID = command.CorrelationID
		event.AggregateID = command.AggregateID
		event.Generation = command.Generation
		event.AggregateSequence = command.AggregateSequence
	}
	return event, nil
}

func runtimeRecordView(wire mqttprotocol.Envelope) deviceRecordPayload {
	// DeviceRecord retains the original v3 JSON; this view only supplies record metadata.
	return deviceRecordPayload{"event_id": wire.ID, "schema": "mqtt.v3", "kind": wire.Kind,
		"event_type": wire.Name, "category": wire.Data["category"], "ack_required": wire.Kind != "telemetry" && wire.Kind != "ack"}
}

func marshalRuntimeView(event stationStatusPayload) ([]byte, error) { return json.Marshal(event) }
