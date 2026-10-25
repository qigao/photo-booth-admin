package deviceoutbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type classifiedPublishError struct {
	err     error
	network bool
}

func (e classifiedPublishError) Error() string          { return e.err.Error() }
func (e classifiedPublishError) Unwrap() error          { return e.err }
func (e classifiedPublishError) RetryableNetwork() bool { return e.network }

func newOutboxTestDB(t *testing.T) *Service {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))
	service, err := New(db, func(context.Context, string, []byte) error { return nil }, Options{
		MaxPendingCommands: 2,
		TTL:                time.Hour,
	})
	require.NoError(t, err)
	return service
}

func testOutboxMessage(messageID string) Message {
	return Message{
		MessageID:         messageID,
		OperationID:       "operation-a",
		TenantID:          "tenant-a",
		DeviceID:          "station-a",
		Topic:             "booth/groups/great-wall/devices/station-a/camera/command",
		Kind:              "payment_update",
		PayloadJSON:       []byte(`{"schema":"picimpact.station.command.v1","kind":"command","type":"print","message_id":"` + messageID + `","correlation_id":"order-a","payload":{"order_id":"order-a","image_ids":["image-a"]}}`),
		CorrelationID:     "order-a",
		CausationID:       "provider:alipay:txn-a",
		AggregateID:       "payment-a",
		Generation:        "payment-v1",
		AggregateSequence: 1,
	}
}

func TestPrintResendsStablePayloadUntilApplicationResult(t *testing.T) {
	service := newOutboxTestDB(t)
	var published [][]byte
	service.publish = func(_ context.Context, _ string, payload []byte) error {
		published = append(published, append([]byte(nil), payload...))
		return nil
	}
	message := testOutboxMessage("print-retry")
	message.Kind = "print"
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.NoError(t, service.FlushPending(context.Background(), 10))
	require.Len(t, published, 1)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).Where("message_id=?", message.MessageID).Update("sent_at", time.Now().Add(-time.Hour)).Error)
	require.NoError(t, service.FlushPending(context.Background(), 10))
	require.Len(t, published, 2)
	require.Equal(t, published[0], published[1])
	require.NoError(t, service.markApplied(service.db, message.MessageID, "result-1"))
	require.NoError(t, service.FlushPending(context.Background(), 10))
	require.Len(t, published, 2)
}

func TestEnqueueRejectsMissingOperationIdentity(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-without-operation")
	message.OperationID = ""

	_, err := service.Enqueue(nil, message)
	require.ErrorContains(t, err, "operation_id")
}

func TestEnqueueIsIdempotentAndRejectsIdentityConflicts(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("payment-a:success")

	result, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.Equal(t, EnqueueCreated, result)

	result, err = service.Enqueue(nil, message)
	require.NoError(t, err)
	require.Equal(t, EnqueueDuplicate, result)

	conflicting := message
	conflicting.PayloadJSON = []byte(`{"schema":"picimpact.payment.v1","message_id":"payment-a:success","payload":{"status":"failed"}}`)
	_, err = service.Enqueue(nil, conflicting)
	require.Error(t, err)
	require.Contains(t, err.Error(), "conflict")

	var rows []models.DeviceCommandOutbox
	require.NoError(t, service.db.Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, message.OperationID, rows[0].OperationID)
	require.True(t, bytes.Equal(message.PayloadJSON, rows[0].PayloadJSON))
}

func TestEnqueueRejectsCapacityWithoutDroppingPendingCommands(t *testing.T) {
	service := newOutboxTestDB(t)
	_, err := service.Enqueue(nil, testOutboxMessage("message-1"))
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-2"))
	require.NoError(t, err)

	_, err = service.Enqueue(nil, testOutboxMessage("message-3"))
	require.Error(t, err)
	require.Contains(t, err.Error(), "capacity")

	var count int64
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).Count(&count).Error)
	require.Equal(t, int64(2), count)
}

func TestFlushPendingRetriesPublishFailuresThenWaitsForApplicationResult(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))

	message := testOutboxMessage("message-retry")
	var attempts [][]byte
	publishErr := classifiedPublishError{err: errors.New("broker unavailable"), network: true}
	service, err := New(db, func(_ context.Context, _ string, payload []byte) error {
		attempts = append(attempts, append([]byte(nil), payload...))
		if len(attempts) == 1 {
			return publishErr
		}
		return nil
	}, Options{MaxPendingCommands: 10, TTL: time.Hour})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, message)
	require.NoError(t, err)

	require.ErrorIs(t, service.FlushPending(context.Background(), 1), publishErr)
	var stored models.DeviceCommandOutbox
	require.NoError(t, db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxPending, stored.Status)
	require.Equal(t, 1, stored.Attempts)

	require.NoError(t, service.FlushPending(context.Background(), 1))
	require.NoError(t, db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxSent, stored.Status)
	require.Equal(t, 2, stored.Attempts)
	require.Len(t, attempts, 2)
	require.True(t, bytes.Equal(attempts[0], attempts[1]))
	var published map[string]interface{}
	require.NoError(t, json.Unmarshal(attempts[0], &published))
	require.Equal(t, float64(stored.ExpiresAt.Unix()), published["expires_at"])

	require.NoError(t, service.FlushPending(context.Background(), 1))
	require.NoError(t, db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxSent, stored.Status)
	require.Equal(t, 2, stored.Attempts)
	require.Len(t, attempts, 2)
}

func TestFlushPendingClosesTerminalPublishFailureWithoutRetry(t *testing.T) {
	service := newOutboxTestDB(t)
	var publishes atomic.Int32
	var observedReason string
	service.publish = func(context.Context, string, []byte) error {
		publishes.Add(1)
		return classifiedPublishError{err: errors.New("publish not authorized")}
	}
	service.options.OnFailed = func(_ *gorm.DB, messageID, reason string) error {
		require.Equal(t, "message-terminal", messageID)
		observedReason = reason
		return nil
	}
	_, err := service.Enqueue(nil, testOutboxMessage("message-terminal"))
	require.NoError(t, err)

	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "not authorized")
	require.NoError(t, service.FlushPending(context.Background(), 1))

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", "message-terminal").Error)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Equal(t, int32(1), publishes.Load())
	require.Equal(t, 1, stored.Attempts)
	require.Contains(t, observedReason, "not authorized")
}

func TestFlushPendingTreatsUnclassifiedPublishFailureAsTerminal(t *testing.T) {
	service := newOutboxTestDB(t)
	service.publish = func(context.Context, string, []byte) error {
		return errors.New("unknown publisher failure")
	}
	_, err := service.Enqueue(nil, testOutboxMessage("message-unknown-failure"))
	require.NoError(t, err)

	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "unknown publisher failure")

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", "message-unknown-failure").Error)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
}

func TestFlushPendingPublishesDatabaseExpiryInEnvelope(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-with-expiry")
	var published map[string]interface{}
	service.publish = func(_ context.Context, _ string, payload []byte) error {
		return json.Unmarshal(payload, &published)
	}
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.NoError(t, service.FlushPending(context.Background(), 1))

	require.Equal(t, float64(stored.ExpiresAt.Unix()), published["expires_at"])
}

func TestParseTTLUsesTenMinuteDefaultAndRejectsInvalidValues(t *testing.T) {
	ttl, err := ParseTTL("")
	require.NoError(t, err)
	require.Equal(t, 10*time.Minute, ttl)

	ttl, err = ParseTTL("45s")
	require.NoError(t, err)
	require.Equal(t, 45*time.Second, ttl)

	_, err = ParseTTL("forever")
	require.Error(t, err)
	_, err = ParseTTL("0s")
	require.Error(t, err)
}

func TestFlushPendingClosesExpiredCommandWithoutPublishing(t *testing.T) {
	service := newOutboxTestDB(t)
	expiredObserved := false
	service.options.OnFailed = func(_ *gorm.DB, messageID, reason string) error {
		expiredObserved = true
		require.Equal(t, "message-expired", messageID)
		require.Equal(t, CommandExpiredError, reason)
		return nil
	}
	message := testOutboxMessage("message-expired")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", message.MessageID).
		Update("expires_at", time.Now().Add(-time.Second)).Error)

	published := false
	service.publish = func(context.Context, string, []byte) error {
		published = true
		return nil
	}
	require.NoError(t, service.FlushPending(context.Background(), 1))

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.False(t, published)
	require.True(t, expiredObserved)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Equal(t, CommandExpiredError, stored.LastError)
	require.Equal(t, 0, stored.Attempts)
	require.NotNil(t, stored.AppliedAt)
}

func TestFlushPendingExpiresSentWithoutRepublishing(t *testing.T) {
	service := newOutboxTestDB(t)
	expiredObserved := false
	service.options.OnFailed = func(_ *gorm.DB, messageID, reason string) error {
		expiredObserved = true
		require.Equal(t, "message-expired-sent", messageID)
		require.Equal(t, CommandExpiredError, reason)
		return nil
	}
	message := testOutboxMessage("message-expired-sent")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", message.MessageID).
		Updates(map[string]interface{}{
			"status":     models.DeviceCommandOutboxSent,
			"attempts":   1,
			"expires_at": time.Now().Add(-time.Second),
		}).Error)

	published := false
	service.publish = func(context.Context, string, []byte) error {
		published = true
		return nil
	}
	require.NoError(t, service.FlushPending(context.Background(), 1))

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.False(t, published)
	require.True(t, expiredObserved)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Equal(t, CommandExpiredError, stored.LastError)
	require.Equal(t, 1, stored.Attempts)
	require.NotNil(t, stored.AppliedAt)
}

func TestFlushPendingDoesNotLetSentCommandsStarvePending(t *testing.T) {
	service := newOutboxTestDB(t)
	sent := testOutboxMessage("message-sent-oldest")
	_, err := service.Enqueue(nil, sent)
	require.NoError(t, err)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", sent.MessageID).
		Updates(map[string]interface{}{
			"status":     models.DeviceCommandOutboxSent,
			"created_at": time.Now().Add(-time.Hour),
		}).Error)
	pending := testOutboxMessage("message-pending-newer")
	_, err = service.Enqueue(nil, pending)
	require.NoError(t, err)

	var publishes atomic.Int32
	service.publish = func(context.Context, string, []byte) error {
		publishes.Add(1)
		return nil
	}
	require.NoError(t, service.FlushPending(context.Background(), 1))

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", pending.MessageID).Error)
	require.Equal(t, int32(1), publishes.Load())
	require.Equal(t, models.DeviceCommandOutboxSent, stored.Status)
}

func TestFlushPendingRollsBackExpiryWhenObserverFails(t *testing.T) {
	service := newOutboxTestDB(t)
	service.options.OnFailed = func(_ *gorm.DB, _, _ string) error {
		return errors.New("aggregate expiry failed")
	}
	message := testOutboxMessage("message-expiry-rollback")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", message.MessageID).
		Update("expires_at", time.Now().Add(-time.Second)).Error)

	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "aggregate expiry failed")
	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxPending, stored.Status)
}

func TestMarkAppliedIsIdempotentAndRejectsConflictingResult(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-applied")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)

	require.NoError(t, service.MarkApplied(message.MessageID, "result-1"))
	require.NoError(t, service.MarkApplied(message.MessageID, "result-1"))
	err = service.MarkApplied(message.MessageID, "result-2")
	require.Error(t, err)
	require.Contains(t, err.Error(), "conflict")

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxApplied, stored.Status)
	require.Equal(t, "result-1", stored.ResultMessageID)
	require.NotNil(t, stored.AppliedAt)
}

func TestMarkAppliedDoesNotReviveExpiredCommand(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-expired-before-result")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)
	require.NoError(t, service.db.Model(&models.DeviceCommandOutbox{}).
		Where("message_id = ?", message.MessageID).
		Update("expires_at", time.Now().Add(-time.Second)).Error)
	require.NoError(t, service.FlushPending(context.Background(), 1))

	err = service.MarkApplied(message.MessageID, "result-late")
	require.ErrorContains(t, err, "conflict")

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Empty(t, stored.ResultMessageID)
	require.Equal(t, CommandExpiredError, stored.LastError)
}

func TestRecordResultPersistsCanonicalTerminalPayloadAndFailure(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-rejected")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)

	resultJSON := []byte(`{"event_type":"device.command.rejected","command_type":"package_sync","success":false,"error":"checksum mismatch"}`)
	require.NoError(t, service.RecordResult(
		message.MessageID,
		"result-rejected",
		models.DeviceCommandOutboxFailed,
		resultJSON,
		"checksum mismatch",
	))
	require.NoError(t, service.RecordResult(
		message.MessageID,
		"result-rejected",
		models.DeviceCommandOutboxFailed,
		resultJSON,
		"checksum mismatch",
	))

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Equal(t, "result-rejected", stored.ResultMessageID)
	require.JSONEq(t, string(resultJSON), string(stored.ResultJSON))
	require.Equal(t, "checksum mismatch", stored.LastError)
	require.NotNil(t, stored.AppliedAt)

	err = service.RecordResult(
		message.MessageID,
		"result-other",
		models.DeviceCommandOutboxApplied,
		[]byte(`{"event_type":"device.command.applied"}`),
		"",
	)
	require.ErrorContains(t, err, "conflict")
}

func TestRecordResultDoesNotOverwriteConcurrentExpiry(t *testing.T) {
	service := newOutboxTestDB(t)
	message := testOutboxMessage("message-result-expiry-race")
	_, err := service.Enqueue(nil, message)
	require.NoError(t, err)

	var transitioned atomic.Bool
	var transitionErr error
	callbackName := "test:expire_before_result_update"
	require.NoError(t, service.db.Callback().Update().Before("gorm:update").Register(
		callbackName,
		func(tx *gorm.DB) {
			if !transitioned.CompareAndSwap(false, true) {
				return
			}
			transitionErr = tx.Session(&gorm.Session{NewDB: true, SkipHooks: true}).Exec(
				"UPDATE device_command_outboxes SET status = ?, last_error = ? WHERE message_id = ?",
				models.DeviceCommandOutboxFailed, CommandExpiredError, message.MessageID,
			).Error
		},
	))
	t.Cleanup(func() { _ = service.db.Callback().Update().Remove(callbackName) })

	err = service.RecordResult(
		message.MessageID,
		"result-racing",
		models.DeviceCommandOutboxApplied,
		[]byte(`{"event_type":"device.command.applied"}`),
		"",
	)
	require.NoError(t, transitionErr)
	require.ErrorContains(t, err, "conflict")

	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", message.MessageID).Error)
	require.Equal(t, models.DeviceCommandOutboxFailed, stored.Status)
	require.Empty(t, stored.ResultMessageID)
	require.Equal(t, CommandExpiredError, stored.LastError)
}

func TestRegisterReconnectFlushReplaysPendingCommands(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))
	require.NoError(t, Configure(db, func(context.Context, string, []byte) error { return nil }, Options{
		MaxPendingCommands: 10,
		TTL:                time.Hour,
	}))
	_, err = Enqueue(nil, testOutboxMessage("message-reconnect"))
	require.NoError(t, err)

	var reconnectHandler func()
	err = RegisterReconnectFlush(func(handler func()) {
		reconnectHandler = handler
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, reconnectHandler)

	reconnectHandler()
	var stored models.DeviceCommandOutbox
	require.NoError(t, db.First(&stored, "message_id = ?", "message-reconnect").Error)
	require.Equal(t, models.DeviceCommandOutboxSent, stored.Status)
}

func TestRunFlusherWaitsForApplicationResultAfterPublishing(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))
	var publishes atomic.Int32
	require.NoError(t, Configure(db, func(context.Context, string, []byte) error {
		publishes.Add(1)
		return nil
	}, Options{MaxPendingCommands: 10, TTL: time.Hour}))
	_, err = Enqueue(nil, testOutboxMessage("message-periodic"))
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunFlusher(ctx, time.Millisecond, 1, nil)
	}()
	require.Eventually(t, func() bool { return publishes.Load() == 1 }, time.Second,
		time.Millisecond)
	require.Never(t, func() bool { return publishes.Load() > 1 }, 25*time.Millisecond,
		time.Millisecond)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
}

func TestConcurrentFlushesPublishPendingCommandOnce(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var publishes atomic.Int32
	service, err := New(db, func(context.Context, string, []byte) error {
		publishes.Add(1)
		entered <- struct{}{}
		<-release
		return nil
	}, Options{MaxPendingCommands: 10, TTL: time.Hour})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-concurrent-flush"))
	require.NoError(t, err)

	flushErrors := make(chan error, 2)
	go func() { flushErrors <- service.FlushPending(context.Background(), 1) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first flush did not reach publisher")
	}
	secondCtx, cancelSecond := context.WithCancel(context.Background())
	secondStarted := make(chan struct{})
	go func() {
		close(secondStarted)
		flushErrors <- service.FlushPending(secondCtx, 1)
	}()
	<-secondStarted
	cancelSecond()
	require.ErrorIs(t, <-flushErrors, context.Canceled)

	close(release)
	require.NoError(t, <-flushErrors)
	require.Equal(t, int32(1), publishes.Load())
}

func TestFlushPendingContextExpiresWhileWaitingForOwnership(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))

	entered := make(chan struct{})
	release := make(chan struct{})
	service, err := New(db, func(context.Context, string, []byte) error {
		close(entered)
		<-release
		return nil
	}, Options{MaxPendingCommands: 10, TTL: time.Hour})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-flush-ownership-timeout"))
	require.NoError(t, err)

	firstDone := make(chan error, 1)
	go func() { firstDone <- service.FlushPending(context.Background(), 1) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first flush did not reach publisher")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	secondDone := make(chan error, 1)
	go func() { secondDone <- service.FlushPending(ctx, 1) }()
	select {
	case flushErr := <-secondDone:
		require.ErrorIs(t, flushErr, context.DeadlineExceeded)
	case <-time.After(250 * time.Millisecond):
		close(release)
		require.NoError(t, <-firstDone)
		t.Fatal("second flush ignored context while waiting for ownership")
	}

	close(release)
	require.NoError(t, <-firstDone)
}

func TestFlushPendingCancelsBlockedPublish(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}))

	service, err := New(db, func(ctx context.Context, _ string, _ []byte) error {
		<-ctx.Done()
		return ctx.Err()
	}, Options{MaxPendingCommands: 10, TTL: time.Hour})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-publish-timeout"))
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err = service.FlushPending(ctx, 1)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	var stored models.DeviceCommandOutbox
	require.NoError(t, db.First(&stored, "message_id = ?", "message-publish-timeout").Error)
	require.Equal(t, models.DeviceCommandOutboxPending, stored.Status)
	require.Nil(t, stored.SentAt)
}

func TestFlushPendingCommitsSentObserverWithOutboxState(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.DeviceCommandOutbox{}, &models.PrintFulfillment{}))
	require.NoError(t, db.Create(&models.PrintFulfillment{
		ID: "order-a:trident:1", TenantID: "tenant-a", OrderID: "order-a",
		SourceDeviceID: "camera-a", TargetDeviceID: "station-a", TargetOwnerType: models.MQTTPrincipalOwnerStation,
		SourceEventID: "failure-1", CommandMessageID: "message-observed", OperationID: "order-a:print",
		Generation: "fulfillment-v1", AggregateSequence: 1, Status: models.PrintFulfillmentPending,
		Manifest: []byte(`{"schema":"image_mcp.order.v1","order_id":"order-a"}`),
	}).Error)

	service, err := New(db, func(context.Context, string, []byte) error { return nil }, Options{
		MaxPendingCommands: 10,
		TTL:                time.Hour,
		OnSent: func(tx *gorm.DB, messageID string) error {
			return tx.Model(&models.PrintFulfillment{}).
				Where("command_message_id = ? AND status = ?", messageID, models.PrintFulfillmentPending).
				Update("status", models.PrintFulfillmentDispatched).Error
		},
	})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-observed"))
	require.NoError(t, err)
	require.NoError(t, service.FlushPending(context.Background(), 1))

	var command models.DeviceCommandOutbox
	require.NoError(t, db.First(&command, "message_id = ?", "message-observed").Error)
	require.Equal(t, models.DeviceCommandOutboxSent, command.Status)
	var fulfillment models.PrintFulfillment
	require.NoError(t, db.First(&fulfillment, "id = ?", "order-a:trident:1").Error)
	require.Equal(t, models.PrintFulfillmentDispatched, fulfillment.Status)
}

func TestFlushPendingRetriesSentObserverWithoutRepublishing(t *testing.T) {
	var publishes atomic.Int32
	var observerAttempts atomic.Int32
	service, err := New(newOutboxTestDB(t).db, func(context.Context, string, []byte) error {
		publishes.Add(1)
		return nil
	}, Options{
		MaxPendingCommands: 10,
		TTL:                time.Hour,
		OnSent: func(*gorm.DB, string) error {
			if observerAttempts.Add(1) == 1 {
				return errors.New("sent observer unavailable")
			}
			return nil
		},
	})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-observer-retry"))
	require.NoError(t, err)

	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "sent observer unavailable")
	var stored models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stored, "message_id = ?", "message-observer-retry").Error)
	require.Equal(t, models.DeviceCommandOutboxPending, stored.Status)
	require.NotNil(t, stored.SentAt)
	require.Equal(t, int32(1), publishes.Load())

	require.NoError(t, service.FlushPending(context.Background(), 1))
	require.NoError(t, service.db.First(&stored, "message_id = ?", "message-observer-retry").Error)
	require.Equal(t, models.DeviceCommandOutboxSent, stored.Status)
	require.Equal(t, int32(1), publishes.Load())
	require.Equal(t, int32(2), observerAttempts.Load())
}

func TestFlushPendingContinuesPastFailedSentObserver(t *testing.T) {
	var publishes atomic.Int32
	service, err := New(newOutboxTestDB(t).db, func(context.Context, string, []byte) error {
		publishes.Add(1)
		return nil
	}, Options{
		MaxPendingCommands: 10,
		TTL:                time.Hour,
		OnSent: func(_ *gorm.DB, messageID string) error {
			if messageID == "message-observer-stuck" {
				return errors.New("sent observer permanently unavailable")
			}
			return nil
		},
	})
	require.NoError(t, err)
	_, err = service.Enqueue(nil, testOutboxMessage("message-observer-stuck"))
	require.NoError(t, err)
	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "sent observer permanently unavailable")
	require.Equal(t, int32(1), publishes.Load())

	_, err = service.Enqueue(nil, testOutboxMessage("message-pending-independent"))
	require.NoError(t, err)
	require.ErrorContains(t, service.FlushPending(context.Background(), 1), "sent observer permanently unavailable")
	require.Equal(t, int32(2), publishes.Load())

	var stuck models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&stuck, "message_id = ?", "message-observer-stuck").Error)
	require.Equal(t, models.DeviceCommandOutboxPending, stuck.Status)
	require.NotNil(t, stuck.SentAt)
	var independent models.DeviceCommandOutbox
	require.NoError(t, service.db.First(&independent, "message_id = ?", "message-pending-independent").Error)
	require.Equal(t, models.DeviceCommandOutboxSent, independent.Status)
}
