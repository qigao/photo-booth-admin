package rustfsadmin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/secretbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const settingsKey = "rustfs_admin_settings"

type Settings struct {
	Enabled        bool   `json:"enabled"`
	Endpoint       string `json:"endpoint"`
	AccessKey      string `json:"access_key"`
	SecretKey      string `json:"secret_key"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// Saved settings replace the environment as a single authoritative snapshot.
func LoadSettings(db *gorm.DB) (Settings, error) {
	if db != nil {
		var row models.SystemConfig
		err := db.Where("key = ?", settingsKey).First(&row).Error
		if err == nil {
			var value Settings
			if err = json.Unmarshal([]byte(row.Value), &value); err != nil {
				return Settings{}, errors.New("invalid stored RustFS settings")
			}
			value.SecretKey, err = secretbox.DecryptString(value.SecretKey)
			return value, err
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return Settings{}, err
		}
	}
	enabled := false
	if raw := strings.TrimSpace(os.Getenv("RUSTFS_ADMIN_SYNC_ENABLED")); raw != "" {
		var err error
		enabled, err = strconv.ParseBool(raw)
		if err != nil {
			return Settings{}, errors.New("invalid RustFS sync flag")
		}
	}
	timeout := defaultTimeout
	if raw := os.Getenv("RUSTFS_ADMIN_TIMEOUT"); raw != "" {
		var err error
		timeout, err = time.ParseDuration(raw)
		if err != nil || timeout <= 0 {
			return Settings{}, errors.New("invalid RustFS timeout")
		}
	}
	return Settings{enabled, os.Getenv("RUSTFS_ADMIN_ENDPOINT"), os.Getenv("RUSTFS_ADMIN_ACCESS_KEY"), os.Getenv("RUSTFS_ADMIN_SECRET_KEY"), int(timeout / time.Second)}, nil
}
func (s Settings) Client(region string) (*Client, error) {
	if s.TimeoutSeconds < 1 || s.TimeoutSeconds > 60 {
		return nil, errors.New("RustFS timeout must be between 1 and 60 seconds")
	}
	return New(Config{Endpoint: s.Endpoint, Region: region, AccessKey: s.AccessKey, SecretKey: s.SecretKey, Timeout: time.Duration(s.TimeoutSeconds) * time.Second})
}
func FromSettings(db *gorm.DB, region string) (*Client, error) {
	s, err := LoadSettings(db)
	if err != nil {
		return nil, err
	}
	if !s.Enabled {
		return nil, nil
	}
	return s.Client(region)
}
func SaveSettings(db *gorm.DB, region string, s Settings) error {
	var err error
	s, err = PrepareSettings(db, region, s)
	if err != nil {
		return err
	}
	s.SecretKey, err = secretbox.EncryptString(s.SecretKey)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"})}).Create(&models.SystemConfig{Key: settingsKey, Value: string(payload)}).Error
}

// PrepareSettings applies the saved-secret rule before external checks or persistence.
func PrepareSettings(db *gorm.DB, region string, s Settings) (Settings, error) {
	if db == nil {
		return Settings{}, errors.New("configuration database unavailable")
	}
	old, err := LoadSettings(db)
	if err != nil {
		return Settings{}, err
	}
	s.Endpoint = strings.TrimRight(strings.TrimSpace(s.Endpoint), "/")
	s.AccessKey = strings.TrimSpace(s.AccessKey)
	if len(s.Endpoint) > 2048 || len(s.AccessKey) > 255 || len(s.SecretKey) > 4096 {
		return Settings{}, errors.New("RustFS settings exceed size limits")
	}
	if s.SecretKey == "" {
		if old.SecretKey != "" && (s.Endpoint != strings.TrimRight(old.Endpoint, "/") || s.AccessKey != old.AccessKey) {
			return Settings{}, errors.New("changing endpoint or access key requires a new secret key")
		}
		s.SecretKey = old.SecretKey
	}
	if s.Enabled || s.Endpoint != "" || s.AccessKey != "" || s.SecretKey != "" {
		if _, err = s.Client(region); err != nil {
			return Settings{}, err
		}
	}
	if s.TimeoutSeconds < 1 || s.TimeoutSeconds > 60 {
		return Settings{}, errors.New("RustFS timeout must be between 1 and 60 seconds")
	}
	return s, nil
}

// Check only reads server information and never creates an account or object.
func (c *Client) Check(ctx context.Context) error { return c.call(ctx, "GET", "info", nil, nil) }
