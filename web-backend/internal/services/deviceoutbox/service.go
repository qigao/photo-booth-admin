package deviceoutbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/metrics"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/observability"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	DefaultMaxPendingCommands       = 10000
	DefaultFlushBatchSize           = 100
	DefaultTTL                      = 10 * time.Minute
	DefaultFlushTimeout             = 10 * time.Second
	DefaultFlushInterval            = time.Second
	DefaultApplicationRetryInterval = 30 * time.Second
	CommandExpiredError             = "device command expired before application result"
	MaintenanceAuthorizationRevoked = "station maintenance authorization revoked"
)

type PublishFunc func(ctx context.Context, topic string, payload []byte) error
type SentObserver func(tx *gorm.DB, messageID string) error
type FailedObserver func(tx *gorm.DB, messageID, reason string) error

type retryableNetworkError interface {
	RetryableNetwork() bool
}

type Options struct {
	ApplicationRetryInterval time.Duration
	MaxPendingCommands       int
	TTL                      time.Duration
	OnSent                   SentObserver
	OnFailed                 FailedObserver
	AuthorizeMaintenance     func(context.Context, models.DeviceCommandOutbox) (bool, error)
}

type Message struct {
	MessageID         string
	OperationID       string
	TenantID          string
	DeviceID          string
	Topic             string
	Kind              string
	PayloadJSON       []byte
	CorrelationID     string
	CausationID       string
	AggregateID       string
	Generation        string
	AggregateSequence uint64
	ExpiresAt         time.Time
}

type EnqueueResult string

const (
	EnqueueCreated   EnqueueResult = "created"
	EnqueueDuplicate EnqueueResult = "duplicate"
)

type Service struct {
	db        *gorm.DB
	publish   PublishFunc
	options   Options
	flushGate chan struct{}
}

var (
	defaultMu      sync.RWMutex
	defaultService *Service
)

func New(db *gorm.DB, publish PublishFunc, options Options) (*Service, error) {
	if db == nil {
		return nil, errors.New("device command outbox database is required")
	}
	if publish == nil {
		return nil, errors.New("device command outbox publisher is required")
	}
	if options.MaxPendingCommands <= 0 {
		options.MaxPendingCommands = DefaultMaxPendingCommands
	}
	if options.ApplicationRetryInterval <= 0 {
		options.ApplicationRetryInterval = DefaultApplicationRetryInterval
	}
	if options.TTL <= 0 {
		options.TTL = DefaultTTL
	}
	return &Service{db: db, publish: publish, options: options, flushGate: make(chan struct{}, 1)}, nil
}

func ParseTTL(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultTTL, nil
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse device command TTL: %w", err)
	}
	if ttl <= 0 {
		return 0, errors.New("device command TTL must be positive")
	}
	return ttl, nil
}

func Configure(db *gorm.DB, publish PublishFunc, options Options) error {
	service, err := New(db, publish, options)
	if err != nil {
		return err
	}
	defaultMu.Lock()
	defaultService = service
	defaultMu.Unlock()
	return nil
}

func Enqueue(tx *gorm.DB, message Message) (EnqueueResult, error) {
	service, err := configuredService()
	if err != nil {
		return "", err
	}
	return service.Enqueue(tx, message)
}

func FlushPending(ctx context.Context, limit int) error {
	service, err := configuredService()
	if err != nil {
		return err
	}
	return service.FlushPending(ctx, limit)
}

func MarkApplied(messageID, resultMessageID string) error {
	service, err := configuredService()
	if err != nil {
		return err
	}
	return service.markApplied(service.db, messageID, resultMessageID)
}

func MarkAppliedTx(tx *gorm.DB, messageID, resultMessageID string) error {
	service, err := configuredService()
	if err != nil {
		return err
	}
	if tx == nil {
		return errors.New("device command outbox transaction is required")
	}
	return service.markApplied(tx, messageID, resultMessageID)
}

func RecordResultTx(tx *gorm.DB, messageID, resultMessageID, status string, resultJSON []byte, lastError string) error {
	service, err := configuredService()
	if err != nil {
		return err
	}
	if tx == nil {
		return errors.New("device command outbox transaction is required")
	}
	return service.recordResult(tx, messageID, resultMessageID, status, resultJSON, lastError)
}

func RegisterReconnectFlush(register func(func()), onError func(error)) error {
	if register == nil {
		return errors.New("device command outbox reconnect registrar is required")
	}
	if _, err := configuredService(); err != nil {
		return err
	}
	register(func() {
		ctx, cancel := context.WithTimeout(context.Background(), DefaultFlushTimeout)
		defer cancel()
		if err := FlushPending(ctx, DefaultFlushBatchSize); err != nil && onError != nil {
			onError(err)
		}
	})
	return nil
}

func RunFlusher(ctx context.Context, interval time.Duration, limit int,
	onError func(error)) error {
	service, err := configuredService()
	if err != nil {
		return err
	}
	if ctx == nil {
		return errors.New("device command outbox flusher context is required")
	}
	if interval <= 0 {
		return errors.New("device command outbox flush interval must be positive")
	}
	if limit <= 0 {
		limit = DefaultFlushBatchSize
	}

	flush := func() {
		flushCtx, cancel := context.WithTimeout(ctx, DefaultFlushTimeout)
		defer cancel()
		if flushErr := service.FlushPending(flushCtx, limit); flushErr != nil &&
			onError != nil && !errors.Is(flushErr, context.Canceled) {
			onError(flushErr)
		}
	}

	flush()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			flush()
		}
	}
}

func configuredService() (*Service, error) {
	defaultMu.RLock()
	service := defaultService
	defaultMu.RUnlock()
	if service == nil {
		return nil, errors.New("device command outbox is not configured")
	}
	return service, nil
}

func (s *Service) Enqueue(tx *gorm.DB, message Message) (EnqueueResult, error) {
	if err := validateMessage(message); err != nil {
		return "", err
	}
	db := tx
	if db == nil {
		db = s.db
	}

	var existing models.DeviceCommandOutbox
	err := db.First(&existing, "message_id = ?", message.MessageID).Error
	if err == nil {
		if !sameMessage(existing, message) {
			return "", fmt.Errorf("device command outbox conflict for message_id %q", message.MessageID)
		}
		return EnqueueDuplicate, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", fmt.Errorf("load device command outbox message: %w", err)
	}

	var pending int64
	if err := db.Model(&models.DeviceCommandOutbox{}).
		Where("status IN ?", []string{models.DeviceCommandOutboxPending, models.DeviceCommandOutboxSent}).
		Count(&pending).Error; err != nil {
		return "", fmt.Errorf("count pending device commands: %w", err)
	}
	if pending >= int64(s.options.MaxPendingCommands) {
		return "", fmt.Errorf("device command outbox capacity exceeded: max=%d", s.options.MaxPendingCommands)
	}

	now := time.Now()
	expiresAt := now.Add(s.options.TTL)
	if !message.ExpiresAt.IsZero() && message.ExpiresAt.Before(expiresAt) {
		expiresAt = message.ExpiresAt
	}
	if expiresAt.Unix() <= now.Unix() {
		return "", errors.New("command expiry must be in the future")
	}
	record := models.DeviceCommandOutbox{
		MessageID: message.MessageID, OperationID: message.OperationID,
		TenantID: message.TenantID, DeviceID: message.DeviceID,
		Topic: message.Topic, Kind: message.Kind,
		PayloadJSON:   datatypes.JSON(append([]byte(nil), message.PayloadJSON...)),
		CorrelationID: message.CorrelationID, CausationID: message.CausationID,
		AggregateID: message.AggregateID, Generation: message.Generation,
		AggregateSequence: message.AggregateSequence,
		Status:            models.DeviceCommandOutboxPending, ExpiresAt: expiresAt,
	}
	if err := db.Create(&record).Error; err != nil {
		return "", fmt.Errorf("create device command outbox message: %w", err)
	}
	if tx == nil {
		s.refreshDepth(db)
	}
	return EnqueueCreated, nil
}

func (s *Service) FlushPending(ctx context.Context, limit int) error {
	requestedAt := time.Now()
	if ctx == nil {
		return errors.New("device command outbox flush context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.refreshDepth(nil)
	select {
	case s.flushGate <- struct{}{}:
		defer func() { <-s.flushGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	ownedAt := time.Now()

	if limit <= 0 {
		limit = DefaultFlushBatchSize
	}
	cutoff := time.Now()
	if err := s.expireOpenCommands(ctx, cutoff, limit); err != nil {
		return err
	}
	flushErr := s.finalizePublishedCommands(ctx, cutoff, limit)
	var retryIDs []string
	if err := s.db.WithContext(ctx).Model(&models.DeviceCommandOutbox{}).
		Where("status = ? AND (kind = ? OR generation = ?) AND sent_at <= ? AND expires_at > ?",
			models.DeviceCommandOutboxSent, "print", devicecommand.MaintenanceGeneration, cutoff.Add(-s.options.ApplicationRetryInterval), cutoff).
		Order("sent_at ASC").Limit(limit).Pluck("id", &retryIDs).Error; err != nil {
		return errors.Join(flushErr, fmt.Errorf("load unconfirmed device commands: %w", err))
	}
	if len(retryIDs) != 0 {
		if err := s.db.WithContext(ctx).Model(&models.DeviceCommandOutbox{}).
			Where("id IN ? AND status = ?", retryIDs, models.DeviceCommandOutboxSent).
			Updates(map[string]interface{}{"status": models.DeviceCommandOutboxPending, "sent_at": nil}).Error; err != nil {
			return errors.Join(flushErr, fmt.Errorf("schedule unconfirmed device commands: %w", err))
		}
	}

	var records []models.DeviceCommandOutbox
	if err := s.db.WithContext(ctx).
		Where("status = ? AND sent_at IS NULL AND expires_at > ?", models.DeviceCommandOutboxPending, cutoff).
		Order("created_at ASC").Limit(limit).Find(&records).Error; err != nil {
		return errors.Join(flushErr, fmt.Errorf("load pending device commands: %w", err))
	}
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return errors.Join(flushErr, err)
		}
		if !record.ExpiresAt.After(time.Now()) {
			if err := s.expireCommand(ctx, record, time.Now()); err != nil {
				return errors.Join(flushErr, err)
			}
			continue
		}
		if record.Generation == devicecommand.MaintenanceGeneration {
			var authorized bool
			if s.options.AuthorizeMaintenance != nil {
				var err error
				authorized, err = s.options.AuthorizeMaintenance(ctx, record)
				if err != nil {
					return errors.Join(flushErr, err)
				}
			}
			if !authorized {
				if err := s.failCommand(ctx, record, time.Now(), MaintenanceAuthorizationRevoked, false); err != nil {
					return errors.Join(flushErr, err)
				}
				continue
			}
		}
		publishAt := time.Now()
		payload, err := mqttprotocol.EncodeOutbound(record.PayloadJSON, record.CreatedAt, record.ExpiresAt)
		if err == nil {
			err = s.publish(ctx, record.Topic, payload)
		}
		if record.Kind == "order.ready" || record.Kind == "payment_update" || record.Kind == "order.failed" {
			observability.LogEvent("payment.outbox_publish", map[string]any{
				"message_id": record.MessageID, "kind": record.Kind,
				"outbox_age_ms": publishAt.Sub(record.CreatedAt).Milliseconds(),
				"flush_wait_ms": ownedAt.Sub(requestedAt).Milliseconds(),
				"publish_ms":    time.Since(publishAt).Milliseconds(), "success": err == nil})
		}
		now := time.Now()
		updates := map[string]interface{}{"attempts": record.Attempts + 1, "updated_at": now}
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return errors.Join(flushErr, ctx.Err())
			}
			if isRetryableNetworkError(err) {
				updates["last_error"] = err.Error()
				if updateErr := s.db.WithContext(ctx).Model(&models.DeviceCommandOutbox{}).
					Where("id = ? AND status = ? AND sent_at IS NULL", record.ID, models.DeviceCommandOutboxPending).
					Updates(updates).Error; updateErr != nil {
					return errors.Join(flushErr, fmt.Errorf("record device command publish failure: %w", updateErr))
				}
				return errors.Join(flushErr, err)
			}
			reason := "device command publish failed permanently: " + err.Error()
			if failErr := s.failCommand(ctx, record, now, reason, true); failErr != nil {
				return errors.Join(flushErr, err, failErr)
			}
			flushErr = errors.Join(flushErr, err)
			continue
		}
		updates["sent_at"] = now
		updates["last_error"] = ""
		updateResult := s.db.WithContext(ctx).Model(&models.DeviceCommandOutbox{}).
			Where("id = ? AND status = ? AND sent_at IS NULL", record.ID, models.DeviceCommandOutboxPending).
			Updates(updates)
		if updateResult.Error != nil {
			return errors.Join(flushErr, fmt.Errorf("record device command broker acknowledgement: %w", updateResult.Error))
		}
		if updateResult.RowsAffected == 0 {
			continue
		}
		record.SentAt = &now
		record.Attempts++
		if err := s.finalizeSentCommand(ctx, record); err != nil {
			flushErr = errors.Join(flushErr, err)
		}
	}
	return flushErr
}

func (s *Service) finalizePublishedCommands(ctx context.Context, cutoff time.Time, limit int) error {
	var records []models.DeviceCommandOutbox
	if err := s.db.WithContext(ctx).Where(
		"status = ? AND sent_at IS NOT NULL AND expires_at > ?",
		models.DeviceCommandOutboxPending, cutoff,
	).Order("sent_at ASC").Limit(limit).Find(&records).Error; err != nil {
		return fmt.Errorf("load published device commands awaiting local commit: %w", err)
	}
	var finalizeErr error
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return errors.Join(finalizeErr, err)
		}
		if err := s.finalizeSentCommand(ctx, record); err != nil {
			finalizeErr = errors.Join(finalizeErr, err)
		}
	}
	return finalizeErr
}

func (s *Service) finalizeSentCommand(ctx context.Context, record models.DeviceCommandOutbox) error {
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.DeviceCommandOutbox{}).
			Where("id = ? AND status = ? AND sent_at IS NOT NULL", record.ID, models.DeviceCommandOutboxPending).
			Updates(map[string]interface{}{
				"status": models.DeviceCommandOutboxSent, "last_error": "", "updated_at": time.Now(),
			})
		if result.Error != nil {
			return fmt.Errorf("mark device command sent: %w", result.Error)
		}
		if result.RowsAffected == 0 || s.options.OnSent == nil {
			return nil
		}
		if err := s.options.OnSent(tx, record.MessageID); err != nil {
			return fmt.Errorf("apply device command sent observer: %w", err)
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

func (s *Service) expireOpenCommands(ctx context.Context, cutoff time.Time, limit int) error {
	var records []models.DeviceCommandOutbox
	if err := s.db.WithContext(ctx).Where("status IN ? AND expires_at <= ?", []string{
		models.DeviceCommandOutboxPending,
		models.DeviceCommandOutboxSent,
	}, cutoff).Order("expires_at ASC").Limit(limit).Find(&records).Error; err != nil {
		return fmt.Errorf("load expired device commands: %w", err)
	}
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.expireCommand(ctx, record, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) expireCommand(ctx context.Context, record models.DeviceCommandOutbox, now time.Time) error {
	return s.failCommand(ctx, record, now, CommandExpiredError, false)
}

func (s *Service) failCommand(ctx context.Context, record models.DeviceCommandOutbox, now time.Time,
	reason string, incrementAttempts bool) error {
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updates := map[string]interface{}{
			"status": models.DeviceCommandOutboxFailed, "last_error": reason,
			"applied_at": now, "updated_at": now,
		}
		if incrementAttempts {
			updates["attempts"] = record.Attempts + 1
		}
		result := tx.Model(&models.DeviceCommandOutbox{}).
			Where("id = ? AND status IN ?", record.ID, []string{
				models.DeviceCommandOutboxPending,
				models.DeviceCommandOutboxSent,
			}).
			Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil
		}
		metrics.ObserveCommandCompleted("failed")
		if s.options.OnFailed == nil {
			return nil
		}
		return s.options.OnFailed(tx, record.MessageID, reason)
	}); err != nil {
		return fmt.Errorf("fail device command: %w", err)
	}
	return nil
}

func isRetryableNetworkError(err error) bool {
	var classified retryableNetworkError
	return errors.As(err, &classified) && classified.RetryableNetwork()
}

func (s *Service) MarkApplied(messageID, resultMessageID string) error {
	return s.markApplied(s.db, messageID, resultMessageID)
}

func (s *Service) RecordResult(messageID, resultMessageID, status string, resultJSON []byte, lastError string) error {
	return s.recordResult(s.db, messageID, resultMessageID, status, resultJSON, lastError)
}

func (s *Service) recordResult(db *gorm.DB, messageID, resultMessageID, status string, resultJSON []byte, lastError string) error {
	messageID = strings.TrimSpace(messageID)
	resultMessageID = strings.TrimSpace(resultMessageID)
	lastError = strings.TrimSpace(lastError)
	if messageID == "" || resultMessageID == "" {
		return errors.New("message_id and result_message_id are required")
	}
	if status != models.DeviceCommandOutboxApplied && status != models.DeviceCommandOutboxFailed && status != models.DeviceCommandOutboxUncertain {
		return fmt.Errorf("unsupported device command terminal status %q", status)
	}
	if len(resultJSON) == 0 || !json.Valid(resultJSON) {
		return errors.New("device command result must be valid JSON")
	}

	var record models.DeviceCommandOutbox
	if err := db.First(&record, "message_id = ?", messageID).Error; err != nil {
		return fmt.Errorf("load device command for result: %w", err)
	}
	if record.Status == models.DeviceCommandOutboxApplied || record.Status == models.DeviceCommandOutboxFailed || record.Status == models.DeviceCommandOutboxUncertain {
		if sameTerminalResult(record, resultMessageID, status, resultJSON, lastError) {
			return nil
		}
		return fmt.Errorf("device command result conflict for message_id %q", messageID)
	}

	now := time.Now()
	result := db.Model(&models.DeviceCommandOutbox{}).
		Where("id = ? AND status IN ?", record.ID, []string{
			models.DeviceCommandOutboxPending,
			models.DeviceCommandOutboxSent,
		}).Updates(map[string]interface{}{
		"status": status, "result_message_id": resultMessageID,
		"result_json": datatypes.JSON(append([]byte(nil), resultJSON...)),
		"applied_at":  now, "last_error": lastError,
	})
	if result.Error != nil {
		return fmt.Errorf("record device command result: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		metrics.ObserveCommandCompleted(status)
		return nil
	}
	var current models.DeviceCommandOutbox
	if err := db.First(&current, "id = ?", record.ID).Error; err != nil {
		return fmt.Errorf("reload device command after concurrent result: %w", err)
	}
	if sameTerminalResult(current, resultMessageID, status, resultJSON, lastError) {
		return nil
	}
	return fmt.Errorf("device command result conflict for message_id %q", messageID)
}

func sameTerminalResult(record models.DeviceCommandOutbox, resultMessageID, status string, resultJSON []byte, lastError string) bool {
	return record.Status == status && record.ResultMessageID == resultMessageID &&
		bytes.Equal(record.ResultJSON, resultJSON) && record.LastError == lastError
}

func (s *Service) markApplied(db *gorm.DB, messageID, resultMessageID string) error {
	messageID = strings.TrimSpace(messageID)
	resultMessageID = strings.TrimSpace(resultMessageID)
	if messageID == "" || resultMessageID == "" {
		return errors.New("message_id and result_message_id are required")
	}
	var record models.DeviceCommandOutbox
	if err := db.First(&record, "message_id = ?", messageID).Error; err != nil {
		return fmt.Errorf("load device command for result: %w", err)
	}
	if record.Status == models.DeviceCommandOutboxApplied {
		if record.ResultMessageID == resultMessageID {
			return nil
		}
		return fmt.Errorf("device command result conflict for message_id %q", messageID)
	}
	if record.Status == models.DeviceCommandOutboxFailed {
		return fmt.Errorf("device command result conflict for message_id %q", messageID)
	}
	now := time.Now()
	result := db.Model(&models.DeviceCommandOutbox{}).
		Where("id = ? AND status IN ?", record.ID, []string{
			models.DeviceCommandOutboxPending,
			models.DeviceCommandOutboxSent,
		}).Updates(map[string]interface{}{
		"status": models.DeviceCommandOutboxApplied, "result_message_id": resultMessageID,
		"applied_at": now, "last_error": "",
	})
	if result.Error != nil {
		return fmt.Errorf("mark device command applied: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("device command result conflict for message_id %q", messageID)
	}
	metrics.ObserveCommandCompleted("applied")
	return nil
}

func (s *Service) refreshDepth(db *gorm.DB) {
	if s == nil {
		return
	}
	if db == nil {
		db = s.db
	}
	if db == nil {
		return
	}
	var depth int64
	if err := db.Model(&models.DeviceCommandOutbox{}).
		Where("status IN ?", []string{models.DeviceCommandOutboxPending, models.DeviceCommandOutboxSent}).
		Count(&depth).Error; err == nil {
		metrics.SetOutboxDepth(depth)
	}
}

func validateMessage(message Message) error {
	if strings.TrimSpace(message.MessageID) == "" || strings.TrimSpace(message.OperationID) == "" ||
		strings.TrimSpace(message.TenantID) == "" ||
		strings.TrimSpace(message.DeviceID) == "" || strings.TrimSpace(message.Topic) == "" ||
		strings.TrimSpace(message.Kind) == "" {
		return errors.New("device command message_id, operation_id, tenant_id, device_id, topic and kind are required")
	}
	if len(message.PayloadJSON) == 0 || !json.Valid(message.PayloadJSON) {
		return errors.New("device command payload must be valid JSON")
	}
	return nil
}

func sameMessage(existing models.DeviceCommandOutbox, message Message) bool {
	return existing.OperationID == message.OperationID &&
		existing.TenantID == message.TenantID && existing.DeviceID == message.DeviceID &&
		existing.Topic == message.Topic && existing.Kind == message.Kind &&
		bytes.Equal(existing.PayloadJSON, message.PayloadJSON) &&
		existing.CorrelationID == message.CorrelationID && existing.CausationID == message.CausationID &&
		existing.AggregateID == message.AggregateID && existing.Generation == message.Generation &&
		existing.AggregateSequence == message.AggregateSequence
}
