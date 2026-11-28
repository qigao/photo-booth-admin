package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PrintOrder struct {
	ID                    string                 `gorm:"primaryKey" json:"id"`
	UserID                string                 `gorm:"index" json:"user_id,omitempty"`
	DeviceID              string                 `gorm:"index" json:"device_id,omitempty"`
	BusinessCurrency      string                 `gorm:"type:varchar(10)" json:"business_currency,omitempty"`
	BusinessLocation      string                 `json:"business_location,omitempty"`
	Station               *Station               `gorm:"foreignKey:DeviceID;references:ID;-:migration" json:"station,omitempty"`
	TenantID              string                 `gorm:"index;not null" json:"tenant_id"`
	User                  User                   `gorm:"foreignKey:UserID;-:migration" json:"user,omitempty"`
	AlbumID               string                 `gorm:"index" json:"album_id"`
	Album                 Album                  `gorm:"foreignKey:AlbumID;-:migration" json:"album,omitempty"`
	StoreID               string                 `gorm:"index" json:"store_id"`
	Store                 User                   `gorm:"foreignKey:StoreID;-:migration" json:"store,omitempty"`
	PrinterDeviceID       *string                `gorm:"index" json:"printer_device_id,omitempty"`
	PrinterDevice         *PrinterDevice         `gorm:"foreignKey:PrinterDeviceID" json:"printer_device,omitempty"`
	PrintMode             string                 `gorm:"type:varchar(16);default:'immediate'" json:"print_mode"`
	PrintCopies           int                    `gorm:"default:0" json:"print_copies"`
	PrintSettingsRevision int                    `gorm:"default:0" json:"print_settings_revision"`
	PaymentID             string                 `gorm:"index" json:"payment_id"`
	Payment               *Payment               `gorm:"foreignKey:PaymentID;-:migration" json:"payment,omitempty"`
	Status                string                 `gorm:"default:'created'" json:"status"` // created, paid, received, processing, printed, shipped, delivered, cancelled
	ShippingAddress       string                 `gorm:"type:text" json:"shipping_address"`
	TotalAmount           float64                `gorm:"type:decimal(10,2)" json:"total_amount"`
	Items                 []PrintOrderItem       `gorm:"foreignKey:PrintOrderID;constraint:OnDelete:CASCADE" json:"items"`
	PrintFulfillments     []PrintFulfillment     `gorm:"foreignKey:OrderID" json:"print_fulfillments,omitempty"`
	RefundRequests        []PaymentRefundRequest `gorm:"-" json:"refund_requests,omitempty"`
	PrintCompensations    []PrintCompensation    `gorm:"-" json:"print_compensations,omitempty"`
	RefundSafetyReason    string                 `gorm:"-" json:"refund_safety_reason,omitempty"`
	CreatedAt             time.Time              `json:"created_at"`
	UpdatedAt             time.Time              `json:"updated_at"`
	DeletedAt             gorm.DeletedAt         `gorm:"index" json:"-"`
}

type Payment struct {
	ID                     string         `gorm:"primaryKey" json:"id"`
	OrderID                string         `gorm:"index" json:"order_id"`
	TenantID               string         `gorm:"index" json:"tenant_id"`
	Provider               string         `json:"provider"` // wechat, alipay, paypal, dummy
	PaymentConfigID        string         `gorm:"index" json:"payment_config_id,omitempty"`
	Amount                 float64        `json:"amount"` // Amount paid
	Currency               string         `gorm:"type:varchar(10);default:'CNY'" json:"currency"`
	PaymentEnvironment     string         `gorm:"type:varchar(20);default:'sandbox'" json:"payment_environment"`
	Status                 string         `json:"status"`                            // pending, success, failed, refunded, closed
	ExternalID             string         `json:"external_id"`                       // Transaction ID from provider
	QrURL                  string         `gorm:"type:text" json:"qr_url,omitempty"` // Native payment QR code / URL for kiosk orders
	RawCallback            string         `gorm:"type:text" json:"raw_callback"`
	BankType               string         `json:"bank_type"`   // e.g., BOC_DEBIT, CREDIT
	ServiceFee             float64        `json:"service_fee"` // Gateway commission
	SettlementTime         *time.Time     `json:"settlement_time"`
	ConfirmedAt            *time.Time     `gorm:"index" json:"confirmed_at"`
	LoginSessionSecretHash string         `gorm:"type:varchar(128);index" json:"-"`
	LoginSessionExpiresAt  *time.Time     `gorm:"index" json:"-"`
	LoginSessionConsumedAt *time.Time     `gorm:"index" json:"-"`
	CreatedAt              time.Time      `json:"created_at"`
	UpdatedAt              time.Time      `json:"updated_at"`
	DeletedAt              gorm.DeletedAt `gorm:"index" json:"-"`
}

func (p *Payment) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

type PaymentLog struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	PaymentID string    `gorm:"index;not null" json:"payment_id"`
	Provider  string    `gorm:"index" json:"provider"`
	SourceID  string    `gorm:"index" json:"source_id"`
	RawData   string    `gorm:"type:text" json:"raw_data"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type PaymentSplit struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	PaymentID  string    `gorm:"index;not null" json:"payment_id"`
	Receiver   string    `json:"receiver_account"`
	Amount     float64   `json:"amount"`
	Status     string    `json:"status"` // success, failed
	ExternalID string    `json:"external_id"`
	CreatedAt  time.Time `json:"created_at"`
}

type PaymentPartner struct {
	ID              string         `gorm:"primaryKey" json:"id"`
	TenantID        string         `gorm:"index;not null" json:"tenant_id"`
	GatewayType     string         `gorm:"index;not null" json:"gateway_type"`
	ReceiverAccount string         `gorm:"index;not null" json:"receiver_account"`
	ReceiverName    string         `json:"receiver_name"`
	ReceiverType    string         `json:"receiver_type"`
	IdentityType    string         `json:"identity_type"`
	RelationType    string         `json:"relation_type"`
	Status          string         `gorm:"default:'active'" json:"status"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

type PaymentRefundRequest struct {
	ID                string         `gorm:"primaryKey" json:"id"`
	PaymentID         string         `gorm:"index;not null" json:"payment_id"`
	TenantID          string         `gorm:"index;not null" json:"tenant_id"`
	Provider          string         `gorm:"index;not null" json:"provider"`
	RequestKey        string         `gorm:"index" json:"request_key"`
	RequestedBy       string         `gorm:"index;not null" json:"requested_by"`
	ApprovedBy        string         `gorm:"index" json:"approved_by"`
	Amount            float64        `gorm:"type:decimal(10,2)" json:"amount"`
	Reason            string         `gorm:"type:text" json:"reason"`
	EarlyRefund       bool           `gorm:"not null;default:false" json:"early_refund"`
	EarlyAcknowledged bool           `gorm:"not null;default:false" json:"early_acknowledged"`
	Status            string         `gorm:"index;default:'pending'" json:"status"` // pending, approved, rejected, processed
	ProcessorNote     string         `gorm:"type:text" json:"processor_note"`
	ProcessedAt       *time.Time     `json:"processed_at"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DeletedAt         gorm.DeletedAt `gorm:"index" json:"-"`
}

func (s *PaymentSplit) BeforeCreate(tx *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	return nil
}

func (l *PaymentLog) BeforeCreate(tx *gorm.DB) error {

	if l.ID == "" {
		l.ID = uuid.New().String()
	}
	return nil
}

func (p *PaymentPartner) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

func (r *PaymentRefundRequest) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

type PrintOrderItem struct {
	ID           string    `gorm:"primaryKey" json:"id"`
	PrintOrderID string    `gorm:"index;not null" json:"print_order_id"`
	ImageID      string    `gorm:"index;not null" json:"image_id"`
	Image        Image     `gorm:"foreignKey:ImageID" json:"image,omitempty"`
	Quantity     int       `gorm:"default:1" json:"quantity"`
	Size         string    `gorm:"default:'4x6'" json:"size"`
	CreatedAt    time.Time `json:"created_at"`
}

func (o *PrintOrder) BeforeCreate(tx *gorm.DB) error {
	if o.ID == "" {
		o.ID = uuid.New().String()
	}
	return nil
}

func (i *PrintOrderItem) BeforeCreate(tx *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.New().String()
	}
	return nil
}

// BSIBusinessReceipt is committed atomically with the business fact it records.
type BSIBusinessReceipt struct {
	TenantID  string `gorm:"primaryKey"`
	Source    string `gorm:"primaryKey"`
	EventID   string `gorm:"primaryKey"`
	Digest    string `gorm:"type:char(64);not null"`
	CreatedAt time.Time
}
