package bsi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestBSIOrderReadOverHTTPS(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.PrintOrder{}))
	for _, tenant := range []string{"dealer-a", "dealer-b"} {
		require.NoError(t, db.Create(&models.Tenant{ID: tenant, Name: tenant, Slug: tenant}).Error)
	}
	for i, row := range []struct{ tenant, created string }{
		{"dealer-a", "2025-01-01T01:00:00+08:00"},
		{"dealer-a", "2025-01-01T23:00:00-02:00"},
		{"dealer-a", "2025-01-01T12:00:00Z"},
		{"dealer-b", "2025-01-01T12:00:00Z"},
		{"dealer-a", "2025-01-03T00:00:00Z"},
	} {
		when, err := time.Parse(time.RFC3339, row.created)
		require.NoError(t, err)
		order := models.PrintOrder{ID: string(rune('a' + i)), TenantID: row.tenant, CreatedAt: when}
		require.NoError(t, db.Create(&order).Error)
	}
	config := Config{TenantID: "dealer-a", GroupID: "site-a", Token: strings.Repeat("B", 43)}
	handler, err := Mount(config, db, http.NotFoundHandler())
	require.NoError(t, err)
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	call := func(method, path, token, rev, body string) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("BSI-Version", version)
		req.Header.Set("BSI-Revision", rev)
		req.Header.Set("X-Request-ID", "portal:1")
		req.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(req)
		require.NoError(t, err)
		defer response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			require.Equal(t, "portal:1", response.Header.Get("X-Request-ID"))
		}
		var jsonBody map[string]any
		payload, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(payload, &jsonBody))
		return response.StatusCode, jsonBody
	}
	status, health := call("GET", "/health", config.Token, "", "")
	require.Equal(t, 200, status)
	require.Equal(t, "ready", health["status"])
	status, descriptor := call("GET", "/api/v1/service/descriptor", config.Token, "", "")
	require.Equal(t, 200, status)
	require.Equal(t, "photo-booth-admin", descriptor["serviceId"])
	require.Equal(t, []any{"query"}, descriptor["capabilities"])

	queryBody := func(group, cursor string) string {
		body, err := json.Marshal(map[string]any{
			"queryId": queryID, "parameters": map[string]any{"groupIds": []string{group},
				"start": "2025-01-01T00:00:00Z", "end": "2025-01-03T00:00:00Z"},
			"page": map[string]any{"limit": 1, "cursor": cursor},
		})
		require.NoError(t, err)
		return string(body)
	}
	const path = "/api/v1/query"
	first := queryBody(config.GroupID, "")
	for _, tt := range []struct {
		key, rev, body string
		status         int
	}{
		{"invalid", revision, first, 401},
		{config.Token, "old", first, 412},
		{config.Token, revision, queryBody("site-b", ""), 403},
		{config.Token, revision, queryBody(config.GroupID, "tampered"), 410},
		{config.Token, revision, first + strings.Repeat(" ", maxPayloadBytes), 413},
		{config.Token, revision, first + "{}", 400},
	} {
		status, _ := call("POST", path, tt.key, tt.rev, tt.body)
		require.Equal(t, tt.status, status)
	}
	status, page1 := call("POST", path, config.Token, revision, first)
	require.Equal(t, 200, status)
	require.Equal(t, modelID, page1["model"])
	require.Equal(t, []any{map[string]any{"groupId": "site-a", "day": "2025-01-01", "orderCount": "1"}}, page1["rows"])
	meta1 := page1["meta"].(map[string]any)
	require.Equal(t, map[string]any{"groupIds": []any{"site-a"}, "tenantId": "dealer-a"}, meta1["scope"])
	cursor := page1["page"].(map[string]any)["nextCursor"].(string)
	status, _ = call("POST", path, config.Token, revision, strings.Replace(queryBody(config.GroupID, cursor), "2025-01-03", "2025-01-04", 1))
	require.Equal(t, 410, status)
	status, page2 := call("POST", path, config.Token, revision, queryBody(config.GroupID, cursor))
	require.Equal(t, 200, status)
	require.Equal(t, []any{map[string]any{"groupId": "site-a", "day": "2025-01-02", "orderCount": "1"}}, page2["rows"])
	require.Nil(t, page2["page"].(map[string]any)["nextCursor"])
	require.Equal(t, meta1["dataAsOf"], page2["meta"].(map[string]any)["dataAsOf"])
}
