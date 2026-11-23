package messaging

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/observability"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

var (
	errMQTTConnectionLost       = errors.New("MQTT transport connection lost")
	errMQTTSubscriptionRejected = errors.New("MQTT subscription rejected")
)

// IsReady includes the consumer's entire desired subscription set, unlike
// IsConnected, which deliberately describes only the transport.
func (s *MQTTService) IsReady() bool {
	return s != nil && s.connected.Load() && s.ready.Load()
}

func (s *MQTTService) ReadinessStatus() string {
	if s == nil {
		return "disconnected"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.connected.Load() {
		return "disconnected"
	}
	if s.ready.Load() {
		return "connected"
	}
	if s.subscriptionErr != nil {
		return "subscription_failed"
	}
	return "subscribing"
}

func (s *MQTTService) attemptTimeout() time.Duration {
	if s.operationTimeout > 0 {
		return s.operationTimeout
	}
	return 10 * time.Second
}

func (s *MQTTService) initialRetryDelay() time.Duration {
	if s.retryDelay > 0 {
		return s.retryDelay
	}
	return 5 * time.Second
}

func (s *MQTTService) ensureRecoveryWorker() context.Context {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if s.recoveryContext == nil {
		s.recoveryContext, s.recoveryCancel = context.WithCancel(context.Background())
		s.recoveryWake = make(chan struct{}, 1)
		s.recoveryDone = make(chan struct{})
		if s.closed.Load() {
			s.recoveryCancel()
		}
		go s.runRecovery(s.recoveryContext, s.recoveryWake, s.recoveryDone)
	}
	return s.recoveryContext
}

// Multiple faults coalesce into one wakeup. A late loss after a successful
// attempt remains queued for the next pass; there is no worker-exit race.
func (s *MQTTService) signalRecovery() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if s.closed.Load() || s.recoveryWake == nil {
		return
	}
	select {
	case s.recoveryWake <- struct{}{}:
	default:
	}
}

func (s *MQTTService) startNetworkReconnect(cause error) {
	if s == nil || s.closed.Load() || errors.Is(cause, context.Canceled) {
		return
	}
	if !retryableConnectionError(cause) {
		observability.LogEvent("mqtt.reconnect_stopped", map[string]any{"error": fmt.Sprint(cause)})
		return
	}
	s.ensureRecoveryWorker()
	s.signalRecovery()
}

func (s *MQTTService) runRecovery(ctx context.Context, wake <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	defer s.reconnecting.Store(false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		}
		s.reconnecting.Store(true)
		delay := s.initialRetryDelay()
		for !s.IsReady() {
			// Consume already coalesced requests; a new loss during this attempt
			// will remain queued if the attempt finishes ready.
			select {
			case <-wake:
			default:
			}
			err := s.recoverOnce(ctx, false)
			if ctx.Err() != nil {
				return
			}
			if err == nil && s.IsReady() {
				break
			}
			if err != nil && !retryableConnectionError(err) {
				observability.LogEvent("mqtt.reconnect_stopped", map[string]any{"error": err.Error()})
				break
			}
			if err != nil {
				observability.LogEvent("mqtt.reconnect_deferred", map[string]any{"error": err.Error(), "retry_ms": delay.Milliseconds()})
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if delay < 30*time.Second {
				delay *= 2
				if delay > 30*time.Second {
					delay = 30 * time.Second
				}
			}
		}
		s.reconnecting.Store(false)
	}
}

func (s *MQTTService) recoverOnce(parent context.Context, force bool) error {
	s.reconnectMu.Lock()
	defer s.reconnectMu.Unlock()
	if s.closed.Load() || parent.Err() != nil {
		return context.Canceled
	}
	if !force && s.IsReady() {
		return nil
	}
	if force || !s.IsConnected() {
		client := mqtt.NewClient(newMQTTClientOptions(s, configuredMQTTBroker()))
		s.mu.Lock()
		previous := s.client
		s.client = client
		s.ready.Store(false)
		s.connected.Store(false)
		s.subscriptionErr = nil
		s.mu.Unlock()
		metrics.SetMQTTConnected(false)
		s.appliedTopics = nil
		if previous != nil {
			previous.Disconnect(250)
		}
		ctx, cancel := context.WithTimeout(parent, s.attemptTimeout())
		err := waitMQTTToken(ctx, client.Connect())
		cancel()
		if err != nil {
			s.discardClient(client)
			return fmt.Errorf("MQTT connect failed: %w", err)
		}
		if !s.setConnected(client, true) {
			s.discardClient(client)
			return mqtt.ErrNotConnected
		}
		observability.LogEvent("mqtt.connected", map[string]any{"broker": normalizeMQTTBroker(configuredMQTTBroker())})
	}
	return s.reconcileSubscriptions(parent)
}

func (s *MQTTService) discardClient(client mqtt.Client) {
	s.mu.Lock()
	if s.client == client {
		s.client = nil
		s.ready.Store(false)
		s.connected.Store(false)
		metrics.SetMQTTConnected(false)
	}
	s.mu.Unlock()
	client.Disconnect(250)
}

// Close cancels the bounded connection/subscription wait, joins the recovery
// owner, and prevents callbacks from restarting it. It is safe to call twice.
func (s *MQTTService) Close() {
	if s == nil {
		return
	}
	s.closed.Store(true)
	s.stopInbound()
	s.recoveryMu.Lock()
	if s.recoveryCancel != nil {
		s.recoveryCancel()
	}
	done := s.recoveryDone
	s.recoveryMu.Unlock()
	if done != nil {
		<-done
	}
	s.reconnectMu.Lock()
	defer s.reconnectMu.Unlock()
	if client := s.currentClient(); client != nil {
		s.discardClient(client)
	}
}

// Authentication, certificate, protocol and ACL errors need operator action.
// Transport-loss callbacks are already known network failures; handshake
// errors are classified separately, without relying on net.Error.Temporary.
func retryableConnectionError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	for _, permanent := range []error{
		packets.ErrorRefusedNotAuthorised, packets.ErrorRefusedBadUsernameOrPassword,
		packets.ErrorRefusedBadProtocolVersion, packets.ErrorRefusedIDRejected,
		packets.ErrorProtocolViolation, errMQTTSubscriptionRejected,
	} {
		if errors.Is(err, permanent) {
			return false
		}
	}
	var verification *tls.CertificateVerificationError
	var authority x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	if errors.As(err, &verification) || errors.As(err, &authority) || errors.As(err, &invalid) || errors.As(err, &hostname) {
		return false
	}
	if errors.Is(err, errMQTTConnectionLost) || errors.Is(err, mqtt.ErrNotConnected) ||
		errors.Is(err, packets.ErrorNetworkError) || errors.Is(err, packets.ErrorRefusedServerUnavailable) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var operation *net.OpError
	var network net.Error
	return errors.As(err, &operation) || (errors.As(err, &network) && (network.Timeout() || network.Temporary()))
}
