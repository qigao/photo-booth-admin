package messageretention

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

const (
	DefaultTraceRetention        = 7 * 24 * time.Hour
	DefaultRecordRetention       = 90 * 24 * time.Hour
	DefaultNotificationRetention = 180 * 24 * time.Hour
	DefaultSweepInterval         = time.Hour
	DefaultBatchSize             = 1000
	MaxBatchSize                 = 10000
)

type Options struct {
	TraceRetention        time.Duration
	RecordRetention       time.Duration
	NotificationRetention time.Duration
	SweepInterval         time.Duration
	BatchSize             int
}

type Result struct {
	TopicTraces            int64
	DeviceRecords          int64
	OperationNotifications int64
	NotificationReads      int64
}

func (r Result) Total() int64 {
	return r.TopicTraces + r.DeviceRecords + r.OperationNotifications + r.NotificationReads
}

func DefaultOptions() Options {
	return Options{
		TraceRetention:        DefaultTraceRetention,
		RecordRetention:       DefaultRecordRetention,
		NotificationRetention: DefaultNotificationRetention,
		SweepInterval:         DefaultSweepInterval,
		BatchSize:             DefaultBatchSize,
	}
}

func LoadOptions(lookup func(string) string) (Options, error) {
	if lookup == nil {
		return Options{}, fmt.Errorf("environment lookup is required")
	}
	options := DefaultOptions()
	durations := []struct {
		key    string
		target *time.Duration
	}{
		{key: "MQTT_TRACE_RETENTION", target: &options.TraceRetention},
		{key: "DEVICE_RECORD_RETENTION", target: &options.RecordRetention},
		{key: "OPERATION_NOTIFICATION_RETENTION", target: &options.NotificationRetention},
		{key: "MESSAGE_RETENTION_SWEEP_INTERVAL", target: &options.SweepInterval},
	}
	for _, item := range durations {
		value := strings.TrimSpace(lookup(item.key))
		if value == "" {
			continue
		}
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= 0 {
			return Options{}, fmt.Errorf("%s must be a positive duration", item.key)
		}
		*item.target = parsed
	}
	if value := strings.TrimSpace(lookup("MESSAGE_RETENTION_BATCH_SIZE")); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > MaxBatchSize {
			return Options{}, fmt.Errorf("MESSAGE_RETENTION_BATCH_SIZE must be between 1 and %d", MaxBatchSize)
		}
		options.BatchSize = parsed
	}
	return options, options.validate()
}

func (o Options) validate() error {
	if o.TraceRetention <= 0 || o.RecordRetention <= 0 || o.NotificationRetention <= 0 || o.SweepInterval <= 0 {
		return fmt.Errorf("retention durations and sweep interval must be positive")
	}
	if o.BatchSize < 1 || o.BatchSize > MaxBatchSize {
		return fmt.Errorf("retention batch size must be between 1 and %d", MaxBatchSize)
	}
	return nil
}

func PruneOnce(ctx context.Context, db *gorm.DB, now time.Time, options Options) (Result, error) {
	if db == nil {
		return Result{}, fmt.Errorf("database is required")
	}
	if err := options.validate(); err != nil {
		return Result{}, err
	}

	result := Result{}
	traceIDs := db.WithContext(ctx).Model(&models.DeviceTopicTrace{}).
		Select("id").Where("created_at < ?", now.Add(-options.TraceRetention)).
		Order("created_at ASC").Limit(options.BatchSize)
	deleted := db.WithContext(ctx).Where("id IN (?)", traceIDs).Delete(&models.DeviceTopicTrace{})
	if deleted.Error != nil {
		return result, fmt.Errorf("delete device topic traces: %w", deleted.Error)
	}
	result.TopicTraces = deleted.RowsAffected

	recordIDs := db.WithContext(ctx).Model(&models.DeviceRecord{}).
		Select("id").Where("created_at < ?", now.Add(-options.RecordRetention)).
		Order("created_at ASC").Limit(options.BatchSize)
	deleted = db.WithContext(ctx).Where("id IN (?)", recordIDs).Delete(&models.DeviceRecord{})
	if deleted.Error != nil {
		return result, fmt.Errorf("delete device records: %w", deleted.Error)
	}
	result.DeviceRecords = deleted.RowsAffected

	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		notificationIDs := tx.Model(&models.OperationNotification{}).
			Select("id").Where("created_at < ?", now.Add(-options.NotificationRetention)).
			Order("created_at ASC").Limit(options.BatchSize)
		reads := tx.Where("notification_id IN (?)", notificationIDs).Delete(&models.OperationNotificationRead{})
		if reads.Error != nil {
			return fmt.Errorf("delete operation notification reads: %w", reads.Error)
		}
		result.NotificationReads = reads.RowsAffected
		notifications := tx.Where("id IN (?)", notificationIDs).Delete(&models.OperationNotification{})
		if notifications.Error != nil {
			return fmt.Errorf("delete operation notifications: %w", notifications.Error)
		}
		result.OperationNotifications = notifications.RowsAffected
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, nil
}
