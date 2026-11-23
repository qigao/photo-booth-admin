package messaging

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/stretchr/testify/require"
)

// A loopback MQTT peer exercises Paho's real tokens, SUBACK return codes and
// connection-lost callbacks without using deployment credentials or services.
type recoveryBroker struct {
	listener                 net.Listener
	mu                       sync.Mutex
	clients                  map[net.Conn]bool
	wg                       sync.WaitGroup
	connections              atomic.Int32
	subscribes               atomic.Int32
	deny                     atomic.Bool
	skipSuback               atomic.Bool
	skipUnsuback             atomic.Bool
	firstConnectionSkipsPing atomic.Bool
	authFailure              atomic.Bool
	unavailableUntil         atomic.Int32
	onSubscribeMessages      []*packets.PublishPacket
}

func newRecoveryBroker(t *testing.T) *recoveryBroker {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	b := &recoveryBroker{listener: l, clients: make(map[net.Conn]bool)}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			b.mu.Lock()
			b.clients[conn] = true
			b.mu.Unlock()
			b.wg.Add(1)
			go b.serve(conn, b.connections.Add(1))
		}
	}()
	t.Cleanup(func() { l.Close(); b.dropConnections(false); b.wg.Wait() })
	return b
}

func (b *recoveryBroker) url() string { return "tcp://" + b.listener.Addr().String() }

func (b *recoveryBroker) dropConnections(reset bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for conn := range b.clients {
		if reset {
			_ = conn.(*net.TCPConn).SetLinger(0)
		}
		conn.Close()
	}
}

func (b *recoveryBroker) serve(conn net.Conn, sequence int32) {
	defer b.wg.Done()
	defer func() { conn.Close(); b.mu.Lock(); delete(b.clients, conn); b.mu.Unlock() }()
	if _, err := packets.ReadPacket(conn); err != nil {
		return
	}
	code := byte(0)
	if b.authFailure.Load() {
		code = 5
	} else if sequence <= b.unavailableUntil.Load() {
		code = 3
	}
	if _, err := conn.Write([]byte{0x20, 2, 0, code}); err != nil || code != 0 {
		return
	}
	for {
		packet, err := packets.ReadPacket(conn)
		if err != nil {
			return
		}
		switch p := packet.(type) {
		case *packets.SubscribePacket:
			b.subscribes.Add(1)
			if b.skipSuback.Load() {
				continue
			}
			reply := packets.NewControlPacket(packets.Suback).(*packets.SubackPacket)
			reply.MessageID = p.MessageID
			for range p.Topics {
				result := byte(1)
				if b.deny.Load() {
					result = 0x80
				}
				reply.ReturnCodes = append(reply.ReturnCodes, result)
			}
			if reply.Write(conn) != nil {
				return
			}
			for _, message := range b.onSubscribeMessages {
				if message.Write(conn) != nil {
					return
				}
			}
		case *packets.PublishPacket:
			if p.Qos == 1 {
				reply := packets.NewControlPacket(packets.Puback).(*packets.PubackPacket)
				reply.MessageID = p.MessageID
				if reply.Write(conn) != nil {
					return
				}
			}
		case *packets.UnsubscribePacket:
			if b.skipUnsuback.Load() {
				continue
			}
			reply := packets.NewControlPacket(packets.Unsuback).(*packets.UnsubackPacket)
			reply.MessageID = p.MessageID
			if reply.Write(conn) != nil {
				return
			}
		case *packets.PingreqPacket:
			if sequence == 1 && b.firstConnectionSkipsPing.Load() {
				continue
			}
			if _, err := conn.Write([]byte{0xd0, 0}); err != nil {
				return
			}
		case *packets.DisconnectPacket:
			return
		}
	}
}

func recoveryTestService(t *testing.T, b *recoveryBroker) *MQTTService {
	t.Helper()
	t.Setenv("MQTT_BROKER", b.url())
	t.Setenv("MQTT_CLIENT_ID", "recovery-test")
	t.Setenv("MQTT_USER", "")
	t.Setenv("MQTT_PASSWORD", "")
	s := &MQTTService{operationTimeout: 150 * time.Millisecond, retryDelay: 20 * time.Millisecond}
	require.NoError(t, s.ReplaceSubscriptions([]string{"booth/service/+/camera/event"}, func(string, []byte) {}))
	t.Cleanup(s.Close)
	return s
}

func TestMQTTRecoversAfterRepeatedConnectionLoss(t *testing.T) {
	b := newRecoveryBroker(t)
	s := recoveryTestService(t, b)
	require.NoError(t, s.Reconnect())
	require.True(t, s.IsReady())
	for _, reset := range []bool{true, false, true} {
		before := b.connections.Load()
		subs := b.subscribes.Load()
		b.dropConnections(reset)
		require.Eventually(t, func() bool { return b.connections.Load() > before && b.subscribes.Load() > subs && s.IsReady() }, 2*time.Second, 5*time.Millisecond)
	}
}

func TestMQTTRecoversAfterRealPahoHeartbeatTimeout(t *testing.T) {
	b := newRecoveryBroker(t)
	b.firstConnectionSkipsPing.Store(true)
	s := recoveryTestService(t, b)
	opts := newMQTTClientOptions(s, b.url())
	opts.SetKeepAlive(time.Second)
	opts.SetPingTimeout(time.Second)
	client := mqtt.NewClient(opts)
	s.client = client
	token := client.Connect()
	require.True(t, token.WaitTimeout(time.Second))
	require.NoError(t, token.Error())
	require.True(t, s.setConnected(client, true))
	s.reconnectMu.Lock()
	err := s.reconcileSubscriptions(context.Background())
	s.reconnectMu.Unlock()
	require.NoError(t, err)
	require.Eventually(t, func() bool { return b.connections.Load() >= 2 && b.subscribes.Load() >= 2 && s.IsReady() }, 5*time.Second, 10*time.Millisecond)
}

func TestMQTTDeniedSubscriptionIsNotReadyAndDoesNotRetryBlindly(t *testing.T) {
	b := newRecoveryBroker(t)
	b.deny.Store(true)
	s := recoveryTestService(t, b)
	require.ErrorIs(t, s.Reconnect(), errMQTTSubscriptionRejected)
	require.True(t, s.IsConnected())
	require.False(t, s.IsReady())
	require.Equal(t, "subscription_failed", s.ReadinessStatus())
	time.Sleep(100 * time.Millisecond)
	require.EqualValues(t, 1, b.connections.Load())
	require.EqualValues(t, 1, b.subscribes.Load())
	b.deny.Store(false)
	require.NoError(t, s.ReplaceSubscriptions([]string{"booth/service/+/camera/event"}, func(string, []byte) {}))
	require.True(t, s.IsReady())
	require.Equal(t, "connected", s.ReadinessStatus())
}

func TestMQTTSubscriptionTimeoutDiscardsConnectionAndRecovers(t *testing.T) {
	b := newRecoveryBroker(t)
	b.skipSuback.Store(true)
	s := recoveryTestService(t, b)
	started := time.Now()
	require.ErrorIs(t, s.Reconnect(), context.DeadlineExceeded)
	require.Less(t, time.Since(started), time.Second)
	require.False(t, s.IsReady())
	b.skipSuback.Store(false)
	require.Eventually(t, func() bool { return b.connections.Load() >= 2 && s.IsReady() }, 2*time.Second, 5*time.Millisecond)
}

func TestMQTTUnsubscribeTimeoutRetainsNewDesiredSet(t *testing.T) {
	b := newRecoveryBroker(t)
	s := recoveryTestService(t, b)
	require.NoError(t, s.Reconnect())
	b.skipUnsuback.Store(true)
	require.ErrorIs(t, s.ReplaceSubscriptions([]string{"booth/service/+/trident/event"}, func(string, []byte) {}), context.DeadlineExceeded)
	require.False(t, s.IsReady())
	b.skipUnsuback.Store(false)
	require.Eventually(t, s.IsReady, 2*time.Second, 5*time.Millisecond)
	s.reconnectMu.Lock()
	applied := len(s.appliedTopics)
	newApplied := s.appliedTopics["booth/service/+/trident/event"]
	s.reconnectMu.Unlock()
	require.Equal(t, 1, applied)
	require.True(t, newApplied)
}

func TestMQTTServerUnavailableRetriesButAuthenticationDoesNot(t *testing.T) {
	for _, auth := range []bool{false, true} {
		t.Run(fmt.Sprint(auth), func(t *testing.T) {
			b := newRecoveryBroker(t)
			s := recoveryTestService(t, b)
			b.authFailure.Store(auth)
			b.unavailableUntil.Store(2) // Paho probes MQTT 3.1.1 and 3.1.
			err := s.Reconnect()
			if auth {
				require.ErrorIs(t, err, packets.ErrorRefusedNotAuthorised)
				connections := b.connections.Load()
				time.Sleep(100 * time.Millisecond)
				require.Equal(t, connections, b.connections.Load())
				require.False(t, s.IsReady())
			} else {
				require.ErrorIs(t, err, packets.ErrorRefusedServerUnavailable)
				require.Eventually(t, s.IsReady, 2*time.Second, 5*time.Millisecond)
			}
		})
	}
}

func TestMQTTCloseCancelsInFlightSubscriptionAndStopsRecovery(t *testing.T) {
	b := newRecoveryBroker(t)
	b.skipSuback.Store(true)
	s := recoveryTestService(t, b)
	s.operationTimeout = 10 * time.Second
	done := make(chan error, 1)
	go func() { done <- s.Reconnect() }()
	require.Eventually(t, func() bool { return b.subscribes.Load() > 0 }, time.Second, time.Millisecond)
	started := time.Now()
	s.Close()
	require.Less(t, time.Since(started), time.Second)
	require.ErrorIs(t, <-done, context.Canceled)
	connections := b.connections.Load()
	time.Sleep(100 * time.Millisecond)
	require.Equal(t, connections, b.connections.Load())
	require.False(t, s.IsReady())
}

func TestMQTTRecoveryClassifiesTransportAndPermanentFailures(t *testing.T) {
	for _, err := range []error{io.ErrUnexpectedEOF, packets.ErrorRefusedServerUnavailable,
		fmt.Errorf("%w: pingresp not received, disconnecting", errMQTTConnectionLost),
		&net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)},
	} {
		require.True(t, retryableConnectionError(err), err)
	}
	for _, err := range []error{context.Canceled, packets.ErrorRefusedNotAuthorised, errMQTTSubscriptionRejected,
		x509.UnknownAuthorityError{}, errors.Join(errMQTTConnectionLost, packets.ErrorProtocolViolation),
	} {
		require.False(t, retryableConnectionError(err), err)
	}
}
