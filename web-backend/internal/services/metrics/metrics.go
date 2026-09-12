package metrics

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/observability"
	"github.com/gin-gonic/gin"
)

var (
	apiRequestsTotal      atomic.Uint64
	apiRequestErrorsTotal atomic.Uint64
	mqttInboundTotal      atomic.Uint64
	mqttOutboundTotal     atomic.Uint64
	mqttRejectedTotal     atomic.Uint64
	mqttConnected         atomic.Bool
	outboxDepth           atomic.Int64
	commandAppliedTotal   atomic.Uint64
	commandFailedTotal    atomic.Uint64
	commandCompletedTotal atomic.Uint64
)

// HTTPMiddleware records low-cardinality request metrics. Route paths are not
// included in labels because user and device IDs must never become metric
// cardinality or leak through an operational endpoint.
func HTTPMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		apiRequestsTotal.Add(1)
		status := c.Writer.Status()
		if status >= http.StatusBadRequest {
			apiRequestErrorsTotal.Add(1)
		}
		observability.LogEvent("http.request", map[string]any{
			"method":      c.Request.Method,
			"route":       c.FullPath(),
			"status":      status,
			"duration_ms": time.Since(started).Milliseconds(),
		})
	}
}

func ObserveMQTTInbound()         { mqttInboundTotal.Add(1) }
func ObserveMQTTOutbound()        { mqttOutboundTotal.Add(1) }
func ObserveMQTTRejected()        { mqttRejectedTotal.Add(1) }
func SetMQTTConnected(value bool) { mqttConnected.Store(value) }
func SetOutboxDepth(value int64)  { outboxDepth.Store(value) }

func ObserveCommandCompleted(status string) {
	commandCompletedTotal.Add(1)
	if status == "applied" {
		commandAppliedTotal.Add(1)
	}
	if status == "failed" {
		commandFailedTotal.Add(1)
	}
}

func Handler(c *gin.Context) {
	c.Header("Content-Type", "text/plain; version=0.0.4")
	c.String(http.StatusOK, RenderPrometheus())
}

func RenderPrometheus() string {
	return fmt.Sprintf(`# HELP picimpact_api_requests_total HTTP requests handled by the Go backend.
# TYPE picimpact_api_requests_total counter
picimpact_api_requests_total %d
# HELP picimpact_api_request_errors_total HTTP requests returning a 4xx or 5xx status.
# TYPE picimpact_api_request_errors_total counter
picimpact_api_request_errors_total %d
# HELP picimpact_mqtt_connected Whether the MQTT client is connected.
# TYPE picimpact_mqtt_connected gauge
picimpact_mqtt_connected %d
# HELP picimpact_mqtt_inbound_total MQTT messages accepted for processing.
# TYPE picimpact_mqtt_inbound_total counter
picimpact_mqtt_inbound_total %d
# HELP picimpact_mqtt_outbound_total MQTT messages published successfully.
# TYPE picimpact_mqtt_outbound_total counter
picimpact_mqtt_outbound_total %d
# HELP picimpact_mqtt_rejected_total MQTT messages rejected before processing.
# TYPE picimpact_mqtt_rejected_total counter
picimpact_mqtt_rejected_total %d
# HELP picimpact_device_command_outbox_depth Pending or sent commands awaiting a terminal result.
# TYPE picimpact_device_command_outbox_depth gauge
picimpact_device_command_outbox_depth %d
# HELP picimpact_device_command_completed_total Commands with an applied or failed result.
# TYPE picimpact_device_command_completed_total counter
picimpact_device_command_completed_total %d
# HELP picimpact_device_command_applied_total Commands completed successfully.
# TYPE picimpact_device_command_applied_total counter
picimpact_device_command_applied_total %d
# HELP picimpact_device_command_failed_total Commands completed unsuccessfully.
# TYPE picimpact_device_command_failed_total counter
picimpact_device_command_failed_total %d
`, apiRequestsTotal.Load(), apiRequestErrorsTotal.Load(), boolInt(mqttConnected.Load()), mqttInboundTotal.Load(), mqttOutboundTotal.Load(), mqttRejectedTotal.Load(), outboxDepth.Load(), commandCompletedTotal.Load(), commandAppliedTotal.Load(), commandFailedTotal.Load())
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
