package mqtttrace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const maxStoredPayloadBytes = 64 * 1024

func RecordMessage(db *gorm.DB, topic, direction string, payload []byte) error {
	if db == nil {
		return nil
	}

	kind := ""
	var owner resourcescope.DeviceOwner
	if parsed, ok := mqttprotocol.ParseServiceEventTopic(topic); ok {
		resolved, err := resourcescope.ResolveDeviceByClientID(db, parsed.ClientID)
		if err != nil {
			return err
		}
		owner = resolved
		kind = parsed.Suffix
	} else if parsed, ok := mqttprotocol.ParseDeviceTopic(topic); ok {
		resolved, err := resourcescope.ResolveDevice(db, parsed.GroupID, parsed.DeviceName)
		if err != nil {
			return err
		}
		owner = resolved
		kind = parsed.Suffix
	} else {
		return nil
	}

	trace := models.DeviceTopicTrace{
		TenantID:    owner.TenantID,
		DeviceID:    owner.OwnerID,
		Topic:       strings.TrimSpace(topic),
		Kind:        kind,
		Direction:   strings.TrimSpace(direction),
		Payload:     normalizePayload(payload),
		PayloadHash: payloadHash(payload),
		PayloadSize: len(payload),
	}
	if trace.Direction == "" {
		trace.Direction = models.DeviceTopicTraceDirectionInbound
	}

	enrichTraceFromPayload(&trace, payload)
	return db.Create(&trace).Error
}

func payloadHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func normalizePayload(payload []byte) datatypes.JSON {
	if len(payload) == 0 {
		return datatypes.JSON([]byte("{}"))
	}
	if len(payload) <= maxStoredPayloadBytes && json.Valid(payload) {
		var body map[string]interface{}
		if json.Unmarshal(payload, &body) == nil && body["version"] == float64(3) {
			data, _ := body["data"].(map[string]interface{})
			artifact, _ := data["artifact"].(map[string]interface{})
			if url, ok := artifact["url"].(string); ok {
				artifact["url"], _, _ = strings.Cut(url, "?")
				redacted, err := json.Marshal(body)
				if err == nil {
					return datatypes.JSON(redacted)
				}
				return datatypes.JSON([]byte("{}"))
			}
		}
		return datatypes.JSON(append([]byte(nil), payload...))
	}

	raw := string(payload)
	truncated := false
	if len(payload) > maxStoredPayloadBytes {
		raw = string(payload[:maxStoredPayloadBytes])
		truncated = true
	}

	wrapped, err := json.Marshal(map[string]interface{}{
		"_raw":       raw,
		"_truncated": truncated,
	})
	if err != nil {
		return datatypes.JSON([]byte("{}"))
	}
	return datatypes.JSON(wrapped)
}

func enrichTraceFromPayload(trace *models.DeviceTopicTrace, payload []byte) {
	var body map[string]interface{}
	if err := json.Unmarshal(payload, &body); err != nil {
		return
	}

	if body["version"] == float64(3) {
		trace.Schema = "mqtt.v3"
		trace.MessageKind = firstStringField(body, "name", "kind")
		trace.CorrelationID = stringField(body, "trace_id")
		trace.OperationID = stringField(body, "id")
		if data, ok := body["data"].(map[string]interface{}); ok {
			trace.PackageID = stringField(data, "package_id")
			trace.OrderID = stringField(data, "order_id")
			trace.JobID = stringField(data, "job_id")
		}
		return
	}
	trace.Schema = stringField(body, "schema")
	trace.MessageKind = firstStringField(body, "type", "event_type", "kind")
	trace.Source = stringField(body, "source")
	trace.CorrelationID = stringField(body, "correlation_id")
	trace.OperationID = stringField(body, "operation_id")

	if nested, ok := body["payload"].(map[string]interface{}); ok {
		trace.PackageID = stringField(nested, "package_id")
		trace.OrderID = stringField(nested, "order_id")
		trace.JobID = stringField(nested, "job_id")
	}
}

func firstStringField(values map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value := stringField(values, key); value != "" {
			return value
		}
	}
	return ""
}

func stringField(values map[string]interface{}, key string) string {
	value, ok := values[key]
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return strings.TrimSpace(typed.String())
	default:
		return strings.TrimSpace(strings.Trim(strings.TrimSpace(toJSONString(typed)), `"`))
	}
}

func toJSONString(value interface{}) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(raw)
}
