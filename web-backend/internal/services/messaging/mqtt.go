package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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
	"github.com/eclipse/paho.mqtt.golang/packets"
)

type publishError struct {
	cause            error
	retryableNetwork bool
}

func (e publishError) Error() string          { return e.cause.Error() }
func (e publishError) Unwrap() error          { return e.cause }
func (e publishError) RetryableNetwork() bool { return e.retryableNetwork }

type MQTTService struct {
	client        mqtt.Client
	mu            sync.Mutex
	reconnectMu   sync.Mutex
	subscriptions []mqttSubscription
	connected     atomic.Bool
	reconnecting  atomic.Bool
}

const (
	defaultMQTTBroker     = "mqtts://mqtt.dev.my-photo.xyz:8883"
	defaultMQTTMessageTTL = 10 * time.Minute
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
	client := mqtt.NewClient(opts)
	service.client = client
	GlobalMQTT = service

	token := client.Connect()
	go func() {
		if token.Wait() && token.Error() != nil {
			observability.LogEvent("mqtt.connection_failed", map[string]any{"error": token.Error().Error()})
			service.startNetworkReconnect(token.Error())
		}
	}()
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
	s.reconnectMu.Lock()
	defer s.reconnectMu.Unlock()

	broker := configuredMQTTBroker()

	opts := newMQTTClientOptions(s, broker)
	nextClient := mqtt.NewClient(opts)

	s.mu.Lock()
	previousClient := s.client
	s.connected.Store(false)
	metrics.SetMQTTConnected(false)
	s.client = nextClient
	s.mu.Unlock()

	if previousClient != nil {
		previousClient.Disconnect(250)
	}

	token := nextClient.Connect()
	if !token.WaitTimeout(10 * time.Second) {
		return fmt.Errorf("MQTT reconnect timed out: %w", context.DeadlineExceeded)
	}
	if err := token.Error(); err != nil {
		return err
	}
	return nil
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

	opts.OnConnect = func(c mqtt.Client) {
		if !service.setConnected(c, true) {
			return
		}
		observability.LogEvent("mqtt.connected", map[string]any{"broker": broker})
		metrics.SetMQTTConnected(true)
		if err := service.resubscribeAll(); err != nil {
			observability.LogEvent("mqtt.resubscribe_failed", map[string]any{"error": err.Error()})
		}
		runOnConnectHandlers()
	}
	opts.OnConnectionLost = func(c mqtt.Client, err error) {
		if !service.setConnected(c, false) {
			return
		}
		observability.LogEvent("mqtt.connection_lost", map[string]any{"error": fmt.Sprint(err)})
		metrics.SetMQTTConnected(false)
		service.startNetworkReconnect(err)
	}
	return opts
}

func (s *MQTTService) startNetworkReconnect(cause error) {
	classified := classifyPublishError(cause)
	retryable, ok := classified.(interface{ RetryableNetwork() bool })
	if !ok || !retryable.RetryableNetwork() {
		observability.LogEvent("mqtt.reconnect_stopped", map[string]any{"error": fmt.Sprint(cause)})
		return
	}
	if !s.reconnecting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.reconnecting.Store(false)
		delay := 5 * time.Second
		for {
			if s.IsConnected() {
				return
			}
			if err := s.Reconnect(); err == nil {
				return
			} else {
				nextClassified := classifyPublishError(err)
				nextRetryable, nextOK := nextClassified.(interface{ RetryableNetwork() bool })
				if !nextOK || !nextRetryable.RetryableNetwork() {
					observability.LogEvent("mqtt.reconnect_stopped", map[string]any{"error": err.Error()})
					return
				}
				observability.LogEvent("mqtt.reconnect_deferred", map[string]any{"error": err.Error()})
			}
			time.Sleep(delay)
			if delay < 30*time.Second {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
	}()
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
	if s.client != client {
		return false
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
	return s.PublishContext(context.Background(), topic, payload)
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
	data, err = withDefaultMessageExpiry(data, time.Now())
	if err != nil {
		return classifyPublishError(err)
	}

	token := client.Publish(topic, publishQoS(topic), false, data)
	if err := waitMQTTToken(ctx, token); err != nil {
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

func withDefaultMessageExpiry(data []byte, now time.Time) ([]byte, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("decode MQTT message envelope: %w", err)
	}
	if envelope == nil {
		return nil, fmt.Errorf("MQTT message envelope must be a JSON object")
	}
	if _, exists := envelope["expires_at"]; exists {
		if err := validateInboundMessageExpiry(data, now); err != nil {
			return nil, fmt.Errorf("MQTT message cannot be published: %w", err)
		}
		return data, nil
	}
	expiresAt, err := json.Marshal(now.Add(defaultMQTTMessageTTL).Unix())
	if err != nil {
		return nil, fmt.Errorf("encode MQTT message expiry: %w", err)
	}
	envelope["expires_at"] = expiresAt
	encoded, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode MQTT message envelope: %w", err)
	}
	return encoded, nil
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
	retryable := errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, mqtt.ErrNotConnected) ||
		errors.Is(err, packets.ErrorNetworkError)
	if !retryable {
		var networkErr net.Error
		retryable = errors.As(err, &networkErr) && (networkErr.Timeout() || networkErr.Temporary())
	}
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
	if strings.TrimSpace(topic) == "" {
		return fmt.Errorf("MQTT topic is required")
	}
	if handler == nil {
		return fmt.Errorf("MQTT handler is required")
	}

	wrapped := mqttMessageHandler(handler)

	s.mu.Lock()
	s.subscriptions = append(s.subscriptions, mqttSubscription{
		topic:   topic,
		qos:     1,
		handler: wrapped,
	})
	s.mu.Unlock()

	if s.currentClient() == nil || !s.IsConnected() {
		return nil
	}
	if err := s.subscribeRaw(topic, 1, wrapped); err != nil {
		if isTransientSubscribeError(err) {
			observability.LogEvent("mqtt.subscribe_deferred", map[string]any{"topic": topic, "error": err.Error()})
			return nil
		}
		return err
	}
	return nil
}

// ReplaceSubscriptions atomically replaces the backend consumer's desired
// topic set. The next reconnect uses only this set, and a live client is
// reconciled immediately.
func (s *MQTTService) ReplaceSubscriptions(topics []string, handler func(string, []byte)) error {
	if s == nil {
		return fmt.Errorf("MQTT service unavailable")
	}
	if handler == nil {
		return fmt.Errorf("MQTT handler is required")
	}

	seen := make(map[string]struct{}, len(topics))
	next := make([]mqttSubscription, 0, len(topics))
	for _, topic := range topics {
		topic = strings.TrimSpace(topic)
		if topic == "" {
			return fmt.Errorf("MQTT topic is required")
		}
		if _, exists := seen[topic]; exists {
			continue
		}
		seen[topic] = struct{}{}
		next = append(next, mqttSubscription{topic: topic, qos: 1, handler: mqttMessageHandler(handler)})
	}

	s.mu.Lock()
	previous := append([]mqttSubscription(nil), s.subscriptions...)
	s.subscriptions = next
	client := s.client
	connected := s.connected.Load()
	s.mu.Unlock()
	if client == nil || !connected {
		return nil
	}

	previousTopics := make([]string, 0, len(previous))
	for _, subscription := range previous {
		previousTopics = append(previousTopics, subscription.topic)
	}
	if len(previousTopics) > 0 {
		token := client.Unsubscribe(previousTopics...)
		token.Wait()
		if err := token.Error(); err != nil {
			return fmt.Errorf("MQTT unsubscribe failed: %w", err)
		}
	}
	return s.resubscribeAll()
}

func mqttMessageHandler(handler func(string, []byte)) mqtt.MessageHandler {
	return func(_ mqtt.Client, message mqtt.Message) {
		payload := append([]byte(nil), message.Payload()...)
		metrics.ObserveMQTTInbound()
		if err := validateInboundMessageExpiry(payload, time.Now()); err != nil {
			metrics.ObserveMQTTRejected()
			observability.LogEvent("mqtt.message_rejected", map[string]any{"topic": message.Topic(), "error": err.Error()})
			return
		}
		if err := mqtttrace.RecordMessage(database.DB, message.Topic(), models.DeviceTopicTraceDirectionInbound, payload); err != nil {
			observability.LogEvent("mqtt.trace_failed", map[string]any{"direction": "inbound", "topic": message.Topic(), "error": err.Error()})
		}
		handler(message.Topic(), payload)
	}
}

func (s *MQTTService) resubscribeAll() error {
	s.mu.Lock()
	subscriptions := append([]mqttSubscription(nil), s.subscriptions...)
	s.mu.Unlock()

	var failures []string
	for _, subscription := range subscriptions {
		if err := s.subscribeRaw(subscription.topic, subscription.qos, subscription.handler); err != nil {
			observability.LogEvent("mqtt.resubscribe_failed", map[string]any{"topic": subscription.topic, "error": err.Error()})
			failures = append(failures, fmt.Sprintf("%s: %v", subscription.topic, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("MQTT resubscribe failed for %d topic(s): %s", len(failures), strings.Join(failures, "; "))
	}
	return nil
}

func (s *MQTTService) subscribeRaw(topic string, qos byte, handler mqtt.MessageHandler) error {
	client := s.currentClient()
	if client == nil || !s.IsConnected() {
		return fmt.Errorf("MQTT client not connected")
	}

	token := client.Subscribe(topic, qos, handler)
	token.Wait()
	return token.Error()
}

func isTransientSubscribeError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "not currently connected") ||
		strings.Contains(message, "not connected")
}
