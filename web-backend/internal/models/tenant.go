package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type Tenant struct {
	ID          string `gorm:"primaryKey" json:"id"`
	Name        string `gorm:"not null" json:"name"`
	Slug        string `gorm:"uniqueIndex;not null" json:"slug"` // For subdomain or URL identifier
	Description string `gorm:"type:text" json:"description"`
	RegionID    string `gorm:"type:varchar(255);index" json:"region_id"`
	GroupID     string `gorm:"type:varchar(255);index" json:"group_id"`

	// Branding Settings
	SiteTitle  string `gorm:"type:text" json:"site_title"`
	BrandColor string `gorm:"type:varchar(20);default:'#6366f1'" json:"brand_color"`
	LogoURL    string `json:"logo_url"`
	FaviconURL string `json:"favicon_url"`

	// Social/Support Info
	SupportEmail string `json:"support_email"`
	WebsiteURL   string `json:"website_url"`

	// Feature Flags
	Features datatypes.JSON `gorm:"type:json" json:"features"` // Use to enable/disable modules

	// Billing and Quotas
	StorageQuota       int64          `gorm:"default:5368709120" json:"storage_quota"` // Default 5GB
	BillingPlan        string         `gorm:"default:'free'" json:"billing_plan"`
	SubscriptionStatus string         `gorm:"default:'active'" json:"subscription_status"`
	SizePricing        datatypes.JSON `gorm:"type:json" json:"size_pricing"`
	SizeDiscountRules  datatypes.JSON `gorm:"type:json" json:"size_discount_rules"`
	SizePriceBooks     datatypes.JSON `gorm:"type:json" json:"size_price_books"`
	PricePlans         datatypes.JSON `gorm:"type:json" json:"price_plans"`

	// Payment Settings
	ActivePaymentEnvironment string `gorm:"type:varchar(20);default:'sandbox'" json:"active_payment_environment"`

	// Relations
	Users    []User    `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	Images   []Image   `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	Tags     []Tag     `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	Albums   []Album   `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	Stations []Station `gorm:"foreignKey:TenantID;-:migration" json:"-"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (t *Tenant) BeforeCreate(tx *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.New().String()
	}
	return nil
}
