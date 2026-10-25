package rustfsadmin

import (
	"context"
	"encoding/base64"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSettingsEncryptedAndUsedAtRuntime(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "false")
	settings := Settings{Enabled: true, Endpoint: "https://storage.example", AccessKey: "manager", SecretKey: "private-token", TimeoutSeconds: 10}
	require.NoError(t, SaveSettings(db, "domain", settings))
	var row models.SystemConfig
	require.NoError(t, db.Where("key = ?", settingsKey).First(&row).Error)
	require.NotContains(t, row.Value, "private-token")
	require.Contains(t, row.Value, "enc:v1:")
	loaded, err := LoadSettings(db)
	require.NoError(t, err)
	require.Equal(t, settings, loaded)
	client, err := FromSettings(db, "domain")
	require.NoError(t, err)
	require.NotNil(t, client)
	settings.SecretKey = ""
	require.NoError(t, SaveSettings(db, "domain", settings))
	loaded, err = LoadSettings(db)
	require.NoError(t, err)
	require.Equal(t, "private-token", loaded.SecretKey)
	settings.Endpoint = "https://another.example"
	require.Error(t, SaveSettings(db, "domain", settings))
	settings.Endpoint = loaded.Endpoint
	settings.Enabled = false
	require.NoError(t, SaveSettings(db, "domain", settings))
	client, err = FromSettings(db, "domain")
	require.NoError(t, err)
	require.Nil(t, client)
	require.NoError(t, db.Model(&models.SystemConfig{}).Where("key = ?", settingsKey).Update("value", "invalid").Error)
	_, err = LoadSettings(db)
	require.Error(t, err)
}
func TestConnectionCheckUsesReadOnlySignedAdminRequest(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "GET", r.Method)
		require.Equal(t, "/rustfs/admin/v3/info", r.URL.Path)
		require.Contains(t, r.Header.Get("Authorization"), "AWS4-HMAC-SHA256")
		w.WriteHeader(status)
	}))
	defer server.Close()
	client, err := (Settings{Endpoint: server.URL, AccessKey: "manager", SecretKey: "token", TimeoutSeconds: 10}).Client("domain")
	require.NoError(t, err)
	require.NoError(t, client.Check(context.Background()))
	status = http.StatusForbidden
	require.ErrorContains(t, client.Check(context.Background()), "HTTP 403")
}
