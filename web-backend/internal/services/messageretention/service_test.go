package messageretention

import (
	"context"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLoadOptionsUsesSafeDefaultsAndValidatesOverrides(t *testing.T) {
	options, err := LoadOptions(func(string) string { return "" })
	require.NoError(t, err)
	require.Equal(t, 7*24*time.Hour, options.TraceRetention)
	require.Equal(t, 90*24*time.Hour, options.RecordRetention)
	require.Equal(t, 180*24*time.Hour, options.NotificationRetention)
	require.Equal(t, time.Hour, options.SweepInterval)
	require.Equal(t, 1000, options.BatchSize)

	values := map[string]string{
		"MQTT_TRACE_RETENTION":             "48h",
		"DEVICE_RECORD_RETENTION":          "720h",
		"OPERATION_NOTIFICATION_RETENTION": "2160h",
		"MESSAGE_RETENTION_SWEEP_INTERVAL": "15m",
		"MESSAGE_RETENTION_BATCH_SIZE":     "250",
	}
	options, err = LoadOptions(func(key string) string { return values[key] })
	require.NoError(t, err)
	require.Equal(t, 48*time.Hour, options.TraceRetention)
	require.Equal(t, 720*time.Hour, options.RecordRetention)
	require.Equal(t, 2160*time.Hour, options.NotificationRetention)
	require.Equal(t, 15*time.Minute, options.SweepInterval)
	require.Equal(t, 250, options.BatchSize)

	for _, invalid := range []map[string]string{
		{"MQTT_TRACE_RETENTION": "0s"},
		{"DEVICE_RECORD_RETENTION": "forever"},
		{"OPERATION_NOTIFICATION_RETENTION": "-1h"},
		{"MESSAGE_RETENTION_SWEEP_INTERVAL": "0s"},
		{"MESSAGE_RETENTION_BATCH_SIZE": "0"},
		{"MESSAGE_RETENTION_BATCH_SIZE": "10001"},
	} {
		_, err := LoadOptions(func(key string) string { return invalid[key] })
		require.Error(t, err)
	}
}

func newRetentionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&models.DeviceTopicTrace{},
		&models.DeviceRecord{},
		&models.OperationNotification{},
		&models.OperationNotificationRead{},
	))
	return db
}

func TestPruneOnceDeletesOnlyRowsOlderThanEachCutoff(t *testing.T) {
	db := newRetentionTestDB(t)
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	options := Options{
		TraceRetention:        7 * 24 * time.Hour,
		RecordRetention:       90 * 24 * time.Hour,
		NotificationRetention: 180 * 24 * time.Hour,
		SweepInterval:         time.Hour,
		BatchSize:             10,
	}

	require.NoError(t, db.Create([]models.DeviceTopicTrace{
		{ID: "trace-old", TenantID: "tenant-a", DeviceID: "device-a", Topic: "old", Kind: "camera/event", Direction: "inbound", CreatedAt: now.Add(-options.TraceRetention - time.Second)},
		{ID: "trace-cutoff", TenantID: "tenant-a", DeviceID: "device-a", Topic: "cutoff", Kind: "camera/event", Direction: "inbound", CreatedAt: now.Add(-options.TraceRetention)},
		{ID: "trace-new", TenantID: "tenant-a", DeviceID: "device-a", Topic: "new", Kind: "camera/event", Direction: "inbound", CreatedAt: now},
	}).Error)
	require.NoError(t, db.Create([]models.DeviceRecord{
		{ID: "record-old", TenantID: "tenant-a", DeviceID: "device-a", Topic: "old", EventID: "event-old", CreatedAt: now.Add(-options.RecordRetention - time.Second)},
		{ID: "record-cutoff", TenantID: "tenant-a", DeviceID: "device-a", Topic: "cutoff", EventID: "event-cutoff", CreatedAt: now.Add(-options.RecordRetention)},
		{ID: "record-new", TenantID: "tenant-a", DeviceID: "device-a", Topic: "new", EventID: "event-new", CreatedAt: now},
	}).Error)
	require.NoError(t, db.Create([]models.OperationNotification{
		{ID: "notification-old", TenantID: "tenant-a", LocationID: "location-a", AlertID: "alert-a", Kind: "opened", DedupeKey: "old", CreatedAt: now.Add(-options.NotificationRetention - time.Second)},
		{ID: "notification-cutoff", TenantID: "tenant-a", LocationID: "location-a", AlertID: "alert-a", Kind: "opened", DedupeKey: "cutoff", CreatedAt: now.Add(-options.NotificationRetention)},
		{ID: "notification-new", TenantID: "tenant-a", LocationID: "location-a", AlertID: "alert-a", Kind: "opened", DedupeKey: "new", CreatedAt: now},
	}).Error)
	require.NoError(t, db.Create(&models.OperationNotificationRead{NotificationID: "notification-old", UserID: "user-a", ReadAt: now}).Error)

	result, err := PruneOnce(context.Background(), db, now, options)
	require.NoError(t, err)
	require.Equal(t, int64(1), result.TopicTraces)
	require.Equal(t, int64(1), result.DeviceRecords)
	require.Equal(t, int64(1), result.OperationNotifications)
	require.Equal(t, int64(1), result.NotificationReads)

	for _, id := range []string{"trace-cutoff", "trace-new"} {
		require.NoError(t, db.First(&models.DeviceTopicTrace{}, "id = ?", id).Error)
	}
	for _, id := range []string{"record-cutoff", "record-new"} {
		require.NoError(t, db.First(&models.DeviceRecord{}, "id = ?", id).Error)
	}
	for _, id := range []string{"notification-cutoff", "notification-new"} {
		require.NoError(t, db.First(&models.OperationNotification{}, "id = ?", id).Error)
	}
}

func TestPruneOnceBoundsEachTableToOneBatch(t *testing.T) {
	db := newRetentionTestDB(t)
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	options := DefaultOptions()
	options.BatchSize = 1

	for _, row := range []models.DeviceTopicTrace{
		{ID: "trace-oldest", TenantID: "tenant-a", DeviceID: "device-a", Topic: "oldest", Kind: "camera/event", Direction: "inbound", CreatedAt: now.Add(-10 * 24 * time.Hour)},
		{ID: "trace-old", TenantID: "tenant-a", DeviceID: "device-a", Topic: "old", Kind: "camera/event", Direction: "inbound", CreatedAt: now.Add(-9 * 24 * time.Hour)},
	} {
		require.NoError(t, db.Create(&row).Error)
	}

	result, err := PruneOnce(context.Background(), db, now, options)
	require.NoError(t, err)
	require.Equal(t, int64(1), result.TopicTraces)
	require.ErrorIs(t, db.First(&models.DeviceTopicTrace{}, "id = ?", "trace-oldest").Error, gorm.ErrRecordNotFound)
	require.NoError(t, db.First(&models.DeviceTopicTrace{}, "id = ?", "trace-old").Error)
}
