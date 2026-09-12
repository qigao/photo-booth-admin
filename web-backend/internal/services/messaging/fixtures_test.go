package messaging

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSharedMQTTFixtureExpiredMessageIsRejected(t *testing.T) {
	_, currentFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	fixturePath := filepath.Join(filepath.Dir(currentFile), "..", "..", "..", "..", "docs", "architecture", "mqtt-fixtures.json")
	data, err := os.ReadFile(fixturePath)
	require.NoError(t, err)
	var fixture struct {
		Expired struct {
			Message json.RawMessage `json:"message"`
		} `json:"expired"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.ErrorContains(t, validateInboundMessageExpiry(fixture.Expired.Message, time.Unix(1800000000, 0)), "expired")
}
