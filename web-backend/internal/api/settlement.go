package api

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	settlementSourceChannel    = "channel"
	settlementSourceSimulation = "simulation"
	settlementStatusDraft      = "draft"
	settlementStatusReviewed   = "reviewed"
	settlementStatusPayable    = "payable"
	settlementStatusPaid       = "paid"
	settlementStatusSimulated  = "simulated_paid"
	settlementStatusZero       = "settled_zero"
)

type settlementRule struct {
	ID                                 string
	FeeBps, FixedFeeMinor, PlatformBps int64
}
type settlementEntry struct {
	ID, TenantID, LocationID, OrderID, Source, EvidenceID, Kind, Currency string
	AmountMinor, CumulativeRefundBeforeMinor                              int64
	OccurredAt, RuleAt                                                    time.Time
	Rule                                                                  settlementRule
	FeeMinor, PlatformMinor, DueMinor                                     int64
}

func settlementShare(amount, bps int64) (int64, error) {
	n := new(big.Int).Mul(big.NewInt(amount), big.NewInt(bps))
	sign := int64(1)
	if n.Sign() < 0 {
		sign = -1
		n.Abs(n)
	}
	n.Add(n, big.NewInt(5000))
	n.Quo(n, big.NewInt(10000))
	n.Mul(n, big.NewInt(sign))
	if !n.IsInt64() {
		return 0, errors.New("currency total exceeds supported financial range")
	}
	return n.Int64(), nil
}

func settlementAdd(values ...int64) (int64, error) {
	total := new(big.Int)
	for _, value := range values {
		total.Add(total, big.NewInt(value))
	}
	if !total.IsInt64() {
		return 0, errors.New("currency total exceeds supported financial range")
	}
	return total.Int64(), nil
}

func settlementNegate(value int64) (int64, error) {
	if value == math.MinInt64 {
		return 0, errors.New("currency total exceeds supported financial range")
	}
	return -value, nil
}

func calculateSettlementEntry(e settlementEntry) (settlementEntry, error) {
	fee := int64(0)
	if e.Kind == "payment" {
		percentage, err := settlementShare(e.AmountMinor, e.Rule.FeeBps)
		if err != nil {
			return e, err
		}
		fee, err = settlementAdd(percentage, e.Rule.FixedFeeMinor)
		if err != nil {
			return e, err
		}
	}
	negativeFee, err := settlementNegate(fee)
	if err != nil {
		return e, err
	}
	base, err := settlementAdd(e.AmountMinor, negativeFee)
	if err != nil {
		return e, err
	}
	platform := int64(0)
	if e.Kind == "refund" {
		refundIncrease, err := settlementNegate(e.AmountMinor)
		if err != nil {
			return e, err
		}
		after, err := settlementAdd(e.CumulativeRefundBeforeMinor, refundIncrease)
		if err != nil {
			return e, err
		}
		beforeShare, err := settlementShare(e.CumulativeRefundBeforeMinor, e.Rule.PlatformBps)
		if err != nil {
			return e, err
		}
		afterShare, err := settlementShare(after, e.Rule.PlatformBps)
		if err != nil {
			return e, err
		}
		negativeAfterShare, err := settlementNegate(afterShare)
		if err != nil {
			return e, err
		}
		platform, err = settlementAdd(beforeShare, negativeAfterShare)
		if err != nil {
			return e, err
		}
	} else if e.Kind != "adjustment" {
		platform, err = settlementShare(base, e.Rule.PlatformBps)
		if err != nil {
			return e, err
		}
	}
	negativePlatform, err := settlementNegate(platform)
	if err != nil {
		return e, err
	}
	due, err := settlementAdd(base, negativePlatform)
	if err != nil {
		return e, err
	}
	e.FeeMinor, e.PlatformMinor, e.DueMinor = fee, platform, due
	return e, nil
}

func canManageSettlements(role string) bool {
	return role == "admin" || role == "accountant" || role == "super_admin"
}
func requireSettlementAccess(c *gin.Context, write bool) bool {
	if !canManageSettlements(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return false
	}
	if write && c.GetString("user_role") == "accountant" {
		return true
	}
	return true
}

func settlementTenant(c *gin.Context, requested string) (string, bool) {
	return resolveScopedTenantID(c, requested)
}

func parseSettlementTime(raw string, endOfDay bool) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("date is required")
	}
	if len(raw) == len("2006-01-02") {
		date, err := time.ParseInLocation("2006-01-02", raw, time.FixedZone("Asia/Shanghai", 8*60*60))
		if err != nil {
			return time.Time{}, errors.New("invalid date")
		}
		if endOfDay {
			date = date.Add(24 * time.Hour)
		}
		return date.UTC(), nil
	}
	date, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, errors.New("invalid date")
	}
	return date, nil
}

func parseSettlementMinor(value json.RawMessage) (int64, error) {
	var n int64
	if err := json.Unmarshal(value, &n); err == nil {
		return n, nil
	}
	var text string
	if err := json.Unmarshal(value, &text); err == nil {
		return strconv.ParseInt(text, 10, 64)
	}
	return 0, errors.New("invalid minor amount")
}

func settlementCurrency(value string) (string, error) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if len(value) != 3 || value[0] < 'A' || value[0] > 'Z' || value[1] < 'A' || value[1] > 'Z' || value[2] < 'A' || value[2] > 'Z' {
		return "", errors.New("invalid currency")
	}
	return value, nil
}

func settlementMinorFromAmount(value float64) (int64, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, errors.New("invalid payment amount")
	}
	scaled := math.Round(value * 100)
	if scaled < float64(math.MinInt64) || scaled > float64(math.MaxInt64) {
		return 0, errors.New("currency amount exceeds supported financial range")
	}
	return int64(scaled), nil
}

func settlementSource(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value != settlementSourceChannel && value != settlementSourceSimulation {
		return "", errors.New("invalid settlement source")
	}
	return value, nil
}

func settlementRuleFor(db *gorm.DB, tenantID, locationID, currency string, at time.Time) (models.SettlementRule, error) {
	var rule models.SettlementRule
	err := db.Where("tenant_id = ? AND location_id = ? AND currency = ? AND effective_at <= ?", tenantID, locationID, currency, at).Order("effective_at DESC").First(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return rule, errors.New("missing settlement rule for evidence time")
	}
	return rule, err
}

func modelSettlementEntry(e settlementEntry) models.SettlementLedgerEntry {
	return models.SettlementLedgerEntry{ID: e.ID, TenantID: e.TenantID, LocationID: e.LocationID, OrderID: e.OrderID, Source: e.Source, EvidenceID: e.EvidenceID, Kind: e.Kind, AmountMinor: e.AmountMinor, Currency: e.Currency, OccurredAt: e.OccurredAt, RuleAt: e.RuleAt, CumulativeRefundBeforeMinor: e.CumulativeRefundBeforeMinor, RuleID: e.Rule.ID, FeeBps: e.Rule.FeeBps, FixedFeeMinor: e.Rule.FixedFeeMinor, PlatformBps: e.Rule.PlatformBps, FeeMinor: e.FeeMinor, PlatformMinor: e.PlatformMinor, DueMinor: e.DueMinor}
}

func settlementEntryFromModel(e models.SettlementLedgerEntry) settlementEntry {
	return settlementEntry{ID: e.ID, TenantID: e.TenantID, LocationID: e.LocationID, OrderID: e.OrderID, Source: e.Source, EvidenceID: e.EvidenceID, Kind: e.Kind, AmountMinor: e.AmountMinor, Currency: e.Currency, OccurredAt: e.OccurredAt, RuleAt: e.RuleAt, CumulativeRefundBeforeMinor: e.CumulativeRefundBeforeMinor, Rule: settlementRule{ID: e.RuleID, FeeBps: e.FeeBps, FixedFeeMinor: e.FixedFeeMinor, PlatformBps: e.PlatformBps}, FeeMinor: e.FeeMinor, PlatformMinor: e.PlatformMinor, DueMinor: e.DueMinor}
}

func totalsJSON(entries []settlementEntry, status string) (map[string]int64, error) {
	result := map[string]int64{"gross_minor": 0, "refund_minor": 0, "net_minor": 0, "fees_minor": 0, "platform_minor": 0, "adjustment_minor": 0, "due_minor": 0, "pending_minor": 0, "paid_minor": 0, "simulated_paid_minor": 0}
	for _, e := range entries {
		if e.Kind == "payment" {
			value, err := settlementAdd(result["gross_minor"], e.AmountMinor)
			if err != nil {
				return nil, err
			}
			result["gross_minor"] = value
		}
		if e.Kind == "refund" {
			refundIncrease, err := settlementNegate(e.AmountMinor)
			if err != nil {
				return nil, err
			}
			value, err := settlementAdd(result["refund_minor"], refundIncrease)
			if err != nil {
				return nil, err
			}
			result["refund_minor"] = value
		}
		if e.Kind == "adjustment" {
			value, err := settlementAdd(result["adjustment_minor"], e.AmountMinor)
			if err != nil {
				return nil, err
			}
			result["adjustment_minor"] = value
		}
		fees, err := settlementAdd(result["fees_minor"], e.FeeMinor)
		if err != nil {
			return nil, err
		}
		platform, err := settlementAdd(result["platform_minor"], e.PlatformMinor)
		if err != nil {
			return nil, err
		}
		due, err := settlementAdd(result["due_minor"], e.DueMinor)
		if err != nil {
			return nil, err
		}
		result["fees_minor"], result["platform_minor"], result["due_minor"] = fees, platform, due
	}
	negativeRefund, err := settlementNegate(result["refund_minor"])
	if err != nil {
		return nil, err
	}
	net, err := settlementAdd(result["gross_minor"], negativeRefund)
	if err != nil {
		return nil, err
	}
	result["net_minor"] = net
	if status != settlementStatusPaid && status != settlementStatusSimulated && status != settlementStatusZero {
		result["pending_minor"] = result["due_minor"]
	}
	if status == settlementStatusPaid {
		result["paid_minor"] = result["due_minor"]
	}
	if status == settlementStatusSimulated {
		result["simulated_paid_minor"] = result["due_minor"]
	}
	return result, nil
}

func loadSettlementEntries(db *gorm.DB, bill models.SettlementBill) ([]settlementEntry, error) {
	var rows []models.SettlementLedgerEntry
	query := db.Where("tenant_id = ? AND location_id = ? AND currency = ? AND source = ? AND occurred_at >= ? AND occurred_at < ?", bill.TenantID, bill.LocationID, bill.Currency, bill.Source, bill.FromAt, bill.ToAt).
		Where("kind <> ?", "adjustment").
		Where("NOT EXISTS (SELECT 1 FROM settlement_bill_entries sbe WHERE sbe.ledger_entry_id = settlement_ledger_entries.id AND sbe.bill_id <> ?)", bill.ID).Order("occurred_at ASC, id ASC")
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}
	entries := make([]settlementEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, settlementEntryFromModel(row))
	}
	return entries, nil
}

func saveSettlementBill(db *gorm.DB, bill *models.SettlementBill, entries []settlementEntry) error {
	for i := range entries {
		var err error
		entries[i], err = calculateSettlementEntry(entries[i])
		if err != nil {
			return err
		}
		if entries[i].Kind == "payment" && entries[i].FeeMinor > entries[i].AmountMinor {
			return errors.New("payment fee exceeds confirmed payment amount")
		}
	}
	values, err := totalsJSON(entries, bill.Status)
	if err != nil {
		return err
	}
	bill.GrossMinor = values["gross_minor"]
	bill.RefundMinor = values["refund_minor"]
	bill.NetMinor = values["net_minor"]
	bill.FeesMinor = values["fees_minor"]
	bill.PlatformMinor = values["platform_minor"]
	bill.AdjustmentMinor = values["adjustment_minor"]
	bill.DueMinor = values["due_minor"]
	bill.PendingMinor = values["pending_minor"]
	bill.PaidMinor = values["paid_minor"]
	bill.SimulatedPaidMinor = values["simulated_paid_minor"]
	if err := db.Save(bill).Error; err != nil {
		return err
	}
	if err := db.Where("bill_id = ?", bill.ID).Delete(&models.SettlementBillEntry{}).Error; err != nil {
		return err
	}
	for _, entry := range entries {
		if err := db.Create(&models.SettlementBillEntry{BillID: bill.ID, LedgerEntryID: entry.ID}).Error; err != nil {
			return err
		}
	}
	return nil
}

func recalculateSettlementBill(db *gorm.DB, bill *models.SettlementBill) error {
	var links []models.SettlementBillEntry
	if err := db.Where("bill_id = ?", bill.ID).Find(&links).Error; err != nil {
		return err
	}
	if len(links) == 0 {
		return db.Save(bill).Error
	}
	ids := make([]string, 0, len(links))
	for _, link := range links {
		ids = append(ids, link.LedgerEntryID)
	}
	var rows []models.SettlementLedgerEntry
	if err := db.Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	entries := make([]settlementEntry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, settlementEntryFromModel(row))
	}
	values, err := totalsJSON(entries, bill.Status)
	if err != nil {
		return err
	}
	bill.GrossMinor = values["gross_minor"]
	bill.RefundMinor = values["refund_minor"]
	bill.NetMinor = values["net_minor"]
	bill.FeesMinor = values["fees_minor"]
	bill.PlatformMinor = values["platform_minor"]
	bill.AdjustmentMinor = values["adjustment_minor"]
	bill.DueMinor = values["due_minor"]
	bill.PendingMinor = values["pending_minor"]
	bill.PaidMinor = values["paid_minor"]
	bill.SimulatedPaidMinor = values["simulated_paid_minor"]
	return db.Save(bill).Error
}

func settlementBillResponse(db *gorm.DB, bill models.SettlementBill) (gin.H, error) {
	var links []models.SettlementBillEntry
	if err := db.Where("bill_id = ?", bill.ID).Find(&links).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(links))
	for _, link := range links {
		ids = append(ids, link.LedgerEntryID)
	}
	var entries []models.SettlementLedgerEntry
	if len(ids) > 0 {
		if err := db.Where("id IN ?", ids).Order("occurred_at ASC, id ASC").Find(&entries).Error; err != nil {
			return nil, err
		}
	}
	entryJSON := make([]gin.H, 0, len(entries))
	for _, row := range entries {
		entryJSON = append(entryJSON, gin.H{"id": row.ID, "order_id": row.OrderID, "source": row.Source, "evidence_id": row.EvidenceID, "kind": row.Kind, "amount_minor": row.AmountMinor, "currency": row.Currency, "occurred_at": row.OccurredAt, "rule_at": row.RuleAt, "fee_minor": row.FeeMinor, "platform_minor": row.PlatformMinor, "due_minor": row.DueMinor})
	}
	var receipt models.SettlementReceipt
	receiptResult := db.Where("bill_id = ?", bill.ID).First(&receipt)
	body := gin.H{"id": bill.ID, "tenant_id": bill.TenantID, "location_id": bill.LocationID, "currency": bill.Currency, "source": bill.Source, "from": bill.FromAt, "to": bill.ToAt, "request_key": bill.RequestKey, "status": bill.Status, "creator_id": bill.CreatorID, "reviewer_id": bill.ReviewerID, "reviewed_at": bill.ReviewedAt, "created_at": bill.CreatedAt, "entries": entryJSON, "totals": gin.H{"gross_minor": bill.GrossMinor, "refund_minor": bill.RefundMinor, "net_minor": bill.NetMinor, "fees_minor": bill.FeesMinor, "platform_minor": bill.PlatformMinor, "adjustment_minor": bill.AdjustmentMinor, "due_minor": bill.DueMinor, "pending_minor": bill.PendingMinor, "paid_minor": bill.PaidMinor, "simulated_paid_minor": bill.SimulatedPaidMinor}}
	if receiptResult.Error == nil {
		body["payment"] = receiptResponse(receipt)
	}
	return body, nil
}

func settlementBillSummaryResponse(db *gorm.DB, bill models.SettlementBill) (gin.H, error) {
	var receipt models.SettlementReceipt
	receiptResult := db.Where("bill_id = ?", bill.ID).First(&receipt)
	body := gin.H{"id": bill.ID, "tenant_id": bill.TenantID, "location_id": bill.LocationID, "currency": bill.Currency, "source": bill.Source, "from": bill.FromAt, "to": bill.ToAt, "request_key": bill.RequestKey, "status": bill.Status, "creator_id": bill.CreatorID, "reviewer_id": bill.ReviewerID, "reviewed_at": bill.ReviewedAt, "created_at": bill.CreatedAt, "entries": []gin.H{}, "totals": gin.H{"gross_minor": bill.GrossMinor, "refund_minor": bill.RefundMinor, "net_minor": bill.NetMinor, "fees_minor": bill.FeesMinor, "platform_minor": bill.PlatformMinor, "adjustment_minor": bill.AdjustmentMinor, "due_minor": bill.DueMinor, "pending_minor": bill.PendingMinor, "paid_minor": bill.PaidMinor, "simulated_paid_minor": bill.SimulatedPaidMinor}}
	if receiptResult.Error == nil {
		body["payment"] = receiptResponse(receipt)
	}
	return body, nil
}

func settlementBillPagedResponse(c *gin.Context, db *gorm.DB, bill models.SettlementBill) (gin.H, error) {
	body, err := settlementBillSummaryResponse(db, bill)
	if err != nil {
		return nil, err
	}
	page, pageSize := boundedNamedPageQuery(c, "entries", 20, 100)
	query := db.Table("settlement_ledger_entries").Joins("JOIN settlement_bill_entries ON settlement_bill_entries.ledger_entry_id = settlement_ledger_entries.id").Where("settlement_bill_entries.bill_id = ?", bill.ID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}
	var entries []models.SettlementLedgerEntry
	if err := query.Order("settlement_ledger_entries.occurred_at ASC, settlement_ledger_entries.id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&entries).Error; err != nil {
		return nil, err
	}
	entryJSON := make([]gin.H, 0, len(entries))
	for _, row := range entries {
		entryJSON = append(entryJSON, gin.H{"id": row.ID, "order_id": row.OrderID, "source": row.Source, "evidence_id": row.EvidenceID, "kind": row.Kind, "amount_minor": row.AmountMinor, "currency": row.Currency, "occurred_at": row.OccurredAt, "rule_at": row.RuleAt, "fee_minor": row.FeeMinor, "platform_minor": row.PlatformMinor, "due_minor": row.DueMinor})
	}
	body["entries"] = entryJSON
	body["entries_pagination"] = gin.H{"total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)}
	return body, nil
}

func receiptResponse(receipt models.SettlementReceipt) gin.H {
	if receipt.ID == "" {
		return nil
	}
	result := gin.H{"direction": receipt.Direction, "request_key": receipt.RequestKey, "reference": receipt.Reference, "reason": receipt.Reason, "actor_id": receipt.ActorID, "at": receipt.RecordedAt, "amount_minor": receipt.AmountMinor, "currency": receipt.Currency, "received_at": receipt.ReceivedAt, "verified_by": receipt.VerifiedBy, "verified_at": receipt.VerifiedAt, "verification_reason": receipt.VerificationReason, "rejected_by": receipt.RejectedBy, "rejected_at": receipt.RejectedAt, "rejection_reason": receipt.RejectionReason}
	if strings.TrimSpace(receipt.HistoryJSON) != "" {
		var history []gin.H
		if json.Unmarshal([]byte(receipt.HistoryJSON), &history) == nil {
			result["history"] = history
		}
	}
	return result
}

func receiptSnapshot(receipt models.SettlementReceipt) gin.H {
	return gin.H{"direction": receipt.Direction, "request_key": receipt.RequestKey, "reference": receipt.Reference, "reason": receipt.Reason, "actor_id": receipt.ActorID, "at": receipt.RecordedAt, "amount_minor": receipt.AmountMinor, "currency": receipt.Currency, "received_at": receipt.ReceivedAt, "verified_by": receipt.VerifiedBy, "verified_at": receipt.VerifiedAt, "verification_reason": receipt.VerificationReason, "rejected_by": receipt.RejectedBy, "rejected_at": receipt.RejectedAt, "rejection_reason": receipt.RejectionReason}
}

func settlementJSONError(c *gin.Context, status int, err error) {
	c.JSON(status, gin.H{"error": err.Error()})
}

// ListSettlements returns the operator's bill register plus unresolved cases.
func ListSettlements(c *gin.Context) {
	if !requireSettlementAccess(c, false) {
		return
	}
	requestedTenantID := strings.TrimSpace(c.Query("tenant_id"))
	allOperators := c.GetString("user_role") == "super_admin" && requestedTenantID == ""
	tenantID := ""
	if !allOperators {
		var ok bool
		tenantID, ok = settlementTenant(c, requestedTenantID)
		if !ok {
			return
		}
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	query := database.DB
	if !allOperators {
		query = query.Where("tenant_id = ?", tenantID)
	}
	for column, value := range map[string]string{"location_id": c.Query("location_id"), "currency": strings.ToUpper(c.Query("currency")), "source": c.Query("source"), "status": c.Query("status")} {
		if strings.TrimSpace(value) != "" {
			query = query.Where(column+" = ?", value)
		}
	}
	var windowStart, windowEnd *time.Time
	if raw := strings.TrimSpace(c.Query("start_at")); raw != "" {
		parsed, err := parseSettlementTime(raw, false)
		if err != nil {
			settlementJSONError(c, http.StatusBadRequest, err)
			return
		}
		windowStart = &parsed
		query = query.Where("to_at > ?", parsed)
	}
	if raw := strings.TrimSpace(c.Query("end_at")); raw != "" {
		parsed, err := parseSettlementTime(raw, true)
		if err != nil {
			settlementJSONError(c, http.StatusBadRequest, err)
			return
		}
		windowEnd = &parsed
		query = query.Where("from_at < ?", parsed)
	}
	if windowStart != nil && windowEnd != nil && !windowStart.Before(*windowEnd) {
		settlementJSONError(c, http.StatusBadRequest, errors.New("start_at must be before end_at"))
		return
	}
	var total int64
	if err := query.Model(&models.SettlementBill{}).Count(&total).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	var bills []models.SettlementBill
	if err := query.Order("from_at DESC, id DESC").Offset((page - 1) * size).Limit(size).Find(&bills).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	rows := make([]gin.H, 0, len(bills))
	for _, bill := range bills {
		body, err := settlementBillSummaryResponse(database.DB, bill)
		if err != nil {
			settlementJSONError(c, 500, err)
			return
		}
		rows = append(rows, body)
	}
	var cases []models.SettlementReconciliationCase
	caseQuery := database.DB
	if !allOperators {
		caseQuery = caseQuery.Where("tenant_id = ?", tenantID)
	}
	for column, value := range map[string]string{"location_id": c.Query("location_id"), "currency": strings.ToUpper(c.Query("currency")), "source": c.Query("source")} {
		if strings.TrimSpace(value) != "" {
			caseQuery = caseQuery.Where(column+" = ?", value)
		}
	}
	if windowStart != nil {
		caseQuery = caseQuery.Where("created_at >= ?", *windowStart)
	}
	if windowEnd != nil {
		caseQuery = caseQuery.Where("created_at < ?", *windowEnd)
	}
	casesPage, casesPageSize := boundedNamedPageQuery(c, "cases", 20, 100)
	var casesTotal int64
	if err := caseQuery.Model(&models.SettlementReconciliationCase{}).Count(&casesTotal).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	if err := caseQuery.Order("created_at DESC, id DESC").Offset((casesPage - 1) * casesPageSize).Limit(casesPageSize).Find(&cases).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"bills": rows, "total": total, "page": page, "page_size": size, "pages": paginationPages(total, size), "cases": cases, "cases_total": casesTotal, "cases_page": casesPage, "cases_page_size": casesPageSize, "cases_pages": paginationPages(casesTotal, casesPageSize)})
}

func GetSettlement(c *gin.Context) {
	if !requireSettlementAccess(c, false) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var bill models.SettlementBill
	if err := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).First(&bill).Error; err != nil {
		settlementJSONError(c, http.StatusNotFound, errors.New("settlement bill not found"))
		return
	}
	body, err := settlementBillPagedResponse(c, database.DB, bill)
	if err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusOK, body)
}

func CreateSettlementBill(c *gin.Context) {
	if !requireSettlementAccess(c, true) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var input struct {
		LocationID string `json:"location_id"`
		Currency   string `json:"currency"`
		Source     string `json:"source"`
		From       string `json:"from"`
		To         string `json:"to"`
		RequestKey string `json:"request_key"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	currency, err := settlementCurrency(input.Currency)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	source, err := settlementSource(input.Source)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	from, err := parseSettlementTime(input.From, false)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	to, err := parseSettlementTime(input.To, true)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	if !to.After(from) {
		settlementJSONError(c, 422, errors.New("invalid settlement period"))
		return
	}
	if strings.TrimSpace(input.LocationID) == "" || strings.TrimSpace(input.RequestKey) == "" {
		settlementJSONError(c, 422, errors.New("location_id and request_key are required"))
		return
	}
	locationID := strings.TrimSpace(input.LocationID)
	requestKey := strings.TrimSpace(input.RequestKey)
	var existing models.SettlementBill
	if database.DB.Where("tenant_id = ? AND request_key = ?", tenantID, requestKey).First(&existing).Error == nil {
		if existing.LocationID != locationID || existing.Currency != currency || existing.Source != source || !existing.FromAt.Equal(from) || !existing.ToAt.Equal(to) || existing.CreatorID != c.GetString("user_id") {
			settlementJSONError(c, 409, errors.New("conflicting bill request"))
			return
		}
		body, _ := settlementBillResponse(database.DB, existing)
		c.JSON(http.StatusOK, body)
		return
	}
	var bill models.SettlementBill
	bill.ID = uuid.New().String()
	bill.TenantID = tenantID
	bill.LocationID = locationID
	bill.Currency = currency
	bill.Source = source
	bill.FromAt = from
	bill.ToAt = to
	bill.RequestKey = requestKey
	bill.Status = settlementStatusDraft
	bill.CreatorID = c.GetString("user_id")
	bill.CreatedAt = time.Now().UTC()
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		entries, err := loadSettlementEntries(tx, bill)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return errors.New("draft is empty or entries are already billed")
		}
		for i := range entries {
			rule, err := settlementRuleFor(tx, tenantID, bill.LocationID, bill.Currency, entries[i].RuleAt)
			if err != nil {
				return err
			}
			entries[i].Rule = settlementRule{ID: rule.ID, FeeBps: rule.FeeBps, FixedFeeMinor: rule.FixedFeeMinor, PlatformBps: rule.PlatformBps}
		}
		if err := tx.Create(&bill).Error; err != nil {
			return err
		}
		return saveSettlementBill(tx, &bill, entries)
	}); err != nil {
		status := 422
		if strings.Contains(err.Error(), "already billed") || strings.Contains(err.Error(), "missing settlement") {
			status = 409
		}
		settlementJSONError(c, status, err)
		return
	}
	body, err := settlementBillResponse(database.DB, bill)
	if err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusCreated, body)
}

func settlementBillAction(c *gin.Context, action string) (*models.SettlementBill, bool) {
	if !requireSettlementAccess(c, true) {
		return nil, false
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return nil, false
	}
	var bill models.SettlementBill
	if err := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).First(&bill).Error; err != nil {
		settlementJSONError(c, 404, errors.New("settlement bill not found"))
		return nil, false
	}
	_ = action
	return &bill, true
}

func RefreshSettlementBill(c *gin.Context) {
	bill, ok := settlementBillAction(c, "refresh")
	if !ok {
		return
	}
	if bill.Status != settlementStatusDraft {
		settlementJSONError(c, 409, errors.New("only draft bills can be refreshed"))
		return
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		entries, err := loadSettlementEntries(tx, *bill)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return errors.New("draft is empty")
		}
		for i := range entries {
			rule, err := settlementRuleFor(tx, bill.TenantID, bill.LocationID, bill.Currency, entries[i].RuleAt)
			if err != nil {
				return err
			}
			entries[i].Rule = settlementRule{ID: rule.ID, FeeBps: rule.FeeBps, FixedFeeMinor: rule.FixedFeeMinor, PlatformBps: rule.PlatformBps}
		}
		return saveSettlementBill(tx, bill, entries)
	}); err != nil {
		settlementJSONError(c, 409, err)
		return
	}
	body, _ := settlementBillResponse(database.DB, *bill)
	c.JSON(http.StatusOK, body)
}

func ReviewSettlementBill(c *gin.Context) {
	bill, ok := settlementBillAction(c, "review")
	if !ok {
		return
	}
	if bill.CreatorID == c.GetString("user_id") {
		settlementJSONError(c, 409, errors.New("bill creator cannot review their own bill"))
		return
	}
	if bill.Status != settlementStatusDraft {
		settlementJSONError(c, 409, errors.New("bill is not awaiting review"))
		return
	}
	now := time.Now().UTC()
	bill.Status = settlementStatusReviewed
	bill.ReviewerID = c.GetString("user_id")
	bill.ReviewedAt = &now
	if err := database.DB.Save(bill).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	body, _ := settlementBillResponse(database.DB, *bill)
	c.JSON(http.StatusOK, body)
}

func MakeSettlementBillPayable(c *gin.Context) {
	bill, ok := settlementBillAction(c, "payable")
	if !ok {
		return
	}
	if bill.Status == settlementStatusPayable || bill.Status == settlementStatusPaid || bill.Status == settlementStatusSimulated || bill.Status == settlementStatusZero {
		body, _ := settlementBillResponse(database.DB, *bill)
		c.JSON(http.StatusOK, body)
		return
	}
	if bill.Status != settlementStatusReviewed {
		settlementJSONError(c, 409, errors.New("bill must be reviewed first"))
		return
	}
	var open int64
	database.DB.Model(&models.SettlementReconciliationCase{}).Where("tenant_id = ? AND location_id = ? AND status <> ?", bill.TenantID, bill.LocationID, "resolved").Count(&open)
	if open > 0 {
		settlementJSONError(c, 409, fmt.Errorf("resolve %d reconciliation cases before progressing this bill", open))
		return
	}
	bill.Status = settlementStatusPayable
	if err := database.DB.Save(bill).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	body, _ := settlementBillResponse(database.DB, *bill)
	c.JSON(http.StatusOK, body)
}

func RecordSettlementPayment(c *gin.Context) {
	bill, ok := settlementBillAction(c, "payment")
	if !ok {
		return
	}
	var input struct {
		RequestKey  string          `json:"request_key"`
		Reference   string          `json:"reference"`
		Reason      string          `json:"reason"`
		Direction   string          `json:"direction"`
		Currency    string          `json:"currency"`
		ReceivedAt  string          `json:"received_at"`
		AmountMinor json.RawMessage `json:"amount_minor"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	amount, err := parseSettlementMinor(input.AmountMinor)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	currency, err := settlementCurrency(input.Currency)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	received, err := parseSettlementTime(input.ReceivedAt, false)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	if received.After(time.Now().UTC()) {
		settlementJSONError(c, 422, errors.New("receipt date cannot be in the future"))
		return
	}
	direction := "none"
	if bill.DueMinor > 0 {
		direction = "platform_to_dealer"
	} else if bill.DueMinor < 0 {
		direction = "dealer_to_platform"
	}
	if input.Direction != "" && input.Direction != direction {
		settlementJSONError(c, 422, errors.New("invalid payment direction"))
		return
	}
	if amount < 0 || amount != abs64(bill.DueMinor) || currency != bill.Currency {
		settlementJSONError(c, 422, errors.New("receipt amount and currency must match the full bill balance"))
		return
	}
	if bill.Status != settlementStatusPayable {
		settlementJSONError(c, 409, errors.New("bill must be payable first"))
		return
	}
	if strings.TrimSpace(input.RequestKey) == "" || strings.TrimSpace(input.Reference) == "" {
		settlementJSONError(c, 422, errors.New("request_key and reference are required"))
		return
	}
	var receipt models.SettlementReceipt
	err = database.DB.Where("bill_id = ?", bill.ID).First(&receipt).Error
	if err == nil && receipt.RejectedBy == "" {
		if receipt.RequestKey != input.RequestKey || receipt.Reference != input.Reference || receipt.AmountMinor != amount {
			settlementJSONError(c, 409, errors.New("conflicting payment record"))
			return
		}
		body, _ := settlementBillResponse(database.DB, *bill)
		c.JSON(http.StatusOK, body)
		return
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		settlementJSONError(c, 500, err)
		return
	}
	if err := database.DB.Where("tenant_id = ? AND (request_key = ? OR reference = ?)", bill.TenantID, input.RequestKey, input.Reference).Where("bill_id <> ?", bill.ID).First(&models.SettlementReceipt{}).Error; err == nil {
		settlementJSONError(c, 409, errors.New("receipt reference or request key already used"))
		return
	}
	now := time.Now().UTC()
	if receipt.ID == "" {
		receipt.ID = uuid.New().String()
		receipt.BillID = bill.ID
	} else {
		var history []gin.H
		if strings.TrimSpace(receipt.HistoryJSON) != "" {
			_ = json.Unmarshal([]byte(receipt.HistoryJSON), &history)
		}
		history = append(history, receiptSnapshot(receipt))
		if encoded, encodeErr := json.Marshal(history); encodeErr == nil {
			receipt.HistoryJSON = string(encoded)
		}
		receipt.RejectedBy = ""
		receipt.RejectedAt = nil
		receipt.RejectionReason = ""
	}
	receipt.Direction = direction
	receipt.RequestKey = input.RequestKey
	receipt.Reference = input.Reference
	receipt.Reason = input.Reason
	receipt.ActorID = c.GetString("user_id")
	receipt.AmountMinor = amount
	receipt.Currency = currency
	receipt.ReceivedAt = received
	receipt.RecordedAt = now
	if err := database.DB.Save(&receipt).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	body, _ := settlementBillResponse(database.DB, *bill)
	c.JSON(http.StatusOK, body)
}

func abs64(value int64) int64 {
	if value == math.MinInt64 {
		return math.MaxInt64
	}
	if value < 0 {
		return -value
	}
	return value
}

func decideSettlementPayment(c *gin.Context, verify bool) {
	bill, ok := settlementBillAction(c, "verify")
	if !ok {
		return
	}
	var input struct {
		ReceiptRequestKey string `json:"receipt_request_key"`
		Reason            string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	var receipt models.SettlementReceipt
	if err := database.DB.Where("bill_id = ?", bill.ID).First(&receipt).Error; err != nil || receipt.RequestKey != input.ReceiptRequestKey {
		settlementJSONError(c, 409, errors.New("receipt changed; reopen the current receipt"))
		return
	}
	if receipt.ActorID == c.GetString("user_id") {
		settlementJSONError(c, 409, errors.New("receipt recorder cannot verify or reject their own receipt"))
		return
	}
	if receipt.VerifiedBy != "" || receipt.RejectedBy != "" {
		settlementJSONError(c, 409, errors.New("receipt is not awaiting independent review"))
		return
	}
	now := time.Now().UTC()
	if verify {
		receipt.VerifiedBy = c.GetString("user_id")
		receipt.VerifiedAt = &now
		receipt.VerificationReason = input.Reason
		if bill.DueMinor == 0 {
			bill.Status = settlementStatusZero
		} else if bill.Source == settlementSourceChannel {
			bill.Status = settlementStatusPaid
		} else {
			bill.Status = settlementStatusSimulated
		}
	} else {
		receipt.RejectedBy = c.GetString("user_id")
		receipt.RejectedAt = &now
		receipt.RejectionReason = input.Reason
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&receipt).Error; err != nil {
			return err
		}
		if err := recalculateSettlementBill(tx, bill); err != nil {
			return err
		}
		return tx.Save(bill).Error
	}); err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	body, _ := settlementBillResponse(database.DB, *bill)
	c.JSON(http.StatusOK, body)
}
func VerifySettlementPayment(c *gin.Context) { decideSettlementPayment(c, true) }
func RejectSettlementPayment(c *gin.Context) { decideSettlementPayment(c, false) }

func AddSettlementRule(c *gin.Context) {
	if !requireSettlementAccess(c, true) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var input struct {
		LocationID    string `json:"location_id"`
		Currency      string `json:"currency"`
		EffectiveAt   string `json:"effective_at"`
		FeeBps        int64  `json:"fee_bps"`
		FixedFeeMinor int64  `json:"fixed_fee_minor"`
		PlatformBps   int64  `json:"platform_bps"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	currency, err := settlementCurrency(input.Currency)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	effective, err := parseSettlementTime(input.EffectiveAt, false)
	if err != nil {
		settlementJSONError(c, 422, err)
		return
	}
	if input.FeeBps < 0 || input.FeeBps > 10000 || input.PlatformBps < 0 || input.PlatformBps > 10000 || input.FixedFeeMinor < 0 {
		settlementJSONError(c, 422, errors.New("invalid settlement rule"))
		return
	}
	locationID := strings.TrimSpace(input.LocationID)
	if locationID == "" {
		settlementJSONError(c, 422, errors.New("location_id is required"))
		return
	}
	var latest models.SettlementRule
	if database.DB.Where("tenant_id = ? AND location_id = ? AND currency = ?", tenantID, locationID, currency).Order("effective_at DESC").First(&latest).Error == nil && !effective.After(latest.EffectiveAt) {
		settlementJSONError(c, 409, errors.New("rule must be a newer version"))
		return
	}
	rule := models.SettlementRule{ID: uuid.New().String(), TenantID: tenantID, LocationID: locationID, Currency: currency, EffectiveAt: effective, FeeBps: input.FeeBps, FixedFeeMinor: input.FixedFeeMinor, PlatformBps: input.PlatformBps, CreatedAt: time.Now().UTC()}
	if err := database.DB.Create(&rule).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusCreated, rule)
}

// AddSettlementAdjustment records a signed correction as a new ledger event;
// the original bill snapshot and its evidence remain unchanged.
func AddSettlementAdjustment(c *gin.Context) {
	bill, ok := settlementBillAction(c, "adjust")
	if !ok {
		return
	}
	if bill.Status == settlementStatusDraft {
		settlementJSONError(c, http.StatusConflict, errors.New("adjustments require a reviewed bill"))
		return
	}
	var input struct {
		RequestKey  string          `json:"request_key"`
		Reason      string          `json:"reason"`
		AmountMinor json.RawMessage `json:"amount_minor"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, http.StatusBadRequest, err)
		return
	}
	amount, err := parseSettlementMinor(input.AmountMinor)
	if err != nil || amount == 0 || strings.TrimSpace(input.RequestKey) == "" || strings.TrimSpace(input.Reason) == "" {
		settlementJSONError(c, http.StatusUnprocessableEntity, errors.New("nonzero amount_minor, request_key and reason are required"))
		return
	}
	var existing models.SettlementLedgerEntry
	if database.DB.Where("tenant_id = ? AND source = ? AND evidence_id = ? AND kind = ?", bill.TenantID, bill.Source, input.RequestKey, "adjustment").First(&existing).Error == nil {
		if existing.AmountMinor != amount || existing.Reason != input.Reason || existing.ReferenceBillID != bill.ID {
			settlementJSONError(c, http.StatusConflict, errors.New("conflicting adjustment request"))
			return
		}
		c.JSON(http.StatusOK, existing)
		return
	}
	var first models.SettlementLedgerEntry
	if err := database.DB.Where("tenant_id = ? AND location_id = ? AND source = ? AND currency = ? AND kind <> ?", bill.TenantID, bill.LocationID, bill.Source, bill.Currency, "adjustment").Order("occurred_at ASC").First(&first).Error; err != nil {
		settlementJSONError(c, http.StatusConflict, errors.New("bill has no evidence rule snapshot"))
		return
	}
	entry := models.SettlementLedgerEntry{ID: uuid.New().String(), TenantID: bill.TenantID, LocationID: bill.LocationID, Source: bill.Source, EvidenceID: input.RequestKey, Kind: "adjustment", AmountMinor: amount, Currency: bill.Currency, OccurredAt: time.Now().UTC(), RuleAt: first.RuleAt, ReferenceBillID: bill.ID, Reason: input.Reason, ActorID: c.GetString("user_id")}
	if err := database.DB.Create(&entry).Error; err != nil {
		settlementJSONError(c, http.StatusInternalServerError, err)
		return
	}
	c.JSON(http.StatusCreated, entry)
}

func SyncSettlementEvidence(c *gin.Context) {
	if !requireSettlementAccess(c, true) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var input struct {
		LocationID string `json:"location_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	if strings.TrimSpace(input.LocationID) == "" {
		settlementJSONError(c, 422, errors.New("location_id is required"))
		return
	}
	inserted := 0
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var payments []models.Payment
		if err := tx.Where("tenant_id = ? AND order_id <> '' AND status IN ?", tenantID, []string{"success", "refunded"}).Find(&payments).Error; err != nil {
			return err
		}
		for _, payment := range payments {
			paymentAt := paymentConfirmationTime(payment)
			var order models.PrintOrder
			if tx.Where("id = ? AND tenant_id = ?", payment.OrderID, tenantID).First(&order).Error != nil {
				continue
			}
			location := order.BusinessLocation
			if location == "" && order.DeviceID != "" {
				var station models.Station
				err := tx.Select("id", "location").Where("id = ? AND tenant_id = ?", order.DeviceID, tenantID).First(&station).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				location = station.Location
			}
			if location != input.LocationID {
				continue
			}
			currency, err := settlementCurrency(payment.Currency)
			if err != nil {
				return err
			}
			amount, err := settlementMinorFromAmount(payment.Amount)
			if err != nil {
				return err
			}
			if amount <= 0 {
				return errors.New("confirmed payment amount must be positive")
			}
			source := settlementSourceChannel
			if dealerOverviewPaymentSource(payment) == "simulation" {
				source = settlementSourceSimulation
			}
			var recordedPayment models.SettlementLedgerEntry
			exists := tx.Where("tenant_id = ? AND source = ? AND evidence_id = ? AND kind = ?", tenantID, source, payment.ID, "payment").First(&recordedPayment).Error
			if exists == nil {
				if recordedPayment.AmountMinor != amount || recordedPayment.Currency != currency || recordedPayment.OrderID != payment.OrderID || !recordedPayment.OccurredAt.Equal(paymentAt) {
					return errors.New("confirmed payment evidence changed after synchronization")
				}
			} else if !errors.Is(exists, gorm.ErrRecordNotFound) {
				return exists
			} else {
				rule, err := settlementRuleFor(tx, tenantID, input.LocationID, currency, paymentAt)
				if err != nil {
					return err
				}
				entry := settlementEntry{ID: uuid.New().String(), TenantID: tenantID, LocationID: input.LocationID, OrderID: payment.OrderID, Source: source, EvidenceID: payment.ID, Kind: "payment", AmountMinor: amount, Currency: currency, OccurredAt: paymentAt, RuleAt: paymentAt, Rule: settlementRule{ID: rule.ID, FeeBps: rule.FeeBps, FixedFeeMinor: rule.FixedFeeMinor, PlatformBps: rule.PlatformBps}}
				entry, err = calculateSettlementEntry(entry)
				if err != nil {
					return err
				}
				recordedPayment = modelSettlementEntry(entry)
				if err := tx.Create(&recordedPayment).Error; err != nil {
					return err
				}
				inserted++
			}
			paymentEntry := settlementEntryFromModel(recordedPayment)
			var refunds []models.PaymentRefundRequest
			if err := tx.Where("payment_id = ? AND tenant_id = ? AND status = ?", payment.ID, tenantID, "processed").Order("processed_at ASC, updated_at ASC, id ASC").Find(&refunds).Error; err != nil {
				return err
			}
			var cumulative int64
			for _, refund := range refunds {
				refundAmount, err := settlementMinorFromAmount(refund.Amount)
				if err != nil {
					return err
				}
				if refundAmount <= 0 {
					return errors.New("processed refund amount must be positive")
				}
				refundCurrency, err := settlementCurrency(payment.Currency)
				if err != nil {
					return err
				}
				var recordedRefund models.SettlementLedgerEntry
				exists = tx.Where("tenant_id = ? AND source = ? AND evidence_id = ? AND kind = ?", tenantID, source, refund.ID, "refund").First(&recordedRefund).Error
				if exists == nil {
					occurred := refund.UpdatedAt
					if refund.ProcessedAt != nil {
						occurred = *refund.ProcessedAt
					}
					negativeRefundAmount, negateErr := settlementNegate(refundAmount)
					if negateErr != nil || recordedRefund.AmountMinor != negativeRefundAmount || recordedRefund.Currency != refundCurrency || recordedRefund.OrderID != payment.OrderID || !recordedRefund.OccurredAt.Equal(occurred) {
						return errors.New("processed refund evidence changed after synchronization")
					}
				} else if !errors.Is(exists, gorm.ErrRecordNotFound) {
					return exists
				} else {
					negativeRefundAmount, err := settlementNegate(refundAmount)
					if err != nil {
						return err
					}
					refundEntry := settlementEntry{ID: uuid.New().String(), TenantID: tenantID, LocationID: input.LocationID, OrderID: payment.OrderID, Source: source, EvidenceID: refund.ID, Kind: "refund", AmountMinor: negativeRefundAmount, Currency: refundCurrency, OccurredAt: func() time.Time {
						if refund.ProcessedAt != nil {
							return *refund.ProcessedAt
						}
						return refund.UpdatedAt
					}(), RuleAt: paymentEntry.RuleAt, CumulativeRefundBeforeMinor: cumulative, Rule: settlementRule{ID: paymentEntry.Rule.ID, FeeBps: paymentEntry.Rule.FeeBps, FixedFeeMinor: paymentEntry.Rule.FixedFeeMinor, PlatformBps: paymentEntry.Rule.PlatformBps}}
					refundEntry, err = calculateSettlementEntry(refundEntry)
					if err != nil {
						return err
					}
					recordedRefund = modelSettlementEntry(refundEntry)
					if err := tx.Create(&recordedRefund).Error; err != nil {
						return err
					}
					inserted++
				}
				cumulative, err = settlementAdd(cumulative, refundAmount)
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		settlementJSONError(c, 409, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"inserted": inserted})
}

func ListSettlementRules(c *gin.Context) {
	if !requireSettlementAccess(c, false) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	query := database.DB.Model(&models.SettlementRule{}).Where("tenant_id = ?", tenantID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	var rules []models.SettlementRule
	if err := query.Order("location_id,currency,effective_at DESC,id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rules).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"rules": rules, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

func CreateSettlementCase(c *gin.Context) {
	if !requireSettlementAccess(c, true) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var input struct {
		LocationID  string `json:"location_id"`
		OrderID     string `json:"order_id"`
		Source      string `json:"source"`
		Currency    string `json:"currency"`
		Type        string `json:"type"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		settlementJSONError(c, 400, err)
		return
	}
	if input.LocationID == "" || input.Type == "" || input.Description == "" {
		settlementJSONError(c, 422, errors.New("location_id, type and description are required"))
		return
	}
	locationID := strings.TrimSpace(input.LocationID)
	var locations int64
	err := database.DB.Model(&models.PrintOrder{}).Where("tenant_id = ? AND business_location = ?", tenantID, locationID).Limit(1).Count(&locations).Error
	if err == nil && locations == 0 {
		err = database.DB.Model(&models.Station{}).Where("tenant_id = ? AND location = ?", tenantID, locationID).Limit(1).Count(&locations).Error
	}
	if err != nil {
		settlementJSONError(c, http.StatusInternalServerError, err)
		return
	}
	if locations == 0 {
		settlementJSONError(c, http.StatusNotFound, errors.New("settlement location not found"))
		return
	}
	source := strings.TrimSpace(input.Source)
	if source != "" {
		normalizedSource, sourceErr := settlementSource(source)
		if sourceErr != nil {
			settlementJSONError(c, http.StatusUnprocessableEntity, sourceErr)
			return
		}
		source = normalizedSource
	}
	currency := strings.TrimSpace(input.Currency)
	if currency != "" {
		normalizedCurrency, currencyErr := settlementCurrency(currency)
		if currencyErr != nil {
			settlementJSONError(c, http.StatusUnprocessableEntity, currencyErr)
			return
		}
		currency = normalizedCurrency
	}
	caseRecord := models.SettlementReconciliationCase{ID: uuid.New().String(), TenantID: tenantID, LocationID: locationID, OrderID: input.OrderID, Source: source, Currency: currency, Type: input.Type, Description: input.Description, Status: "open", OpenedBy: c.GetString("user_id"), CreatedAt: time.Now().UTC()}
	if err := database.DB.Create(&caseRecord).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusCreated, caseRecord)
}
func ChangeSettlementCase(c *gin.Context) {
	if !requireSettlementAccess(c, true) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var item models.SettlementReconciliationCase
	if err := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).First(&item).Error; err != nil {
		settlementJSONError(c, 404, errors.New("settlement case not found"))
		return
	}
	action := c.Param("action")
	now := time.Now().UTC()
	switch action {
	case "submit":
		if item.Status != "open" {
			settlementJSONError(c, 409, errors.New("case is not open"))
			return
		}
		item.Status = "submitted"
	case "resolve":
		if item.Status == "resolved" {
			c.JSON(http.StatusOK, item)
			return
		}
		item.Status = "resolved"
		item.ResolvedBy = c.GetString("user_id")
		item.ResolvedAt = &now
	case "reopen":
		item.Status = "open"
		item.ResolvedBy = ""
		item.ResolvedAt = nil
	default:
		settlementJSONError(c, 404, errors.New("settlement case action not found"))
		return
	}
	if err := database.DB.Save(&item).Error; err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func ExportSettlementCSV(c *gin.Context) {
	if !requireSettlementAccess(c, false) {
		return
	}
	tenantID, ok := settlementTenant(c, c.Query("tenant_id"))
	if !ok {
		return
	}
	var bill models.SettlementBill
	if err := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), tenantID).First(&bill).Error; err != nil {
		settlementJSONError(c, 404, errors.New("settlement bill not found"))
		return
	}
	body, err := settlementBillResponse(database.DB, bill)
	if err != nil {
		settlementJSONError(c, 500, err)
		return
	}
	_ = body
	var entries []models.SettlementLedgerEntry
	database.DB.Table("settlement_ledger_entries").Joins("JOIN settlement_bill_entries ON settlement_bill_entries.ledger_entry_id = settlement_ledger_entries.id").Where("settlement_bill_entries.bill_id = ?", bill.ID).Order("occurred_at,id").Find(&entries)
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="settlement-`+bill.ID+`.csv"`)
	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"Bill", "Status", "Source", "Currency", "From", "To", "Gross minor units", "Refund minor units", "Net minor units", "Fees minor units", "Due minor units"})
	_ = w.Write([]string{bill.ID, bill.Status, bill.Source, bill.Currency, bill.FromAt.Format(time.RFC3339), bill.ToAt.Format(time.RFC3339), strconv.FormatInt(bill.GrossMinor, 10), strconv.FormatInt(bill.RefundMinor, 10), strconv.FormatInt(bill.NetMinor, 10), strconv.FormatInt(bill.FeesMinor, 10), strconv.FormatInt(bill.DueMinor, 10)})
	_ = w.Write([]string{"Evidence ID", "Kind", "Order ID", "Amount minor units", "Currency", "Occurred at", "Fee minor units", "Platform minor units", "Due minor units"})
	for _, entry := range entries {
		_ = w.Write([]string{entry.EvidenceID, entry.Kind, entry.OrderID, strconv.FormatInt(entry.AmountMinor, 10), entry.Currency, entry.OccurredAt.Format(time.RFC3339), strconv.FormatInt(entry.FeeMinor, 10), strconv.FormatInt(entry.PlatformMinor, 10), strconv.FormatInt(entry.DueMinor, 10)})
	}
	w.Flush()
}
