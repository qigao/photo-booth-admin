package metrics

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderPrometheusExposesMigrationOperationalSignals(t *testing.T) {
	SetMQTTConnected(true)
	SetOutboxDepth(3)
	ObserveMQTTInbound()
	ObserveMQTTOutbound()
	ObserveMQTTRejected()
	ObserveCommandCompleted("applied")
	ObserveCommandCompleted("failed")

	output := RenderPrometheus()
	for _, metric := range []string{
		"picimpact_api_requests_total",
		"picimpact_mqtt_connected 1",
		"picimpact_mqtt_inbound_total",
		"picimpact_mqtt_outbound_total",
		"picimpact_mqtt_rejected_total",
		"picimpact_device_command_outbox_depth 3",
		"picimpact_device_command_completed_total",
		"picimpact_device_command_applied_total",
		"picimpact_device_command_failed_total",
	} {
		require.True(t, strings.Contains(output, metric), metric)
	}
}
