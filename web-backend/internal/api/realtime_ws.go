package api

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	realtimeWriteWait  = 10 * time.Second
	realtimePongWait   = 60 * time.Second
	realtimePingPeriod = 45 * time.Second
	realtimeMaxPayload = 64 * 1024
)

type realtimeEnvelope struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type realtimeAckPayload struct {
	ID      string `json:"id,omitempty"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Code    string `json:"code,omitempty"`
	TraceID string `json:"trace_id,omitempty"`
}

type realtimeClient struct {
	hub      *realtimeHub
	conn     *websocket.Conn
	send     chan []byte
	userID   string
	role     string
	tenantID string
}

type realtimeHub struct {
	mu      sync.RWMutex
	clients map[*realtimeClient]struct{}
}

var defaultRealtimeHub = &realtimeHub{clients: map[*realtimeClient]struct{}{}}

var realtimeUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return realtimeOriginAllowed(r)
	},
}

func realtimeOriginAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	candidate, ok := normalizeRealtimeOrigin(origin)
	if !ok {
		return false
	}
	for _, allowed := range realtimeAllowedOrigins() {
		if candidate == allowed {
			return true
		}
	}
	return false
}

// realtimeAllowedOrigins intentionally mirrors the browser CORS deployment
// inputs, but compares complete origins. A base-domain suffix is not an
// authorization boundary: an unrelated subdomain must not open a socket.
func realtimeAllowedOrigins() []string {
	values := make([]string, 0, 12)
	seen := make(map[string]struct{})
	add := func(raw string) {
		if normalized, ok := normalizeRealtimeOrigin(raw); ok {
			if _, exists := seen[normalized]; !exists {
				seen[normalized] = struct{}{}
				values = append(values, normalized)
			}
		}
	}
	if explicit := strings.TrimSpace(os.Getenv("CORS_ALLOW_ORIGINS")); explicit != "" {
		for _, raw := range strings.FieldsFunc(explicit, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			add(raw)
		}
		return values
	}
	add(os.Getenv("WEBAUTHN_ORIGIN"))
	if parsed, err := url.Parse(strings.TrimSpace(os.Getenv("WEBAUTHN_ORIGIN"))); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
			alias := *parsed
			if host == parsed.Hostname() {
				continue
			}
			if parsed.Port() != "" {
				alias.Host = host + ":" + parsed.Port()
			} else {
				alias.Host = host
			}
			add(alias.String())
		}
	}
	for _, key := range []string{"NGINX_ADMIN_SERVER_NAME", "NGINX_API_SERVER_NAME", "NGINX_MSG_SERVER_NAME"} {
		for _, host := range strings.Fields(strings.TrimSpace(os.Getenv(key))) {
			add("http://" + host)
			add("https://" + host)
		}
	}
	if baseDomain := strings.TrimSpace(os.Getenv("PUBLIC_BASE_DOMAIN")); baseDomain != "" {
		baseDomain = strings.TrimPrefix(strings.TrimPrefix(baseDomain, "https://"), "http://")
		baseDomain = strings.TrimRight(baseDomain, "/")
		for _, host := range []string{baseDomain, "admin." + baseDomain, "api." + baseDomain, "msg." + baseDomain} {
			add("http://" + host)
			add("https://" + host)
		}
	}
	if len(values) == 0 {
		add("http://localhost:4173")
		add("http://127.0.0.1:4173")
	}
	return values
}

func normalizeRealtimeOrigin(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", false
	}
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	}
	return scheme + "://" + host, true
}

func (h *realtimeHub) add(client *realtimeClient) {
	h.mu.Lock()
	h.clients[client] = struct{}{}
	h.mu.Unlock()
}

func (h *realtimeHub) remove(client *realtimeClient) {
	h.mu.Lock()
	if _, ok := h.clients[client]; ok {
		delete(h.clients, client)
		close(client.send)
	}
	h.mu.Unlock()
}

func (h *realtimeHub) broadcastToTenant(tenantID string, message any) {
	data, err := json.Marshal(message)
	if err != nil {
		log.Printf("realtime ws marshal failed: %v", err)
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for client := range h.clients {
		if !client.authorizationFresh() {
			go h.remove(client)
			continue
		}
		if client.canReadTenant(tenantID) {
			select {
			case client.send <- data:
			default:
				go h.remove(client)
			}
		}
	}
}

func (h *realtimeHub) sendToUser(tenantID, userID string, message any) {
	tenantID = strings.TrimSpace(tenantID)
	userID = strings.TrimSpace(userID)
	if tenantID == "" || userID == "" {
		return
	}
	data, err := json.Marshal(message)
	if err != nil {
		log.Printf("realtime ws marshal failed: %v", err)
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for client := range h.clients {
		if client.userID != userID || !client.canReadTenant(tenantID) {
			continue
		}
		select {
		case client.send <- data:
		default:
			go h.remove(client)
		}
	}
}

func (c *realtimeClient) canReadTenant(tenantID string) bool {
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return false
	}
	if c.role == "super_admin" {
		return true
	}
	return c.tenantID == tenantID
}

func realtimeClaimsFromRequest(c *gin.Context) (*middleware.Claims, error) {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		cookie, err := c.Cookie(middleware.AuthCookieName)
		if err == nil {
			token = strings.TrimSpace(cookie)
		}
	}
	if token == "" {
		return nil, errors.New("authentication required")
	}
	return middleware.ParseToken(token)
}

func HandleRealtimeWebSocket(c *gin.Context) {
	claims, err := realtimeClaimsFromRequest(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
		return
	}
	if err := middleware.RefreshClaims(claims); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Session is no longer valid"})
		return
	}

	conn, err := realtimeUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("realtime ws upgrade failed: %v", err)
		return
	}

	client := &realtimeClient{
		hub:      defaultRealtimeHub,
		conn:     conn,
		send:     make(chan []byte, 64),
		userID:   claims.UserID,
		role:     claims.Role,
		tenantID: claims.TenantID,
	}
	defaultRealtimeHub.add(client)

	go client.writePump()
	client.readPump()
}

func BroadcastDeviceRuntimeToRealtime(topic string, payload []byte) {
	parsed, ok := parseDeviceRuntimeTopicForRealtime(topic)
	if !ok {
		return
	}

	var rawPayload any
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &rawPayload); err != nil {
			rawPayload = string(payload)
		}
	}

	defaultRealtimeHub.broadcastToTenant(parsed.TenantID, gin.H{
		"type": "device.runtime",
		"payload": gin.H{
			"tenant_id": parsed.TenantID,
			"device_id": parsed.DeviceID,
			"topic":     topic,
			"kind":      parsed.Suffix,
			"payload":   rawPayload,
			"seen_at":   time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
}

func broadcastOperationNotificationToRealtime(notification models.OperationNotification, alert models.OperationAlert) {
	deviceName := strings.TrimSpace(alert.DeviceName)
	if deviceName == "" {
		deviceName = strings.TrimSpace(alert.DeviceID)
	}
	message := deviceName + " 出现" + strings.TrimSpace(alert.Kind) + "告警"
	if reason := strings.TrimSpace(alert.Reason); reason != "" {
		message += "：" + reason
	}
	defaultRealtimeHub.broadcastToTenant(notification.TenantID, gin.H{
		"id":               "operation.notification:" + notification.ID,
		"type":             "operation.notification",
		"operatorId":       notification.TenantID,
		"deviceId":         alert.DeviceID,
		"locationId":       notification.LocationID,
		"alertId":          notification.AlertID,
		"notificationKind": notification.Kind,
		"category":         "operations",
		"eventType":        alert.Kind,
		"status":           alert.Status,
		"message":          message,
		"at":               notification.CreatedAt.UnixMilli(),
	})
}

func parseDeviceRuntimeTopicForRealtime(topic string) (struct {
	TenantID string
	DeviceID string
	Suffix   string
}, bool) {
	parsed, ok := parseRealtimeDeviceTopic(topic)
	return parsed, ok
}

func parseRealtimeDeviceTopic(topic string) (struct {
	TenantID string
	DeviceID string
	Suffix   string
}, bool) {
	if parsed, ok := mqttprotocol.ParseServiceEventTopic(topic); ok {
		owner, err := resourcescope.ResolveDeviceByClientID(database.DB, parsed.ClientID)
		if err != nil {
			return struct {
				TenantID string
				DeviceID string
				Suffix   string
			}{}, false
		}
		return struct {
			TenantID string
			DeviceID string
			Suffix   string
		}{TenantID: owner.TenantID, DeviceID: owner.OwnerID, Suffix: parsed.Suffix}, true
	}
	return struct {
		TenantID string
		DeviceID string
		Suffix   string
	}{}, false
}

func (c *realtimeClient) readPump() {
	defer func() {
		c.hub.remove(c)
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(realtimeMaxPayload)
	_ = c.conn.SetReadDeadline(time.Now().Add(realtimePongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(realtimePongWait))
	})

	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		if !c.authorizationFresh() {
			return
		}
		c.handleMessage(data)
	}
}

func (c *realtimeClient) writePump() {
	ticker := time.NewTicker(realtimePingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case message, ok := <-c.send:
			if !c.authorizationFresh() {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}
		case <-ticker.C:
			if !c.authorizationFresh() {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(realtimeWriteWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *realtimeClient) authorizationFresh() bool {
	claims := &middleware.Claims{UserID: c.userID, TenantID: c.tenantID, Role: c.role}
	if err := middleware.RefreshClaims(claims); err != nil {
		return false
	}
	return claims.TenantID == c.tenantID && claims.Role == c.role
}

func (c *realtimeClient) handleMessage(data []byte) {
	var envelope realtimeEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		c.sendAck("", false, "invalid_json", "Invalid websocket message")
		return
	}

	switch envelope.Type {
	case "ping":
		c.sendEvent("pong", gin.H{"time": time.Now().UTC().Format(time.RFC3339Nano)})
	case "station.command":
		c.handleStationCommand(envelope)
	case "station.command.broadcast":
		c.handleStationCommandBroadcast(envelope)
	default:
		c.sendAck(envelope.ID, false, "unsupported_type", "Unsupported websocket message type")
	}
}

func (c *realtimeClient) handleStationCommand(envelope realtimeEnvelope) {
	var input struct {
		StationID string                 `json:"station_id"`
		TenantID  string                 `json:"tenant_id"`
		Type      string                 `json:"type"`
		Payload   map[string]interface{} `json:"payload"`
	}
	if err := json.Unmarshal(envelope.Payload, &input); err != nil {
		c.sendAck(envelope.ID, false, "invalid_payload", "Invalid station command payload")
		return
	}

	station, _, err := dispatchStationCommandForActor(stationCommandActor{
		UserID:   c.userID,
		Role:     c.role,
		TenantID: c.tenantID,
	}, input.StationID, stationCommandInput{
		TenantID: input.TenantID,
		Type:     input.Type,
		Payload:  input.Payload,
	})
	if err != nil {
		code := "dispatch_failed"
		message := "Failed to dispatch station command"
		if dispatchErr, ok := err.(*stationCommandDispatchError); ok {
			message = dispatchErr.Message
		}
		c.sendAck(envelope.ID, false, code, message)
		return
	}

	LogSecurityEventFromValues(c.userID, "", station.TenantID, "station_command", "success", "station_id="+station.ID+" type="+input.Type)
	c.sendAck(envelope.ID, true, "", "")
}

func (c *realtimeClient) handleStationCommandBroadcast(envelope realtimeEnvelope) {
	var input struct {
		TenantID string                 `json:"tenant_id"`
		Type     string                 `json:"type"`
		Payload  map[string]interface{} `json:"payload"`
	}
	if err := json.Unmarshal(envelope.Payload, &input); err != nil {
		c.sendAck(envelope.ID, false, "invalid_payload", "Invalid station command payload")
		return
	}

	tenantID, _, err := dispatchBroadcastStationCommandForActor(stationCommandActor{
		UserID:   c.userID,
		Role:     c.role,
		TenantID: c.tenantID,
	}, stationCommandInput{
		TenantID: input.TenantID,
		Type:     input.Type,
		Payload:  input.Payload,
	})
	if err != nil {
		message := "Failed to dispatch broadcast command"
		if dispatchErr, ok := err.(*stationCommandDispatchError); ok {
			message = dispatchErr.Message
		}
		LogSecurityEventFromValues(c.userID, "", tenantID, "station_broadcast_command", "failed", "type="+input.Type+" error="+err.Error())
		c.sendAck(envelope.ID, false, "dispatch_failed", message)
		return
	}

	LogSecurityEventFromValues(c.userID, "", tenantID, "station_broadcast_command", "success", "type="+input.Type)
	c.sendAck(envelope.ID, true, "", "")
}

func (c *realtimeClient) sendAck(id string, ok bool, code, message string) {
	c.sendEvent("ack", realtimeAckPayload{
		ID:    id,
		OK:    ok,
		Error: message,
		Code:  code,
	})
}

func (c *realtimeClient) sendEvent(eventType string, payload any) {
	data, err := json.Marshal(gin.H{
		"type":    eventType,
		"payload": payload,
	})
	if err != nil {
		return
	}
	select {
	case c.send <- data:
	default:
		go c.hub.remove(c)
	}
}

func LogSecurityEventFromValues(userID, email, tenantID, action, status, details string) {
	if database.DB == nil {
		return
	}
	database.DB.Create(&models.AuditLog{
		UserID:    userID,
		UserEmail: email,
		TenantID:  tenantID,
		Action:    action,
		Status:    status,
		Metadata:  details,
	})
}
