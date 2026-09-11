package api

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRealtimeHubSendToUserIsolatesTenantAndUser(t *testing.T) {
	hub := &realtimeHub{clients: make(map[*realtimeClient]struct{})}
	target := &realtimeClient{
		hub: hub, send: make(chan []byte, 1), userID: "user-a", tenantID: "tenant-a",
	}
	otherUser := &realtimeClient{
		hub: hub, send: make(chan []byte, 1), userID: "user-b", tenantID: "tenant-a",
	}
	otherTenant := &realtimeClient{
		hub: hub, send: make(chan []byte, 1), userID: "user-a", tenantID: "tenant-b",
	}
	hub.clients[target] = struct{}{}
	hub.clients[otherUser] = struct{}{}
	hub.clients[otherTenant] = struct{}{}

	hub.sendToUser("tenant-a", "user-a", map[string]string{"type": "order_update"})

	var payload map[string]string
	require.NoError(t, json.Unmarshal(<-target.send, &payload))
	require.Equal(t, "order_update", payload["type"])
	require.Empty(t, otherUser.send)
	require.Empty(t, otherTenant.send)
}

func TestParseRealtimeDeviceTopicAcceptsCanonicalUplinkTopics(t *testing.T) {
	setupStationRuntimeTestDB(t)

	tests := []struct {
		name       string
		topic      string
		wantSuffix string
	}{
		{
			name:       "camera event",
			topic:      "booth/service/station-a/camera/event",
			wantSuffix: "camera/event",
		},
		{
			name:       "trident event",
			topic:      "booth/service/station-a/trident/event",
			wantSuffix: "trident/event",
		},
		{
			name:       "service camera event",
			topic:      "booth/service/station-a/camera/event",
			wantSuffix: "camera/event",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed, ok := parseRealtimeDeviceTopic(test.topic)
			require.True(t, ok)
			require.Equal(t, "tenant-a", parsed.TenantID)
			require.Equal(t, "station-a", parsed.DeviceID)
			require.Equal(t, test.wantSuffix, parsed.Suffix)
		})
	}
}
