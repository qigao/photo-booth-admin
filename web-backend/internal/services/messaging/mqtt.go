package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqtttrace"
	"github.com/besscroft/picimpact/backend/internal/services/observability"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type publishError struct {
	cause            error
	retryableNetwork bool
}

func (e publishError) Error() string          { return e.cause.Error() }
func (e publishError) Unwrap() error          { return e.cause }
func (e publishError) RetryableNetwork() bool { return e.retryableNetwork }

type MQTTService struct {
	client           mqtt.Client
	mu               sync.Mutex
	reconnectMu      sync.Mutex
	subscriptions    []mqttSubscription
	connected        atomic.Bool
	reconnecting     atomic.Bool
	ready            atomic.Bool
	closed           atomic.Bool
	desiredSet       bool
	subscriptionErr  error
	appliedTopics    map[string]bool // reconnectMu owns broker subscription progress.
	recoveryMu       sync.Mutex
	recoveryContext  context.Context
	recoveryCancel   context.CancelFunc
	recoveryWake     chan struct{}
	recoveryDone     chan struct{}
	operationTimeout time.Duration
	retryDelay       time.Duration
	inboundMu        sync.Mutex
	inbound          *mqttInboundDispatcher
}

const (
	defaultMQTTBroker = "mqtts://mqtt.dev.my-photo.xyz:8883"
)

type mqttSubscription struct {
	topic   string
	qos     byte
	handler mqtt.MessageHandler
}

var GlobalMQTT *MQTTService

var (
	onConnectMu       sync.Mutex
	onConnectHandlers []func()
)

func RegisterOnConnectHandler(handler func()) {
	if handler == nil {
		return
	}
	onConnectMu.Lock()
	onConnectHandlers = append(onConnectHandlers, handler)
	onConnectMu.Unlock()
}

func InitMQTT() {
	service := &MQTTService{}
	broker := configuredMQTTBroker()
	opts := newMQTTClientOptions(service, broker)
	service.client = mqtt.NewClient(opts)
	GlobalMQTT = service

	service.startNetworkReconnect(mqtt.ErrNotConnected)
}

func (s *MQTTService) IsConnected() bool {
	if s == nil {
		return false
	}
	return s.connected.Load()
}

func (s *MQTTService) Reconnect() error {
	if s == nil {
		return fmt.Errorf("MQTT service unavailable")
	}
	err := s.recoverOnce(s.ensureRecoveryWorker(), true)
	if err != nil {
		s.startNetworkReconnect(err)
	}
	return err
}

func newMQTTClientOptions(service *MQTTService, broker string) *mqtt.ClientOptions {
	broker = normalizeMQTTBroker(broker)
	username := strings.TrimSpace(os.Getenv("MQTT_USER"))
	clientID := strings.TrimSpace(os.Getenv("MQTT_CLIENT_ID"))
	opts := mqtt.NewClientOptions()
	opts.AddBroker(broker)
	opts.SetClientID(clientID)
	opts.SetUsername(username)
	opts.SetPassword(configuredMQTTPassword())
	opts.SetAutoReconnect(false)
	opts.SetMaxReconnectInterval(30 * time.Second)
	opts.SetConnectRetry(false)
	opts.SetConnectRetryInterval(5 * time.Second)
	opts.SetConnectTimeout(5 * time.Second)

	opts.OnConnectionLost = func(c mqtt.Client, err error) {
		if !service.setConnected(c, false) {
			return
		}
		observability.LogEvent("mqtt.connection_lost", map[string]any{"error": fmt.Sprint(err)})
		service.startNetworkReconnect(fmt.Errorf("%w: %w", errMQTTConnectionLost, err))
	}
	return opts
}

func configuredMQTTBroker() string {
	broker := strings.TrimSpace(os.Getenv("MQTT_BROKER"))
	if broker == "" {
		broker = defaultMQTTBroker
	}
	return broker
}

func normalizeMQTTBroker(broker string) string {
	broker = strings.TrimSpace(broker)
	if strings.HasPrefix(strings.ToLower(broker), "mqtts://") {
		return "ssl://" + broker[len("mqtts://"):]
	}
	return broker
}

func configuredMQTTPassword() string {
	return os.Getenv("MQTT_PASSWORD")
}

func (s *MQTTService) setConnected(client mqtt.Client, connected bool) bool {
	if s == nil || client == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != client || (connected && (s.closed.Load() || !client.IsConnectionOpen())) {
		return false
	}
	if !connected {
		s.ready.Store(false)
	}
	s.connected.Store(connected)
	metrics.SetMQTTConnected(connected)
	return true
}

func (s *MQTTService) currentClient() mqtt.Client {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

func runOnConnectHandlers() {
	onConnectMu.Lock()
	handlers := append([]func(){}, onConnectHandlers...)
	onConnectMu.Unlock()

	for _, handler := range handlers {
		go handler()
	}
}

func (s *MQTTService) Publish(topic string, payload interface{}) error {
	// This facade is also called from inbound application handlers. A missing
	// PUBACK must not retain the ordered receiver forever and starve checkout.
	timeout := 10 * time.Second
	if s != nil {
		timeout = s.attemptTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return s.PublishContext(ctx, topic, payload)
}

func (s *MQTTService) PublishContext(ctx context.Context, topic string, payload interface{}) error {
	if ctx == nil {
		return classifyPublishError(fmt.Errorf("MQTT publish context is required"))
	}
	client := s.currentClient()
	if client == nil || !s.IsConnected() {
		return classifyPublishError(fmt.Errorf("MQTT client not connected: %w", mqtt.ErrNotConnected))
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return classifyPublishError(err)
	}
	wire, err := mqttprotocol.Decode(data)
	if err != nil {
		return classifyPublishError(err)
	}

	publishAt := time.Now()
	token := client.Publish(topic, publishQoS(topic), false, data)
	admittedAt := time.Now()
	waitErr := waitMQTTToken(ctx, token)
	if wire.Name == "order.create" || wire.Name == "payment.completed" || wire.Name == "order.failed" {
		observability.LogEvent("mqtt.payment_publish", map[string]any{
			"message_id": wire.ID, "name": wire.Name,
			"admission_ms": admittedAt.Sub(publishAt).Milliseconds(),
			"puback_ms":    time.Since(admittedAt).Milliseconds(), "success": waitErr == nil})
	}
	if err := waitErr; err != nil {
		return classifyPublishError(err)
	}
	metrics.ObserveMQTTOutbound()
	traceDB := database.DB
	if traceDB != nil {
		traceDB = traceDB.WithContext(ctx)
	}
	if err := mqtttrace.RecordMessage(traceDB, topic, models.DeviceTopicTraceDirectionOutbound, data); err != nil {
		observability.LogEvent("mqtt.trace_failed", map[string]any{"direction": "outbound", "topic": topic, "error": err.Error()})
	}
	return nil
}

func validateInboundMessageExpiry(data []byte, now time.Time) error {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("decode MQTT message envelope: %w", err)
	}
	if envelope == nil {
		return fmt.Errorf("MQTT message envelope must be a JSON object")
	}
	raw, exists := envelope["expires_at"]
	if !exists {
		return nil
	}
	var expiresAt int64
	if err := json.Unmarshal(raw, &expiresAt); err != nil || expiresAt <= 0 {
		return fmt.Errorf("MQTT message expires_at must be a positive Unix timestamp")
	}
	if expiresAt <= now.Unix() {
		return fmt.Errorf("MQTT message expired")
	}
	return nil
}

func classifyPublishError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	// Paho 1.5.1 emits this untyped error when it clears in-flight
	// publish tokens after losing the connection before PUBACK.
	retryable := retryableConnectionError(err) || err.Error() == "connection lost before Publish completed"
	return publishError{cause: err, retryableNetwork: retryable}
}

func waitMQTTToken(ctx context.Context, token mqtt.Token) error {
	if ctx == nil {
		return fmt.Errorf("MQTT token wait context is required")
	}
	if token == nil {
		return fmt.Errorf("MQTT publish returned no completion token")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-token.Done():
		return token.Error()
	}
}

func publishQoS(topic string) byte {
	parsed, ok := mqttprotocol.ParseDeviceTopic(strings.TrimSpace(topic))
	if ok && mqttprotocol.IsCommandSuffix(parsed.Suffix) {
		return 1
	}
	return 0
}

func (s *MQTTService) PublishToTrident(groupID, deviceName string, payload interface{}) error {
	topic := mqttprotocol.DeviceTridentCommandTopic(groupID, deviceName)
	if topic == "" {
		return fmt.Errorf("invalid MQTT group/device path")
	}
	return s.Publish(topic, payload)
}

func (s *MQTTService) Subscribe(topic string, handler func(string, []byte)) error {
	if s == nil {
		return fmt.Errorf("MQTT service unavailable")
	}
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return fmt.Errorf("MQTT topic is required")
	}
	if handler == nil {
		return fmt.Errorf("MQTT handler is required")
	}
	s.reconnectMu.Lock()
	s.mu.Lock()
	next := append([]mqttSubscription(nil), s.subscriptions...)
	s.mu.Unlock()
	replaced := false
	for i := range next {
		if next[i].topic == topic {
			next[i].handler = s.inboundHandler(handler, nil)
			replaced = true
			break
		}
	}
	if !replaced {
		next = append(next, mqttSubscription{topic: topic, qos: 1, handler: s.inboundHandler(handler, nil)})
	}
	err := s.replaceDesiredSubscriptions(next)
	s.reconnectMu.Unlock()
	s.finishSubscriptionUpdate(err)
	return err
}

// ReplaceSubscriptions retains the desired set even when applying it fails.
// Only removed topics are unsubscribed; readiness requires every new SUBACK.
func (s *MQTTService) ReplaceSubscriptions(topics []string, handler func(string, []byte)) error {
	return s.ReplaceFilteredSubscriptions(topics, nil, handler)
}

// ReplaceFilteredSubscriptions applies admission on a bounded inbound worker,
// before recording a trace or delivering the message to the consumer.
func (s *MQTTService) ReplaceFilteredSubscriptions(topics []string, accept func([]byte) bool, handler func(string, []byte)) error {
	if s == nil {
		return fmt.Errorf("MQTT service unavailable")
	}
	if handler == nil {
		return fmt.Errorf("MQTT handler is required")
	}
	seen := make(map[string]bool, len(topics))
	next := make([]mqttSubscription, 0, len(topics))
	for _, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic == "" {
			return fmt.Errorf("MQTT topic is required")
		}
		if !seen[topic] {
			next = append(next, mqttSubscription{topic: topic, qos: 1, handler: s.inboundHandler(handler, accept)})
			seen[topic] = true
		}
	}
	s.reconnectMu.Lock()
	err := s.replaceDesiredSubscriptions(next)
	s.reconnectMu.Unlock()
	s.finishSubscriptionUpdate(err)
	return err
}

func mqttMessageHandler(handler func(string, []byte)) mqtt.MessageHandler {
	return func(_ mqtt.Client, message mqtt.Message) {
		processMQTTInbound(message.Topic(), append([]byte(nil), message.Payload()...), handler)
	}
}

func processMQTTInbound(topic string, payload []byte, handler func(string, []byte)) {
	metrics.ObserveMQTTInbound()
	if err := validateInboundMessageExpiry(payload, time.Now()); err != nil {
		metrics.ObserveMQTTRejected()
		observability.LogEvent("mqtt.message_rejected", map[string]any{"topic": topic, "error": err.Error()})
		return
	}
	if err := mqtttrace.RecordMessage(database.DB, topic, models.DeviceTopicTraceDirectionInbound, payload); err != nil {
		observability.LogEvent("mqtt.trace_failed", map[string]any{"direction": "inbound", "topic": topic, "error": err.Error()})
	}
	handler(topic, payload)
}

func isTransientSubscribeError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not currently connected") ||
		strings.Contains(message, "not connected")
}
