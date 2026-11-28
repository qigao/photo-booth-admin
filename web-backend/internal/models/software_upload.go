package models

import "time"

// SoftwareUpload records a ZIP submitted to the software release workspace.
type SoftwareUpload struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	TenantID   string     `gorm:"not null;index:idx_software_upload_scope_time,priority:1" json:"-"`
	UserID     string     `gorm:"not null" json:"-"`
	UploadedBy string     `gorm:"not null" json:"uploaded_by"`
	Model      string     `gorm:"not null" json:"model"`
	Component  string     `gorm:"not null" json:"component"`
	Platform   string     `gorm:"not null" json:"platform"`
	Version    string     `gorm:"not null" json:"version"`
	Filename   string     `gorm:"not null" json:"filename"`
	SizeBytes  int64      `gorm:"not null" json:"size_bytes"`
	SHA256     string     `json:"sha256,omitempty"`
	Signature  string     `json:"signature,omitempty"`
	Status     string     `gorm:"not null" json:"status"`
	CreatedAt  time.Time  `gorm:"index:idx_software_upload_scope_time,priority:2" json:"created_at"`
	UploadedAt *time.Time `json:"uploaded_at,omitempty"`
}
