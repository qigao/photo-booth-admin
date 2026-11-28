package devicecommand

import (
	"errors"
	"fmt"
	"strings"
)

const (
	Schema                = "picimpact.station.command.v1"
	Generation            = "station-command-v1"
	MaintenanceGeneration = "station-maintenance-v3"
)

var supportedTypes = map[string]struct{}{
	"start_app":               {},
	"stop_app":                {},
	"restart_app":             {},
	"status_app":              {},
	"print":                   {},
	"config_update":           {},
	"photo_templates.delete":  {},
	"screensaver.list":        {},
	"screensaver.delete":      {},
	"background.list":         {},
	"background.delete":       {},
	"os.status":               {},
	"os.restart":              {},
	"os.shutdown":             {},
	"printer.status":          {},
	"printer.start":           {},
	"printer.stop":            {},
	"printer.restart":         {},
	"print.cancel":            {},
	"app.update":              {},
	"printer.spooler.restart": {},
	"photo_templates.update":  {},
	"background.update":       {},
	"screensaver.update":      {},
}

func SupportedType(commandType string) bool {
	_, ok := supportedTypes[strings.TrimSpace(commandType)]
	return ok
}

type Envelope struct {
	Schema            string                 `json:"schema"`
	Kind              string                 `json:"kind"`
	Type              string                 `json:"type"`
	MessageID         string                 `json:"message_id"`
	OperationID       string                 `json:"operation_id"`
	CorrelationID     string                 `json:"correlation_id"`
	CausationID       string                 `json:"causation_id"`
	AggregateID       string                 `json:"aggregate_id"`
	Generation        string                 `json:"generation"`
	AggregateSequence uint64                 `json:"aggregate_sequence"`
	Payload           map[string]interface{} `json:"payload"`
}

func NewEnvelope(operationID, deviceID, commandType string, payload map[string]interface{}) (Envelope, error) {
	operationID = strings.TrimSpace(operationID)
	deviceID = strings.TrimSpace(deviceID)
	commandType = strings.TrimSpace(commandType)
	if operationID == "" {
		return Envelope{}, errors.New("station command operation_id is required")
	}
	if deviceID == "" {
		return Envelope{}, errors.New("station command device_id is required")
	}
	if commandType == "" {
		return Envelope{}, errors.New("station command type is required")
	}
	if !SupportedType(commandType) {
		return Envelope{}, fmt.Errorf("unsupported station command type %q", commandType)
	}

	cloned := make(map[string]interface{}, len(payload))
	for key, value := range payload {
		if key != "id" {
			cloned[key] = value
		}
	}
	envelope := Envelope{
		Schema: Schema, Kind: "command", Type: commandType,
		MessageID: operationID + ":" + deviceID, OperationID: operationID,
		CorrelationID: operationID, CausationID: operationID,
		AggregateID: operationID, Generation: Generation, AggregateSequence: 1,
		Payload: cloned,
	}
	return envelope, Validate(envelope)
}

func Validate(envelope Envelope) error {
	required := []struct {
		name  string
		value string
	}{
		{"schema", envelope.Schema}, {"kind", envelope.Kind}, {"type", envelope.Type},
		{"message_id", envelope.MessageID}, {"operation_id", envelope.OperationID},
		{"correlation_id", envelope.CorrelationID}, {"causation_id", envelope.CausationID},
		{"aggregate_id", envelope.AggregateID}, {"generation", envelope.Generation},
	}
	for _, field := range required {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("station command %s is required", field.name)
		}
	}
	if envelope.Schema != Schema || envelope.Kind != "command" {
		return errors.New("station command schema or kind is unsupported")
	}
	if !SupportedType(envelope.Type) {
		return fmt.Errorf("unsupported station command type %q", envelope.Type)
	}
	if envelope.AggregateSequence == 0 {
		return errors.New("station command aggregate_sequence must be positive")
	}
	return nil
}
