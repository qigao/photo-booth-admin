package devicecommand

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewEnvelopeBuildsUniquePerTargetIdentity(t *testing.T) {
	payload := map[string]interface{}{"reason": "maintenance"}

	first, err := NewEnvelope("operation-a", "station-a", "restart_app", payload)
	require.NoError(t, err)
	second, err := NewEnvelope("operation-a", "station-b", "restart_app", payload)
	require.NoError(t, err)

	require.Equal(t, Schema, first.Schema)
	require.Equal(t, "command", first.Kind)
	require.Equal(t, "restart_app", first.Type)
	require.Equal(t, "operation-a", first.OperationID)
	require.Equal(t, "operation-a", first.CorrelationID)
	require.Equal(t, "operation-a", first.CausationID)
	require.Equal(t, "operation-a", first.AggregateID)
	require.Equal(t, Generation, first.Generation)
	require.Equal(t, uint64(1), first.AggregateSequence)
	require.NotEqual(t, first.MessageID, second.MessageID)
	require.Equal(t, "maintenance", first.Payload["reason"])
	require.NotContains(t, first.Payload, "id")
}

func TestNewEnvelopeRejectsIncompleteInput(t *testing.T) {
	_, err := NewEnvelope("", "station-a", "restart_app", nil)
	require.ErrorContains(t, err, "operation_id")

	_, err = NewEnvelope("operation-a", "", "restart_app", nil)
	require.ErrorContains(t, err, "device_id")

	_, err = NewEnvelope("operation-a", "station-a", "", nil)
	require.ErrorContains(t, err, "command type")
}

func TestValidateRejectsMissingCanonicalIdentity(t *testing.T) {
	envelope, err := NewEnvelope("operation-a", "station-a", "config_update", map[string]interface{}{
		"content": "enabled: true\n",
	})
	require.NoError(t, err)
	envelope.CausationID = ""

	require.ErrorContains(t, Validate(envelope), "causation_id")
}

func TestNewEnvelopeRejectsUnsupportedCommandType(t *testing.T) {
	for _, commandType := range []string{"upgrade", "reboot_app", "command", "photo_templates.list"} {
		_, err := NewEnvelope("operation-a", "station-a", commandType, nil)
		require.ErrorContains(t, err, "unsupported")
	}
}
