package messaging

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/observability"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

const mqttInboundCapacity = 64
const mqttInboundMaxPayload = 256 << 10

type mqttInboundJob struct {
	topic    string
	payload  []byte
	handler  func(string, []byte)
	queuedAt time.Time
	orderID  string
}

// Camera events and Trident upload events preserve their own FIFO order.
// Neither lane runs inside Paho's ordered packet router: that router must stay
// available to deliver PUBACK while a business handler publishes its reply.
type mqttInboundDispatcher struct {
	mu           sync.Mutex
	closed       bool
	queues       [2]chan mqttInboundJob
	checkout     chan mqttInboundJob
	done         chan struct{}
	wg           sync.WaitGroup
	closeOnce    sync.Once
	lastRejected time.Time
}

func newMQTTInboundDispatcher(capacity int) *mqttInboundDispatcher {
	d := &mqttInboundDispatcher{done: make(chan struct{}), checkout: make(chan mqttInboundJob, capacity)}
	for i := range d.queues {
		d.queues[i] = make(chan mqttInboundJob, capacity)
		d.wg.Add(1)
		if i == 0 {
			go d.runCamera()
		} else {
			go d.run(d.queues[i])
		}
	}
	return d
}

func (d *mqttInboundDispatcher) run(queue <-chan mqttInboundJob) {
	defer d.wg.Done()
	for {
		select {
		case <-d.done:
			return
		case job := <-queue:
			d.mu.Lock()
			closed := d.closed
			d.mu.Unlock()
			if closed {
				return
			}
			d.process(job)
		}
	}
}

// One camera owner preserves FIFO within each priority. A checkout carries
// its immutable selection, so preceding UI telemetry need not finish first.
func (d *mqttInboundDispatcher) runCamera() {
	defer d.wg.Done()
	burst := 0
	for {
		var job mqttInboundJob
		if burst >= 8 {
			select {
			case job = <-d.queues[0]:
				burst = 0
			default:
			}
		}
		if job.handler == nil {
			select {
			case job = <-d.checkout:
				burst++
			default:
			}
		}
		if job.handler == nil {
			select {
			case <-d.done:
				return
			case job = <-d.checkout:
				burst++
			case job = <-d.queues[0]:
				burst = 0
			}
		}
		d.mu.Lock()
		closed := d.closed
		d.mu.Unlock()
		if closed {
			return
		}
		d.process(job)
	}
}

func (d *mqttInboundDispatcher) process(job mqttInboundJob) {
	started := time.Now()
	job.handler(job.topic, job.payload)
	if job.orderID != "" {
		observability.LogEvent("mqtt.checkout_handled", map[string]any{
			"order_id": job.orderID, "queue_ms": started.Sub(job.queuedAt).Milliseconds(),
			"handler_ms": time.Since(started).Milliseconds()})
	}
}

func (d *mqttInboundDispatcher) submit(topic string, payload []byte, handler func(string, []byte)) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	lane := 0
	if strings.HasSuffix(topic, "/trident/event") {
		lane = 1
	}
	queue := d.queues[lane]
	orderID := ""
	if lane == 0 && len(payload) <= mqttInboundMaxPayload {
		var envelope struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			TraceID string `json:"trace_id"`
		}
		if json.Unmarshal(payload, &envelope) == nil && envelope.Kind == "command" && envelope.Name == "order.create" {
			queue = d.checkout
			orderID = envelope.TraceID
		}
	}
	if len(payload) <= mqttInboundMaxPayload && len(topic) <= 65535 && len(queue) < cap(queue) {
		// Copy before returning the borrowed Paho message to its owner.
		queue <- mqttInboundJob{topic: strings.Clone(topic), payload: append([]byte(nil), payload...), handler: handler, queuedAt: time.Now(), orderID: orderID}
		return true
	}
	metrics.ObserveMQTTRejected()
	if time.Since(d.lastRejected) >= 10*time.Second {
		d.lastRejected = time.Now()
		observability.LogEvent("mqtt.inbound_rejected", map[string]any{"lane": lane, "queued": len(d.queues[lane]), "payload_bytes": len(payload)})
	}
	// No application ACK is emitted. Durable device outboxes retry; telemetry
	// may be superseded, as it already is on business-handler rejection.
	return false
}

func (d *mqttInboundDispatcher) close() {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		if !d.closed {
			d.closed = true
			close(d.done)
		}
		d.mu.Unlock()
		d.wg.Wait()
		// Unstarted jobs receive no application ACK and are retried by the sender.
		for _, queue := range d.queues {
			for len(queue) > 0 {
				<-queue
			}
		}
		for len(d.checkout) > 0 {
			<-d.checkout
		}
	})
}

func (s *MQTTService) inboundHandler(handler func(string, []byte), accept func([]byte) bool) mqtt.MessageHandler {
	return func(_ mqtt.Client, message mqtt.Message) {
		s.inboundMu.Lock()
		defer s.inboundMu.Unlock()
		if s.closed.Load() {
			return
		}
		if s.inbound == nil {
			s.inbound = newMQTTInboundDispatcher(mqttInboundCapacity)
		}
		s.inbound.submit(message.Topic(), message.Payload(), func(topic string, payload []byte) {
			if accept == nil || accept(payload) {
				processMQTTInbound(topic, payload, handler)
			}
		})
	}
}

func (s *MQTTService) stopInbound() {
	s.inboundMu.Lock()
	d := s.inbound
	s.inboundMu.Unlock()
	if d != nil {
		d.close()
	}
}
