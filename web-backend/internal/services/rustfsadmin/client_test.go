package rustfsadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSyncUsesNativeAPIAndExactMQTTCredential(t *testing.T) {
	var operations []string
	token := "flw_mqtt_v1_" + strings.Repeat("a", 43)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operations = append(operations, r.URL.Path)
		require.Contains(t, r.Header.Get("Authorization"), "/booth/s3/aws4_request")
		require.Contains(t, r.Header.Get("Authorization"), "Credential=backend-admin/")
		require.NotEmpty(t, r.Header.Get("X-Amz-Content-Sha256"))
		switch r.URL.Path {
		case adminPrefix + "add-canned-policy":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "photo-upload-client-a", r.URL.Query().Get("name"))
			data, _ := json.Marshal(body)
			require.Contains(t, string(data), "arn:aws:s3:::ord-*/client-a/*")
			require.NotContains(t, string(data), "s3:GetObject")
		case adminPrefix + "add-user":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "camera-a", r.URL.Query().Get("accessKey"))
			require.Equal(t, token, body["secretKey"])
			require.NotContains(t, body, "policy")
			require.Equal(t, "enabled", body["status"])
		case adminPrefix + "set-user-or-group-policy":
			var body any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Nil(t, body)
			require.Equal(t, "false", r.URL.Query().Get("isGroup"))
			require.Equal(t, "photo-upload-client-a", r.URL.Query().Get("policyName"))
			require.Equal(t, "camera-a", r.URL.Query().Get("userOrGroup"))
		default:
			t.Errorf("unexpected operation %s", r.URL.Path)
		}
	}))
	defer server.Close()
	client, err := New(Config{server.URL, "booth", "backend-admin", "backend-secret", time.Second})
	require.NoError(t, err)
	require.NoError(t, client.Sync(context.Background(), "camera-a", token, "client-a", true))
	require.Equal(t, []string{adminPrefix + "add-canned-policy", adminPrefix + "add-user", adminPrefix + "set-user-or-group-policy"}, operations)
}

func TestSyncReportsPolicyAttachmentFailure(t *testing.T) {
	var operations []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operations = append(operations, r.URL.Path)
		if r.URL.Path == adminPrefix+"set-user-or-group-policy" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("secret token backend-secret"))
		}
	}))
	defer server.Close()
	client, err := New(Config{server.URL, "booth", "backend-admin", "backend-secret", time.Second})
	require.NoError(t, err)
	err = client.Sync(context.Background(), "camera", "token", "client", true)
	require.EqualError(t, err, "RustFS set-user-or-group-policy: HTTP 403")
	require.Equal(t, []string{adminPrefix + "add-canned-policy", adminPrefix + "add-user", adminPrefix + "set-user-or-group-policy"}, operations)
}

func TestSyncStopsOnPolicyFailureWithoutLeakingResponse(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("secret token backend-secret"))
	}))
	defer server.Close()
	client, err := New(Config{server.URL, "booth", "backend-admin", "backend-secret", time.Second})
	require.NoError(t, err)
	err = client.Sync(context.Background(), "camera", "token", "client", true)
	require.EqualError(t, err, "RustFS add-canned-policy: HTTP 403")
	require.Equal(t, 1, calls)
	require.Error(t, client.Sync(context.Background(), "camera", "token", "*", true))
	require.Error(t, client.Delete(context.Background(), "backend-admin"))
	require.Equal(t, 1, calls)
}

func TestDisableDeleteAndCancellation(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasSuffix(r.URL.Path, "add-user") {
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, "disabled", body["status"])
		}
		if strings.HasSuffix(r.URL.Path, "remove-user") {
			require.Equal(t, http.MethodDelete, r.Method)
		}
	}))
	defer server.Close()
	client, err := New(Config{server.URL, "booth", "backend-admin", "backend-secret", time.Second})
	require.NoError(t, err)
	require.NoError(t, client.Sync(context.Background(), "camera", "token", "client", false))
	require.NoError(t, client.Delete(context.Background(), "camera"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.Error(t, client.Sync(ctx, "camera", "token", "client", true))
	require.Equal(t, 4, calls)
}

func TestEnvironmentRequiresCompleteConfiguration(t *testing.T) {
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "false")
	client, err := FromEnv("booth")
	require.NoError(t, err)
	require.Nil(t, client)
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "true")
	t.Setenv("RUSTFS_ADMIN_ENDPOINT", "")
	_, err = FromEnv("booth")
	require.Error(t, err)
}
