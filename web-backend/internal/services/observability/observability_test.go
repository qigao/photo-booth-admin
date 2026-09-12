package observability

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFormatEventProducesStructuredJSONWithoutSecrets(t *testing.T) {
	line, err := FormatEvent("http.request", map[string]any{
		"method": "GET",
		"status": 200,
		"token":  "must-not-be-logged",
	})
	require.NoError(t, err)
	var record map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &record))
	require.Equal(t, "http.request", record["event"])
	require.Equal(t, "GET", record["method"])
	require.NotContains(t, line, "must-not-be-logged")
	require.NotEmpty(t, record["at"])
}
