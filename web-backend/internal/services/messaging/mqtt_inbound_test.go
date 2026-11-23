package messaging

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/eclipse/paho.mqtt.golang/packets"
	"github.com/stretchr/testify/require"
)

func TestMQTTInboundSeparatesUploadAndCheckoutAndOwnsPayload(t *testing.T) {
	d := newMQTTInboundDispatcher(2)
	release := make(chan struct{})
	started := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }); d.close() })
	require.True(t, d.submit("booth/service/a/trident/event", []byte("upload"), func(string, []byte) { close(started); <-release }))
	<-started
	payload := []byte("owned")
	got := make(chan string, 3)
	require.True(t, d.submit("booth/service/a/trident/event", payload, func(_ string, data []byte) { got <- string(data) }))
	require.True(t, d.submit("booth/service/a/trident/event", nil, func(string, []byte) { got <- "next" }))
	payload[0] = 'X'
	require.True(t, d.submit("booth/service/a/camera/event", nil, func(string, []byte) { got <- "checkout" }))
	select {
	case value := <-got:
		require.Equal(t, "checkout", value)
	case <-time.After(time.Second):
		t.Fatal("upload blocked checkout")
	}
	once.Do(func() { close(release) })
	select {
	case value := <-got:
		require.Equal(t, "owned", value)
	case <-time.After(time.Second):
		t.Fatal("queued upload missing")
	}
	select {
	case value := <-got:
		require.Equal(t, "next", value)
	case <-time.After(time.Second):
		t.Fatal("FIFO successor missing")
	}
}

func TestMQTTInboundFullAndCloseDoNotExecuteUnacceptedJobs(t *testing.T) {
	d := newMQTTInboundDispatcher(1)
	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }); d.close() })
	require.True(t, d.submit("camera/event", nil, func(string, []byte) { close(started); <-release }))
	<-started
	called := make(chan struct{}, 2)
	handler := func(string, []byte) { called <- struct{}{} }
	require.True(t, d.submit("camera/event", nil, handler))
	require.False(t, d.submit("camera/event", nil, handler))
	require.False(t, d.submit("trident/event", make([]byte, mqttInboundMaxPayload+1), handler))
	closed := make(chan struct{})
	go func() { d.close(); close(closed) }()
	require.Eventually(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.closed }, time.Second, time.Millisecond)
	require.False(t, d.submit("camera/event", nil, handler))
	once.Do(func() { close(release) })
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("close did not join worker")
	}
	require.Empty(t, called)
}

func TestMQTTCheckoutOvertakesQueuedCameraTelemetry(t *testing.T) {
	d := newMQTTInboundDispatcher(2)
	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }); d.close() })
	require.True(t, d.submit("booth/service/a/camera/event", nil, func(string, []byte) { close(started); <-release }))
	<-started
	order := make(chan string, 3)
	require.True(t, d.submit("booth/service/a/camera/event", []byte(`{"kind":"telemetry","name":"ui.transition"}`), func(string, []byte) { order <- "telemetry1" }))
	require.True(t, d.submit("booth/service/a/camera/event", []byte(`{"kind":"telemetry","name":"ui.transition"}`), func(string, []byte) { order <- "telemetry2" }))
	// Admission remains available even with the normal camera queue full.
	require.True(t, d.submit("booth/service/a/camera/event", []byte(`{"kind":"command","name":"order.create","trace_id":"ord-test"}`), func(string, []byte) { order <- "checkout" }))
	once.Do(func() { close(release) })
	for _, expected := range []string{"checkout", "telemetry1", "telemetry2"} {
		select {
		case actual := <-order:
			require.Equal(t, expected, actual)
		case <-time.After(time.Second):
			t.Fatal("message not handled")
		}
	}
}

func TestMQTTInboundPahoProgressWhileUploadBlocks(t *testing.T) {
	b := newRecoveryBroker(t)
	for i, topic := range []string{"booth/service/a/trident/event", "booth/service/a/camera/event"} {
		p := packets.NewControlPacket(packets.Publish).(*packets.PublishPacket)
		p.TopicName, p.Payload, p.Qos, p.MessageID = topic, []byte(`{"version":3,"id":"probe","kind":"event","name":"test","time":1792066000,"data":{}}`), 1, uint16(i+1)
		b.onSubscribeMessages = append(b.onSubscribeMessages, p)
	}
	s := recoveryTestService(t, b)
	release, started := make(chan struct{}), make(chan struct{})
	var once sync.Once
	// Registered after service cleanup so the blocked handler is released first.
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	result := make(chan error, 1)
	require.NoError(t, s.ReplaceSubscriptions([]string{"booth/service/+/+/event"}, func(topic string, _ []byte) {
		if topic == "booth/service/a/trident/event" {
			close(started)
			<-release
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		result <- s.PublishContext(ctx, "booth/service/a/camera/command", mqttprotocol.Envelope{Version: 3, ID: "reply", Kind: "ack", ReplyTo: "probe", Time: 1792066000, Data: map[string]interface{}{}})
	}))
	require.NoError(t, s.Reconnect())
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("upload not delivered")
	}
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("checkout/PUBACK blocked by upload")
	}
}
