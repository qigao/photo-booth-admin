package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type deviceRecordPayload map[string]interface{}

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
	return publishDeviceRecordACK(ackTopic, mqttprotocol.Envelope{Version: 3, Kind: "ack", ID: "ack:" + record.ID, ReplyTo: record.EventID, Time: record.CreatedAt.Unix(), Data: map[string]interface{}{"server_record_id": record.ID}})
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

	wire, err := mqttprotocol.Decode(payload)
	if err != nil {
		return nil, false, err
	}
	if wire.Kind == "ack" {
		return nil, false, errors.New("unexpected device ACK")
	}
	if wire.Kind == "command" && wire.ExpiresAt <= time.Now().Unix() {
		return nil, false, errors.New("device command expired")
	}
	body := runtimeRecordView(wire)
	eventID := wire.ID
	if subject, ok := wire.Data["subject"].(map[string]interface{}); ok {
		if station, ok := subject["station_id"].(string); ok && station != "" && station != parsedTopic.DeviceName {
			return nil, false, errors.New("device subject mismatch")
		}
	}
	ackRequired := wire.Kind != "telemetry"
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
