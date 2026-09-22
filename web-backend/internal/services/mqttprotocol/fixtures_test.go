package mqttprotocol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

type sharedMQTTFixture struct {
	Valid struct {
		CameraEventTopic    string            `json:"camera_event_topic"`
		TridentEventTopic   string            `json:"trident_event_topic"`
		CameraCommandTopic  string            `json:"camera_command_topic"`
		TridentCommandTopic string            `json:"trident_command_topic"`
		CameraEvent         json.RawMessage   `json:"camera_event"`
		TridentEvent        json.RawMessage   `json:"trident_event"`
		StationCommand      json.RawMessage   `json:"station_command"`
		Envelopes           []json.RawMessage `json:"envelopes"`
	} `json:"valid"`
	InvalidEnvelopes []json.RawMessage `json:"invalid_envelopes"`
	Expired          struct {
		Message json.RawMessage `json:"message"`
	} `json:"expired"`
	InvalidTopics      []string `json:"invalid_topics"`
	ForeignDomainTopic string   `json:"foreign_domain_topic"`
	LegacyNodeTopics   struct {
		Event   string `json:"event"`
		Command string `json:"command"`
	} `json:"legacy_node_topics"`
}

func loadSharedMQTTFixture(t *testing.T) sharedMQTTFixture {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	fixturePath := filepath.Join(filepath.Dir(currentFile), "..", "..", "..", "..", "docs", "architecture", "mqtt-fixtures.json")
	data, err := os.ReadFile(fixturePath)
	require.NoError(t, err)
	var fixture sharedMQTTFixture
	require.NoError(t, json.Unmarshal(data, &fixture))
	return fixture
}

func TestSharedMQTTFixtureMatchesGoTopicAndEnvelopeContracts(t *testing.T) {
	fixture := loadSharedMQTTFixture(t)

	for _, topic := range []string{fixture.Valid.CameraEventTopic, fixture.Valid.TridentEventTopic} {
		parsed, ok := ParseServiceEventTopic(topic)
		require.True(t, ok, topic)
		require.Equal(t, "demo-domain", parsed.DomainID)
	}
	for _, topic := range []string{fixture.Valid.CameraCommandTopic, fixture.Valid.TridentCommandTopic} {
		parsed, ok := ParseDeviceTopic(topic)
		require.True(t, ok, topic)
		require.Equal(t, "demo-domain", parsed.DomainID)
	}

	for _, payload := range append([]json.RawMessage{
		fixture.Valid.CameraEvent, fixture.Valid.TridentEvent, fixture.Valid.StationCommand,
	}, fixture.Valid.Envelopes...) {
		envelope, err := Decode(payload)
		require.NoError(t, err, string(payload))
		require.Equal(t, Version, envelope.Version)
	}
	for _, payload := range fixture.InvalidEnvelopes {
		_, err := Decode(payload)
		require.Error(t, err, string(payload))
	}

	for _, topic := range fixture.InvalidTopics {
		_, deviceOK := ParseDeviceTopic(topic)
		_, serviceOK := ParseServiceEventTopic(topic)
		require.False(t, deviceOK || serviceOK, topic)
	}
	for _, topic := range []string{fixture.LegacyNodeTopics.Event, fixture.LegacyNodeTopics.Command} {
		require.NotEmpty(t, topic)
		_, deviceOK := ParseDeviceTopic(topic)
		_, serviceOK := ParseServiceEventTopic(topic)
		require.False(t, deviceOK || serviceOK, topic)
	}
	_, ok := ParseServiceEventTopic(fixture.ForeignDomainTopic)
	require.True(t, ok)
}
