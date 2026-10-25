package messaging

import (
	"context"
	"fmt"

	"github.com/besscroft/picimpact/backend/internal/services/observability"
	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Caller holds reconnectMu, so a desired-set change cannot race an in-flight
// reconciliation. The connection-lost callback never acquires this lock.
func (s *MQTTService) replaceDesiredSubscriptions(next []mqttSubscription) error {
	if s.closed.Load() {
		return context.Canceled
	}
	s.mu.Lock()
	s.subscriptions = next
	s.desiredSet = true
	s.subscriptionErr = nil
	s.ready.Store(false)
	s.mu.Unlock()
	if !s.IsConnected() {
		return nil
	}
	s.recoveryMu.Lock()
	parent := s.recoveryContext
	s.recoveryMu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	return s.reconcileSubscriptions(parent)
}

func (s *MQTTService) finishSubscriptionUpdate(err error) {
	if err != nil {
		s.startNetworkReconnect(err)
	} else if !s.IsReady() {
		s.signalRecovery()
	}
}

// Caller holds reconnectMu. One deadline bounds the entire round, including
// UNSUBACK. On timeout the connection is discarded, containing late tokens.
func (s *MQTTService) reconcileSubscriptions(parent context.Context) (err error) {
	s.mu.Lock()
	client := s.client
	configured := s.desiredSet
	subscriptions := append([]mqttSubscription(nil), s.subscriptions...)
	s.ready.Store(false)
	s.mu.Unlock()
	if !configured {
		return fmt.Errorf("MQTT consumer subscriptions are not configured")
	}
	if client == nil || !s.IsConnected() {
		return mqtt.ErrNotConnected
	}
	defer func() {
		if err == nil {
			return
		}
		s.mu.Lock()
		if s.client == client {
			s.subscriptionErr = err
			s.ready.Store(false)
		}
		s.mu.Unlock()
		if retryableConnectionError(err) || parent.Err() != nil {
			s.discardClient(client)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, s.attemptTimeout())
	defer cancel()
	if s.appliedTopics == nil {
		s.appliedTopics = make(map[string]bool)
	}
	desired := make(map[string]bool, len(subscriptions))
	for _, subscription := range subscriptions {
		desired[subscription.topic] = true
	}
	var removed []string
	for topic := range s.appliedTopics {
		if !desired[topic] {
			removed = append(removed, topic)
		}
	}
	if len(removed) > 0 {
		if err := waitMQTTToken(ctx, client.Unsubscribe(removed...)); err != nil {
			return fmt.Errorf("MQTT unsubscribe failed: %w", err)
		}
		for _, topic := range removed {
			delete(s.appliedTopics, topic)
		}
	}
	for _, subscription := range subscriptions {
		token := client.Subscribe(subscription.topic, subscription.qos, subscription.handler)
		if err := waitMQTTToken(ctx, token); err != nil {
			if isTransientSubscribeError(err) {
				err = fmt.Errorf("%w: %v", mqtt.ErrNotConnected, err)
			}
			return fmt.Errorf("MQTT subscribe %s failed: %w", subscription.topic, err)
		}
		result, ok := token.(interface{ Result() map[string]byte })
		if !ok {
			return fmt.Errorf("%w: topic=%s missing SUBACK result", errMQTTSubscriptionRejected, subscription.topic)
		}
		code, exists := result.Result()[subscription.topic]
		if !exists || code > subscription.qos {
			return fmt.Errorf("%w: topic=%s code=0x%02x present=%t", errMQTTSubscriptionRejected, subscription.topic, code, exists)
		}
		s.appliedTopics[subscription.topic] = true
	}
	s.mu.Lock()
	valid := s.client == client && s.connected.Load() && client.IsConnectionOpen() && !s.closed.Load()
	if valid {
		s.subscriptionErr = nil
		s.ready.Store(true)
	}
	s.mu.Unlock()
	if !valid {
		return mqtt.ErrNotConnected
	}
	observability.LogEvent("mqtt.ready", map[string]any{"subscriptions": len(subscriptions)})
	runOnConnectHandlers()
	return nil
}
