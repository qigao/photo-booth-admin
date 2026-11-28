package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestStationMaintenanceRoundTrip(t *testing.T) {
	setupStationRuntimeTestDB(t)
	require.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}, &models.DeviceRecord{}))
	clientID := strings.TrimSpace(os.Getenv("RETRO_MAINTENANCE_TEST_CLIENT"))
	if clientID == "" {
		clientID = "station-a"
	}
	require.NoError(t, database.DB.Model(&models.MQTTPrincipal{}).Where("id = ?", "station-a").Update("id", clientID).Error)
	require.NoError(t, database.DB.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Test booth",
		Config: []byte(`{"retro_maintenance":{"os.status":[],"app.restart":["fixture"]},"retro_maintenance_users":["field-a"]}`)}).Error)
	require.NoError(t, database.DB.Create(&models.User{ID: "field-a", Email: "field-a@example.test", TenantID: "tenant-a", Role: "operations"}).Error)
	const path = "/stations/station-a/maintenance"
	withActor := func(tenant, user, role string, field bool) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("tenant_id", tenant)
			c.Set("user_id", user)
			c.Set("user_role", role)
			c.Set("principal_role", role)
			c.Set(fieldQRContextKey, field)
		}
	}
	router := gin.New()
	handler := NewMediaPackageHandler(nil)
	for _, actor := range []struct {
		prefix, tenant, user, role string
		field                      bool
	}{
		{"/web", "tenant-a", "admin-a", "admin", false}, {"/field", "tenant-a", "field-a", "operations", true},
		{"/foreign", "tenant-b", "foreign", "operations", true}, {"/ungranted", "tenant-a", "field-other", "operations", true},
	} {
		group := router.Group(actor.prefix, withActor(actor.tenant, actor.user, actor.role, actor.field))
		group.POST("/stations/:id/maintenance", handler.SendStationMaintenance)
		group.GET("/stations/:id/maintenance", GetStationMaintenance)
		group.GET("/stations/:id/maintenance/history", GetStationMaintenanceHistory)
	}
	call := func(method, route, body string, status int) map[string]interface{} {
		t.Helper()
		req := httptest.NewRequest(method, route, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		require.Equal(t, status, response.Code, response.Body.String())
		var payload map[string]interface{}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
		return payload
	}
	call(http.MethodGet, "/foreign"+path, "", http.StatusNotFound)
	call(http.MethodGet, "/ungranted"+path, "", http.StatusForbidden)
	call(http.MethodPost, "/field"+path, `{"type":"os.status","request_key":"wrong-qr"}`, http.StatusForbidden)
	call(http.MethodPost, "/web"+path, `{"type":"printer.restart","request_key":"unknown"}`, http.StatusConflict)
	request := `{"type":"os.status","request_key":"test-web"}`
	first := call(http.MethodPost, "/web"+path, request, http.StatusAccepted)
	duplicate := call(http.MethodPost, "/web"+path, request, http.StatusAccepted)
	require.Equal(t, first["operation_id"], duplicate["operation_id"])
	call(http.MethodPost, "/web"+path, `{"type":"os.status","target":"different input","request_key":"test-web"}`, http.StatusConflict)
	fieldInput := maintenanceInput{Type: "app.restart", Target: "fixture", RequestKey: "test-miniapp", QR: deviceQR("tenant-a", "station-a")}
	brokerURL := os.Getenv("RETRO_MAINTENANCE_TEST_BROKER")
	fixturePID, _ := strconv.Atoi(os.Getenv("RETRO_MAINTENANCE_TEST_FIXTURE_PID"))
	if brokerURL != "" && fixturePID == 0 {
		fieldInput.Type, fieldInput.Target = "os.status", ""
	}
	fieldRequest, err := json.Marshal(fieldInput)
	require.NoError(t, err)
	second := call(http.MethodPost, "/field"+path, string(fieldRequest), http.StatusAccepted)
	var persisted int64
	require.NoError(t, database.DB.Model(&models.AuditLog{}).Where("action = ?", "station.maintenance").Count(&persisted).Error)
	require.EqualValues(t, 2, persisted)
	var commands []mqttprotocol.Envelope
	acks := make(map[string]bool)
	eventTopic := mqttprotocol.ServiceTridentEventTopic(clientID)
	var broker mqtt.Client
	arrived := make(chan []byte, 20)
	if brokerURL != "" {
		require.NotEmpty(t, os.Getenv("RETRO_MAINTENANCE_TEST_CLIENT"), "use an isolated Trident client ID")
		broker = mqtt.NewClient(mqtt.NewClientOptions().AddBroker(brokerURL).SetClientID("retro-tests-" + uuid.NewString()).SetConnectTimeout(3 * time.Second))
		connected := broker.Connect()
		require.True(t, connected.WaitTimeout(5*time.Second))
		require.NoError(t, connected.Error())
		t.Cleanup(func() { broker.Disconnect(200) })
		subscribed := broker.Subscribe(eventTopic, 1, func(_ mqtt.Client, msg mqtt.Message) {
			select {
			case arrived <- append([]byte(nil), msg.Payload()...):
			default:
			}
		})
		require.True(t, subscribed.WaitTimeout(5*time.Second))
		require.NoError(t, subscribed.Error())
	}
	publish := func(topic string, payload []byte) error {
		if broker == nil {
			return nil
		}
		published := broker.Publish(topic, 1, false, payload)
		if !published.WaitTimeout(5 * time.Second) {
			return context.DeadlineExceeded
		}
		return published.Error()
	}
	require.NoError(t, deviceoutbox.Configure(database.DB, func(_ context.Context, topic string, payload []byte) error {
		command, err := mqttprotocol.Decode(payload)
		if err != nil {
			return err
		}
		require.Equal(t, mqttprotocol.DeviceTridentCommandTopic("great-wall", clientID), topic)
		require.Contains(t, []string{"os.status", fieldInput.Type}, command.Name)
		commands = append(commands, command)
		return publish(topic, payload)
	}, deviceoutbox.Options{AuthorizeMaintenance: AuthorizeStationMaintenance}))
	previousACK := publishDeviceRecordACK
	t.Cleanup(func() { publishDeviceRecordACK = previousACK })
	publishDeviceRecordACK = func(topic string, value interface{}) error {
		ack := value.(mqttprotocol.Envelope)
		acks[ack.ReplyTo] = true
		payload, err := mqttprotocol.Encode(ack)
		if err != nil {
			return err
		}
		return publish(topic, payload)
	}
	require.NoError(t, deviceoutbox.FlushPending(context.Background(), 10))
	require.Len(t, commands, 2)
	if broker == nil {
		for _, command := range commands {
			accepted := mqttprotocol.Envelope{Version: 3, ID: command.ID + ":accepted", Name: command.Name, Kind: "result", ReplyTo: command.ID, Time: time.Now().Unix(),
				Data: map[string]interface{}{"status": "accepted"}}
			wire, err := mqttprotocol.Encode(accepted)
			require.NoError(t, err)
			require.NoError(t, processAndAckStationEvent(eventTopic, wire))
			require.True(t, acks[accepted.ID])
			result := accepted
			result.ID = command.ID + ":result"
			result.Data = map[string]interface{}{"status": "succeeded", "boot_id": "test-boot"}
			wire, err = mqttprotocol.Encode(result)
			require.NoError(t, err)
			require.NoError(t, processAndAckStationEvent(eventTopic, wire))
			require.NoError(t, processAndAckStationEvent(eventTopic, wire))
		}
	} else {
		seen := make(map[string]bool)
		var firstHeartbeat, nextHeartbeat int64
		expected := make(map[string]string)
		for _, command := range commands {
			expected[command.ID] = command.Name
		}
		deadline := time.After(15 * time.Second)
		for len(seen) < len(commands) || nextHeartbeat <= firstHeartbeat {
			select {
			case payload := <-arrived:
				envelope, err := mqttprotocol.Decode(payload)
				require.NoError(t, err)
				require.NoError(t, processAndAckStationEvent(eventTopic, payload))
				if envelope.Kind == "telemetry" && envelope.Name == "device.heartbeat" {
					if firstHeartbeat == 0 {
						firstHeartbeat = envelope.Time
					}
					nextHeartbeat = max(nextHeartbeat, envelope.Time)
				}
				if envelope.Kind == "result" && expected[envelope.ReplyTo] == envelope.Name && envelope.Data["status"] != "accepted" {
					require.Equal(t, "succeeded", envelope.Data["status"])
					if envelope.Name == "app.restart" {
						pid, err := strconv.Atoi(detailString(envelope.Data, "pid"))
						require.NoError(t, err)
						require.Positive(t, pid)
						require.NotEqual(t, fixturePID, pid)
					} else {
						require.NotEmpty(t, envelope.Data["boot_id"])
					}
					seen[envelope.ReplyTo] = true
				}
			case <-deadline:
				t.Fatalf("received %d of %d live Trident results; heartbeat observations %d–%d", len(seen), len(commands), firstHeartbeat, nextHeartbeat)
			}
		}
		history := call(http.MethodGet, "/field"+path+"/history?range=1h", "", http.StatusOK)
		webHistory := call(http.MethodGet, "/web"+path+"/history?range=1h", "", http.StatusOK)
		if history["to"] == webHistory["to"] {
			require.Equal(t, history["summary"], webHistory["summary"])
		}
		require.Greater(t, history["summary"].(map[string]interface{})["online_seconds"].(float64), 0.0)
		require.Greater(t, webHistory["summary"].(map[string]interface{})["online_seconds"].(float64), 0.0)
	}
	snapshot := call(http.MethodGet, "/field"+path, "", http.StatusOK)
	require.Equal(t, snapshot["operations"], call(http.MethodGet, "/web"+path, "", http.StatusOK)["operations"])
	require.Len(t, snapshot["operations"], 2)
	for _, value := range snapshot["operations"].([]interface{}) {
		operation := value.(map[string]interface{})
		require.Equal(t, "succeeded", operation["status"])
		require.Contains(t, []interface{}{first["operation_id"], second["operation_id"]}, operation["operation_id"])
	}
	call(http.MethodPost, "/field"+path, strings.Replace(string(fieldRequest), "test-miniapp", "will-be-revoked", 1), http.StatusAccepted)
	require.NoError(t, database.DB.Model(&models.Station{}).Where("id = ?", "station-a").Update("config", `{"retro_maintenance":{"os.status":[]}}`).Error)
	require.NoError(t, deviceoutbox.FlushPending(context.Background(), 10))
	require.Len(t, commands, 2, "withdrawn device grant must freeze the queued command")
}

func TestStationMaintenanceUsesCurrentAuthenticatedCapabilities(t *testing.T) {
	setupStationRuntimeTestDB(t)
	require.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}, &models.DeviceRecord{}))
	station := models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Test booth",
		Config: []byte(`{"retro_maintenance_enabled":true}`)}
	require.NoError(t, database.DB.Create(&station).Error)

	topic := mqttprotocol.ServiceTridentEventTopic(station.ID)
	now := time.Now().Unix()
	heartbeat := func(id, data string, timestamp int64) []byte {
		return []byte(fmt.Sprintf(`{"version":3,"id":%q,"kind":"telemetry","name":"device.heartbeat","time":%d,"data":%s}`, id, timestamp, data))
	}
	saveHeartbeat := func(id, data string, timestamp int64) {
		record, ack, err := processDeviceRecordMessage(topic, heartbeat(id, data, timestamp))
		require.NoError(t, err)
		require.NotNil(t, record)
		require.False(t, ack)
	}
	const path = "/stations/station-a/maintenance"
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("tenant_id", station.TenantID)
		c.Set("user_id", "admin-a")
		c.Set("user_role", "admin")
	})
	router.GET("/stations/:id/maintenance", GetStationMaintenance)
	router.POST("/stations/:id/maintenance", NewMediaPackageHandler(nil).SendStationMaintenance)
	router.GET("/stations", ListStations)
	snapshot := func(want maintenancePolicy, capabilityStatus string) {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var result struct {
			Commands         maintenancePolicy
			MQTTReady        bool   `json:"mqtt_ready"`
			CapabilityStatus string `json:"capability_status"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
		require.Equal(t, want, result.Commands)
		require.True(t, result.MQTTReady)
		require.Equal(t, capabilityStatus, result.CapabilityStatus)

		response = httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stations?command_options=1", nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var list struct {
			Stations []stationListItem
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
		require.Len(t, list.Stations, 1)
		require.NotNil(t, list.Stations[0].CommandOptions)
		require.Equal(t, want, list.Stations[0].CommandOptions.Commands)
		require.True(t, list.Stations[0].CommandOptions.MQTTReady)
		require.Equal(t, capabilityStatus, list.Stations[0].CommandOptions.CapabilityStatus)
	}
	command := func(target, key string, want int) {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(fmt.Sprintf(
			`{"type":"app.restart","target":%q,"request_key":%q}`, target, key)))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(response, req)
		require.Equal(t, want, response.Code, response.Body.String())
	}
	configure := func(config string) {
		require.NoError(t, database.DB.Model(&station).Update("config", json.RawMessage(config)).Error)
	}
	snapshot(maintenancePolicy{"os.status": {}}, "not_reported")
	saveHeartbeat("capable", `{"maintenance_commands":{"os.status":[],"app.restart":["image_mcp","camera","camera"],"printer.restart":["queue"],"printer.spooler.restart":[],"background.update":["studio"],"future.operation":["unused"]}}`, now-2)
	require.NoError(t, database.DB.Create(&models.DeviceRecord{
		TenantID: station.TenantID, DeviceID: station.ID, EventID: "wrong-topic", Topic: mqttprotocol.ServiceTridentEventTopic("wrong"),
		EventType: "device.heartbeat", Payload: heartbeat("wrong-topic", `{"maintenance_commands":{"os.shutdown":[]}}`, now),
	}).Error)
	snapshot(maintenancePolicy{"os.status": {}, "app.restart": {"image_mcp", "camera"},
		"printer.restart": {"queue"}, "printer.spooler.restart": {}, "background.update": {"studio"}}, "reported")

	spooler := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"type":"printer.spooler.restart","request_key":"spooler-1"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(spooler, request)
	require.Equal(t, http.StatusAccepted, spooler.Code, spooler.Body.String())
	var spoolerRecord models.DeviceCommandOutbox
	require.NoError(t, database.DB.First(&spoolerRecord, "device_id = ? AND kind = ?", station.ID, "printer.spooler.restart").Error)
	wire, err := mqttprotocol.EncodeOutbound(spoolerRecord.PayloadJSON, time.Now(), spoolerRecord.ExpiresAt)
	require.NoError(t, err)
	envelope, err := mqttprotocol.Decode(wire)
	require.NoError(t, err)
	require.Equal(t, "printer.spooler.restart", envelope.Name)
	require.Empty(t, envelope.Data)
	previousACK := publishDeviceRecordACK
	t.Cleanup(func() { publishDeviceRecordACK = previousACK })
	var acked string
	publishDeviceRecordACK = func(_ string, payload interface{}) error {
		acked = payload.(mqttprotocol.Envelope).ReplyTo
		return nil
	}
	err = processAndAckStationEvent(topic, []byte(fmt.Sprintf(
		`{"version":3,"id":"spooler-result","kind":"result","name":"printer.spooler.restart","time":%d,"reply_to":%q,"data":{"status":"succeeded","state":"running"}}`,
		now, spoolerRecord.MessageID)))
	require.NoError(t, err)
	require.Equal(t, "spooler-result", acked)
	require.NoError(t, database.DB.First(&spoolerRecord, "message_id = ?", spoolerRecord.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxApplied, spoolerRecord.Status)

	configure(`{"retro_maintenance_enabled":true,"retro_maintenance":{"app.restart":["camera","ghost"],"os.shutdown":[]}}`)
	snapshot(maintenancePolicy{"app.restart": {"camera"}}, "reported")
	command("ghost", "invalid-target", http.StatusConflict)
	command("camera", "valid-target", http.StatusAccepted)
	var record models.DeviceCommandOutbox
	require.NoError(t, database.DB.First(&record, "device_id = ? AND kind = ?", station.ID, "restart_app").Error)
	allowed, err := AuthorizeStationMaintenance(context.Background(), record)
	require.NoError(t, err)
	require.True(t, allowed)

	saveHeartbeat("reduced", `{"maintenance_commands":{"app.restart":["image_mcp"]}}`, now-1)
	snapshot(maintenancePolicy{}, "reported")
	allowed, err = AuthorizeStationMaintenance(context.Background(), record)
	require.NoError(t, err)
	require.False(t, allowed)
	saveHeartbeat("invalid", `{"maintenance_commands":{"app.restart":"camera"}}`, now)
	snapshot(maintenancePolicy{}, "invalid")
	command("camera", "invalid-report", http.StatusConflict)

	saveHeartbeat("legacy", `{}`, now+1)
	snapshot(maintenancePolicy{"app.restart": {"camera", "ghost"}, "os.shutdown": {}}, "not_reported")
	configure(`{"retro_maintenance_enabled":false,"retro_maintenance":{"app.restart":["camera"]}}`)
	saveHeartbeat("capable-again", `{"maintenance_commands":{"app.restart":["camera"]}}`, now+2)
	snapshot(maintenancePolicy{}, "reported")
	command("camera", "disabled", http.StatusConflict)
}

func TestStationMaintenanceUsesSharedResourcesForAuthorizedStation(t *testing.T) {
	previous, previousConfig := database.DB, database.ConfigDB
	setupStationRuntimeTestDB(t)
	t.Cleanup(func() { database.DB, database.ConfigDB = previous, previousConfig })
	require.NoError(t, database.DB.AutoMigrate(&models.DeviceRecord{}))
	station := models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Shared resource station",
		Type: "booth", Config: []byte(`{"retro_update_platform":"windows-x64","retro_maintenance":{"app.update":["camera"],"photo_templates.update":["studio"],"screensaver.update":["lobby"],"background.update":["studio"]}}`)}
	require.NoError(t, database.DB.Create(&station).Error)
	for _, source := range []struct{ id, tenant, visibility, status, manifest string }{
		{"shared-templates", "tenant-b", "global", "ready", `{"kind":"photo_templates"}`},
		{"shared-screensaver", "tenant-b", "global", "ready", `{"kind":"screensaver"}`},
		{"private-other", "tenant-b", "tenant", "ready", `{"kind":"photo_templates"}`},
		{"shared-draft", "tenant-b", "global", "draft", `{"kind":"screensaver"}`},
	} {
		require.NoError(t, database.DB.Create(&models.MediaPackage{ID: source.id, Name: source.id, Version: "2", TenantID: source.tenant,
			VisibilityScope: source.visibility, Status: source.status, Manifest: []byte(source.manifest), CreatedByUserID: "uploader",
			ZipStorageKey: "shared/" + source.id + ".zip", ZipURL: "https://storage.example.test/shared/zip", ZipSize: 24,
			SHA256: strings.Repeat("a", 64)}).Error)
	}
	for _, upload := range []struct{ id, tenant, model, component, platform, status string }{
		{"local-camera", "tenant-a", "booth", "camera", "windows-x64", softwareUploadStored},
		{"unsigned-camera", "tenant-a", "booth", "camera", "windows-x64", softwareUploadStored},
		{"shared-screen", "", "booth", "screensaver", "windows-x64", softwareUploadStored},
		{"local-templates", "tenant-a", "booth", "photo_templates", "windows-x64", softwareUploadStored},
		{"local-background", "tenant-a", "booth", "background", "windows-x64", softwareUploadStored},
		{"foreign-camera", "tenant-b", "booth", "camera", "windows-x64", softwareUploadStored},
		{"wrong-architecture", "tenant-a", "booth", "camera", "windows-arm64", softwareUploadStored},
		{"wrong-model", "tenant-a", "other", "camera", "windows-x64", softwareUploadStored},
		{"pending", "tenant-a", "booth", "camera", "windows-x64", softwareUploadPending},
	} {
		signature := "YWJjZA=="
		if upload.id == "unsigned-camera" || upload.component != "camera" {
			signature = ""
		}
		require.NoError(t, database.DB.Create(&models.SoftwareUpload{ID: upload.id, TenantID: upload.tenant,
			Model: upload.model, Platform: upload.platform, Component: upload.component, Status: upload.status,
			Version: "3.0.0", Filename: upload.id + ".zip", SizeBytes: 24, SHA256: strings.Repeat("a", 64), Signature: signature}).Error)
	}
	const path = "/stations/station-a/maintenance"
	router := gin.New()
	router.GET("/stations/:id/maintenance", func(c *gin.Context) {
		c.Set("tenant_id", station.TenantID)
		c.Set("user_role", "admin")
	}, GetStationMaintenance)
	router.GET("/platform/stations/:id/maintenance", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
	}, GetStationMaintenance)
	for _, command := range []struct{ tenant, device, id, plan string }{
		{"tenant-a", station.ID, "price-a", "night"},
		{"tenant-a", "different-station", "price-b", "weekend"},
		{"tenant-b", station.ID, "price-c", "standard"},
	} {
		require.NoError(t, database.DB.Create(&models.DeviceCommandOutbox{
			TenantID: command.tenant, DeviceID: command.device, Kind: "config_update", MessageID: command.id, OperationID: command.id,
			ExpiresAt: time.Now().Add(time.Minute), Status: models.DeviceCommandOutboxApplied,
			PayloadJSON: []byte(fmt.Sprintf(`{"payload":{"config_scope":"pricing","active_plan":%q}}`, command.plan)),
		}).Error)
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var snapshot struct {
		Packages   []struct{ ID string }
		CanManage  bool `json:"can_manage"`
		Operations []struct {
			CommandType string `json:"command_type"`
			Plan        string `json:"active_plan"`
			Status      string
		}
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
	var ids []string
	for _, pkg := range snapshot.Packages {
		ids = append(ids, pkg.ID)
	}
	require.ElementsMatch(t, []string{"shared-templates", "shared-screensaver", "local-camera", "shared-screen", "local-templates", "local-background"}, ids)
	require.True(t, snapshot.CanManage)
	require.Len(t, snapshot.Operations, 1)
	require.Equal(t, "pricing.update", snapshot.Operations[0].CommandType)
	require.Equal(t, "night", snapshot.Operations[0].Plan)
	require.Equal(t, "applied", snapshot.Operations[0].Status)
	for _, lookup := range []struct {
		route, query, id string
		status           int
	}{
		{path, "?package_id=local-background", "local-background", http.StatusOK},
		{path, "?package_id=foreign-camera", "", http.StatusOK},
		{path, "?package_id=wrong-architecture", "", http.StatusOK},
		{"/platform" + path, "?tenant_id=tenant-a&package_id=local-background", "local-background", http.StatusOK},
		{"/platform" + path, "?tenant_id=tenant-b", "", http.StatusNotFound},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, lookup.route+lookup.query, nil))
		require.Equal(t, lookup.status, response.Code, response.Body.String())
		if lookup.status != http.StatusOK {
			continue
		}
		snapshot.Packages = nil
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &snapshot))
		require.Equal(t, lookup.route == path, snapshot.CanManage)
		if lookup.id == "" {
			require.Empty(t, snapshot.Packages)
		} else {
			require.Len(t, snapshot.Packages, 1)
			require.Equal(t, lookup.id, snapshot.Packages[0].ID)
		}
	}

	h := NewMediaPackageHandler(&MockStorage{})
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, nil)
	for _, request := range []maintenanceInput{
		{Type: "photo_templates.update", Target: "studio", PackageID: "shared-templates"},
		{Type: "screensaver.update", Target: "lobby", PackageID: "shared-screensaver"},
	} {
		payload, err := h.maintenancePayload(c, database.DB, station, request)
		require.NoError(t, err)
		require.Equal(t, request.Target, payload["resource_id"])
		require.Equal(t, "2", payload["version"])
	}
	for _, id := range []string{"private-other", "shared-draft", "shared-screensaver"} {
		_, err := h.maintenancePayload(c, database.DB, station, maintenanceInput{Type: "photo_templates.update", Target: "studio", PackageID: id})
		var dispatchError *stationCommandDispatchError
		require.ErrorAs(t, err, &dispatchError)
		require.Equal(t, http.StatusBadRequest, dispatchError.Status)
	}
	for _, update := range []struct{ command, id, target, targetKey, objectKey string }{
		{"app.update", "local-camera", "camera", "target", "software-uploads/local-camera.zip"},
		{"screensaver.update", "shared-screen", "lobby", "resource_id", "software-uploads/screensaver/shared-screen.zip"},
		{"photo_templates.update", "local-templates", "studio", "resource_id", "software-uploads/photo_templates/local-templates.zip"},
		{"background.update", "local-background", "studio", "resource_id", "software-uploads/background/local-background.zip"},
	} {
		payload, err := h.maintenancePayload(c, database.DB, station, maintenanceInput{Type: update.command, Target: update.target, PackageID: update.id})
		require.NoError(t, err)
		require.Equal(t, update.target, payload[update.targetKey])
		require.Equal(t, "3.0.0", payload["version"])
		artifact := payload["artifact"].(map[string]interface{})
		require.Equal(t, int64(24), artifact["size_bytes"])
		require.Equal(t, strings.Repeat("a", 64), artifact["sha256"])
		if update.command == "app.update" {
			require.Equal(t, "YWJjZA==", artifact["signature"])
		}
		require.Contains(t, artifact["url"], update.objectKey)
		artifact["url"] = "https://storage.example.test/" + update.objectKey
		envelope, err := devicecommand.NewEnvelope("release-operation", station.ID, update.command, payload)
		require.NoError(t, err)
		raw, err := json.Marshal(envelope)
		require.NoError(t, err)
		now := time.Now()
		wire, err := mqttprotocol.EncodeOutbound(raw, now, now.Add(time.Minute))
		require.NoError(t, err)
		command, err := mqttprotocol.Decode(wire)
		require.NoError(t, err)
		require.Equal(t, update.command, command.Name)
		require.Equal(t, update.target, command.Data[update.targetKey])
	}
	for _, id := range []string{"foreign-camera", "wrong-architecture", "wrong-model", "shared-screen", "pending"} {
		_, err := h.maintenancePayload(c, database.DB, station, maintenanceInput{Type: "app.update", Target: "camera", PackageID: id})
		var dispatchError *stationCommandDispatchError
		require.ErrorAs(t, err, &dispatchError)
		require.Equal(t, http.StatusBadRequest, dispatchError.Status)
	}
}
