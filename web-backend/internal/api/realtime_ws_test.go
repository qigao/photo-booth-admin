package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRealtimeOriginRequiresAnExactConfiguredOrigin(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "https://admin.example.com")

	require.True(t, realtimeOriginAllowed(realtimeOriginRequest("https://admin.example.com")))
	require.False(t, realtimeOriginAllowed(realtimeOriginRequest("https://evil.example.com")))
	require.False(t, realtimeOriginAllowed(realtimeOriginRequest("https://admin.example.com.attacker.test")))
	require.False(t, realtimeOriginAllowed(realtimeOriginRequest("https://admin.example.com/path")))
}

func TestRealtimeOriginDoesNotAllowArbitraryLoopbackPorts(t *testing.T) {
	t.Setenv("CORS_ALLOW_ORIGINS", "http://localhost:4173")
	require.True(t, realtimeOriginAllowed(realtimeOriginRequest("http://localhost:4173")))
	require.False(t, realtimeOriginAllowed(realtimeOriginRequest("http://localhost:5173")))
}

func TestRealtimeOriginAllowsRequestsWithoutBrowserOrigin(t *testing.T) {
	require.True(t, realtimeOriginAllowed(httptest.NewRequest("GET", "http://api.example.com/live", nil)))
}

func realtimeOriginRequest(origin string) *http.Request {
	request := httptest.NewRequest("GET", "http://api.example.com/live", nil)
	request.Header.Set("Origin", origin)
	return request
}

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
