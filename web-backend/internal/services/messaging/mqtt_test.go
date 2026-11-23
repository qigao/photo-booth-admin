package messaging

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type timeoutNetworkError struct{}

func (timeoutNetworkError) Error() string   { return "network timeout" }
func (timeoutNetworkError) Timeout() bool   { return true }
func (timeoutNetworkError) Temporary() bool { return true }

var _ net.Error = timeoutNetworkError{}

type permanentNetworkError struct{}

func (permanentNetworkError) Error() string   { return "permanent network failure" }
func (permanentNetworkError) Timeout() bool   { return false }
func (permanentNetworkError) Temporary() bool { return false }

var _ net.Error = permanentNetworkError{}

type controlledMQTTToken struct {
	done chan struct{}
	err  error
}

func (t *controlledMQTTToken) Wait() bool {
	<-t.done
	return true
}

func (t *controlledMQTTToken) WaitTimeout(timeout time.Duration) bool {
	select {
	case <-t.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (t *controlledMQTTToken) Done() <-chan struct{} { return t.done }
func (t *controlledMQTTToken) Error() error          { return t.err }

type controlledMQTTClient struct {
	token mqtt.Token
}

type inboundMQTTMessage struct {
	topic   string
	payload []byte
}

func (m inboundMQTTMessage) Duplicate() bool   { return false }
func (m inboundMQTTMessage) Qos() byte         { return 1 }
func (m inboundMQTTMessage) Retained() bool    { return false }
func (m inboundMQTTMessage) Topic() string     { return m.topic }
func (m inboundMQTTMessage) MessageID() uint16 { return 1 }
func (m inboundMQTTMessage) Payload() []byte   { return m.payload }
func (m inboundMQTTMessage) Ack()              {}

func (c *controlledMQTTClient) IsConnected() bool      { return true }
func (c *controlledMQTTClient) IsConnectionOpen() bool { return true }
func (c *controlledMQTTClient) Connect() mqtt.Token    { return c.token }
func (c *controlledMQTTClient) Disconnect(uint)        {}
func (c *controlledMQTTClient) Publish(string, byte, bool, interface{}) mqtt.Token {
	return c.token
}
func (c *controlledMQTTClient) Subscribe(string, byte, mqtt.MessageHandler) mqtt.Token {
	return c.token
}
func (c *controlledMQTTClient) SubscribeMultiple(map[string]byte, mqtt.MessageHandler) mqtt.Token {
	return c.token
}
func (c *controlledMQTTClient) Unsubscribe(...string) mqtt.Token     { return c.token }
func (c *controlledMQTTClient) AddRoute(string, mqtt.MessageHandler) {}
func (c *controlledMQTTClient) OptionsReader() mqtt.ClientOptionsReader {
	return mqtt.ClientOptionsReader{}
}

func TestPublishQoSUsesAtLeastOnceForDeviceCommands(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	require.Equal(t, byte(1), publishQoS(mqttprotocol.DeviceCameraCommandTopic("great-wall", "device-a")))
	require.Equal(t, byte(1), publishQoS(mqttprotocol.DeviceTridentCommandTopic("great-wall", "device-a")))
	require.Equal(t, byte(0), publishQoS(mqttprotocol.ServiceCameraEventTopic("device-a")))
	require.Equal(t, byte(0), publishQoS("unrelated/topic"))
}

func TestWaitMQTTTokenReturnsWhenContextExpires(t *testing.T) {
	token := &controlledMQTTToken{done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()

	err := waitMQTTToken(ctx, token)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestWaitMQTTTokenReturnsCompletionResult(t *testing.T) {
	publishErr := errors.New("publish rejected")
	done := make(chan struct{})
	close(done)

	require.ErrorIs(t, waitMQTTToken(context.Background(), &controlledMQTTToken{
		done: done,
		err:  publishErr,
	}), publishErr)
	require.NoError(t, waitMQTTToken(context.Background(), &controlledMQTTToken{done: done}))
}

func TestClassifyPublishErrorRetriesOnlyKnownNetworkFailures(t *testing.T) {
	for _, err := range []error{
		mqtt.ErrNotConnected,
		packets.ErrorNetworkError,
		io.EOF,
		timeoutNetworkError{},
		context.DeadlineExceeded,
	} {
		classified := classifyPublishError(err)
		require.ErrorIs(t, classified, err)
		require.True(t, classified.(interface{ RetryableNetwork() bool }).RetryableNetwork())
	}
}

func TestClassifyPublishErrorDoesNotRetryTerminalFailures(t *testing.T) {
	for _, err := range []error{
		mqtt.ErrInvalidQos,
		packets.ErrorProtocolViolation,
		permanentNetworkError{},
		errors.New("not authorized"),
	} {
		classified := classifyPublishError(err)
		require.ErrorIs(t, classified, err)
		require.False(t, classified.(interface{ RetryableNetwork() bool }).RetryableNetwork())
	}
}

func TestClassifyPublishErrorPreservesCancellationAsControlFlow(t *testing.T) {
	require.ErrorIs(t, classifyPublishError(context.Canceled), context.Canceled)
	_, classified := classifyPublishError(context.Canceled).(interface{ RetryableNetwork() bool })
	require.False(t, classified)
}

func TestPublishContextClassifiesDisconnectedClientAsNetworkFailure(t *testing.T) {
	service := &MQTTService{}
	err := service.PublishContext(context.Background(), "topic", map[string]string{"kind": "command"})
	require.Error(t, err)
	require.True(t, err.(interface{ RetryableNetwork() bool }).RetryableNetwork())
}

func TestPublishBoundsMissingAcknowledgementWithoutCallerDeadline(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	token := &controlledMQTTToken{done: make(chan struct{})}
	service := &MQTTService{client: &controlledMQTTClient{token: token}, operationTimeout: 25 * time.Millisecond}
	service.connected.Store(true)
	started := time.Now()
	err := service.Publish(mqttprotocol.DeviceCameraCommandTopic("great-wall", "device-a"),
		mqttprotocol.Envelope{Version: 3, ID: "ack-1", Kind: "ack", ReplyTo: "event-1", Time: 1780000000, Data: map[string]interface{}{}})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(started), time.Second)
	require.True(t, err.(interface{ RetryableNetwork() bool }).RetryableNetwork())
	// The same service can publish a subsequent response after the timeout.
	close(token.done)
	require.NoError(t, service.Publish("booth/service/device-a/camera/event",
		mqttprotocol.Envelope{Version: 3, ID: "ack-2", Kind: "ack", ReplyTo: "event-2", Time: 1780000000, Data: map[string]interface{}{}}))
}

func TestValidateInboundMessageExpiryRejectsExpiredAndMalformedMessages(t *testing.T) {
	now := time.Unix(1_000, 0)
	require.ErrorContains(t, validateInboundMessageExpiry([]byte(`{"expires_at":999}`), now), "expired")
	require.ErrorContains(t, validateInboundMessageExpiry([]byte(`{"expires_at":"later"}`), now), "positive Unix timestamp")
	require.NoError(t, validateInboundMessageExpiry([]byte(`{"expires_at":1001}`), now))
	require.NoError(t, validateInboundMessageExpiry([]byte(`{"kind":"legacy"}`), now))
}

func TestMQTTMessageHandlerDoesNotPersistExpiredInboundTrace(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.MQTTPrincipal{}, &models.DeviceTopicTrace{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "client-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-a", Enabled: true,
	}).Error)
	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })

	called := false
	handler := mqttMessageHandler(func(string, []byte) { called = true })
	handler(nil, inboundMQTTMessage{
		topic:   "booth/service/client-a/camera/event",
		payload: []byte(`{"schema":"picimpact.device.v2","kind":"event","expires_at":1}`),
	})

	require.False(t, called)
	var traceCount int64
	require.NoError(t, db.Model(&models.DeviceTopicTrace{}).Count(&traceCount).Error)
	require.Zero(t, traceCount)
}

func TestPublishContextPropagatesContextToTraceDatabase(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	previousDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previousDB })

	type traceContextKey struct{}
	const traceContextValue = "trace-context"
	var observed interface{}
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(
		"test:observe_trace_context",
		func(tx *gorm.DB) { observed = tx.Statement.Context.Value(traceContextKey{}) },
	))

	done := make(chan struct{})
	close(done)
	service := &MQTTService{client: &controlledMQTTClient{
		token: &controlledMQTTToken{done: done},
	}}
	service.connected.Store(true)
	ctx := context.WithValue(context.Background(), traceContextKey{}, traceContextValue)
	t.Setenv("PICIMPACT_DOMAIN", "booth")

	require.NoError(t, service.PublishContext(ctx,
		mqttprotocol.DeviceCameraCommandTopic("great-wall", "device-a"),
		mqttprotocol.Envelope{Version: 3, ID: "ack-1", Kind: "ack", ReplyTo: "event-1", Time: 1780000000, Data: map[string]interface{}{}},
	))
	require.Equal(t, traceContextValue, observed)
}

func TestRunOnConnectHandlersInvokesRegisteredHandlers(t *testing.T) {
	onConnectMu.Lock()
	onConnectHandlers = nil
	onConnectMu.Unlock()
	t.Cleanup(func() {
		onConnectMu.Lock()
		onConnectHandlers = nil
		onConnectMu.Unlock()
	})

	called := make(chan struct{}, 1)
	RegisterOnConnectHandler(func() {
		called <- struct{}{}
	})

	runOnConnectHandlers()

	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("registered MQTT connect handler was not invoked")
	}
}

func TestNewMQTTClientOptionsDisablesLibraryBlindRetries(t *testing.T) {
	t.Setenv("MQTT_USER", "user-a")
	t.Setenv("MQTT_CLIENT_ID", "client-7f4c12")
	t.Setenv("MQTT_PASSWORD", "password-a")

	opts := newMQTTClientOptions(&MQTTService{}, "tcp://mqtt.example:1883")
	reader := mqtt.NewOptionsReader(opts)

	require.False(t, reader.AutoReconnect())
	require.False(t, reader.ConnectRetry())
	require.Equal(t, 5*time.Second, reader.ConnectRetryInterval())
	require.Equal(t, 5*time.Second, reader.ConnectTimeout())
	require.Equal(t, 30*time.Second, reader.MaxReconnectInterval())
	require.Equal(t, "user-a", reader.Username())
	require.Equal(t, "password-a", reader.Password())
	require.Len(t, reader.Servers(), 1)
	require.Equal(t, "tcp://mqtt.example:1883", reader.Servers()[0].String())
	require.Equal(t, "client-7f4c12", reader.ClientID())
}

func TestNetworkReconnectDoesNotStartForAuthenticationFailure(t *testing.T) {
	service := &MQTTService{}
	service.startNetworkReconnect(packets.ErrorRefusedNotAuthorised)
	require.False(t, service.reconnecting.Load())
}

func TestMQTTSBrokerUsesPahoTLSProtocol(t *testing.T) {
	opts := newMQTTClientOptions(&MQTTService{}, "mqtts://mqtt.dev.my-photo.xyz:8883")
	reader := mqtt.NewOptionsReader(opts)

	require.Len(t, reader.Servers(), 1)
	require.Equal(t, "ssl://mqtt.dev.my-photo.xyz:8883", reader.Servers()[0].String())
}

func TestGeneratedFlowieCredentialTokenIsUsedVerbatimForMQTTConnect(t *testing.T) {
	token := "flw_mqtt_v1_0123456789abcdefghijklmnopqrstuvwxyz_ABCDEF"
	t.Setenv("MQTT_PASSWORD", token)

	opts := newMQTTClientOptions(&MQTTService{}, "mqtts://mqtt.dev.my-photo.xyz:8883")
	reader := mqtt.NewOptionsReader(opts)
	require.Equal(t, token, reader.Password())
}

func TestMQTTServiceIsConnectedHandlesNilService(t *testing.T) {
	var service *MQTTService
	require.False(t, service.IsConnected())
	require.False(t, (&MQTTService{}).IsConnected())
}

func TestReplaceSubscriptionsUpdatesOfflineDesiredTopicSet(t *testing.T) {
	service := &MQTTService{}
	handler := func(string, []byte) {}

	require.NoError(t, service.ReplaceSubscriptions([]string{
		"booth/groups/great-wall/devices/+/heartbeat",
		"booth/groups/great-wall/devices/+/heartbeat",
		"booth/groups/bund/devices/+/event",
	}, handler))
	require.Equal(t, []string{
		"booth/groups/great-wall/devices/+/heartbeat",
		"booth/groups/bund/devices/+/event",
	}, subscriptionTopics(service.subscriptions))

	require.NoError(t, service.ReplaceSubscriptions([]string{"guangdong/shenzhen/+/payment"}, handler))
	require.Equal(t, []string{"guangdong/shenzhen/+/payment"}, subscriptionTopics(service.subscriptions))
}

func subscriptionTopics(subscriptions []mqttSubscription) []string {
	topics := make([]string, 0, len(subscriptions))
	for _, subscription := range subscriptions {
		topics = append(topics, subscription.topic)
	}
	return topics
}

func TestMQTTServiceConnectionStateFollowsCurrentClientCallbacks(t *testing.T) {
	service := &MQTTService{}
	opts := newMQTTClientOptions(service, "tcp://mqtt.example:1883")
	current := &controlledMQTTClient{}
	stale := &controlledMQTTClient{}
	service.client = current

	service.setConnected(stale, true)
	require.False(t, service.IsConnected())

	service.setConnected(current, true)
	require.True(t, service.IsConnected())

	opts.OnConnectionLost(stale, errors.New("stale connection lost"))
	require.True(t, service.IsConnected())

	// Closing suppresses recovery in this callback-identity unit test.
	service.closed.Store(true)
	opts.OnConnectionLost(current, errors.New("current connection lost"))
	require.False(t, service.IsConnected())
}

func TestInitMQTTExposesServiceBeforeBrokerConnects(t *testing.T) {
	previous := GlobalMQTT
	t.Cleanup(func() {
		GlobalMQTT.Close()
		GlobalMQTT = previous
	})
	t.Setenv("MQTT_BROKER", "tcp://256.256.256.256:1883")
	t.Setenv("MQTT_USER", "")
	t.Setenv("MQTT_PASSWORD", "")

	started := time.Now()
	require.NoError(t, InitMQTT())

	require.Less(t, time.Since(started), time.Second)
	require.NotNil(t, GlobalMQTT)
	require.NotNil(t, GlobalMQTT.currentClient())
}

func TestMQTTBrokerSettingsSelectAddressForNextStart(t *testing.T) {
	t.Setenv("MQTT_BROKER", "tcp://127.0.0.1:1883")
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	for _, invalid := range []string{
		"tcp://broker.example.test:1883", "mqtts://broker.example.test",
		"mqtts://user:secret@broker.example.test:8883", "mqtts://broker.example.test:8883?token=secret",
	} {
		require.ErrorIs(t, SaveMQTTBrokerEndpoint(db, invalid), ErrInvalidMQTTBroker)
	}
	require.NoError(t, SaveMQTTBrokerEndpoint(db, "mqtts://broker.example.test:8883"))
	configured, err := LoadMQTTBroker(db)
	require.NoError(t, err)
	require.Equal(t, "mqtts://broker.example.test:8883", configured)
	require.NoError(t, SaveMQTTBrokerEndpoint(db, "mqtt://127.0.0.1:1884"))
	require.NoError(t, SaveMQTTBrokerEndpoint(db, ""))
	configured, err = LoadMQTTBroker(db)
	require.NoError(t, err)
	require.Equal(t, "tcp://127.0.0.1:1883", configured)
	require.Equal(t, "mqtts://broker.example.test:8883", publicMQTTBrokerEndpoint("mqtts://user:secret@broker.example.test:8883?token=secret"))
}

func TestIsTransientSubscribeErrorMatchesPahoInitialConnectionRace(t *testing.T) {
	require.True(t, isTransientSubscribeError(errors.New("not currently connected and ResumeSubs not set")))
	require.True(t, isTransientSubscribeError(errors.New("MQTT client not connected")))
	require.False(t, isTransientSubscribeError(errors.New("not authorized")))
	require.False(t, isTransientSubscribeError(nil))
}
