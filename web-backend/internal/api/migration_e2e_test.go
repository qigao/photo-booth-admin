package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestMigratedAdminEndToEndFlow(t *testing.T) {
	setupStationRuntimeTestDB(t)
	t.Setenv("JWT_SECRET", "migration-e2e-secret")
	t.Setenv("PUBLIC_BASE_DOMAIN", "my-photo.xyz")
	t.Setenv("CORS_ALLOW_ORIGINS", "http://127.0.0.1:4173")

	passwordHash, err := bcrypt.GenerateFromPassword([]byte("e2e-password"), bcrypt.MinCost)
	require.NoError(t, err)
	passwordHashString := string(passwordHash)
	require.NoError(t, database.DB.Create(&models.User{
		ID: "e2e-admin", Email: "e2e@my-photo.xyz", PasswordHash: &passwordHashString,
		TenantID: "tenant-a", Role: "admin",
	}).Error)
	require.NoError(t, database.DB.Create(&models.Station{
		ID: "station-a", Name: "Station A", TenantID: "tenant-a", Status: "offline",
	}).Error)
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}))

	router := gin.New()
	router.POST("/api/v1/auth/login", Login)
	router.GET("/api/v1/auth/me", middleware.AuthMiddleware(), GetCurrentUser)
	router.GET("/api/v1/auth/analytics", middleware.AuthMiddleware(), GetAnalytics)
	router.POST("/api/v1/auth/logout", middleware.AuthMiddleware(), Logout)
	router.GET("/api/v1/ws", HandleRealtimeWebSocket)

	server := httptest.NewServer(router)
	defer server.Close()

	loginBody := bytes.NewBufferString(`{"username":"e2e","password":"e2e-password","operator_slug":"tenant-a"}`)
	loginRequest, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/auth/login", loginBody)
	require.NoError(t, err)
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse, err := http.DefaultClient.Do(loginRequest)
	require.NoError(t, err)
	defer loginResponse.Body.Close()
	require.Equal(t, http.StatusOK, loginResponse.StatusCode)
	var loginPayload struct {
		Token string         `json:"token"`
		User  map[string]any `json:"user"`
	}
	require.NoError(t, json.NewDecoder(loginResponse.Body).Decode(&loginPayload))
	require.NotEmpty(t, loginPayload.Token)
	require.Equal(t, "e2e", loginPayload.User["username"])

	requestWithToken := func(method, path string) *http.Request {
		request, requestErr := http.NewRequest(method, server.URL+path, nil)
		require.NoError(t, requestErr)
		request.Header.Set("Authorization", "Bearer "+loginPayload.Token)
		return request
	}

	meResponse, err := http.DefaultClient.Do(requestWithToken(http.MethodGet, "/api/v1/auth/me"))
	require.NoError(t, err)
	meBytes, err := io.ReadAll(meResponse.Body)
	require.NoError(t, err)
	meResponse.Body.Close()
	require.Equal(t, http.StatusOK, meResponse.StatusCode)
	var mePayload map[string]any
	require.NoError(t, json.Unmarshal(meBytes, &mePayload))
	require.Equal(t, "e2e", mePayload["username"])

	analyticsResponse, err := http.DefaultClient.Do(requestWithToken(http.MethodGet, "/api/v1/auth/analytics"))
	require.NoError(t, err)
	analyticsResponse.Body.Close()
	require.Equal(t, http.StatusOK, analyticsResponse.StatusCode)

	wsURL, err := url.Parse("ws" + server.URL[len("http"):] + "/api/v1/ws")
	require.NoError(t, err)
	wsURL.RawQuery = url.Values{"token": []string{loginPayload.Token}}.Encode()
	dialer := websocket.Dialer{}
	wsHeaders := http.Header{"Origin": []string{"http://127.0.0.1:4173"}}
	connection, _, err := dialer.Dial(wsURL.String(), wsHeaders)
	require.NoError(t, err)
	defer connection.Close()

	require.NoError(t, connection.WriteJSON(map[string]any{"id": "ping-1", "type": "ping"}))
	pong := readMigrationWebsocketMessage(t, connection)
	require.Equal(t, "pong", pong["type"])

	BroadcastDeviceRuntimeToRealtime(
		"booth/service/station-a/trident/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"station.status","status":"online"}`),
	)
	runtimeMessage := readMigrationWebsocketMessage(t, connection)
	require.Equal(t, "device.runtime", runtimeMessage["type"])
	runtimePayload, ok := runtimeMessage["payload"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "station-a", runtimePayload["device_id"])

	require.NoError(t, connection.WriteJSON(map[string]any{
		"id": "command-request-1", "type": "station.command",
		"payload": map[string]any{
			"station_id": "station-a", "tenant_id": "tenant-a", "type": "status_app",
			"payload": map[string]any{},
		},
	}))
	ackMessage := readMigrationWebsocketMessage(t, connection)
	require.Equal(t, "ack", ackMessage["type"])
	ackPayload, ok := ackMessage["payload"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "command-request-1", ackPayload["id"])
	require.Equal(t, true, ackPayload["ok"])

	var command models.DeviceCommandOutbox
	require.Eventually(t, func() bool {
		return database.DB.Where("device_id = ? AND kind = ?", "station-a", "status_app").First(&command).Error == nil
	}, time.Second, 10*time.Millisecond)

	resultEvent := map[string]any{
		"schema": "picimpact.device.v2", "kind": "event", "event_id": "result-event-1",
		"event_type": "device.command.applied", "message_id": "result-message-1",
		"operation_id": command.OperationID, "correlation_id": command.CorrelationID,
		"causation_id": command.MessageID, "aggregate_id": command.AggregateID,
		"generation": command.Generation, "aggregate_sequence": command.AggregateSequence,
		"data": map[string]any{"result": "success"},
	}
	resultBytes, err := json.Marshal(resultEvent)
	require.NoError(t, err)
	var publishedRecordACKs []publishedDeviceRecordACK
	stubDeviceRecordACKPublisher(t, &publishedRecordACKs, 0)
	require.NoError(t, processAndAckStationEvent("booth/service/station-a/trident/event", resultBytes))
	require.Len(t, publishedRecordACKs, 1)
	require.Equal(t, "result-event-1", publishedRecordACKs[0].payload.EventID)
	BroadcastDeviceRuntimeToRealtime("booth/service/station-a/trident/event", resultBytes)
	resultMessage := readMigrationWebsocketMessage(t, connection)
	require.Equal(t, "device.runtime", resultMessage["type"])

	var applied models.DeviceCommandOutbox
	require.NoError(t, database.DB.First(&applied, "message_id = ?", command.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxApplied, applied.Status)

	// A live socket must not keep the JWT's old admin authority after the
	// account is downgraded. The next realtime broadcast rechecks the account
	// and closes the connection before delivering another event.
	require.NoError(t, database.DB.Model(&models.User{}).Where("id = ?", "e2e-admin").Update("role", "user").Error)
	BroadcastDeviceRuntimeToRealtime(
		"booth/service/station-a/trident/event",
		[]byte(`{"schema":"picimpact.device.v2","kind":"event","event_type":"station.status","status":"online"}`),
	)
	require.NoError(t, connection.SetReadDeadline(time.Now().Add(time.Second)))
	_, _, readErr := connection.ReadMessage()
	require.Error(t, readErr)

	logoutResponse, err := http.DefaultClient.Do(requestWithToken(http.MethodPost, "/api/v1/auth/logout"))
	require.NoError(t, err)
	logoutResponse.Body.Close()
	require.Equal(t, http.StatusOK, logoutResponse.StatusCode)
}

func readMigrationWebsocketMessage(t *testing.T, connection *websocket.Conn) map[string]any {
	t.Helper()
	require.NoError(t, connection.SetReadDeadline(time.Now().Add(time.Second)))
	_, payload, err := connection.ReadMessage()
	require.NoError(t, err)
	var message map[string]any
	require.NoError(t, json.Unmarshal(payload, &message))
	return message
}
