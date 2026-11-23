package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupOperationLifecycleTest(t *testing.T) *gin.Context {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Station{}, &models.OperationAlert{}, &models.OperationSetting{}, &models.OperationCondition{}, &models.OperationNotification{}, &models.OperationNotificationRead{}))
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("user_role", "admin")
	c.Set("tenant_id", "tenant-a")
	c.Set("user_id", "operator-a")
	return c
}

func TestOperationsFeedSeparatesTenantAndPlatformVisibility(t *testing.T) {
	setupOperationLifecycleTest(t)
	require.NoError(t, database.DB.AutoMigrate(&models.Tenant{}, &models.DeviceRecord{}))
	now := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	for index, tenant := range []models.Tenant{{ID: "tenant-a", Slug: "a", Name: "北区"}, {ID: "tenant-b", Slug: "b", Name: "南区"}} {
		require.NoError(t, database.DB.Create(&tenant).Error)
		station := models.Station{ID: tenant.Slug + "-booth", TenantID: tenant.ID, Name: tenant.Name + "设备"}
		require.NoError(t, database.DB.Create(&station).Error)
		created := now.Add(time.Duration(index) * time.Second)
		alert := models.OperationAlert{ID: tenant.ID + "-alert", TenantID: tenant.ID, DeviceID: station.ID, Kind: "device_fault", Status: "open"}
		require.NoError(t, database.DB.Create(&alert).Error)
		require.NoError(t, database.DB.Create(&models.OperationNotification{ID: tenant.ID + "-notification", TenantID: tenant.ID,
			AlertID: alert.ID, Kind: "opened", DedupeKey: tenant.ID, CreatedAt: created}).Error)
		require.NoError(t, database.DB.Create(&models.DeviceRecord{TenantID: tenant.ID, DeviceID: station.ID, EventID: tenant.ID + "-event",
			EventType: "print.failed", Payload: []byte(`{"data":{"message":"打印失败"}}`), CreatedAt: created}).Error)
	}
	require.NoError(t, database.DB.Create(&models.DeviceRecord{TenantID: "tenant-a", DeviceID: "a-booth", EventID: "unrelated",
		EventType: "photo.original_uploaded", Payload: []byte(`{"url":"https://private.invalid/private.jpg"}`), CreatedAt: now}).Error)
	get := func(role, query string) string {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Set("user_role", role)
		c.Set("tenant_id", "tenant-a")
		c.Set("user_id", "actor")
		c.Request = httptest.NewRequest(http.MethodGet, "/notifications?"+query, nil)
		ListOperationNotifications(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		return recorder.Body.String()
	}
	require.Contains(t, get("admin", "tenant_id=tenant-b"), `"notification_total":1`)
	platformAlerts := get("super_admin", "")
	require.Contains(t, platformAlerts, `"notification_total":2`)
	require.Contains(t, platformAlerts, `"tenant_name":"南区"`)
	operatorEvents := get("admin", "feed=events&tenant_id=tenant-b")
	require.Contains(t, operatorEvents, "北区设备")
	require.NotContains(t, operatorEvents, "南区设备")
	require.NotContains(t, operatorEvents, "private.jpg")
	platformEvents := get("super_admin", "feed=events&notification_page=2&notification_page_size=1")
	require.Contains(t, platformEvents, `"total":2`)
	require.Contains(t, platformEvents, "北区设备")
	require.NotContains(t, platformEvents, "南区设备")
}

func TestOperationLifecycleHonorsDelayRecoveryAndNotificationDedupe(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	base := time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC)
	station := models.Station{ID: "device-a", TenantID: "tenant-a", Name: "Booth A", Type: "booth", Location: "location-a", Status: "offline", LastSeen: func() *time.Time { value := base; return &value }()}
	require.NoError(t, database.DB.Create(&station).Error)
	require.NoError(t, database.DB.Create(&models.OperationSetting{TenantID: "tenant-a", LocationID: "location-a", DelaySeconds: 30, RecoverySeconds: 10, EscalationSeconds: 60, ReminderSeconds: 20}).Error)

	require.NoError(t, syncOperationAlertsAt(c, base))
	var alerts []models.OperationAlert
	require.NoError(t, database.DB.Find(&alerts).Error)
	require.Empty(t, alerts)
	require.NoError(t, syncOperationAlertsAt(c, base.Add(29*time.Second)))
	require.NoError(t, database.DB.Find(&alerts).Error)
	require.Empty(t, alerts)
	require.NoError(t, syncOperationAlertsAt(c, base.Add(30*time.Second)))
	require.NoError(t, database.DB.Find(&alerts).Error)
	require.Len(t, alerts, 1)
	var notifications []models.OperationNotification
	require.NoError(t, database.DB.Find(&notifications).Error)
	require.Len(t, notifications, 1)

	require.NoError(t, syncOperationAlertsAt(c, base.Add(91*time.Second)))
	require.NoError(t, syncOperationAlertsAt(c, base.Add(112*time.Second)))
	require.NoError(t, database.DB.Find(&notifications).Error)
	require.Len(t, notifications, 3)

	lastSeen := base.Add(112 * time.Second)
	require.NoError(t, database.DB.Model(&station).Updates(map[string]any{"status": "active", "last_seen": lastSeen}).Error)
	require.NoError(t, syncOperationAlertsAt(c, base.Add(113*time.Second)))
	require.NoError(t, syncOperationAlertsAt(c, base.Add(123*time.Second)))
	require.NoError(t, database.DB.First(&alerts, "id = ?", alerts[0].ID).Error)
	require.Equal(t, "resolved", alerts[0].Status)
}

func TestOperationNotificationBroadcastsOnlyAfterNewDurableInsert(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	require.NoError(t, database.DB.AutoMigrate(&models.User{}))
	require.NoError(t, database.DB.Create(&models.User{
		ID: "operator-a", Email: "operator-a@example.com", TenantID: "tenant-a", Role: "admin",
	}).Error)
	hub := &realtimeHub{clients: make(map[*realtimeClient]struct{})}
	client := &realtimeClient{
		hub: hub, send: make(chan []byte, 2), userID: "operator-a", role: "admin", tenantID: "tenant-a",
	}
	hub.add(client)
	previousHub := defaultRealtimeHub
	defaultRealtimeHub = hub
	t.Cleanup(func() { defaultRealtimeHub = previousHub })

	now := time.Date(2026, 9, 15, 9, 30, 0, 0, time.UTC)
	alert := models.OperationAlert{
		ID: "alert-live", TenantID: "tenant-a", LocationID: "location-a", LocationName: "南区",
		DeviceID: "device-a", DeviceName: "设备 A", Kind: "offline", Status: "open", Reason: "MQTT 心跳超时",
	}
	require.NoError(t, operationNotification(c, alert, "opened", "opened", now))
	require.Len(t, client.send, 1)
	var event map[string]interface{}
	require.NoError(t, json.Unmarshal(<-client.send, &event))
	require.Equal(t, "operation.notification", event["type"])
	require.Equal(t, "tenant-a", event["operatorId"])
	require.Equal(t, "device-a", event["deviceId"])
	require.Equal(t, "offline", event["eventType"])
	require.Equal(t, "open", event["status"])
	require.Equal(t, float64(now.UnixMilli()), event["at"])
	require.NotEmpty(t, event["id"])
	require.NotEmpty(t, event["message"])

	require.NoError(t, operationNotification(c, alert, "opened", "opened", now.Add(time.Minute)))
	require.Empty(t, client.send, "deduplicated notification must not be broadcast again")
	var notificationCount int64
	require.NoError(t, database.DB.Model(&models.OperationNotification{}).Count(&notificationCount).Error)
	require.Equal(t, int64(1), notificationCount)
}

func TestOperationNotificationUnreadCountIncludesRowsBeyondFirstPage(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	base := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	for index := 0; index < 101; index++ {
		alertID := fmt.Sprintf("alert-%03d", index)
		notificationID := fmt.Sprintf("notification-%03d", index)
		require.NoError(t, database.DB.Create(&models.OperationAlert{
			ID: alertID, TenantID: "tenant-a", LocationID: "location-a", DeviceID: fmt.Sprintf("device-%03d", index),
			Kind: "offline", Source: "device", Status: "open", CreatedAt: base.Add(time.Duration(index) * time.Minute), UpdatedAt: base.Add(time.Duration(index) * time.Minute),
		}).Error)
		require.NoError(t, database.DB.Create(&models.OperationNotification{
			ID: notificationID, TenantID: "tenant-a", LocationID: "location-a", AlertID: alertID, Kind: "opened", DedupeKey: alertID + ":opened", CreatedAt: base.Add(time.Duration(index) * time.Minute),
		}).Error)
	}
	require.NoError(t, database.DB.Create(&models.OperationNotificationRead{NotificationID: "notification-000", UserID: "operator-a", ReadAt: base}).Error)
	require.NoError(t, database.DB.Create(&models.OperationNotificationRead{NotificationID: "notification-001", UserID: "operator-a", ReadAt: base}).Error)

	rows, unread, total, err := operationNotificationsForVisible(c, 100)
	require.NoError(t, err)
	require.Len(t, rows, 100)
	require.Equal(t, 99, unread, "unread count must include the older notification outside the first page")
	require.Equal(t, 101, total)

	pageTwo, _ := gin.CreateTestContext(httptest.NewRecorder())
	pageTwo.Request = httptest.NewRequest(http.MethodGet, "/api/v1/operator/operations?notification_page=2", nil)
	pageTwo.Set("user_role", "admin")
	pageTwo.Set("tenant_id", "tenant-a")
	pageTwo.Set("user_id", "operator-a")
	rows, unread, total, err = operationNotificationsForVisible(pageTwo, 100)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "notification-000", rows[0].ID)
	require.Equal(t, 99, unread)
	require.Equal(t, 101, total)
}

func TestListOperationNotificationsIsReadOnly(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	lastSeen := time.Date(2026, 9, 13, 8, 0, 0, 0, time.UTC)
	require.NoError(t, database.DB.Create(&models.Station{ID: "offline-device", TenantID: "tenant-a", Name: "Offline", Type: "booth", Location: "location-a", Status: "offline", LastSeen: &lastSeen}).Error)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/operator/operations/notifications?notification_page=1", nil)
	ListOperationNotifications(c)
	require.Equal(t, http.StatusOK, c.Writer.Status())
	var alerts []models.OperationAlert
	require.NoError(t, database.DB.Find(&alerts).Error)
	require.Empty(t, alerts, "badge reads must not evaluate or create alerts")
}

func TestOperationSettingsKeepSameLocationSeparatePerOperator(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	c.Set("user_role", "super_admin")

	stations := []models.Station{
		{ID: "device-a", TenantID: "operator-a", Name: "Booth A", Type: "booth", Location: "shared-location"},
		{ID: "device-b", TenantID: "operator-b", Name: "Booth B", Type: "booth", Location: "shared-location"},
	}
	for _, station := range stations {
		require.NoError(t, database.DB.Create(&station).Error)
	}
	require.NoError(t, database.DB.Create(&models.OperationSetting{TenantID: "operator-a", LocationID: "shared-location", DelaySeconds: 30, RecoverySeconds: 10, EscalationSeconds: 60, ReminderSeconds: 120}).Error)
	require.NoError(t, database.DB.Create(&models.OperationSetting{TenantID: "operator-b", LocationID: "shared-location", DelaySeconds: 90, RecoverySeconds: 20, EscalationSeconds: 180, ReminderSeconds: 240}).Error)

	settings, err := operationSettingsForVisible(c, stations)
	require.NoError(t, err)
	require.Len(t, settings, 2)
	byTenant := map[string]models.OperationSetting{}
	for _, setting := range settings {
		byTenant[setting.TenantID] = setting
	}
	require.Equal(t, 30, byTenant["operator-a"].DelaySeconds)
	require.Equal(t, 90, byTenant["operator-b"].DelaySeconds)
	require.Equal(t, 90, operationSettingFor(c, "operator-b", "shared-location").DelaySeconds)
}

func TestUpdateOperationSettingsUsesExplicitOperatorScope(t *testing.T) {
	c := setupOperationLifecycleTest(t)
	c.Set("user_role", "super_admin")
	require.NoError(t, database.DB.AutoMigrate(&models.AuditLog{}))
	stations := []models.Station{
		{ID: "device-a", TenantID: "operator-a", Name: "Booth A", Type: "booth", Location: "shared-location"},
		{ID: "device-b", TenantID: "operator-b", Name: "Booth B", Type: "booth", Location: "shared-location"},
	}
	for _, station := range stations {
		require.NoError(t, database.DB.Create(&station).Error)
	}
	for _, tenantID := range []string{"operator-a", "operator-b"} {
		require.NoError(t, database.DB.Create(&models.OperationSetting{TenantID: tenantID, LocationID: "shared-location", DelaySeconds: 30, RecoverySeconds: 10, EscalationSeconds: 60, ReminderSeconds: 120}).Error)
	}

	requestBody, err := json.Marshal(map[string]any{
		"tenant_id":          "operator-b",
		"location_id":        "shared-location",
		"delay_seconds":      90,
		"recovery_seconds":   20,
		"escalation_seconds": 180,
		"reminder_seconds":   240,
	})
	require.NoError(t, err)
	c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/operator/operations/settings", bytes.NewReader(requestBody))
	UpdateOperationSettings(c)
	require.Equal(t, http.StatusOK, c.Writer.Status())

	var operatorA, operatorB models.OperationSetting
	require.NoError(t, database.DB.First(&operatorA, "tenant_id = ? AND location_id = ?", "operator-a", "shared-location").Error)
	require.NoError(t, database.DB.First(&operatorB, "tenant_id = ? AND location_id = ?", "operator-b", "shared-location").Error)
	require.Equal(t, 30, operatorA.DelaySeconds)
	require.Equal(t, 90, operatorB.DelaySeconds)
}
