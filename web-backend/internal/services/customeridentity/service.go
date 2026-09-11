package customeridentity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

const (
	ProviderWechat = "wechat"
	ProviderAlipay = "alipay"
	SessionTTL     = 7 * 24 * time.Hour
	maxSessions    = 10000
)

var (
	ErrInvalidIdentity    = errors.New("invalid verified identity")
	ErrSessionUnavailable = errors.New("customer session unavailable")
	ErrSessionCapacity    = errors.New("customer session capacity reached")
)

type Clock func() time.Time

type Service struct {
	db  *gorm.DB
	now Clock
}

type IssuedSession struct {
	SessionID  string
	CustomerID string
	Provider   string
	Token      string
	CSRF       string
	ExpiresAt  time.Time
}

type ActiveSession struct {
	SessionID  string
	CustomerID string
	Provider   string
	CSRF       string
	ExpiresAt  time.Time
}

func New(db *gorm.DB, now Clock) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{db: db, now: now}
}

func (s *Service) Database() *gorm.DB {
	return s.db
}

func (s *Service) Login(provider, appID, subject string) (IssuedSession, error) {
	if !validIdentity(provider, appID, subject) {
		return IssuedSession{}, ErrInvalidIdentity
	}

	var issued IssuedSession
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var identity models.CustomerPlatformIdentity
		err := tx.Where("provider = ? AND app_id = ? AND subject = ?", provider, appID, subject).First(&identity).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			account := models.CustomerAccount{}
			if err := tx.Create(&account).Error; err != nil {
				return err
			}
			identity = models.CustomerPlatformIdentity{
				Provider:   provider,
				AppID:      appID,
				Subject:    subject,
				CustomerID: account.ID,
			}
			if err := tx.Create(&identity).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		var account models.CustomerAccount
		if err := tx.First(&account, "id = ?", identity.CustomerID).Error; err != nil {
			return err
		}
		if account.MergedInto != nil {
			return ErrSessionUnavailable
		}

		var active int64
		if err := tx.Model(&models.CustomerSession{}).
			Where("revoked_at IS NULL AND expires_at > ?", s.now()).Count(&active).Error; err != nil {
			return err
		}
		if active >= maxSessions {
			return ErrSessionCapacity
		}

		token, err := randomToken()
		if err != nil {
			return err
		}
		csrf, err := randomToken()
		if err != nil {
			return err
		}
		expiresAt := s.now().Add(SessionTTL)
		session := models.CustomerSession{
			CustomerID: identity.CustomerID,
			Provider:   provider,
			TokenHash:  hashToken(token),
			CSRF:       csrf,
			ExpiresAt:  expiresAt,
		}
		if err := tx.Create(&session).Error; err != nil {
			return err
		}
		issued = IssuedSession{
			SessionID:  session.ID,
			CustomerID: session.CustomerID,
			Provider:   session.Provider,
			Token:      token,
			CSRF:       csrf,
			ExpiresAt:  expiresAt,
		}
		return nil
	})
	return issued, err
}

func (s *Service) Session(token string) (ActiveSession, error) {
	if !validToken(token) {
		return ActiveSession{}, ErrSessionUnavailable
	}
	var session models.CustomerSession
	if err := s.db.Where("token_hash = ? AND revoked_at IS NULL AND expires_at > ?", hashToken(token), s.now()).First(&session).Error; err != nil {
		return ActiveSession{}, ErrSessionUnavailable
	}
	var account models.CustomerAccount
	if err := s.db.First(&account, "id = ?", session.CustomerID).Error; err != nil || account.MergedInto != nil {
		return ActiveSession{}, ErrSessionUnavailable
	}
	return ActiveSession{
		SessionID:  session.ID,
		CustomerID: session.CustomerID,
		Provider:   session.Provider,
		CSRF:       session.CSRF,
		ExpiresAt:  session.ExpiresAt,
	}, nil
}

func (s *Service) Revoke(token string) error {
	if !validToken(token) {
		return nil
	}
	now := s.now()
	return s.db.Model(&models.CustomerSession{}).
		Where("token_hash = ? AND revoked_at IS NULL", hashToken(token)).
		Update("revoked_at", &now).Error
}

func validIdentity(provider, appID, subject string) bool {
	if provider != ProviderWechat && provider != ProviderAlipay {
		return false
	}
	return nonEmptyBounded(appID, 256) && nonEmptyBounded(subject, 512)
}

func nonEmptyBounded(value string, max int) bool {
	trimmed := strings.TrimSpace(value)
	return trimmed == value && trimmed != "" && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}

func randomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func validToken(value string) bool {
	if len(value) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil
}

func ValidToken(value string) bool {
	return validToken(value)
}

func hashToken(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func HashToken(value string) string {
	return hashToken(value)
}
