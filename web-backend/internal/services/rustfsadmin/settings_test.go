package rustfsadmin

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionCheckUsesReadOnlySignedAdminRequest(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "GET", r.Method)
		require.Equal(t, "/rustfs/admin/v3/info", r.URL.Path)
		require.Contains(t, r.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
		w.WriteHeader(int(status.Load()))
	}))
	defer server.Close()
	client, err := New(Config{Endpoint: server.URL, Region: "domain", AccessKey: "manager", SecretKey: "token", Timeout: 10 * time.Second})
	require.NoError(t, err)
	require.NoError(t, client.Check(context.Background()))
	status.Store(http.StatusForbidden)
	require.ErrorContains(t, client.Check(context.Background()), "HTTP 403")
}
