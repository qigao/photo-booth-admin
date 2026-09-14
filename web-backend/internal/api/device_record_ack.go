package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type deviceRecordPayload map[string]interface{}

type deviceRecordAck struct {
	Schema         string `json:"schema"`
	Kind           string `json:"kind"`
	EventID        string `json:"event_id"`
	Status         string `json:"status"`
	ServerRecordID string `json:"server_record_id,omitempty"`
}

var publishDeviceRecordACK = func(topic string, payload interface{}) error {
	if messaging.GlobalMQTT == nil {
		return fmt.Errorf("MQTT service unavailable")
	}
	return messaging.GlobalMQTT.Publish(topic, payload)
}

func handleDeviceRecordMessage(topic string, payload []byte) error {
	record, shouldAck, err := processDeviceRecordMessage(topic, payload)
	if err != nil {
		return err
	}
	return publishProcessedDeviceRecordACK(record, shouldAck)
}

func publishProcessedDeviceRecordACK(record *models.DeviceRecord, shouldAck bool) error {
	if !shouldAck {
		return nil
	}
	if record == nil {
		return errors.New("device record ACK requires a persisted record")
	}
	ackTopic := strings.TrimSpace(record.AckTopic)
	if ackTopic == "" {
		return errors.New("device record ACK topic was not resolved from its region/group/device path")
	}
	return publishDeviceRecordACK(ackTopic, deviceRecordAck{
		Schema:         "picimpact.record.v1",
		Kind:           "record.ack",
		EventID:        record.EventID,
		Status:         models.DeviceRecordStatusAccepted,
		ServerRecordID: record.ID,
	})
}

func processDeviceRecordMessage(topic string, payload []byte) (*models.DeviceRecord, bool, error) {
	if database.DB == nil {
		return nil, false, errors.New("application database is not initialized")
	}

	parsedTopic, owner, ok, err := resolveInboundDeviceEvent(topic)
	if err != nil {
		return nil, false, fmt.Errorf("resolve device record owner: %w", err)
	}
	if !ok {
		return nil, false, nil
	}

	body, err := decodeDeviceRecordPayload(payload)
	if err != nil {
		return nil, false, fmt.Errorf("invalid device record payload: %w", err)
	}

	eventIDValue, eventIDExists := body["event_id"]
	eventID, eventIDIsString := eventIDValue.(string)
	eventID = strings.TrimSpace(eventID)
	if !eventIDExists || !eventIDIsString || eventID == "" {
		return nil, false, errors.New("canonical device event event_id must be a non-empty string")
	}
	if deviceRecordString(body, "schema") != "picimpact.device.v2" ||
		deviceRecordString(body, "kind") != "event" ||
		deviceRecordString(body, "event_type") == "" {
		return nil, false, errors.New("canonical device event envelope is required")
	}
	if err := validateDeviceRecordIdentity(parsedTopic, body); err != nil {
		return nil, false, err
	}

	ackRequired, err := deviceRecordBool(body, "ack_required")
	if err != nil {
		return nil, false, err
	}
	ackRequired = ackRequired || deviceEventRequiresACK(deviceRecordString(body, "event_type"))
	ackTopic := ""
	if ackRequired {
		ackTopic = deviceRecordAckTopic(parsedTopic, body)
	}

	rawPayload := datatypes.JSON([]byte("{}"))
	if len(payload) > 0 && json.Valid(payload) {
		rawPayload = datatypes.JSON(append([]byte(nil), payload...))
	}

	record := models.DeviceRecord{
		TenantID:    owner.TenantID,
		DeviceID:    owner.OwnerID,
		Topic:       strings.TrimSpace(topic),
		EventID:     eventID,
		Schema:      deviceRecordString(body, "schema"),
		Kind:        deviceRecordString(body, "kind"),
		Source:      deviceRecordString(body, "source"),
		Category:    deviceRecordString(body, "category"),
		EventType:   deviceRecordString(body, "event_type"),
		AckRequired: ackRequired,
		AckTopic:    ackTopic,
		Status:      models.DeviceRecordStatusAccepted,
		Payload:     rawPayload,
	}

	result := database.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "event_id"}},
		DoNothing: true,
	}).Create(&record)
	if result.Error != nil {
		return nil, false, fmt.Errorf("failed to store device record: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		return &record, ackRequired, nil
	}

	var existing models.DeviceRecord
	if err := database.DB.First(&existing, "event_id = ?", eventID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, fmt.Errorf("device record insert was skipped but existing event_id was not found")
		}
		return nil, false, fmt.Errorf("failed to load existing device record: %w", err)
	}
	if existing.AckTopic == "" && ackRequired {
		existing.AckTopic = ackTopic
	}
	if existing.TenantID != record.TenantID ||
		existing.DeviceID != record.DeviceID ||
		strings.TrimSpace(existing.Topic) != record.Topic ||
		!bytes.Equal([]byte(existing.Payload), []byte(record.Payload)) {
		return nil, false, fmt.Errorf("device record conflict for event_id %q", eventID)
	}
	return &existing, ackRequired || existing.AckRequired, nil
}

func deviceEventRequiresACK(eventType string) bool {
	normalized := strings.ToLower(strings.TrimSpace(eventType))
	for _, prefix := range []string{
		"order.", "order_",
		"payment.", "payment_",
		"refund.", "refund_",
		"print.", "print_",
		"device.command.", "device_command_",
	} {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	for _, part := range strings.FieldsFunc(normalized, func(r rune) bool {
		return r == '.' || r == '_' || r == '-' || r == '/'
	}) {
		switch part {
		case "fault", "error", "failed", "offline", "rejected", "uncertain":
			return true
		}
	}
	return false
}

func decodeDeviceRecordPayload(payload []byte) (deviceRecordPayload, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	var body deviceRecordPayload
	if err := decoder.Decode(&body); err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New("payload must be a JSON object")
	}
	return body, nil
}

func validateDeviceRecordIdentity(topic mqttprotocol.DeviceTopic, body deviceRecordPayload) error {
	subject, ok := body["subject"].(map[string]interface{})
	if !ok {
		return nil
	}
	if stationID := deviceRecordString(subject, "station_id"); stationID != "" && stationID != topic.DeviceName {
		return fmt.Errorf("device record device mismatch: topic=%s payload=%s", topic.DeviceName, stationID)
	}
	return nil
}

func deviceRecordAckTopic(topic mqttprotocol.DeviceTopic, _ deviceRecordPayload) string {
	if topic.Suffix == mqttprotocol.SuffixCameraEvent {
		return mqttprotocol.DeviceCameraCommandTopic(topic.GroupID, topic.DeviceName)
	}
	return mqttprotocol.DeviceTridentCommandTopic(topic.GroupID, topic.DeviceName)
}

func deviceRecordString(values map[string]interface{}, key string) string {
	value, exists := values[key]
	if !exists || value == nil {
		return ""
	}
	typed, ok := value.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(typed)
}

func deviceRecordBool(values map[string]interface{}, key string) (bool, error) {
	value, exists := values[key]
	if !exists || value == nil {
		return false, nil
	}
	typed, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("canonical device event %s must be a boolean", key)
	}
	return typed, nil
}
