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
`, apiRequestsTotal.Load(), apiRequestErrorsTotal.Load())
}
