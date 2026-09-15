package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CustomerAccount is the durable identity shared by a customer's platform logins.
// It is intentionally separate from User: customers do not receive operator roles
// or operator-scoped administrative credentials.
type CustomerAccount struct {
	ID         string         `gorm:"primaryKey" json:"id"`
	MergedInto *string        `gorm:"index" json:"-"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

func (a *CustomerAccount) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	return nil
}

type CustomerPlatformIdentity struct {
	Provider   string          `gorm:"primaryKey;type:varchar(16);uniqueIndex:idx_customer_platform_identity_account,priority:2" json:"provider"`
	AppID      string          `gorm:"primaryKey;type:varchar(256);uniqueIndex:idx_customer_platform_identity_account,priority:3" json:"app_id"`
	Subject    string          `gorm:"primaryKey;type:varchar(512)" json:"-"`
	CustomerID string          `gorm:"not null;index;uniqueIndex:idx_customer_platform_identity_account,priority:1" json:"customer_id"`
	Account    CustomerAccount `gorm:"foreignKey:CustomerID;-:migration" json:"-"`
	CreatedAt  time.Time       `json:"created_at"`
}

type CustomerSession struct {
	ID         string          `gorm:"primaryKey" json:"id"`
	CustomerID string          `gorm:"not null;index" json:"customer_id"`
	Provider   string          `gorm:"type:varchar(16);not null" json:"provider"`
	TokenHash  string          `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	CSRF       string          `gorm:"type:char(43);not null" json:"-"`
	ExpiresAt  time.Time       `gorm:"not null;index" json:"expires_at"`
	RevokedAt  *time.Time      `gorm:"index" json:"-"`
	Account    CustomerAccount `gorm:"foreignKey:CustomerID;-:migration" json:"-"`
	CreatedAt  time.Time       `json:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

type CustomerAlbumClaim struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	TokenHash  string     `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	TenantID   string     `gorm:"not null;index" json:"tenant_id"`
	OrderID    string     `gorm:"not null;index" json:"order_id"`
	IssuerID   string     `gorm:"not null;index" json:"issuer_id"`
	ExpiresAt  time.Time  `gorm:"not null;index" json:"expires_at"`
	ConsumedBy *string    `gorm:"index" json:"-"`
	ConsumedAt *time.Time `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (c *CustomerAlbumClaim) BeforeCreate(tx *gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.New().String()
	}
	return nil
}

type CustomerAlbum struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;index;uniqueIndex:idx_customer_album_order,priority:1" json:"tenant_id"`
	OrderID    string    `gorm:"not null;index;uniqueIndex:idx_customer_album_order,priority:2;uniqueIndex:idx_customer_album_customer_order,priority:2" json:"order_id"`
	CustomerID string    `gorm:"not null;index;uniqueIndex:idx_customer_album_customer_order,priority:1" json:"customer_id"`
	OperatorID string    `gorm:"not null;index" json:"operator_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (a *CustomerAlbum) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	return nil
}

type CustomerAccountLink struct {
	ID          string     `gorm:"primaryKey" json:"id"`
	TokenHash   string     `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	InitiatorID string     `gorm:"not null;index" json:"initiator_id"`
	OtherID     *string    `gorm:"index" json:"-"`
	Status      string     `gorm:"type:varchar(16);not null;index" json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `gorm:"not null;index" json:"expires_at"`
	ConfirmedAt *time.Time `json:"-"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (l *CustomerAccountLink) BeforeCreate(tx *gorm.DB) error {
	if l.ID == "" {
		l.ID = uuid.New().String()
	}
	return nil
}

type CustomerPaymentRequest struct {
	ID          string    `gorm:"primaryKey" json:"id"`
	TenantID    string    `gorm:"not null;index" json:"tenant_id"`
	OrderID     string    `gorm:"not null;index" json:"order_id"`
	CustomerID  string    `gorm:"not null;index;uniqueIndex:idx_customer_payment_request_key,priority:1" json:"customer_id"`
	RequestKey  string    `gorm:"type:varchar(256);not null;uniqueIndex:idx_customer_payment_request_key,priority:2" json:"request_key"`
	Provider    string    `gorm:"type:varchar(16);not null" json:"provider"`
	AmountMinor int64     `gorm:"not null" json:"amount_minor"`
	Currency    string    `gorm:"type:varchar(10);not null" json:"currency"`
	Status      string    `gorm:"type:varchar(16);not null;index" json:"status"`
	ExpiresAt   time.Time `gorm:"not null;index" json:"expires_at"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (r *CustomerPaymentRequest) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

type CustomerPrinterCode struct {
	ID        string     `gorm:"primaryKey" json:"id"`
	TokenHash string     `gorm:"type:char(64);not null;uniqueIndex" json:"-"`
	TenantID  string     `gorm:"not null;index" json:"tenant_id"`
	DeviceID  string     `gorm:"not null;index" json:"device_id"`
	ExpiresAt *time.Time `gorm:"index" json:"expires_at,omitempty"`
	RevokedAt *time.Time `gorm:"index" json:"-"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (p *CustomerPrinterCode) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

type CustomerPrintRequest struct {
	ID              string    `gorm:"primaryKey" json:"id"`
	TenantID        string    `gorm:"not null;index" json:"tenant_id"`
	OrderID         string    `gorm:"not null;index" json:"order_id"`
	CustomerID      string    `gorm:"not null;index;uniqueIndex:idx_customer_print_request_key,priority:1" json:"customer_id"`
	PrinterDeviceID string    `gorm:"not null;index" json:"printer_device_id"`
	PhotoIndex      *int      `gorm:"index" json:"photo_index,omitempty"`
	RequestKey      string    `gorm:"type:varchar(256);not null;uniqueIndex:idx_customer_print_request_key,priority:2" json:"request_key"`
	Status          string    `gorm:"type:varchar(16);not null;index" json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (r *CustomerPrintRequest) BeforeCreate(tx *gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.New().String()
	}
	return nil
}

func (s *CustomerSession) BeforeCreate(tx *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	return nil
}
