package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type User struct {
	ID                     string            `gorm:"primaryKey" json:"id"`
	Email                  string            `gorm:"uniqueIndex:idx_user_tenant" json:"email"`
	TenantID               string            `gorm:"uniqueIndex:idx_user_tenant;index" json:"tenant_id"`
	Tenant                 Tenant            `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	PasswordHash           *string           `gorm:"type:text" json:"-"`
	PasswordChangeRequired bool              `gorm:"not null;default:false" json:"password_change_required"`
	TOTPSecret             *string           `gorm:"type:text" json:"-"`
	TOTPEnabled            bool              `gorm:"default:false" json:"totp_enabled"`
	Role                   string            `gorm:"type:varchar(20);default:'user'" json:"role"` // 'admin', 'user'
	ContactName            string            `gorm:"type:varchar(120)" json:"contact_name"`
	Phone                  string            `gorm:"type:varchar(40);index" json:"phone"`
	Address                string            `gorm:"type:text" json:"address"` // Shipping address for prints
	Passkeys               []Passkey         `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE;-:migration" json:"-"`
	OpenIDAccounts         []OpenIDAccount   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE;-:migration" json:"-"`
	Images                 []Image           `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE;-:migration" json:"-"`
	Albums                 []Album           `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE;-:migration" json:"-"`
	MQTT                   *MQTTPrincipal    `gorm:"-" json:"mqtt,omitempty"`
	Storage                *StoragePrincipal `gorm:"-" json:"-"`
	CreatedAt              time.Time         `json:"created_at"`
	UpdatedAt              time.Time         `json:"updated_at"`
	DeletedAt              gorm.DeletedAt    `gorm:"index" json:"-"`
}

// BeforeCreate generates a UUID for the user
func (u *User) BeforeCreate(tx *gorm.DB) error {
	if u.ID == "" {
		u.ID = uuid.New().String()
	}
	return nil
}

type Passkey struct {
	ID         string         `gorm:"primaryKey" json:"id"`
	UserID     string         `gorm:"not null;index" json:"user_id"`
	TenantID   string         `gorm:"not null;index" json:"tenant_id"`
	PublicKey  []byte         `gorm:"not null" json:"-"`
	Counter    int64          `gorm:"not null" json:"counter"`
	Transports string         `gorm:"type:text" json:"transports"` // JSON array
	User       User           `gorm:"foreignKey:UserID;-:migration" json:"-"`
	CreatedAt  time.Time      `json:"created_at"`
	DeletedAt  gorm.DeletedAt `gorm:"index" json:"-"`
}

// BeforeCreate generates a UUID for the passkey
func (p *Passkey) BeforeCreate(tx *gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.New().String()
	}
	return nil
}

type OpenIDAccount struct {
	ID        string         `gorm:"primaryKey" json:"id"`
	UserID    string         `gorm:"not null;index" json:"user_id"`
	User      User           `gorm:"foreignKey:UserID;-:migration" json:"-"`
	Subject   string         `gorm:"not null;uniqueIndex:idx_openid_account_subject_issuer_tenant" json:"subject"`      // Unique ID from provider (sub)
	Issuer    string         `gorm:"not null;index;uniqueIndex:idx_openid_account_subject_issuer_tenant" json:"issuer"` // Provider URL (iss)
	TenantID  string         `gorm:"not null;index;uniqueIndex:idx_openid_account_subject_issuer_tenant" json:"tenant_id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

// BeforeCreate generates a UUID for the OpenID account
func (o *OpenIDAccount) BeforeCreate(tx *gorm.DB) error {
	if o.ID == "" {
		o.ID = uuid.New().String()
	}
	return nil
}
