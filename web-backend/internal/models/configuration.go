package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	ConfigurationSourceDevice     = "device"
	ConfigurationSourceSimulation = "simulation"

	ConfigurationDraftRevisionInitial = 1

	ConfigurationDeploymentQueued       = "queued"
	ConfigurationDeploymentSent         = "sent"
	ConfigurationDeploymentAcknowledged = "acknowledged"
	ConfigurationDeploymentApplied      = "applied"
	ConfigurationDeploymentFailed       = "failed"
	ConfigurationDeploymentExpired      = "expired"
)

// ConfigurationDraft is mutable editor state. It is never sent to a device directly.
type ConfigurationDraft struct {
	ID         string         `gorm:"primaryKey" json:"id"`
	TenantID   string         `gorm:"not null;index" json:"tenant_id"`
	LocationID *string        `gorm:"index" json:"location_id"`
	ScopeKey   string         `gorm:"not null;index" json:"scope_key"`
	Source     string         `gorm:"not null;index" json:"source"`
	Config     datatypes.JSON `gorm:"type:json;not null" json:"config"`
	Revision   int            `gorm:"not null" json:"revision"`
	Reason     string         `gorm:"type:text;not null" json:"reason"`
	Inherit    bool           `gorm:"not null;default:false" json:"inherit"`
	CreatedBy  string         `gorm:"index" json:"created_by"`
	UpdatedBy  string         `gorm:"index" json:"updated_by"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

func (m *ConfigurationDraft) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Revision == 0 {
		m.Revision = ConfigurationDraftRevisionInitial
	}
	return nil
}

// ConfigurationVersion is an immutable published snapshot.
type ConfigurationVersion struct {
	ID         string         `gorm:"primaryKey" json:"id"`
	TenantID   string         `gorm:"not null;index" json:"tenant_id"`
	LocationID *string        `gorm:"index" json:"location_id"`
	ScopeKey   string         `gorm:"not null;index" json:"scope_key"`
	Source     string         `gorm:"not null;index" json:"source"`
	Config     datatypes.JSON `gorm:"type:json;not null" json:"config"`
	Reason     string         `gorm:"type:text;not null" json:"reason"`
	CreatedBy  string         `gorm:"index" json:"created_by"`
	CreatedAt  time.Time      `gorm:"index" json:"created_at"`
}

func (m *ConfigurationVersion) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	return nil
}

// ConfigurationBinding points a default or location override at an immutable version.
// ScopeKey avoids database-specific NULL uniqueness behavior for the default scope.
type ConfigurationBinding struct {
	ID         string    `gorm:"primaryKey" json:"id"`
	TenantID   string    `gorm:"not null;uniqueIndex:uq_configuration_binding,priority:1" json:"tenant_id"`
	LocationID *string   `gorm:"index" json:"location_id"`
	ScopeKey   string    `gorm:"not null;uniqueIndex:uq_configuration_binding,priority:2" json:"scope_key"`
	Source     string    `gorm:"not null;uniqueIndex:uq_configuration_binding,priority:3" json:"source"`
	VersionID  string    `gorm:"not null;index" json:"version_id"`
	CreatedBy  string    `gorm:"index" json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (m *ConfigurationBinding) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	return nil
}

// ConfigurationDeployment is the operator-facing projection of a device config command.
// Applied is only reached from a device event; enqueueing the MQTT command is sent.
type ConfigurationDeployment struct {
	ID                 string    `gorm:"primaryKey" json:"id"`
	TenantID           string    `gorm:"not null;index" json:"tenant_id"`
	LocationID         string    `gorm:"index" json:"location_id"`
	DeviceID           string    `gorm:"not null;index" json:"device_id"`
	Source             string    `gorm:"not null;index" json:"source"`
	VersionID          string    `gorm:"not null;index" json:"version_id"`
	BindingVersionID   string    `gorm:"not null;index" json:"binding_version_id"`
	Kind               string    `gorm:"not null" json:"kind"`
	Status             string    `gorm:"not null;index" json:"status"`
	OperationID        string    `gorm:"not null;index" json:"operation_id"`
	Message            string    `gorm:"type:text" json:"message,omitempty"`
	LastEventMessageID string    `gorm:"index" json:"last_event_message_id,omitempty"`
	CreatedBy          string    `gorm:"index" json:"created_by"`
	CreatedAt          time.Time `gorm:"index" json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (m *ConfigurationDeployment) BeforeCreate(tx *gorm.DB) error {
	if m.ID == "" {
		m.ID = uuid.NewString()
	}
	if m.Status == "" {
		m.Status = ConfigurationDeploymentQueued
	}
	if m.OperationID == "" {
		m.OperationID = m.ID
	}
	return nil
}
