package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/observability"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/besscroft/picimpact/backend/internal/services/rules"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type stationStatusPayload struct {
	Schema            string                 `json:"schema"`
	Kind              string                 `json:"kind"`
	Source            string                 `json:"source"`
	Category          string                 `json:"category"`
	EventType         string                 `json:"event_type"`
	Status            string                 `json:"status"`
	Timestamp         int64                  `json:"timestamp"`
	Payload           map[string]interface{} `json:"payload"`
	Data              map[string]interface{} `json:"data"`
	Correlation       map[string]interface{} `json:"correlation"`
	PaymentID         string                 `json:"payment_id"`
	OrderID           string                 `json:"order_id"`
	Provider          string                 `json:"provider"`
	ExternalID        string                 `json:"external_id"`
	Transaction       string                 `json:"transaction_id"`
	Message           string                 `json:"message"`
	MessageID         string                 `json:"message_id"`
	OperationID       string                 `json:"operation_id"`
	CorrelationID     string                 `json:"correlation_id"`
	CausationID       string                 `json:"causation_id"`
	AggregateID       string                 `json:"aggregate_id"`
	Generation        string                 `json:"generation"`
	AggregateSequence uint64                 `json:"aggregate_sequence"`
}

func StartStationStatusConsumer() error {
	return startStationMessageConsumer(nil, handleStationStatusMessage)
}

func StartBusinessMQTTConsumer() error {
	return startStationMessageConsumer(acceptBusinessMQTTPayload, handleBusinessMQTTMessage)
}

func startStationMessageConsumer(accept func([]byte) bool, handler func(string, []byte)) error {
	if messaging.GlobalMQTT == nil {
		return errors.New("MQTT service unavailable")
	}
	topics, _, err := mqttsync.BackendServiceAccountTopicFilters(database.ConfigDB)
	if err != nil {
		return err
	}
	if err := messaging.GlobalMQTT.ReplaceFilteredSubscriptions(topics, accept, handler); err != nil {
		return fmt.Errorf("refresh MQTT status consumer subscriptions: %w", err)
	}
	for _, topic := range topics {
		log.Printf("MQTT consumer configured for %s", topic)
	}
	return nil
}

func businessInboundMessage(wire mqttprotocol.Envelope) bool {
	switch wire.Kind {
	case "command":
		return wire.Name == "order.create"
	case "action":
		switch wire.Name {
		case "photo.capture", "photo.select", "photo.deselect", "checkout.start":
			return true
		}
	case "result":
		return wire.Name == "print.submit" || wire.Name == "print.fulfill"
	case "event":
		switch wire.Name {
		case "photo.captured", "photo.prepare", "photo.thumbnail_uploaded", "photo.original_uploaded",
			"order.ready_applied", "payment.applied", "payment.failure_applied", "print.completed", "print.failed":
			return true
		}
	case "telemetry":
		return wire.Name == "payment.observed"
	}
	return false
}

func BusinessMQTTDispatch(payload []byte) error {
	wire, err := mqttprotocol.Decode(payload)
	if err != nil {
		return err
	}
	switch wire.Kind {
	case "result":
		if wire.Name == "order.create" {
			return nil
		}
	case "event":
		switch wire.Name {
		case "payment.pending", "payment.completed", "payment.failed", "payment.refunded":
			return nil
		}
	case "command":
		if wire.Name == "print.submit" || wire.Name == "print.fulfill" {
			return nil
		}
	}
	return errors.New("message is outside the Admin business MQTT scope")
}

func acceptBusinessMQTTPayload(payload []byte) bool {
	wire, err := mqttprotocol.Decode(payload)
	if err != nil {
		log.Printf("Ignoring invalid Retro MQTT message: %v", err)
		return false
	}
	return businessInboundMessage(wire)
}

func handleBusinessMQTTMessage(topic string, payload []byte) {
	if err := processRecordedStationEvent(topic, payload, false); err != nil {
		log.Printf("Failed to process Retro business message: %v", err)
	}
}

func handleStationStatusMessage(topic string, payload []byte) {
	if err := processAndAckStationEvent(topic, payload); err != nil {
		log.Printf("Failed to process station status event topic=%s: %v", topic, err)
		return
	}
	BroadcastDeviceRuntimeToRealtime(topic, payload)
}

func processAndAckStationEvent(topic string, payload []byte) error {
	return processRecordedStationEvent(topic, payload, true)
}

func processRecordedStationEvent(topic string, payload []byte, applyRuntime bool) error {
	startedAt := time.Now()
	record, shouldAck, err := processDeviceRecordMessage(topic, payload)
	if err != nil {
		return err
	}
	event, err := decodeRuntimeV3(topic, payload)
	if err != nil {
		return err
	}
	view, err := marshalRuntimeView(event)
	if err != nil {
		return err
	}
	recordAt := time.Now()
	if err := processStationEvent(topic, view, applyRuntime); err != nil {
		return err
	}
	preparedAt := time.Now()
	err = publishProcessedDeviceRecordACK(record, shouldAck)
	if event.EventType == "order.add_request" {
		observability.LogEvent("payment.checkout_processed", map[string]any{
			"message_id": event.MessageID, "record_ms": recordAt.Sub(startedAt).Milliseconds(),
			"prepare_ms":         preparedAt.Sub(recordAt).Milliseconds(),
			"application_ack_ms": time.Since(preparedAt).Milliseconds(), "ack_success": err == nil})
	}
	return err
}

func processRuntimeSnapshot(topic string, payload []byte) error {
	return processStationEvent(topic, payload, true)
}

func processStationEvent(topic string, payload []byte, applyRuntime bool) error {
	if database.DB == nil {
		return errors.New("application database is not initialized")
	}

	parsedTopic, owner, ok, err := resolveInboundDeviceEvent(topic)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("invalid device runtime topic: %s", topic)
	}

	var event stationStatusPayload
	if err := json.Unmarshal(payload, &event); err != nil {
		return err
	}
	if event.Schema != "picimpact.device.v2" {
		return errors.New("unsupported internal runtime schema")
	}
	if event.Kind != "event" || event.EventType == "" {
		return errors.New("internal event_type required")
	}
	if parsedTopic.Suffix == mqttprotocol.SuffixTridentEvent &&
		(event.EventType == "photo.prepare" || event.EventType == "photo.thumbnail_uploaded" || event.EventType == "photo.original_uploaded") {
		return handleCameraPhotoEvent(owner, event)
	}

	if parsedTopic.Suffix == mqttprotocol.SuffixCameraEvent &&
		strings.EqualFold(event.EventType, "order.add_request") {
		if err := handleDeviceOrderAddRequest(owner, event); err != nil {
			return fmt.Errorf("handle device order add request: %w", err)
		}
	}

	status, details := normalizeDeviceRuntimePayload(event)

	if parsedTopic.Suffix == mqttprotocol.SuffixCameraEvent {
		eventType := strings.ToLower(detailString(details, "event_type"))
		switch eventType {
		case "order.ready.applied":
			if err := reconcileCameraCommandApplication(owner, details, "order.ready"); err != nil {
				return err
			}
		case "payment.complete.applied", "payment.failed":
			if err := reconcileCameraCommandApplication(owner, details, "payment_update"); err != nil {
				return err
			}
		}
		if eventType == "print.invoke.rejected" || eventType == "print.observed.failed" {
			if err := handleCameraPrintFailure(owner, event, details); err != nil {
				return err
			}
			requestDeviceCommandFlush()
		}
	}
	if parsedTopic.Suffix == mqttprotocol.SuffixTridentEvent {
		eventType := strings.ToLower(detailString(details, "event_type"))
		if detailString(details, "command_type") == "print.fulfillment.requested" && strings.HasPrefix(eventType, "device.command.") {
			status := detailString(details, "result")
			if status == "accepted" {
				return MarkPrintFulfillmentDispatched(database.DB, detailString(details, "causation_id"))
			}
			outcome := "print.invoke.rejected"
			if status == "succeeded" {
				outcome = "print.invoke.accepted"
			}
			if status == "uncertain" {
				outcome = "print.invoke.uncertain"
			}
			details["event_type"] = outcome
			details["v3_result_status"] = status
			return reconcilePrintFulfillmentReport(owner, details)
		}

		if strings.HasPrefix(eventType, "device.command.") {
			if event.Schema != "picimpact.device.v2" || event.Kind != "event" {
				return errors.New("canonical device command fact requires picimpact.device.v2 event envelope")
			}
			if err := reconcileStationCommandApplication(owner, eventType, details); err != nil {
				return err
			}
		}
		if eventType == "print.invoke.accepted" || eventType == "print.invoke.rejected" ||
			eventType == "print.invoke.uncertain" {
			if err := reconcilePrintFulfillmentReport(owner, details); err != nil {
				return err
			}
		}
	}

	if !applyRuntime {
		return reconcilePrintDeliveryReport(owner.TenantID, owner.OwnerID, details)
	}
	seenAt := time.Now()
	if event.Timestamp > 0 {
		seenAt = time.Unix(event.Timestamp, 0)
	}

	updates := map[string]interface{}{
		"last_seen": seenAt,
	}
	if status != "" && shouldApplyStationRuntimeStatus(parsedTopic.Suffix, event) {
		updates["status"] = status
	}

	runtimeModel := any(&models.Station{})
	if owner.OwnerType == models.MQTTPrincipalOwnerPrinter {
		runtimeModel = &models.PrinterDevice{}
	}
	if err := database.DB.Model(runtimeModel).
		Where("id = ? AND tenant_id = ? AND (last_seen IS NULL OR last_seen <= ?)", owner.OwnerID, owner.TenantID, seenAt).
		Where("status NOT IN ?", []string{"disabled", "blocked"}).Updates(updates).Error; err != nil {
		return fmt.Errorf("failed to update station runtime state: %w", err)
	}
	if err := evaluateRuntimeAlert(owner, event, status, details); err != nil {
		// Rules are a platform-configurable extension point. A malformed rule
		// must never make MQTT acknowledgement fail, so retain the event state
		// and log the rule error instead.
		log.Printf("failed to evaluate device alert rule tenant=%s device=%s: %v", owner.TenantID, owner.OwnerID, err)
	}

	if err := reconcilePrintDeliveryReport(owner.TenantID, owner.OwnerID, details); err != nil {
		return err
	}
	return nil
}

func evaluateRuntimeAlert(owner resourcescope.DeviceOwner, event stationStatusPayload, status string, details map[string]interface{}) error {
	if !database.DB.Migrator().HasTable(&models.OperationAlert{}) {
		return nil
	}
	message := strings.TrimSpace(event.Message)
	if message == "" {
		message = detailString(details, "message")
	}
	fact := rules.DefaultFact(event.EventType, event.Category, status, message, event.Source)
	contents := []string{""}
	if database.DB.Migrator().HasTable(&models.AlertRule{}) {
		var configured []models.AlertRule
		if err := database.DB.Where("tenant_id IN ? AND enabled = ?", []string{owner.TenantID, ""}, true).
			Order("CASE WHEN tenant_id = '' THEN 1 ELSE 0 END, created_at ASC, id ASC").Find(&configured).Error; err != nil {
			return err
		}
		if len(configured) > 0 {
			contents = make([]string, 0, len(configured))
			for _, rule := range configured {
				contents = append(contents, rule.Content)
			}
		}
	}
	type match struct{ kind, reason string }
	var matches []match
	seenKinds := make(map[string]bool)
	for _, content := range contents {
		candidate := *fact
		if err := rules.Evaluate(content, &candidate); err != nil {
			if content != "" {
				continue
			}
			return err
		}
		if !candidate.Alert {
			continue
		}
		kind := strings.TrimSpace(candidate.AlertKind)
		if kind == "" {
			kind = "device_fault"
		}
		if seenKinds[kind] {
			continue
		}
		reason := strings.TrimSpace(candidate.AlertReason)
		if reason == "" {
			reason = message
		}
		matches = append(matches, match{kind, reason})
		seenKinds[kind] = true
	}
	if len(matches) == 0 {
		return nil
	}
	locationID, deviceName := "", owner.DeviceName
	if owner.OwnerType == models.MQTTPrincipalOwnerPrinter {
		var printer models.PrinterDevice
		if err := database.DB.Select("name", "store_id").Where("id = ? AND tenant_id = ?", owner.OwnerID, owner.TenantID).First(&printer).Error; err == nil {
			deviceName, locationID = printer.Name, printer.StoreID
		}
	} else {
		var station models.Station
		if err := database.DB.Select("name", "location").Where("id = ? AND tenant_id = ?", owner.OwnerID, owner.TenantID).First(&station).Error; err == nil {
			deviceName, locationID = station.Name, station.Location
		}
	}
	now := time.Now().UTC()
	type openedAlert struct {
		alert        models.OperationAlert
		notification models.OperationNotification
	}
	opened := make([]openedAlert, 0, len(matches))
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		for _, match := range matches {
			var alert models.OperationAlert
			find := tx.Where("tenant_id = ? AND device_id = ? AND kind = ? AND source = ? AND status <> ?", owner.TenantID, owner.OwnerID, match.kind, owner.OwnerType, "resolved").First(&alert)
			if find.Error == nil {
				continue
			}
			if !errors.Is(find.Error, gorm.ErrRecordNotFound) {
				return find.Error
			}
			alert = models.OperationAlert{TenantID: owner.TenantID, LocationID: locationID, LocationName: locationID, DeviceID: owner.OwnerID, DeviceName: deviceName,
				Kind: match.kind, Source: owner.OwnerType, Status: "open", Reason: match.reason, CreatedAt: now, UpdatedAt: now}
			if err := tx.Create(&alert).Error; err != nil {
				return err
			}
			notification, err := insertOperationNotification(tx, alert, "opened", "opened", now)
			if err != nil {
				return err
			}
			if notification != nil {
				opened = append(opened, openedAlert{alert: alert, notification: *notification})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, entry := range opened {
		broadcastOperationNotificationToRealtime(entry.notification, entry.alert)
	}
	return nil
}

func reconcileStationCommandApplication(owner resourcescope.DeviceOwner, eventType string, details map[string]interface{}) error {
	commandMessageID := detailString(details, "causation_id")
	resultMessageID := detailString(details, "message_id")
	operationID := detailString(details, "operation_id")
	correlationID := detailString(details, "correlation_id")
	aggregateID := detailString(details, "aggregate_id")
	generation := detailString(details, "generation")
	sequence := detailUint64(details, "aggregate_sequence")
	if commandMessageID == "" || resultMessageID == "" || operationID == "" ||
		correlationID == "" || aggregateID == "" || generation == "" || sequence == 0 {
		return errors.New("device command fact identity is incomplete")
	}
	resultJSON, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("encode canonical device command result: %w", err)
	}

	var dispatchStatus string
	switch eventType {
	case "device.command.accepted":
		dispatchStatus = "syncing"
	case "device.command.applied":
		dispatchStatus = "applied"
	case "device.command.rejected", "device.command.failed":
		dispatchStatus = "failed"
	case "device.command.uncertain":
		dispatchStatus = "uncertain"
	default:
		return fmt.Errorf("unsupported device command fact %q", eventType)
	}

	return database.DB.Transaction(func(tx *gorm.DB) error {
		var command models.DeviceCommandOutbox
		if err := tx.First(&command, "message_id = ?", commandMessageID).Error; err != nil {
			return fmt.Errorf("load station command result causation: %w", err)
		}
		if command.TenantID != owner.TenantID || command.DeviceID != owner.OwnerID {
			return fmt.Errorf("station command result owner mismatch for command %q", commandMessageID)
		}
		if command.OperationID != operationID || command.CorrelationID != correlationID ||
			command.AggregateID != aggregateID || command.Generation != generation ||
			command.AggregateSequence != sequence {
			return fmt.Errorf("station command result identity mismatch for command %q", commandMessageID)
		}
		if eventType == "device.command.accepted" && (command.Status == models.DeviceCommandOutboxApplied || command.Status == models.DeviceCommandOutboxFailed || command.Status == models.DeviceCommandOutboxUncertain) {
			return nil
		}
		if command.Generation == devicecommand.MaintenanceGeneration && eventType == "device.command.accepted" {
			return tx.Model(&command).Where("status IN ?", []string{models.DeviceCommandOutboxPending, models.DeviceCommandOutboxSent}).
				Update("result_json", datatypes.JSON(resultJSON)).Error
		}
		// Expiry is an uncertainty boundary, not evidence of printer failure.
		// Preserve late device evidence for operators without reopening dispatch.
		if command.Kind == "print" && command.Generation != devicecommand.MaintenanceGeneration && command.Status == models.DeviceCommandOutboxFailed &&
			command.LastError == deviceoutbox.CommandExpiredError {
			if command.ResultMessageID != "" && command.ResultMessageID != resultMessageID {
				return errors.New("conflicting late print result")
			}
			return tx.Model(&command).Updates(map[string]interface{}{
				"result_message_id": resultMessageID, "result_json": datatypes.JSON(resultJSON),
			}).Error
		}
		if eventType != "device.command.accepted" {
			terminalStatus := models.DeviceCommandOutboxApplied
			if dispatchStatus == "failed" {
				terminalStatus = models.DeviceCommandOutboxFailed
			}
			if dispatchStatus == "uncertain" {
				terminalStatus = models.DeviceCommandOutboxUncertain
			}
			if command.Generation == devicecommand.MaintenanceGeneration && command.Status == models.DeviceCommandOutboxFailed && command.ResultMessageID == "" &&
				(command.LastError == deviceoutbox.CommandExpiredError || command.LastError == deviceoutbox.MaintenanceAuthorizationRevoked && command.Attempts > 0) {
				update := tx.Model(&command).Where("status = ? AND last_error = ? AND result_message_id = ''", command.Status, command.LastError).
					Updates(map[string]interface{}{"status": terminalStatus, "result_message_id": resultMessageID,
						"result_json": datatypes.JSON(resultJSON), "last_error": detailString(details, "error"), "applied_at": time.Now()})
				if update.Error != nil || update.RowsAffected != 0 {
					return update.Error
				}
			}
			if err := deviceoutbox.RecordResultTx(
				tx, commandMessageID, resultMessageID, terminalStatus, resultJSON,
				detailString(details, "error", "message", "reason"),
			); err != nil {
				return err
			}
		}
		if err := reconcileConfigurationDeploymentTx(tx, command, dispatchStatus, resultMessageID, detailString(details, "error", "message", "reason")); err != nil {
			return fmt.Errorf("update configuration deployment: %w", err)
		}

		updates := map[string]interface{}{"status": dispatchStatus, "last_error": nil}
		if dispatchStatus == "failed" {
			if errorText := detailString(details, "error", "message", "reason"); errorText != "" {
				updates["last_error"] = errorText
			}
		}
		result := tx.Model(&models.MediaPackageDispatch{}).
			Where("id = ? AND tenant_id = ? AND station_id = ?", operationID, owner.TenantID, owner.OwnerID).
			Updates(updates)
		if result.Error != nil {
			return fmt.Errorf("update canonical media package dispatch: %w", result.Error)
		}
		return nil
	})
}

func reconcileCameraCommandApplication(owner resourcescope.DeviceOwner, details map[string]interface{}, expectedKind string) error {
	commandMessageID := detailString(details, "causation_id")
	resultMessageID := detailString(details, "message_id")
	if commandMessageID == "" || resultMessageID == "" {
		return errors.New("Camera command application requires causation_id and message_id")
	}

	return database.DB.Transaction(func(tx *gorm.DB) error {
		var command models.DeviceCommandOutbox
		if err := tx.First(&command, "message_id = ?", commandMessageID).Error; err != nil {
			return fmt.Errorf("load applied payment command: %w", err)
		}
		if command.Kind != expectedKind {
			return fmt.Errorf("Camera application causation %q references command kind %q, expected %q", commandMessageID, command.Kind, expectedKind)
		}
		if command.TenantID != owner.TenantID || command.DeviceID != owner.OwnerID {
			return fmt.Errorf("Camera application owner mismatch for command %q", commandMessageID)
		}
		if correlationID := detailString(details, "correlation_id"); correlationID != "" && correlationID != command.CorrelationID {
			return fmt.Errorf("Camera application correlation mismatch for command %q", commandMessageID)
		}
		return deviceoutbox.MarkAppliedTx(tx, commandMessageID, resultMessageID)
	})
}

func shouldApplyStationRuntimeStatus(topicSuffix string, event stationStatusPayload) bool {
	if !mqttprotocol.IsEventSuffix(topicSuffix) {
		return false
	}
	messageType := strings.ToLower(strings.Join([]string{event.Kind, event.EventType, event.Category}, " "))
	return !strings.Contains(messageType, "payment") && !strings.Contains(messageType, "worker.process")
}

func normalizeDeviceRuntimePayload(event stationStatusPayload) (string, map[string]interface{}) {
	details := map[string]interface{}{}
	for key, value := range event.Payload {
		details[key] = value
	}
	for key, value := range event.Data {
		details[key] = value
	}
	for key, value := range event.Correlation {
		if _, exists := details[key]; !exists {
			details[key] = value
		}
	}
	if event.Category != "" {
		details["category"] = event.Category
	}
	if event.EventType != "" {
		details["event_type"] = event.EventType
	}
	if event.Kind != "" {
		details["kind"] = event.Kind
	}
	if event.Status != "" {
		details["status"] = event.Status
	}
	if event.PaymentID != "" {
		details["payment_id"] = event.PaymentID
	}
	if event.OrderID != "" {
		details["order_id"] = event.OrderID
	}
	if event.Provider != "" {
		details["provider"] = event.Provider
	}
	if event.ExternalID != "" {
		details["external_id"] = event.ExternalID
	}
	if event.Transaction != "" {
		details["transaction_id"] = event.Transaction
	}
	if event.Message != "" {
		details["message"] = event.Message
	}
	if event.MessageID != "" {
		details["message_id"] = event.MessageID
	}
	if event.OperationID != "" {
		details["operation_id"] = event.OperationID
	}
	if event.CorrelationID != "" {
		details["correlation_id"] = event.CorrelationID
	}
	if event.CausationID != "" {
		details["causation_id"] = event.CausationID
	}
	if event.AggregateID != "" {
		details["aggregate_id"] = event.AggregateID
	}
	if event.Generation != "" {
		details["generation"] = event.Generation
	}
	if event.AggregateSequence > 0 {
		details["aggregate_sequence"] = event.AggregateSequence
	}
	if commandType := detailString(details, "command_type"); commandType != "" {
		if _, exists := details["type"]; !exists {
			details["type"] = commandType
		}
	}

	if detailString(details, "result") == "" {
		switch strings.ToLower(detailString(details, "event_type")) {
		case "order.completed":
			details["result"] = "success"
		case "order.failed":
			details["result"] = "failed"
		case "order.received", "order.printing":
			details["result"] = "syncing"
		case "payment.complete.applied":
			details["result"] = "success"
		case "payment.failed":
			details["result"] = "failed"
		}
	}

	status := strings.TrimSpace(event.Status)
	return status, details
}

func reconcilePrintDeliveryReport(tenantID, stationID string, details map[string]interface{}) error {
	if details == nil {
		return nil
	}

	eventType := strings.ToLower(detailString(details, "event_type"))
	orderID := detailString(details, "order_id")
	if orderID == "" {
		return nil
	}

	jobStatus := ""
	orderStatus := ""
	switch eventType {
	case "order.received":
		jobStatus = "claimed"
		orderStatus = "received"
	case "order.printing":
		jobStatus = "printing"
		orderStatus = "processing"
	case "order.completed":
		jobStatus = "completed"
		orderStatus = "printed"
	case "order.failed":
		jobStatus = "failed"
	default:
		return nil
	}

	var order models.PrintOrder
	if err := database.DB.First(&order, "id = ? AND tenant_id = ?", orderID, tenantID).Error; err != nil {
		return fmt.Errorf("load print order for MQTT lifecycle ownership: %w", err)
	}

	now := time.Now()
	jobUpdates := map[string]interface{}{
		"status": jobStatus,
	}
	if jobStatus == "printing" {
		jobUpdates["started_at"] = now
	}
	if jobStatus == "completed" || jobStatus == "failed" {
		jobUpdates["completed_at"] = now
	}
	if jobStatus == "failed" {
		if errorText := detailString(details, "error", "message"); errorText != "" {
			jobUpdates["last_error"] = errorText
		}
	}

	jobQuery := database.DB.Model(&models.PrintJob{}).
		Where("tenant_id = ? AND order_id = ?", tenantID, orderID)
	if jobID := detailString(details, "job_id"); jobID != "" {
		var job models.PrintJob
		if err := database.DB.First(&job, "id = ? AND tenant_id = ? AND order_id = ?", jobID, tenantID, orderID).Error; err != nil {
			return fmt.Errorf("load print job for MQTT lifecycle ownership: %w", err)
		}
		if job.PrinterDeviceID == nil || strings.TrimSpace(*job.PrinterDeviceID) != stationID {
			return fmt.Errorf("print job MQTT lifecycle owner mismatch: station=%s job=%s", stationID, jobID)
		}
		jobQuery = jobQuery.Where("id = ? AND printer_device_id = ?", jobID, stationID)
	} else if stationID != "" {
		var stationJobCount int64
		if err := database.DB.Model(&models.PrintJob{}).
			Where("tenant_id = ? AND order_id = ? AND printer_device_id = ?", tenantID, orderID, stationID).
			Count(&stationJobCount).Error; err != nil {
			return fmt.Errorf("failed to match print job station: %w", err)
		}
		if stationJobCount > 0 {
			jobQuery = jobQuery.Where("printer_device_id = ?", stationID)
		} else if strings.TrimSpace(order.DeviceID) != stationID {
			return fmt.Errorf("print order MQTT lifecycle owner mismatch: station=%s order=%s", stationID, orderID)
		}
	}
	if err := jobQuery.Where("status NOT IN ?", []string{"completed", "cancelled"}).Updates(jobUpdates).Error; err != nil {
		return fmt.Errorf("failed to update print jobs from MQTT lifecycle: %w", err)
	}

	if orderStatus == "" {
		return nil
	}

	if !shouldAutoAdvancePrintOrderStatus(order.Status, orderStatus) {
		return nil
	}
	if err := database.DB.Model(&order).Update("status", orderStatus).Error; err != nil {
		return fmt.Errorf("failed to update print order from MQTT lifecycle: %w", err)
	}
	order.Status = orderStatus
	publishPrintOrderStatusUpdate(&order, orderStatus)
	return nil
}

func detailFloat(details map[string]interface{}, keys ...string) float64 {
	for _, key := range keys {
		value, exists := details[key]
		if !exists || value == nil {
			continue
		}
		switch typed := value.(type) {
		case float64:
			return typed
		case float32:
			return float64(typed)
		case json.Number:
			if parsed, err := typed.Float64(); err == nil {
				return parsed
			}
		case int:
			return float64(typed)
		case int64:
			return float64(typed)
		case string:
			if parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
				return parsed
			}
		}
	}
	return 0
}

var errNoDevicePaymentChannel = errors.New("device order has no available payment channel")

// A checkout command has a durable terminal result, including preparation failures.
// Dummy completion still uses the same payment transition as provider callbacks.
func handleDeviceOrderAddRequest(owner resourcescope.DeviceOwner, event stationStatusPayload) error {
	if database.DB == nil {
		return errors.New("application database is not initialized")
	}
	// A failed command is terminal too. An identical QoS retry must not become a
	// new successful purchase after the operator changes payment configuration.
	if event.MessageID != "" && owner.OwnerType == models.MQTTPrincipalOwnerStation {
		var count int64
		if err := database.DB.Model(&models.DeviceCommandOutbox{}).Where(
			"message_id = ? AND tenant_id = ? AND device_id = ?",
			event.MessageID+":failed", owner.TenantID, owner.OwnerID).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			requestDeviceCommandFlush()
			return nil
		}
	}
	err := prepareDeviceOrder(owner, event)
	if err == nil || event.MessageID == "" || owner.OwnerType != models.MQTTPrincipalOwnerStation {
		return err
	}
	// Payment completion can fail after order.ready was committed. Do not issue
	// a contradictory order failure in that case; its payment recovery owns it.
	var readyCount int64
	if queryErr := database.DB.Model(&models.DeviceCommandOutbox{}).Where(
		"causation_id = ? AND tenant_id = ? AND device_id = ? AND kind = ?",
		event.MessageID, owner.TenantID, owner.OwnerID, "order.ready").Count(&readyCount).Error; queryErr != nil {
		return errors.Join(err, queryErr)
	}
	if readyCount != 0 {
		return err
	}
	code, message := "ORDER_CREATE_FAILED", "Unable to prepare checkout. Please try again."
	if errors.Is(err, errNoDevicePaymentChannel) {
		code, message = "NO_PAYMENT_CHANNEL", "No payment channel is configured for this station."
	}
	_, details := normalizeDeviceRuntimePayload(event)
	orderID := detailString(details, "order_id", "orderId")
	if orderID == "" {
		return err
	}
	envelope := buildDeviceOrderReadyEnvelope(orderID, 0, "", nil, event.MessageID, event.MessageID)
	envelope["message_id"] = event.MessageID + ":failed"
	envelope["type"] = "order.failed"
	envelope["payload"] = map[string]interface{}{"order_id": orderID, "status": "failed"}
	envelope["error"] = map[string]interface{}{"code": code, "message": message}
	if enqueueErr := database.DB.Transaction(func(tx *gorm.DB) error {
		return enqueueDeviceOrderResult(tx, owner, envelope)
	}); enqueueErr != nil {
		return errors.Join(err, enqueueErr)
	}
	requestDeviceCommandFlush()
	return err
}

func prepareDeviceOrder(owner resourcescope.DeviceOwner, event stationStatusPayload) error {
	if database.DB == nil {
		return errors.New("application database is not initialized")
	}
	if owner.OwnerType != models.MQTTPrincipalOwnerStation {
		return nil
	}

	// Device-v2 producers may split request fields across payload, data, and
	// correlation. Reuse the canonical normalized view so order_id is retained.
	_, details := normalizeDeviceRuntimePayload(event)
	orderID := strings.TrimSpace(detailString(details, "order_id", "orderId"))
	if orderID == "" {
		return errors.New("device order add request is missing order_id")
	}
	amount := detailFloat(details, "amount")
	if amount <= 0 {
		return errors.New("device order add request has an invalid amount")
	}
	currency := strings.ToUpper(strings.TrimSpace(detailString(details, "currency")))
	if currency == "" {
		currency = "CNY"
	}
	causationID := detailString(details, "message_id", "event_id")
	if causationID == "" {
		causationID = "order:" + orderID + ":add_request"
	}
	operationID := detailString(details, "operation_id")
	if operationID == "" {
		operationID = "order:" + orderID + ":checkout"
	}

	var existing models.PrintOrder
	existingErr := database.DB.First(&existing, "id = ? AND tenant_id = ?", orderID, owner.TenantID).Error
	if existingErr == nil {
		if existing.DeviceID != owner.OwnerID {
			return fmt.Errorf("device order owner mismatch: order=%s source=%s", existing.DeviceID, owner.OwnerID)
		}
		if err := validateCameraOrderReplay(database.DB, existing, details); err != nil {
			return err
		}
		err := database.DB.Transaction(func(tx *gorm.DB) error {
			qrCodes, err := backfillDeviceOrderDummyQRCodesTx(tx, orderID, owner.TenantID, existing.TotalAmount, currency)
			if err != nil {
				return err
			}
			if len(qrCodes) == 0 {
				hasDummyPayment, err := hasPendingDummyDevicePaymentTx(tx, orderID, owner.TenantID)
				if err != nil {
					return err
				}
				if !hasDummyPayment && existing.Status != "paid" {
					return errNoDevicePaymentChannel
				}
				return nil
			}
			return enqueueDeviceOrderResult(tx, owner, buildDeviceOrderReadyEnvelope(
				orderID, existing.TotalAmount, currency, qrCodes, causationID, operationID))
		})
		if err == nil {
			requestDeviceCommandFlush()
			err = autoCompleteDummyDevicePayments(orderID, owner.TenantID)
		}
		return err
	}
	if !errors.Is(existingErr, gorm.ErrRecordNotFound) {
		return fmt.Errorf("load existing device order: %w", existingErr)
	}

	qrCodes := make([]map[string]interface{}, 0, 4)
	payments := make([]models.Payment, 0, 4)
	var paymentSetupErrors []error
	hasDummyPayment := false
	title := fmt.Sprintf("Station Order %s", orderID)
	// 所有已配置渠道都出链接（含 dummy 模拟预付）；未配置的渠道跳过。
	for _, provider := range []string{paymentProviderWechat, paymentProviderAlipay, paymentProviderPaypal, paymentProviderDummy} {
		configs, err := loadActivePaymentConfigs(owner.TenantID, provider)
		if err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				paymentSetupErrors = append(paymentSetupErrors, fmt.Errorf("load %s payment config: %w", provider, err))
				log.Printf("device order payment config load failed tenant_id=%s provider=%s err=%v", owner.TenantID, provider, err)
			}
			continue
		}
		for index := range configs {
			config := &configs[index]
			if provider == paymentProviderDummy {
				hasDummyPayment = true
			}
			paymentRec := models.Payment{
				ID:                 uuid.NewString(),
				OrderID:            orderID,
				TenantID:           owner.TenantID,
				Provider:           provider,
				PaymentConfigID:    config.ID,
				Amount:             amount,
				Currency:           paymentCurrencyFromConfig(provider, config),
				PaymentEnvironment: paymentEnvironmentFromConfig(config),
				Status:             "pending",
			}
			qrURL, err := createDevicePaymentQRCode(provider, config, paymentRec.ID, amount, title)
			if err != nil {
				paymentSetupErrors = append(paymentSetupErrors, fmt.Errorf("prepare %s payment: %w", provider, err))
				log.Printf("device order payment QR generation failed tenant_id=%s provider=%s account_id=%s err=%v", owner.TenantID, provider, config.ID, err)
			} else if strings.TrimSpace(qrURL) != "" {
				paymentRec.QrURL = strings.TrimSpace(qrURL)
				qrCodes = append(qrCodes, map[string]interface{}{
					"provider": provider, "account_id": config.ID, "url": paymentRec.QrURL,
				})
			} else {
				paymentSetupErrors = append(paymentSetupErrors, fmt.Errorf("prepare %s payment returned an empty URL", provider))
				log.Printf("device order payment QR generation returned empty URL tenant_id=%s provider=%s account_id=%s", owner.TenantID, provider, config.ID)
			}
			payments = append(payments, paymentRec)
		}
	}

	err := database.DB.Transaction(func(tx *gorm.DB) error {
		order := models.PrintOrder{
			ID: orderID, DeviceID: owner.OwnerID, TenantID: owner.TenantID,
			Status: "created", TotalAmount: amount,
		}
		if err := tx.Create(&order).Error; err != nil {
			return fmt.Errorf("create device order: %w", err)
		}
		if err := attachCameraOrderPhotos(tx, owner, orderID, details); err != nil {
			return err
		}
		for index := range payments {
			if err := tx.Create(&payments[index]).Error; err != nil {
				return fmt.Errorf("create device payment: %w", err)
			}
		}
		if len(qrCodes) == 0 {
			if !hasDummyPayment {
				if len(paymentSetupErrors) != 0 {
					return errors.Join(paymentSetupErrors...)
				}
				return errNoDevicePaymentChannel
			}
			return nil
		}
		return enqueueDeviceOrderResult(tx, owner, buildDeviceOrderReadyEnvelope(
			orderID, amount, currency, qrCodes, causationID, operationID))
	})
	if err == nil {
		requestDeviceCommandFlush()
		err = autoCompleteDummyDevicePayments(orderID, owner.TenantID)
	}
	return err
}

func autoCompleteDummyDevicePayments(orderID, tenantID string) error {
	var completedCount int64
	if err := database.DB.Model(&models.Payment{}).Where(
		"order_id = ? AND tenant_id = ? AND status = ?",
		orderID, tenantID, "success",
	).Count(&completedCount).Error; err != nil {
		return fmt.Errorf("check completed device payments: %w", err)
	}
	if completedCount > 0 {
		return nil
	}

	var payments []models.Payment
	if err := database.DB.Where(
		"order_id = ? AND tenant_id = ? AND provider = ? AND status = ?",
		orderID, tenantID, paymentProviderDummy, "pending",
	).Order("payment_config_id ASC, created_at ASC, id ASC").Limit(1).Find(&payments).Error; err != nil {
		return fmt.Errorf("load automatic dummy payments: %w", err)
	}
	for index := range payments {
		paymentRec := &payments[index]
		processed, err := applyPaymentStatusUpdate(
			paymentRec,
			paymentProviderDummy,
			"success",
			`{"automatic":true,"simulated":true}`,
			"SIMULATED_"+paymentRec.ID,
			"",
			"",
			"automatic:"+paymentRec.ID,
		)
		if err != nil {
			return fmt.Errorf("automatically complete dummy payment %q: %w", paymentRec.ID, err)
		}
		if processed {
			LogSecurityEventFromValues(
				"", "", tenantID, "payment_received", "success", "Payment ID: "+paymentRec.ID+" (automatic dummy)")
		}
	}
	return nil
}

func loadDeviceOrderQRCodes(orderID, tenantID string) []map[string]interface{} {
	return loadDeviceOrderQRCodesTx(database.DB, orderID, tenantID)
}

func backfillDeviceOrderDummyQRCodesTx(tx *gorm.DB, orderID, tenantID string, amount float64, title string) ([]map[string]interface{}, error) {
	var payments []models.Payment
	if err := tx.Where(
		"order_id = ? AND tenant_id = ? AND provider = ? AND (qr_url IS NULL OR trim(qr_url) = '')",
		orderID, tenantID, paymentProviderDummy,
	).Order("payment_config_id ASC, created_at ASC, id ASC").Find(&payments).Error; err != nil {
		return nil, fmt.Errorf("load dummy payments for QR backfill: %w", err)
	}
	for index := range payments {
		paymentRec := &payments[index]
		config, err := loadPaymentConfigForRecord(paymentRec)
		if err != nil {
			log.Printf("device order QR backfill config load failed tenant_id=%s payment_id=%s provider=%s err=%v", tenantID, paymentRec.ID, paymentRec.Provider, err)
			continue
		}
		qrURL, err := createDevicePaymentQRCode(paymentProviderDummy, config, paymentRec.ID, amount, title)
		if err != nil {
			log.Printf("device order QR backfill failed tenant_id=%s payment_id=%s provider=%s err=%v", tenantID, paymentRec.ID, paymentRec.Provider, err)
			continue
		}
		if strings.TrimSpace(qrURL) == "" {
			log.Printf("device order QR backfill returned empty URL tenant_id=%s payment_id=%s provider=%s", tenantID, paymentRec.ID, paymentRec.Provider)
			continue
		}
		qrURL = strings.TrimSpace(qrURL)
		if err := tx.Model(&models.Payment{}).Where("id = ? AND tenant_id = ?", paymentRec.ID, tenantID).Update("qr_url", qrURL).Error; err != nil {
			return nil, fmt.Errorf("persist dummy payment QR URL: %w", err)
		}
	}
	return loadDeviceOrderQRCodesTx(tx, orderID, tenantID), nil
}

func hasPendingDummyDevicePaymentTx(tx *gorm.DB, orderID, tenantID string) (bool, error) {
	var count int64
	if err := tx.Model(&models.Payment{}).
		Where("order_id = ? AND tenant_id = ? AND provider = ? AND status = ?",
			orderID, tenantID, paymentProviderDummy, "pending").
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("check pending dummy payment: %w", err)
	}
	return count > 0, nil
}

func loadDeviceOrderQRCodesTx(tx *gorm.DB, orderID, tenantID string) []map[string]interface{} {
	var payments []models.Payment
	if err := tx.Select("provider", "payment_config_id", "qr_url").Where("order_id = ? AND tenant_id = ?", orderID, tenantID).Find(&payments).Error; err != nil {
		return nil
	}
	qrCodes := make([]map[string]interface{}, 0, len(payments))
	for _, paymentRec := range payments {
		if qrURL := strings.TrimSpace(paymentRec.QrURL); qrURL != "" {
			qrCodes = append(qrCodes, map[string]interface{}{
				"provider": paymentRec.Provider, "account_id": paymentRec.PaymentConfigID, "url": qrURL,
			})
		}
	}
	return qrCodes
}

func buildDeviceOrderReadyEnvelope(orderID string, amount float64, currency string, qrCodes []map[string]interface{}, causationID, operationID string) map[string]interface{} {
	if qrCodes == nil {
		qrCodes = []map[string]interface{}{}
	}
	businessPayload := map[string]interface{}{
		"order_id": orderID,
		"order_no": orderID,
		"amount":   amount,
		"currency": currency,
		"status":   "ready",
		"qr_codes": qrCodes,
	}
	if len(qrCodes) == 0 {
		businessPayload["message"] = "no payment channel available"
	}
	return map[string]interface{}{
		"schema": "picimpact.order.v1", "kind": "command", "type": "order.ready",
		"message_id": "order:" + orderID + ":ready", "operation_id": operationID,
		"correlation_id": orderID, "causation_id": causationID, "aggregate_id": orderID,
		"generation": "order-v1", "aggregate_sequence": uint64(1), "payload": businessPayload,
	}
}

func enqueueDeviceOrderResult(tx *gorm.DB, owner resourcescope.DeviceOwner, envelope map[string]interface{}) error {
	topic := stationCameraCommandTopic(owner.TenantID, owner.OwnerID)
	if topic == "" {
		return errors.New("device order ready topic cannot be resolved")
	}
	payloadJSON, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode order.ready command: %w", err)
	}
	_, err = deviceoutbox.Enqueue(tx, deviceoutbox.Message{
		MessageID:   detailString(envelope, "message_id"),
		OperationID: detailString(envelope, "operation_id"), TenantID: owner.TenantID,
		DeviceID: owner.OwnerID, Topic: topic, Kind: detailString(envelope, "type"), PayloadJSON: payloadJSON,
		CorrelationID: detailString(envelope, "correlation_id"), CausationID: detailString(envelope, "causation_id"),
		AggregateID: detailString(envelope, "aggregate_id"), Generation: detailString(envelope, "generation"),
		AggregateSequence: 1,
	})
	return err
}

func detailString(details map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		value, exists := details[key]
		if !exists || value == nil {
			continue
		}

		switch typed := value.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				return trimmed
			}
		case fmt.Stringer:
			if trimmed := strings.TrimSpace(typed.String()); trimmed != "" {
				return trimmed
			}
		case json.Number:
			if trimmed := strings.TrimSpace(typed.String()); trimmed != "" {
				return trimmed
			}
		case float64:
			return strings.TrimSpace(fmt.Sprintf("%.0f", typed))
		case float32:
			return strings.TrimSpace(fmt.Sprintf("%.0f", typed))
		case int:
			return fmt.Sprintf("%d", typed)
		case int64:
			return fmt.Sprintf("%d", typed)
		case int32:
			return fmt.Sprintf("%d", typed)
		}
	}

	return ""
}

func detailUint64(details map[string]interface{}, key string) uint64 {
	value, exists := details[key]
	if !exists {
		return 0
	}
	switch typed := value.(type) {
	case uint64:
		return typed
	case int:
		if typed > 0 {
			return uint64(typed)
		}
	case float64:
		if typed > 0 && typed == float64(uint64(typed)) {
			return uint64(typed)
		}
	case json.Number:
		parsed, err := strconv.ParseUint(typed.String(), 10, 64)
		if err == nil {
			return parsed
		}
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(typed), 10, 64)
		if err == nil {
			return parsed
		}
	}
	return 0
}
