package api

import (
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
)

func cloneStationCommandPayload(payload map[string]interface{}) map[string]interface{} {
	if len(payload) == 0 {
		return map[string]interface{}{}
	}

	cloned := make(map[string]interface{}, len(payload))
	for key, value := range payload {
		cloned[key] = value
	}
	return cloned
}

func resolveEnvelopeCommandID(payload map[string]interface{}) string {
	if value, ok := payload["id"].(string); ok && strings.TrimSpace(value) != "" {
		return strings.TrimSpace(value)
	}

	return models.NewID()
}

func buildStationCommandEnvelope(stationID, commandType string, payload map[string]interface{}) (devicecommand.Envelope, error) {
	clonedPayload := cloneStationCommandPayload(payload)
	operationID := resolveEnvelopeCommandID(clonedPayload)
	return devicecommand.NewEnvelope(operationID, stationID, strings.TrimSpace(commandType), clonedPayload)
}
