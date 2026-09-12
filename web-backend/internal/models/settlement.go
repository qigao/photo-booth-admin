package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// SettlementRule is versioned by effective time. Financial calculations copy
// the rule values onto ledger entries so later edits can never rewrite history.
type SettlementRule struct {
	ID            string    `gorm:"primaryKey" json:"id"`
	TenantID      string    `gorm:"index;not null" json:"tenant_id"`
	LocationID    string    `gorm:"index;not null" json:"location_id"`
	Currency      string    `gorm:"type:varchar(3);not null" json:"currency"`
	EffectiveAt   time.Time `gorm:"index;not null" json:"effective_at"`
	FeeBps        int64     `json:"fee_bps"`
	FixedFeeMinor int64     `json:"fixed_fee_minor"`
	PlatformBps   int64     `json:"platform_bps"`
	CreatedAt     time.Time `json:"created_at"`
}

func (r *SettlementRule) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

type SettlementLedgerEntry struct {
	ID                          string    `gorm:"primaryKey" json:"id"`
	TenantID                    string    `gorm:"index;not null" json:"tenant_id"`
	LocationID                  string    `gorm:"index;not null" json:"location_id"`
	OrderID                     string    `gorm:"index" json:"order_id"`
	Source                      string    `gorm:"index;not null" json:"source"`
	EvidenceID                  string    `gorm:"index;not null" json:"evidence_id"`
	Kind                        string    `gorm:"index;not null" json:"kind"`
	AmountMinor                 int64     `json:"amount_minor"`
	Currency                    string    `gorm:"type:varchar(3);not null" json:"currency"`
	OccurredAt                  time.Time `json:"occurred_at"`
	RuleAt                      time.Time `json:"rule_at"`
	OriginalPaymentID           string    `json:"original_payment_id,omitempty"`
	CumulativeRefundBeforeMinor int64     `json:"cumulative_refund_before_minor,omitempty"`
	ReferenceBillID             string    `json:"reference_bill_id,omitempty"`
	Reason                      string    `gorm:"type:text" json:"reason,omitempty"`
	ActorID                     string    `json:"actor_id,omitempty"`
	RuleID                      string    `json:"rule_id,omitempty"`
	FeeBps                      int64     `json:"fee_bps"`
	FixedFeeMinor               int64     `json:"fixed_fee_minor"`
	PlatformBps                 int64     `json:"platform_bps"`
	FeeMinor                    int64     `json:"fee_minor"`
	PlatformMinor               int64     `json:"platform_minor"`
	DueMinor                    int64     `json:"due_minor"`
	CreatedAt                   time.Time `json:"created_at"`
}

func (e *SettlementLedgerEntry) BeforeCreate(tx *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.New().String()
	}
	return nil
}

type SettlementBill struct {
	ID                 string     `gorm:"primaryKey" json:"id"`
	TenantID           string     `gorm:"index;not null" json:"tenant_id"`
	LocationID         string     `gorm:"index;not null" json:"location_id"`
	Currency           string     `gorm:"type:varchar(3);not null" json:"currency"`
	Source             string     `gorm:"index;not null" json:"source"`
	FromAt             time.Time  `gorm:"index;not null" json:"from"`
	ToAt               time.Time  `gorm:"index;not null" json:"to"`
	RequestKey         string     `gorm:"index;not null" json:"request_key"`
	Status             string     `gorm:"index;not null" json:"status"`
	CreatorID          string     `gorm:"index;not null" json:"creator_id"`
	ReviewerID         string     `json:"reviewer_id,omitempty"`
	ReviewedAt         *time.Time `json:"reviewed_at,omitempty"`
	GrossMinor         int64      `json:"gross_minor"`
	RefundMinor        int64      `json:"refund_minor"`
	NetMinor           int64      `json:"net_minor"`
	FeesMinor          int64      `json:"fees_minor"`
	PlatformMinor      int64      `json:"platform_minor"`
	AdjustmentMinor    int64      `json:"adjustment_minor"`
	DueMinor           int64      `json:"due_minor"`
	PendingMinor       int64      `json:"pending_minor"`
	PaidMinor          int64      `json:"paid_minor"`
	SimulatedPaidMinor int64      `json:"simulated_paid_minor"`
	CreatedAt          time.Time  `json:"created_at"`
}

func (b *SettlementBill) BeforeCreate(tx *gorm.DB) error {
	if b.ID == "" {
		b.ID = uuid.New().String()
	}
	return nil
}

type SettlementBillEntry struct {
	ID            string `gorm:"primaryKey" json:"id"`
	BillID        string `gorm:"uniqueIndex:idx_settlement_bill_entry;not null" json:"bill_id"`
	LedgerEntryID string `gorm:"uniqueIndex:idx_settlement_bill_entry;not null" json:"ledger_entry_id"`
}

func (e *SettlementBillEntry) BeforeCreate(tx *gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.New().String()
	}
	return nil
}

type SettlementReceipt struct {
	ID                 string     `gorm:"primaryKey" json:"id"`
	BillID             string     `gorm:"uniqueIndex;not null" json:"bill_id"`
	Direction          string     `json:"direction"`
	RequestKey         string     `gorm:"index;not null" json:"request_key"`
	Reference          string     `gorm:"index;not null" json:"reference"`
	Reason             string     `gorm:"type:text" json:"reason"`
	ActorID            string     `json:"actor_id"`
	AmountMinor        int64      `json:"amount_minor"`
	Currency           string     `gorm:"type:varchar(3)" json:"currency"`
	ReceivedAt         time.Time  `json:"received_at"`
	RecordedAt         time.Time  `json:"recorded_at"`
	VerifiedBy         string     `json:"verified_by,omitempty"`
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
	VerificationReason string     `gorm:"type:text" json:"verification_reason,omitempty"`
	RejectedBy         string     `json:"rejected_by,omitempty"`
	RejectedAt         *time.Time `json:"rejected_at,omitempty"`
	RejectionReason    string     `gorm:"type:text" json:"rejection_reason,omitempty"`
	HistoryJSON        string     `gorm:"type:text" json:"-"`
}

func (r *SettlementReceipt) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

type SettlementReconciliationCase struct {
	ID          string     `gorm:"primaryKey" json:"id"`
	TenantID    string     `gorm:"index;not null" json:"tenant_id"`
	LocationID  string     `gorm:"index;not null" json:"location_id"`
	OrderID     string     `gorm:"index" json:"order_id"`
	Source      string     `json:"source"`
	Currency    string     `gorm:"type:varchar(3)" json:"currency"`
	Type        string     `json:"type"`
	Description string     `gorm:"type:text" json:"description"`
	Status      string     `gorm:"index;not null" json:"status"`
	OpenedBy    string     `json:"opened_by"`
	ResolvedBy  string     `json:"resolved_by,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func (c *SettlementReconciliationCase) BeforeCreate(tx *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.New().String()
	}
	return nil
}
