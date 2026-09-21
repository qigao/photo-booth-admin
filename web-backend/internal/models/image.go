package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	ImageVisibilityPrivate          = "private"
	ImageVisibilityTenantReadonly   = "tenant_readonly"
	ImageVisibilityPlatformReadonly = "platform_readonly"
)

const (
	AlbumVisibilityPrivate          = "private"
	AlbumVisibilityTenantReadonly   = "tenant_readonly"
	AlbumVisibilityPlatformReadonly = "platform_readonly"
)

type Image struct {
	ID          string  `gorm:"primaryKey" json:"id"`
	Title       *string `gorm:"type:text" json:"title"`
	Description *string `gorm:"type:text" json:"description"`
	URL         string  `gorm:"not null" json:"url"`
	// Legacy images mirror URL; Camera images have a separate thumbnail object.
	ThumbnailURL        string `gorm:"not null" json:"thumbnail_url"`
	StorageKey          string `gorm:"not null" json:"storage_key"`
	ThumbnailStorageKey string `gorm:"not null;default:''" json:"-"`
	OriginalReady       bool   `gorm:"-" json:"original_ready"`
	Placeholder         string `gorm:"type:text" json:"placeholder"`

	// Metadata
	Width  int    `gorm:"not null" json:"width"`
	Height int    `gorm:"not null" json:"height"`
	Format string `gorm:"type:varchar(10)" json:"format"`
	Size   int64  `gorm:"not null" json:"size"`

	// EXIF data (JSON)
	EXIF datatypes.JSON `gorm:"type:json" json:"exif"`

	// Geolocation
	Latitude  *float64 `gorm:"index:idx_location" json:"latitude"`
	Longitude *float64 `gorm:"index:idx_location" json:"longitude"`
	Location  *string  `gorm:"type:text" json:"location"`

	// Relations
	UserID          string  `gorm:"not null;index" json:"user_id"`
	User            User    `gorm:"foreignKey:UserID;-:migration" json:"user,omitempty"`
	TenantID        string  `gorm:"not null;index" json:"tenant_id"`
	Tenant          Tenant  `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	VisibilityScope string  `gorm:"not null;default:'private';index" json:"visibility_scope"`
	Tags            []Tag   `gorm:"many2many:image_tags;-:migration" json:"tags"`
	Albums          []Album `gorm:"many2many:album_images;-:migration" json:"albums"`

	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

func (i *Image) SyncDisplayURL() {
	if i == nil {
		return
	}
	if i.URL != "" && i.ThumbnailStorageKey == "" {
		i.ThumbnailURL = i.URL
	}
}

// BeforeCreate generates a UUID for the image
func (i *Image) BeforeCreate(tx *gorm.DB) error {
	if i.ID == "" {
		i.ID = uuid.New().String()
	}
	if i.VisibilityScope == "" {
		i.VisibilityScope = ImageVisibilityPrivate
	}
	i.SyncDisplayURL()
	return nil
}

func (i *Image) BeforeSave(tx *gorm.DB) error {
	i.SyncDisplayURL()
	return nil
}

func (i *Image) BeforeUpdate(tx *gorm.DB) error {
	if tx == nil || tx.Statement == nil || !tx.Statement.Changed("URL") {
		return nil
	}

	urlValue := i.URL
	if values, ok := tx.Statement.Dest.(map[string]interface{}); ok {
		if rawURL, exists := values["url"]; exists {
			if url, ok := rawURL.(string); ok {
				urlValue = url
			}
		}
		if rawURL, exists := values["URL"]; exists {
			if url, ok := rawURL.(string); ok {
				urlValue = url
			}
		}
	}
	if urlValue != "" {
		tx.Statement.SetColumn("ThumbnailURL", urlValue)
	}
	return nil
}

type Tag struct {
	ID        string         `gorm:"primaryKey" json:"id"`
	Name      string         `gorm:"uniqueIndex:idx_tag_user_tenant;not null" json:"name"`
	UserID    string         `gorm:"uniqueIndex:idx_tag_user_tenant;not null" json:"user_id"`
	TenantID  string         `gorm:"uniqueIndex:idx_tag_user_tenant;not null;index" json:"tenant_id"`
	Tenant    Tenant         `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	Color     *string        `gorm:"type:varchar(20)" json:"color"`
	Images    []Image        `gorm:"many2many:image_tags;-:migration" json:"-"`
	CreatedAt time.Time      `json:"created_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

// BeforeCreate generates a UUID for the tag
func (t *Tag) BeforeCreate(tx *gorm.DB) error {
	if t.ID == "" {
		t.ID = uuid.New().String()
	}
	return nil
}

type Album struct {
	ID              string         `gorm:"primaryKey" json:"id"`
	Name            string         `gorm:"not null" json:"name"`
	Description     *string        `gorm:"type:text" json:"description"`
	CoverImageID    *string        `gorm:"type:text" json:"cover_image_id"`
	UserID          *string        `gorm:"index" json:"user_id,omitempty"`
	User            User           `gorm:"foreignKey:UserID;-:migration" json:"user,omitempty"`
	IsPublic        bool           `gorm:"default:false" json:"is_public"`
	TenantID        string         `gorm:"not null;index" json:"tenant_id"`
	Tenant          Tenant         `gorm:"foreignKey:TenantID;-:migration" json:"-"`
	VisibilityScope string         `gorm:"not null;default:'private';index" json:"visibility_scope"`
	Images          []Image        `gorm:"many2many:album_images;-:migration" json:"images"`
	CreatedAt       time.Time      `json:"created_at"`
	UpdatedAt       time.Time      `json:"updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"index" json:"-"`
}

// BeforeCreate generates a UUID for the album
func (a *Album) BeforeCreate(tx *gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.New().String()
	}
	if a.VisibilityScope == "" {
		a.VisibilityScope = AlbumVisibilityPrivate
	}
	return nil
}
