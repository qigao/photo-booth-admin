package metrics

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderPrometheusExposesBusinessHTTPOnly(t *testing.T) {
	SetMQTTConnected(true)
	SetOutboxDepth(3)
	output := RenderPrometheus()
	require.Contains(t, output, "picimpact_api_requests_total")
	require.Contains(t, output, "picimpact_api_request_errors_total")
	require.NotContains(t, output, "picimpact_mqtt")
	require.NotContains(t, output, "picimpact_device")
}
