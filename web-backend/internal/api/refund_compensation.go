package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceoutbox"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	errRefundPrintEvidenceUnresolved = errors.New("print evidence is unresolved; reconcile the device result before processing a normal refund")
	errRefundPrintEvidenceUnknown    = errors.New("print quantities are unknown; reconcile device evidence before processing a refund")
)

func printRefundSafetyReason(db *gorm.DB, tenantID, orderID string) (string, error) {
	if db == nil {
		return "", errors.New("database is not initialized")
	}
	var activeFulfillments int64
	if err := db.Model(&models.PrintFulfillment{}).
		Where("tenant_id = ? AND order_id = ? AND status IN ?", tenantID, orderID, []string{
			models.PrintFulfillmentPending, models.PrintFulfillmentDispatched, models.PrintFulfillmentUncertain,
		}).Count(&activeFulfillments).Error; err != nil {
		return "", fmt.Errorf("check print fulfillment state: %w", err)
	}
	if activeFulfillments > 0 {
		return errRefundPrintEvidenceUnresolved.Error(), nil
	}
	var activeJobs int64
	if err := db.Model(&models.PrintJob{}).
		Where("tenant_id = ? AND order_id = ? AND status IN ?", tenantID, orderID, []string{"queued", "claimed", "downloading", "printing"}).
		Count(&activeJobs).Error; err != nil {
		return "", fmt.Errorf("check print job state: %w", err)
	}
	if activeJobs > 0 {
		return errRefundPrintEvidenceUnresolved.Error(), nil
	}
	var unknownFulfillments int64
	if err := db.Model(&models.PrintFulfillment{}).
		Where("tenant_id = ? AND order_id = ? AND status IN ? AND (printed_copies IS NULL OR wasted_copies IS NULL)", tenantID, orderID, []string{
			models.PrintFulfillmentCompleted, models.PrintFulfillmentFailed,
		}).Count(&unknownFulfillments).Error; err != nil {
		return "", fmt.Errorf("check print quantities: %w", err)
	}
	if unknownFulfillments > 0 {
		return errRefundPrintEvidenceUnknown.Error(), nil
	}
	return "", nil
}

func ensureRefundPrintSafe(db *gorm.DB, tenantID, orderID string, early bool) error {
	reason, err := printRefundSafetyReason(db, tenantID, orderID)
	if err != nil {
		return err
	}
	if early {
		if reason == "" {
			return errors.New("exceptional early refund is only available while print evidence is unresolved")
		}
		return nil
	}
	if reason != "" {
		if strings.Contains(reason, "quantities") {
			return errRefundPrintEvidenceUnknown
		}
		return errRefundPrintEvidenceUnresolved
	}
	return nil
}

type CreateCompensationPrintInput struct {
	RequestKey string `json:"request_key"`
	Reason     string `json:"reason" binding:"required"`
}

func compensationFromAttempt(tx *gorm.DB, compensation *models.PrintCompensation) error {
	if compensation == nil || compensation.AttemptID == "" {
		return nil
	}
	var attempt models.PrintFulfillment
	if err := tx.Select("id", "requested_copies").First(&attempt, "id = ?", compensation.AttemptID).Error; err != nil {
		return err
	}
	compensation.Copies = attempt.RequestedCopies
	return nil
}

func (h *PaymentHandler) CreateCompensationPrint(c *gin.Context) {
	if !canOperateTenantFunds(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input CreateCompensationPrintInput
	if err := h.shouldBindJSON(c, &input); err != nil {
		return
	}
	reason := strings.TrimSpace(input.Reason)
	if reason == "" || len(reason) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Reason must contain 1–500 characters"})
		return
	}
	requestKey := strings.TrimSpace(input.RequestKey)
	if requestKey == "" {
		requestKey = uuid.NewString()
	}
	if len(requestKey) > 128 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "request_key must be 1–128 characters"})
		return
	}

	refundID := strings.TrimSpace(c.Param("id"))
	tenantID, ok := resolveScopedTenantID(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var refund models.PaymentRefundRequest
	if err := database.DB.Where("id = ? AND tenant_id = ?", refundID, tenantID).First(&refund).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Refund request not found"})
		return
	}
	if refund.Status != "processed" || !refund.EarlyRefund {
		c.JSON(http.StatusConflict, gin.H{"error": "Only a processed exceptional refund can create compensation"})
		return
	}
	var payment models.Payment
	if err := database.DB.Where("id = ? AND tenant_id = ?", refund.PaymentID, tenantID).First(&payment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Refund payment not found"})
		return
	}
	if payment.OrderID == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "Refund is not attached to a print order"})
		return
	}

	var compensation models.PrintCompensation
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var existing models.PrintCompensation
		if err := tx.Where("tenant_id = ? AND order_id = ? AND request_key = ?", tenantID, payment.OrderID, requestKey).First(&existing).Error; err == nil {
			if existing.RefundRequestID != refund.ID || existing.RequestedBy != c.GetString("user_id") || existing.Reason != reason {
				return gorm.ErrDuplicatedKey
			}
			compensation = existing
			return compensationFromAttempt(tx, &compensation)
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND id = ?", tenantID, refund.ID).First(&refund).Error; err != nil {
			return err
		}
		if refund.Status != "processed" || !refund.EarlyRefund {
			return errors.New("only a processed exceptional refund can create compensation")
		}
		if err := tx.Where("tenant_id = ? AND refund_request_id = ?", tenantID, refund.ID).First(&existing).Error; err == nil {
			return errors.New("a compensation attempt already exists for this refund")
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var order models.PrintOrder
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", payment.OrderID, tenantID).First(&order).Error; err != nil {
			return err
		}
		if order.PrintCopies <= 0 {
			return errors.New("print quantity is unknown; reconcile the sold package first")
		}
		var fulfillments []models.PrintFulfillment
		if err := tx.Where("tenant_id = ? AND order_id = ?", tenantID, order.ID).Order("aggregate_sequence ASC").Find(&fulfillments).Error; err != nil {
			return err
		}
		if len(fulfillments) == 0 {
			return errors.New("no print evidence is available for compensation")
		}
		printed := 0
		var source models.PrintFulfillment
		for _, attempt := range fulfillments {
			if attempt.Status != models.PrintFulfillmentCompleted && attempt.Status != models.PrintFulfillmentFailed {
				return errRefundPrintEvidenceUnresolved
			}
			if attempt.PrintedCopies == nil || attempt.WastedCopies == nil {
				return errRefundPrintEvidenceUnknown
			}
			printed += *attempt.PrintedCopies
			source = attempt
		}
		remaining := order.PrintCopies - printed
		if remaining <= 0 {
			return errors.New("no uncompensated print copies remain")
		}
		var principal models.MQTTPrincipal
		if err := tx.Where("tenant_id = ? AND owner_type = ? AND owner_id = ? AND enabled = ?", tenantID, source.TargetOwnerType, source.TargetDeviceID, true).First(&principal).Error; err != nil {
			return errors.New("compensation printer is unavailable")
		}
		clientID, err := mqttsync.ClientIDForPrincipal(&principal)
		if err != nil {
			return err
		}
		groupID := ""
		var tenant models.Tenant
		if err := tx.First(&tenant, "id = ?", tenantID).Error; err == nil {
			groupID = tenant.GroupID
		} else {
			return err
		}
		topic := mqttprotocol.DeviceTridentCommandTopic(groupID, clientID)
		if topic == "" {
			return errors.New("compensation printer topic is invalid")
		}
		manifest := map[string]interface{}{}
		if err := json.Unmarshal(source.Manifest, &manifest); err != nil {
			return fmt.Errorf("decode print manifest: %w", err)
		}
		manifest["compensation_copies"] = remaining
		manifestJSON, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		var maxSequence uint64
		if err := tx.Model(&models.PrintFulfillment{}).Where("tenant_id = ? AND order_id = ?", tenantID, order.ID).Select("COALESCE(MAX(aggregate_sequence), 0)").Scan(&maxSequence).Error; err != nil {
			return err
		}
		sequence := maxSequence + 1
		attemptID := fmt.Sprintf("%s:compensation:%s", order.ID, refund.ID)
		commandMessageID := fmt.Sprintf("%s:compensation:%s", order.ID, refund.ID)
		operationID := fmt.Sprintf("%s:compensation:%s", order.ID, refund.ID)
		envelope := map[string]interface{}{
			"schema": "retro.print.fulfillment.v1", "kind": "command", "type": "print.fulfillment.compensation_requested",
			"message_id": commandMessageID, "operation_id": operationID, "correlation_id": order.ID,
			"causation_id": refund.ID, "aggregate_id": order.ID, "generation": printFulfillmentGeneration,
			"aggregate_sequence": sequence, "payload": map[string]interface{}{
				"fulfillment_attempt_id": attemptID, "copies": remaining, "manifest": manifest,
			},
		}
		payloadJSON, err := json.Marshal(envelope)
		if err != nil {
			return err
		}
		now := time.Now()
		fulfillment := models.PrintFulfillment{
			ID: attemptID, TenantID: tenantID, OrderID: order.ID, SourceDeviceID: source.SourceDeviceID,
			TargetDeviceID: source.TargetDeviceID, TargetOwnerType: source.TargetOwnerType,
			SourceEventID: "refund-compensation:" + refund.ID, CommandMessageID: commandMessageID,
			OperationID: operationID, Generation: printFulfillmentGeneration, AggregateSequence: sequence,
			Status: models.PrintFulfillmentPending, RequestedCopies: remaining, Manifest: datatypes.JSON(manifestJSON),
		}
		if err := tx.Create(&fulfillment).Error; err != nil {
			return err
		}
		compensation = models.PrintCompensation{
			TenantID: tenantID, OrderID: order.ID, RefundRequestID: refund.ID, AttemptID: attemptID,
			RequestKey: requestKey, RequestedBy: c.GetString("user_id"), Reason: reason,
			Copies: remaining, Status: models.PrintCompensationQueued, CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.Create(&compensation).Error; err != nil {
			return err
		}
		if _, err := deviceoutbox.Enqueue(tx, deviceoutbox.Message{
			MessageID: commandMessageID, OperationID: operationID, TenantID: tenantID, DeviceID: source.TargetDeviceID,
			Topic: topic, Kind: "print.fulfillment.compensation_requested", PayloadJSON: payloadJSON,
			CorrelationID: order.ID, CausationID: refund.ID, AggregateID: order.ID,
			Generation: printFulfillmentGeneration, AggregateSequence: sequence,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			c.JSON(http.StatusConflict, gin.H{"error": "Conflicting compensation request"})
			return
		}
		status := http.StatusConflict
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "print_compensation_queued", "success", "Refund Request ID: "+refund.ID)
	requestDeviceCommandFlush()
	c.JSON(http.StatusCreated, gin.H{"compensation": compensation})
}
