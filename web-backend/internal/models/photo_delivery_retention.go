package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	PhotoRetentionDefaultClaimTTLSeconds  = 24 * 60 * 60
	PhotoRetentionDefaultSignedTTLSeconds = 60
	PhotoRetentionPolicyRevisionInitial   = 0

	PhotoRetentionHoldActive   = "held"
	PhotoRetentionHoldReleased = "released"

	PhotoCollectionDeletionPending = "pending"
	PhotoCollectionDeletionDeleted = "deleted"

	PhotoDeletionPending = "pending"
	PhotoDeletionDeleted = "deleted"
)

type PhotoRetentionPolicy struct {
	TenantID         string    `gorm:"primaryKey" json:"tenant_id"`
	Revision         int       `gorm:"not null" json:"revision"`
	ClaimTTLSeconds  int       `gorm:"not null" json:"claim_ttl_seconds"`
	SignedTTLSeconds int       `gorm:"not null" json:"signed_ttl_seconds"`
	RetentionDays    *int      `json:"retention_days"`
	UpdatedBy        string    `gorm:"index" json:"updated_by"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type PhotoRetentionHold struct {
	ID        string    `gorm:"primaryKey" json:"id"`
	TenantID  string    `gorm:"not null;uniqueIndex:uq_photo_retention_hold,priority:1;index" json:"tenant_id"`
	OrderID   string    `gorm:"not null;uniqueIndex:uq_photo_retention_hold,priority:2;index" json:"order_id"`
	Status    string    `gorm:"not null;index" json:"status"`
	Reason    string    `gorm:"type:text;not null" json:"reason"`
	ActorID   string    `gorm:"not null" json:"actor_id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (h *PhotoRetentionHold) BeforeCreate(tx *gorm.DB) error {
	if h.ID == "" {
		h.ID = uuid.NewString()
	}
	return nil
}

type PhotoCollectionDeletion struct {
	ID          string     `gorm:"primaryKey" json:"id"`
	TenantID    string     `gorm:"not null;uniqueIndex:uq_photo_collection_deletion,priority:1;index" json:"tenant_id"`
	OrderID     string     `gorm:"not null;uniqueIndex:uq_photo_collection_deletion,priority:2;index" json:"order_id"`
	Status      string     `gorm:"not null;index" json:"status"`
	ActorID     string     `gorm:"not null" json:"actor_id"`
	RequestedAt time.Time  `json:"requested_at"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (d *PhotoCollectionDeletion) BeforeCreate(tx *gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	return nil
}

type PhotoDeletion struct {
	ID          string     `gorm:"primaryKey" json:"id"`
	TenantID    string     `gorm:"not null;uniqueIndex:uq_photo_deletion,priority:1;index" json:"tenant_id"`
	OrderID     string     `gorm:"not null;uniqueIndex:uq_photo_deletion,priority:2;index" json:"order_id"`
	PhotoIndex  int        `gorm:"not null;uniqueIndex:uq_photo_deletion,priority:3" json:"photo_index"`
	ImageID     string     `gorm:"index" json:"image_id"`
	StorageKey  string     `gorm:"type:text" json:"storage_key"`
	Status      string     `gorm:"not null;index" json:"status"`
	ActorID     string     `gorm:"not null" json:"actor_id"`
	RequestedAt time.Time  `json:"requested_at"`
	DeletedAt   *time.Time `json:"deleted_at,omitempty"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (d *PhotoDeletion) BeforeCreate(tx *gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	return nil
}
