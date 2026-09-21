package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildStationCommandEnvelopeRejectsRemovedSyncCommands(t *testing.T) {
	for _, name := range []string{"package_sync", "photo_templates.sync"} {
		_, err := buildStationCommandEnvelope("station-a", name, map[string]interface{}{"id": "operation-a"})
		assert.Error(t, err)
	}
}

func TestBuildStationCommandEnvelopeUsesUniqueMessageIDPerTarget(t *testing.T) {
	payload := map[string]interface{}{"id": "operation-broadcast-a"}

	first, err := buildStationCommandEnvelope("station-a", "restart_app", payload)
	assert.NoError(t, err)
	second, err := buildStationCommandEnvelope("station-b", "restart_app", payload)
	assert.NoError(t, err)

	assert.NotEqual(t, first.MessageID, second.MessageID)
	assert.Equal(t, first.OperationID, second.OperationID)
}
