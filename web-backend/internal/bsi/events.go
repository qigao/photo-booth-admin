package bsi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const eventRevision = "1.1.1"

var (
	eventIDPattern   = regexp.MustCompile("^[A-Za-z0-9._:-]{1,192}$")
	minorPattern     = regexp.MustCompile("^[1-9][0-9]{0,9}$")
	errFactConflict  = errors.New("business fact conflict")
	errFactPending   = errors.New("business fact dependency pending")
	eventDefinitions = []struct {
		name     string
		required []string
		optional []string
	}{
		{"orders.recorded", []string{"orderId", "amountMinor", "currency"}, []string{"terminalId", "locationId"}},
		{"payments.confirmed", []string{"paymentId", "orderId", "amountMinor", "currency", "provider", "environment"}, []string{"paymentVersion", "transactionId"}},
		{"refunds.processed", []string{"refundId", "paymentId", "amountMinor", "currency"}, nil},
	}
)

type eventEnvelope struct {
	ID            string    `json:"eventId"`
	Source        string    `json:"source"`
	Type          string    `json:"type"`
	SchemaVersion string    `json:"schemaVersion"`
	TenantID      string    `json:"tenantId"`
	OccurredAt    time.Time `json:"occurredAt"`
	Subject       struct {
		Groups []string `json:"groupIds"`
	} `json:"subject"`
	CorrelationID string            `json:"correlationId,omitempty"`
	ContentType   string            `json:"dataContentType"`
	Data          map[string]string `json:"data"`
}

func eventDescriptors() []any {
	list := make([]any, 0, len(eventDefinitions))
	for _, def := range eventDefinitions {
		fields := map[string]any{}
		for _, key := range append(append([]string(nil), def.required...), def.optional...) {
			fields[key] = map[string]string{"type": "string"}
		}
		list = append(list, map[string]any{
			"type": def.name, "direction": "receive", "schemaVersion": revision,
			"dataSchema": map[string]any{"type": "object", "required": def.required, "additionalProperties": false, "properties": fields},
		})
	}
	return list
}

func (s *service) receive(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_CONTENT_TYPE")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPayloadBytes)
	var event eventEnvelope
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&event)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == nil {
			err = errors.New("expected one event")
		} else if err == io.EOF {
			err = nil
		}
	}
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE")
	case err != nil || !eventIDPattern.MatchString(event.ID) || event.OccurredAt.IsZero() || event.OccurredAt.Nanosecond()%int(time.Millisecond) != 0 ||
		(event.CorrelationID != "" && !eventIDPattern.MatchString(event.CorrelationID)):
		fail(w, http.StatusBadRequest, "INVALID_EVENT")
	case event.Source != s.eventSource || event.TenantID != s.tenantID ||
		len(event.Subject.Groups) != 1 || event.Subject.Groups[0] != s.groupID:
		fail(w, http.StatusForbidden, "OUT_OF_SCOPE")
	case event.SchemaVersion != revision:
		fail(w, http.StatusPreconditionFailed, "SCHEMA_MISMATCH")
	case event.ContentType != "application/json":
		fail(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_EVENT_CONTENT")
	default:
		minor, valid := validateFact(event)
		if !valid {
			fail(w, http.StatusUnprocessableEntity, "INVALID_BUSINESS_FACT")
			return
		}
		event.OccurredAt = event.OccurredAt.UTC()
		if err := s.commitFact(ctx, event, minor); err != nil {
			switch {
			case errors.Is(err, errFactConflict):
				fail(w, http.StatusConflict, "BUSINESS_FACT_CONFLICT")
			case errors.Is(err, errFactPending):
				w.Header().Set("Retry-After", "1")
				fail(w, http.StatusServiceUnavailable, "BUSINESS_FACT_DEPENDENCY_PENDING")
			default:
				log.Printf("BSI business fact transaction failed for request %s", r.Header.Get("X-Request-ID"))
				w.Header().Set("Retry-After", "1")
				fail(w, http.StatusServiceUnavailable, "UNAVAILABLE")
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func validateFact(event eventEnvelope) (int64, bool) {
	for _, def := range eventDefinitions {
		if event.Type != def.name {
			continue
		}
		allowed := make(map[string]bool)
		for _, key := range def.required {
			if event.Data[key] == "" {
				return 0, false
			}
			allowed[key] = true
		}
		for _, key := range def.optional {
			allowed[key] = true
		}
		for key, value := range event.Data {
			if !allowed[key] || (!scopeID.MatchString(value) && key != "amountMinor") {
				return 0, false
			}
		}
		if !minorPattern.MatchString(event.Data["amountMinor"]) {
			return 0, false
		}
		minor, err := strconv.ParseInt(event.Data["amountMinor"], 10, 64)
		if err != nil {
			return 0, false
		}
		currency := event.Data["currency"]
		if currency != "CNY" && currency != "USD" && currency != "EUR" {
			return 0, false
		}
		if event.Type == "payments.confirmed" {
			if version, supplied := event.Data["paymentVersion"]; supplied {
				sequence, err := strconv.ParseUint(version, 10, 53)
				if err != nil || sequence == 0 || strconv.FormatUint(sequence, 10) != version {
					return 0, false
				}
			}
			provider, environment := event.Data["provider"], event.Data["environment"]
			switch provider {
			case "wechat", "alipay", "paypal", "dummy":
			default:
				return 0, false
			}
			if (environment != "production" && environment != "sandbox") ||
				(provider == "dummy" && environment != "sandbox") {
				return 0, false
			}
		}
		return minor, true
	}
	return 0, false
}

func (s *service) commitFact(ctx context.Context, event eventEnvelope, minor int64) error {
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(encoded)
	receipt := models.BSIBusinessReceipt{
		TenantID: event.TenantID, Source: event.Source, EventID: event.ID, Digest: hex.EncodeToString(digest[:]),
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var tenant models.Tenant
		if err := tx.Select("id").First(&tenant, "id = ?", event.TenantID).Error; err != nil {
			return err
		}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var saved models.BSIBusinessReceipt
			err := tx.First(&saved, "tenant_id = ? AND source = ? AND event_id = ?", event.TenantID, event.Source, event.ID).Error
			if err != nil {
				return err
			}
			if saved.Digest != receipt.Digest {
				return errFactConflict
			}
			return nil
		}
		switch event.Type {
		case "orders.recorded":
			return saveOrderFact(tx, event, minor)
		case "payments.confirmed":
			return savePaymentFact(tx, event, minor)
		case "refunds.processed":
			return saveRefundFact(tx, event, minor)
		}
		return errFactConflict
	})
}

func amountMinor(amount float64) int64 { return int64(math.Round(amount * 100)) }

func saveOrderFact(tx *gorm.DB, event eventEnvelope, minor int64) error {
	order := models.PrintOrder{ID: event.Data["orderId"], TenantID: event.TenantID,
		DeviceID: event.Data["terminalId"], BusinessLocation: event.Data["locationId"],
		BusinessCurrency: event.Data["currency"], TotalAmount: float64(minor) / 100, CreatedAt: event.OccurredAt}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Omit(clause.Associations).Create(&order)
	if result.Error != nil || result.RowsAffected != 0 {
		return result.Error
	}
	var existing models.PrintOrder
	if err := tx.Unscoped().First(&existing, "id = ?", order.ID).Error; err != nil {
		return err
	}
	if existing.DeletedAt.Valid || existing.TenantID != order.TenantID || existing.DeviceID != order.DeviceID ||
		existing.BusinessLocation != order.BusinessLocation || existing.BusinessCurrency != order.BusinessCurrency ||
		amountMinor(existing.TotalAmount) != minor || !existing.CreatedAt.Equal(event.OccurredAt) {
		return errFactConflict
	}
	return nil
}

func savePaymentFact(tx *gorm.DB, event eventEnvelope, minor int64) error {
	data := event.Data
	var order models.PrintOrder
	err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, "id = ?", data["orderId"]).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errFactPending
	}
	if err != nil {
		return err
	}
	if order.DeletedAt.Valid || order.TenantID != event.TenantID || (order.PaymentID != "" && order.PaymentID != data["paymentId"]) ||
		amountMinor(order.TotalAmount) != minor || (order.BusinessCurrency != "" && order.BusinessCurrency != data["currency"]) {
		return errFactConflict
	}
	var priorPayment models.Payment
	err = tx.Unscoped().First(&priorPayment, "id = ?", data["paymentId"]).Error
	if err == nil {
		if priorPayment.DeletedAt.Valid || priorPayment.TenantID != event.TenantID || priorPayment.OrderID != order.ID ||
			priorPayment.Provider != data["provider"] || priorPayment.PaymentEnvironment != data["environment"] ||
			priorPayment.Currency != data["currency"] || amountMinor(priorPayment.Amount) != minor ||
			(data["transactionId"] != "" && priorPayment.ExternalID != data["transactionId"]) ||
			priorPayment.ConfirmedAt == nil || !priorPayment.ConfirmedAt.Equal(event.OccurredAt) ||
			(priorPayment.Status != "success" && priorPayment.Status != "refunded") || order.PaymentID != priorPayment.ID {
			return errFactConflict
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if order.PaymentID != "" || order.Status != "created" || event.OccurredAt.Before(order.CreatedAt) {
		return errFactConflict
	}
	payment := models.Payment{ID: data["paymentId"], OrderID: order.ID, TenantID: event.TenantID,
		Provider: data["provider"], Currency: data["currency"], PaymentEnvironment: data["environment"],
		Amount: float64(minor) / 100, ExternalID: data["transactionId"], Status: "success", CreatedAt: event.OccurredAt, ConfirmedAt: &event.OccurredAt}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&payment)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errFactConflict
	}
	return tx.Model(&order).Updates(map[string]any{"payment_id": payment.ID, "status": "paid"}).Error
}

func saveRefundFact(tx *gorm.DB, event eventEnvelope, minor int64) error {
	data := event.Data
	var payment models.Payment
	err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).First(&payment, "id = ?", data["paymentId"]).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errFactPending
	}
	if err != nil {
		return err
	}
	if payment.DeletedAt.Valid || payment.TenantID != event.TenantID || payment.Currency != data["currency"] ||
		payment.ConfirmedAt == nil || event.OccurredAt.Before(*payment.ConfirmedAt) ||
		(payment.Status != "success" && payment.Status != "refunded") {
		return errFactConflict
	}
	var existing models.PaymentRefundRequest
	err = tx.Unscoped().First(&existing, "id = ?", data["refundId"]).Error
	if err == nil {
		if existing.DeletedAt.Valid || existing.TenantID != event.TenantID || existing.PaymentID != payment.ID ||
			existing.Status != "processed" || amountMinor(existing.Amount) != minor ||
			existing.ProcessedAt == nil || !existing.ProcessedAt.Equal(event.OccurredAt) {
			return errFactConflict
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	var refunded float64
	if err := tx.Model(&models.PaymentRefundRequest{}).Select("COALESCE(SUM(amount), 0)").
		Where("tenant_id = ? AND payment_id = ? AND status = ?", event.TenantID, payment.ID, "processed").Scan(&refunded).Error; err != nil {
		return err
	}
	refundedMinor := amountMinor(refunded)
	if payment.Status == "refunded" || minor > amountMinor(payment.Amount)-refundedMinor {
		return errFactConflict
	}
	refund := models.PaymentRefundRequest{ID: data["refundId"], PaymentID: payment.ID,
		TenantID: event.TenantID, Provider: payment.Provider, RequestedBy: event.Source, Amount: float64(minor) / 100,
		Status: "processed", CreatedAt: event.OccurredAt, ProcessedAt: &event.OccurredAt}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&refund)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errFactConflict
	}
	if minor+refundedMinor == amountMinor(payment.Amount) {
		return tx.Model(&payment).Update("status", "refunded").Error
	}
	return nil
}
