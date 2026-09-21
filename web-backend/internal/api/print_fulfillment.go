package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const printFulfillmentGeneration = "fulfillment-v1"

func handleCameraPrintFailure(owner resourcescope.DeviceOwner, event stationStatusPayload, details map[string]interface{}) error {
	if owner.OwnerType != models.MQTTPrincipalOwnerStation {
		return errors.New("camera print failure must originate from a Station owner")
	}
	eventType := strings.ToLower(strings.TrimSpace(event.EventType))
	if eventType != "print.invoke.rejected" && eventType != "print.observed.failed" {
		return nil
	}
	if event.Schema != "picimpact.device.v2" {
		return fmt.Errorf("unsupported Camera print failure schema %q", event.Schema)
	}
	if detailsEventType := strings.ToLower(detailString(details, "event_type")); detailsEventType != eventType {
		return errors.New("camera print failure event_type mismatch")
	}

	sourceEventID := detailString(details, "message_id")
	orderID := detailString(details, "order_id")
	if sourceEventID == "" || orderID == "" {
		return errors.New("camera print failure requires message_id and order_id")
	}
	manifest, manifestJSON, err := validateRemotePrintManifest(details["manifest"], orderID)
	if err != nil {
		return err
	}

	err = database.DB.Transaction(func(tx *gorm.DB) error {
		var duplicate models.PrintFulfillment
		if err := tx.First(&duplicate, "source_event_id = ?", sourceEventID).Error; err == nil {
			if duplicate.TenantID == owner.TenantID && duplicate.SourceDeviceID == owner.OwnerID && duplicate.OrderID == orderID {
				return nil
			}
			return fmt.Errorf("print fulfillment source event conflict for %q", sourceEventID)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("load print fulfillment replay: %w", err)
		}

		var order models.PrintOrder
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&order, "id = ? AND tenant_id = ?", orderID, owner.TenantID).Error; err != nil {
			return fmt.Errorf("load Camera print order: %w", err)
		}
		if order.DeviceID != owner.OwnerID {
			return fmt.Errorf("camera print failure owner mismatch: order=%s source=%s", order.DeviceID, owner.OwnerID)
		}

		var successfulPayments int64
		if err := tx.Model(&models.Payment{}).
			Where("tenant_id = ? AND order_id = ? AND status = ?", owner.TenantID, orderID, "success").
			Count(&successfulPayments).Error; err != nil {
			return fmt.Errorf("verify print fulfillment payment: %w", err)
		}
		if successfulPayments == 0 {
			return errors.New("print fulfillment requires a server-authoritative successful payment")
		}

		var active int64
		if err := tx.Model(&models.PrintFulfillment{}).
			Where("tenant_id = ? AND order_id = ? AND status IN ?", owner.TenantID, orderID,
				[]string{models.PrintFulfillmentPending, models.PrintFulfillmentDispatched, models.PrintFulfillmentUncertain}).
			Count(&active).Error; err != nil {
			return fmt.Errorf("count active print fulfillments: %w", err)
		}
		if active > 0 {
			return errors.New("print fulfillment already has an active attempt")
		}

		var maxSequence uint64
		if err := tx.Model(&models.PrintFulfillment{}).
			Where("tenant_id = ? AND order_id = ?", owner.TenantID, orderID).
			Select("COALESCE(MAX(aggregate_sequence), 0)").Scan(&maxSequence).Error; err != nil {
			return fmt.Errorf("load print fulfillment sequence: %w", err)
		}
		sequence := maxSequence + 1
		targetOwnerType := models.MQTTPrincipalOwnerStation
		targetDeviceID := owner.OwnerID
		if order.PrinterDeviceID != nil && strings.TrimSpace(*order.PrinterDeviceID) != "" {
			targetOwnerType = models.MQTTPrincipalOwnerPrinter
			targetDeviceID = strings.TrimSpace(*order.PrinterDeviceID)
		}
		var principal models.MQTTPrincipal
		if err := tx.Where("tenant_id = ? AND owner_type = ? AND owner_id = ? AND enabled = ?",
			owner.TenantID, targetOwnerType, targetDeviceID, true).First(&principal).Error; err != nil {
			return fmt.Errorf("resolve print fulfillment Trident target: %w", err)
		}
		clientID, err := mqttsync.ClientIDForPrincipal(&principal)
		if err != nil {
			return fmt.Errorf("resolve print fulfillment MQTT client ID: %w", err)
		}
		topic := mqttprotocol.DeviceTridentCommandTopic(owner.Scope.GroupID, clientID)
		if topic == "" {
			return errors.New("print fulfillment Trident command topic is invalid")
		}

		attemptID := fmt.Sprintf("%s:trident:%d", orderID, sequence)
		commandMessageID := fmt.Sprintf("%s:fulfillment:%d", orderID, sequence)
		operationID := detailString(details, "operation_id")
		if operationID == "" {
			operationID = orderID + ":print"
		}
		envelope := map[string]interface{}{
			"schema": "retro.print.fulfillment.v1", "kind": "command", "type": "print.fulfillment.requested",
			"message_id": commandMessageID, "operation_id": operationID, "correlation_id": orderID,
			"causation_id": sourceEventID, "aggregate_id": orderID,
			"generation": printFulfillmentGeneration, "aggregate_sequence": sequence,
			"payload": map[string]interface{}{"fulfillment_attempt_id": attemptID, "manifest": manifest},
		}
		payloadJSON, err := json.Marshal(envelope)
		if err != nil {
			return fmt.Errorf("encode print fulfillment command: %w", err)
		}
		fulfillment := models.PrintFulfillment{
			ID: attemptID, TenantID: owner.TenantID, OrderID: orderID,
			SourceDeviceID: owner.OwnerID, TargetDeviceID: targetDeviceID, TargetOwnerType: targetOwnerType,
			SourceEventID: sourceEventID, CommandMessageID: commandMessageID, OperationID: operationID,
			Generation: printFulfillmentGeneration, AggregateSequence: sequence,
			Status: models.PrintFulfillmentPending, RequestedCopies: order.PrintCopies, Manifest: datatypes.JSON(manifestJSON),
			LastError: detailString(details, "reason", "error", "message"),
		}
		if err := tx.Create(&fulfillment).Error; err != nil {
			return fmt.Errorf("create print fulfillment: %w", err)
		}
		if _, err := deviceoutbox.Enqueue(tx, deviceoutbox.Message{
			MessageID: commandMessageID, OperationID: operationID,
			TenantID: owner.TenantID, DeviceID: targetDeviceID,
			Topic: topic, Kind: "print.fulfillment.requested", PayloadJSON: payloadJSON,
			CorrelationID: orderID, CausationID: sourceEventID, AggregateID: orderID,
			Generation: printFulfillmentGeneration, AggregateSequence: sequence,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

func reconcilePrintFulfillmentReport(owner resourcescope.DeviceOwner, details map[string]interface{}) error {
	eventType := strings.ToLower(detailString(details, "event_type"))
	if eventType != "print.invoke.accepted" && eventType != "print.invoke.rejected" &&
		eventType != "print.invoke.uncertain" {
		return nil
	}
	resultMessageID := detailString(details, "message_id")
	commandMessageID := detailString(details, "causation_id")
	orderID := detailString(details, "order_id")
	if resultMessageID == "" || commandMessageID == "" || orderID == "" {
		return errors.New("print fulfillment result requires message_id, causation_id and order_id")
	}

	var completedOrder *models.PrintOrder
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var fulfillment models.PrintFulfillment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&fulfillment, "tenant_id = ? AND command_message_id = ?", owner.TenantID, commandMessageID).Error; err != nil {
			return fmt.Errorf("load print fulfillment result target: %w", err)
		}
		if fulfillment.TargetOwnerType != owner.OwnerType || fulfillment.TargetDeviceID != owner.OwnerID {
			return fmt.Errorf("print fulfillment result owner mismatch: expected=%s/%s actual=%s/%s",
				fulfillment.TargetOwnerType, fulfillment.TargetDeviceID, owner.OwnerType, owner.OwnerID)
		}
		if orderID != fulfillment.OrderID {
			return fmt.Errorf("print fulfillment result order mismatch: expected=%s actual=%s", fulfillment.OrderID, orderID)
		}

		nextStatus := ""
		switch eventType {
		case "print.invoke.accepted":
			nextStatus = models.PrintFulfillmentCompleted
		case "print.invoke.rejected":
			nextStatus = models.PrintFulfillmentFailed
		case "print.invoke.uncertain":
			nextStatus = models.PrintFulfillmentUncertain
		}
		if fulfillment.Status == models.PrintFulfillmentCompleted || fulfillment.Status == models.PrintFulfillmentFailed {
			if fulfillment.Status == nextStatus && fulfillment.ResultMessageID == resultMessageID {
				return recordFulfillmentCommandResult(tx, commandMessageID, resultMessageID, details)
			}
			return fmt.Errorf("stale terminal print fulfillment result for command %q", commandMessageID)
		}
		if fulfillment.Status == models.PrintFulfillmentUncertain && nextStatus != models.PrintFulfillmentCompleted {
			if nextStatus == models.PrintFulfillmentUncertain && fulfillment.ResultMessageID == resultMessageID {
				return recordFulfillmentCommandResult(tx, commandMessageID, resultMessageID, details)
			}
			return fmt.Errorf("uncertain print fulfillment requires authoritative completion or operator resolution")
		}
		if fulfillment.Status != models.PrintFulfillmentPending &&
			fulfillment.Status != models.PrintFulfillmentDispatched &&
			fulfillment.Status != models.PrintFulfillmentUncertain {
			return fmt.Errorf("illegal print fulfillment state %q", fulfillment.Status)
		}

		now := time.Now()
		updates := map[string]interface{}{
			"status": nextStatus, "result_message_id": resultMessageID,
			"last_error": detailString(details, "error", "reason", "message"),
		}
		if printed, ok := detailNonNegativeInt(details, "printed_copies", "printedCopies"); ok {
			updates["printed_copies"] = printed
		}
		if wasted, ok := detailNonNegativeInt(details, "wasted_copies", "wastedCopies"); ok {
			updates["wasted_copies"] = wasted
		}
		if nextStatus == models.PrintFulfillmentCompleted || nextStatus == models.PrintFulfillmentFailed {
			updates["completed_at"] = now
		}
		if err := tx.Model(&fulfillment).Updates(updates).Error; err != nil {
			return fmt.Errorf("update print fulfillment result: %w", err)
		}
		var compensation models.PrintCompensation
		if err := tx.Where("tenant_id = ? AND attempt_id = ?", fulfillment.TenantID, fulfillment.ID).First(&compensation).Error; err == nil {
			compensationStatus := models.PrintCompensationFailed
			if nextStatus == models.PrintFulfillmentCompleted {
				compensationStatus = models.PrintCompensationSucceeded
			}
			if err := tx.Model(&compensation).Updates(map[string]interface{}{"status": compensationStatus, "updated_at": now}).Error; err != nil {
				return fmt.Errorf("update print compensation result: %w", err)
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("load print compensation result: %w", err)
		}
		if err := recordFulfillmentCommandResult(tx, commandMessageID, resultMessageID, details); err != nil {
			return err
		}

		if nextStatus == models.PrintFulfillmentCompleted {
			var order models.PrintOrder
			if err := tx.First(&order, "id = ? AND tenant_id = ?", fulfillment.OrderID, fulfillment.TenantID).Error; err != nil {
				return fmt.Errorf("load completed fulfillment order: %w", err)
			}
			if shouldAutoAdvancePrintOrderStatus(order.Status, "printed") {
				if err := tx.Model(&order).Update("status", "printed").Error; err != nil {
					return fmt.Errorf("mark fulfillment order printed: %w", err)
				}
				order.Status = "printed"
				completedOrder = &order
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if completedOrder != nil {
		publishPrintOrderStatusUpdate(completedOrder, "printed")
	}
	return nil
}

func validateRemotePrintManifest(value interface{}, orderID string) (map[string]interface{}, []byte, error) {
	manifest, ok := value.(map[string]interface{})
	if !ok {
		return nil, nil, errors.New("print fulfillment manifest must be an object")
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return nil, nil, fmt.Errorf("encode print fulfillment manifest: %w", err)
	}
	var normalized map[string]interface{}
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return nil, nil, fmt.Errorf("normalize print fulfillment manifest: %w", err)
	}
	if detailString(normalized, "schema") != "image_mcp.order.v1" {
		return nil, nil, errors.New("print fulfillment manifest schema must be image_mcp.order.v1")
	}
	if detailString(normalized, "order_id") != orderID {
		return nil, nil, errors.New("print fulfillment manifest order_id mismatch")
	}
	if _, exists := normalized["report_print_result"]; exists {
		return nil, nil, errors.New("print fulfillment manifest field report_print_result has been removed")
	}
	photos, ok := normalized["photos"].([]interface{})
	if !ok || len(photos) == 0 {
		return nil, nil, errors.New("print fulfillment manifest requires at least one photo")
	}
	for _, value := range photos {
		photo, ok := value.(map[string]interface{})
		if !ok {
			return nil, nil, errors.New("print fulfillment photo must be an object")
		}
		if _, exists := photo["local_path"]; exists {
			return nil, nil, errors.New("print fulfillment photo local_path is forbidden")
		}
		if _, exists := photo["server_path"]; exists {
			return nil, nil, errors.New("print fulfillment photo server_path is forbidden")
		}
		if detailString(photo, "stored_name") == "" {
			return nil, nil, errors.New("print fulfillment photo stored_name is required")
		}
	}
	normalizedJSON, err := json.Marshal(normalized)
	if err != nil {
		return nil, nil, fmt.Errorf("encode normalized print fulfillment manifest: %w", err)
	}
	return normalized, normalizedJSON, nil
}

func detailNonNegativeInt(details map[string]interface{}, keys ...string) (int, bool) {
	for _, key := range keys {
		value, ok := details[key]
		if !ok {
			continue
		}
		var parsed int
		switch typed := value.(type) {
		case int:
			parsed = typed
		case int64:
			parsed = int(typed)
		case float64:
			if typed != float64(int(typed)) {
				return 0, false
			}
			parsed = int(typed)
		case json.Number:
			value, err := strconv.Atoi(string(typed))
			if err != nil {
				return 0, false
			}
			parsed = value
		case string:
			value, err := strconv.Atoi(strings.TrimSpace(typed))
			if err != nil {
				return 0, false
			}
			parsed = value
		default:
			return 0, false
		}
		if parsed < 0 {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

func requestDeviceCommandFlush() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), deviceoutbox.DefaultFlushTimeout)
		defer cancel()
		_ = deviceoutbox.FlushPending(ctx, deviceoutbox.DefaultFlushBatchSize)
	}()
}

func MarkPrintFulfillmentDispatched(tx *gorm.DB, messageID string) error {
	if tx == nil {
		return errors.New("print fulfillment dispatch transaction is required")
	}
	now := time.Now()
	result := tx.Model(&models.PrintFulfillment{}).
		Where("command_message_id = ? AND status = ?", messageID, models.PrintFulfillmentPending).
		Updates(map[string]interface{}{"status": models.PrintFulfillmentDispatched, "dispatched_at": now})
	if result.Error != nil {
		return fmt.Errorf("mark print fulfillment dispatched: %w", result.Error)
	}
	return nil
}

func MarkPrintFulfillmentFailed(tx *gorm.DB, messageID, reason string) error {
	if tx == nil {
		return errors.New("print fulfillment failure transaction is required")
	}
	if strings.TrimSpace(messageID) == "" || strings.TrimSpace(reason) == "" {
		return errors.New("print fulfillment failure requires message ID and reason")
	}
	now := time.Now()
	var fulfillment models.PrintFulfillment
	if err := tx.Where("command_message_id = ?", messageID).First(&fulfillment).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("load print fulfillment failure target: %w", err)
		}
		return nil // Direct station print status remains in the command outbox.
	}
	result := tx.Model(&models.PrintFulfillment{}).
		Where("command_message_id = ? AND status IN ?", messageID, []string{
			models.PrintFulfillmentPending,
			models.PrintFulfillmentDispatched,
			models.PrintFulfillmentUncertain,
		}).
		Updates(map[string]interface{}{
			"status": models.PrintFulfillmentFailed, "last_error": reason,
			"completed_at": now, "updated_at": now,
		})
	if result.Error != nil {
		return fmt.Errorf("mark print fulfillment failed: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		if err := tx.Model(&models.PrintCompensation{}).
			Where("tenant_id = ? AND attempt_id = ?", fulfillment.TenantID, fulfillment.ID).
			Updates(map[string]interface{}{"status": models.PrintCompensationFailed, "updated_at": now}).Error; err != nil {
			return fmt.Errorf("mark print compensation failed: %w", err)
		}
	}
	return nil
}

// The v3 adapter preserves the execution outcome instead of treating every
// fulfillment report as a successful command. Internal historical callers retain
// their existing application acknowledgement semantics.
func recordFulfillmentCommandResult(tx *gorm.DB, commandID, resultID string, details map[string]interface{}) error {
	status := detailString(details, "v3_result_status")
	if status == "" {
		return deviceoutbox.MarkAppliedTx(tx, commandID, resultID)
	}
	terminal := models.DeviceCommandOutboxFailed
	if status == "succeeded" {
		terminal = models.DeviceCommandOutboxApplied
	}
	if status == "uncertain" {
		terminal = models.DeviceCommandOutboxUncertain
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return deviceoutbox.RecordResultTx(tx, commandID, resultID, terminal, raw, detailString(details, "error"))
}
