package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CustomerAccount is the durable identity shared by a customer's platform logins.
// It is intentionally separate from User: customers do not receive operator roles
// or tenant-scoped administrative credentials.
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

func (s *CustomerSession) BeforeCreate(tx *gorm.DB) error {
	if s.ID == "" {
		s.ID = uuid.New().String()
	}
	return nil
}
