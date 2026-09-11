package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type PaymentConfig struct {
	ID             string `gorm:"primaryKey" json:"id"`
	TenantID       string `gorm:"index;not null" json:"tenant_id"`
	Tenant         Tenant `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	GatewayType    string `gorm:"type:varchar(20);not null" json:"gateway_type"` // 'alipay', 'wechat', 'paypal', 'dummy'
	AccountName    string `gorm:"type:varchar(120);not null;default:''" json:"account_name"`
	AppID          string `json:"app_id"`
	IsEnabled      bool   `gorm:"default:true" json:"is_enabled"`
	IsProduction   bool   `gorm:"default:false" json:"is_production"`
	DefaultPayMode string `gorm:"type:varchar(20);default:web" json:"default_pay_mode"`
	GatewayURL     string `gorm:"type:text" json:"gateway_url"`
	NotifyURL      string `json:"notify_url"`
	ReturnURL      string `json:"return_url"`
	Subject        string `gorm:"type:varchar(255)" json:"subject"`

	// API Keys and Secrets
	PrivateKey  string `gorm:"type:text" json:"private_key"`
	PublicKey   string `gorm:"type:text" json:"public_key"`
	PlatformKey string `gorm:"type:text" json:"platform_key"`

	// Extra config data (mch_id, api_v3_key, etc.)
	ConfigData datatypes.JSON `json:"config_data"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (pc *PaymentConfig) BeforeCreate(tx *gorm.DB) error {
	if pc.ID == "" {
		pc.ID = uuid.New().String()
	}
	return nil
}

// WeChatConfig helper struct for ConfigData
type WeChatConfig struct {
	MchID       string `json:"mch_id"`
	APIV3Key    string `json:"api_v3_key"`
	SerialNo    string `json:"serial_no"`
	PublicKeyID string `json:"public_key_id,omitempty"`
	PublicKey   string `json:"public_key,omitempty"`
	SPAppID     string `json:"sp_appid,omitempty"`
	SubMchID    string `json:"sub_mchid,omitempty"`
}

func (w *WeChatConfig) ToJSON() (datatypes.JSON, error) {
	b, err := json.Marshal(w)
	return datatypes.JSON(b), err
}

type AlipayConfig struct {
	CredentialMode   string `json:"credential_mode,omitempty"` // keypair, cert
	AppAuthToken     string `json:"app_auth_token,omitempty"`
	AppPublicCert    string `json:"app_public_cert,omitempty"`
	AlipayRootCert   string `json:"alipay_root_cert,omitempty"`
	AlipayPublicCert string `json:"alipay_public_cert,omitempty"`
}

func (a *AlipayConfig) ToJSON() (datatypes.JSON, error) {
	b, err := json.Marshal(a)
	return datatypes.JSON(b), err
}

// PayPalConfig helper struct for ConfigData
type PayPalConfig struct {
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	Secret       string `json:"secret,omitempty"`
	WebhookID    string `json:"webhook_id,omitempty"`
	Currency     string `json:"currency,omitempty"`
	Intent       string `json:"intent,omitempty"`
	BrandName    string `json:"brand_name,omitempty"`
	Locale       string `json:"locale,omitempty"`
	UserAction   string `json:"user_action,omitempty"`
	CancelURL    string `json:"cancel_url,omitempty"`
}

func (p *PayPalConfig) ToJSON() (datatypes.JSON, error) {
	b, err := json.Marshal(p)
	return datatypes.JSON(b), err
}
