package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBuildStationCommandEnvelopePreservesGeneratedDownloadURL(t *testing.T) {
	payload := map[string]interface{}{
		"id":              "operation-upgrade-a",
		"download_url":    "https://api.example.com/download?token=secret",
		"zip_storage_key": "/region/group/package/app.zip",
	}

	envelope, err := buildStationCommandEnvelope("station-a", "package_sync", payload)
	assert.NoError(t, err)
	commandPayload := envelope.Payload

	assert.Equal(t, "picimpact.station.command.v1", envelope.Schema)
	assert.Equal(t, "operation-upgrade-a:station-a", envelope.MessageID)
	assert.Equal(t, "operation-upgrade-a", envelope.OperationID)
	assert.Equal(t, "https://api.example.com/download?token=secret", commandPayload["download_url"])
	assert.Equal(t, "https://api.example.com/download?token=secret", payload["download_url"])
	assert.NotContains(t, commandPayload, "id")
}

func TestBuildStationCommandEnvelopePreservesTemplateDownloadURL(t *testing.T) {
	payload := map[string]interface{}{
		"id":           "operation-template-a",
		"download_url": "https://api.example.com/download?token=secret",
		"storage_key":  "region/group/photo/templates.zip",
	}

	envelope, err := buildStationCommandEnvelope("station-a", "photo_templates.sync", payload)
	assert.NoError(t, err)

	assert.Equal(t, "https://api.example.com/download?token=secret", envelope.Payload["download_url"])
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
