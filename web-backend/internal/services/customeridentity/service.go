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
	ErrLinkUnavailable    = errors.New("customer account link unavailable")
	ErrLinkConflict       = errors.New("customer account link conflicts")
	ErrLinkNotReady       = errors.New("customer account link is not ready")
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

type IssuedLink struct {
	ID        string
	Token     string
	ExpiresAt time.Time
}

type LinkState struct {
	ID             string
	Status         string
	ExpiresAt      time.Time
	OtherProviders []string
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

func (s *Service) CreateLink(customerID string) (IssuedLink, error) {
	var issued IssuedLink
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.assertActiveCustomer(tx, customerID); err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerAccountLink{}).
			Where("initiator_id = ? AND status IN ?", customerID, []string{"pending", "joined"}).
			Update("status", "cancelled").Error; err != nil {
			return err
		}
		token, err := randomToken()
		if err != nil {
			return err
		}
		expiresAt := s.now().Add(5 * time.Minute)
		link := models.CustomerAccountLink{
			TokenHash:   hashToken(token),
			InitiatorID: customerID,
			Status:      "pending",
			ExpiresAt:   expiresAt,
		}
		if err := tx.Create(&link).Error; err != nil {
			return err
		}
		issued = IssuedLink{ID: link.ID, Token: token, ExpiresAt: expiresAt}
		return nil
	})
	return issued, err
}

func (s *Service) JoinLink(customerID, token string) (LinkState, error) {
	if !validToken(token) {
		return LinkState{}, ErrLinkUnavailable
	}
	var result LinkState
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.assertActiveCustomer(tx, customerID); err != nil {
			return err
		}
		var link models.CustomerAccountLink
		if err := tx.Where("token_hash = ?", hashToken(token)).First(&link).Error; err != nil || link.ExpiresAt.Before(s.now()) || (link.Status != "pending" && link.Status != "joined") {
			return ErrLinkUnavailable
		}
		if err := s.assertActiveCustomer(tx, link.InitiatorID); err != nil {
			return ErrLinkUnavailable
		}
		if link.InitiatorID == customerID || link.OtherID != nil && *link.OtherID != customerID {
			return ErrLinkConflict
		}
		if err := tx.Model(&link).Updates(map[string]any{"other_id": customerID, "status": "joined"}).Error; err != nil {
			return err
		}
		result = LinkState{ID: link.ID, Status: "joined", ExpiresAt: link.ExpiresAt}
		return nil
	})
	return result, err
}

func (s *Service) Link(customerID, linkID string) (LinkState, error) {
	if err := s.assertActiveCustomer(s.db, customerID); err != nil {
		return LinkState{}, ErrLinkUnavailable
	}
	var link models.CustomerAccountLink
	if err := s.db.Where("id = ? AND initiator_id = ?", linkID, customerID).First(&link).Error; err != nil {
		return LinkState{}, ErrLinkUnavailable
	}
	status := link.Status
	if status != "confirmed" && link.ExpiresAt.Before(s.now()) {
		status = "expired"
	}
	providers := []string{}
	if link.OtherID != nil && link.Status == "joined" {
		var rows []struct{ Provider string }
		if err := s.db.Model(&models.CustomerPlatformIdentity{}).Select("DISTINCT provider").Where("customer_id = ?", *link.OtherID).Order("provider").Find(&rows).Error; err != nil {
			return LinkState{}, err
		}
		for _, row := range rows {
			providers = append(providers, row.Provider)
		}
	}
	return LinkState{ID: link.ID, Status: status, ExpiresAt: link.ExpiresAt, OtherProviders: providers}, nil
}

func (s *Service) ConfirmLink(customerID, linkID string) (LinkState, error) {
	var result LinkState
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := s.assertActiveCustomer(tx, customerID); err != nil {
			return ErrLinkUnavailable
		}
		var link models.CustomerAccountLink
		if err := tx.Where("id = ? AND initiator_id = ?", linkID, customerID).First(&link).Error; err != nil {
			return ErrLinkUnavailable
		}
		if link.Status == "confirmed" {
			result = LinkState{ID: link.ID, Status: "confirmed", ExpiresAt: link.ExpiresAt}
			return nil
		}
		if link.ExpiresAt.Before(s.now()) || link.Status != "joined" || link.OtherID == nil {
			return ErrLinkNotReady
		}
		sourceID := *link.OtherID
		if err := s.assertActiveCustomer(tx, sourceID); err != nil {
			return ErrLinkNotReady
		}
		if err := s.checkMergeConflicts(tx, customerID, sourceID); err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerAlbum{}).Where("customer_id = ?", sourceID).Update("customer_id", customerID).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerAlbumClaim{}).Where("consumed_by = ?", sourceID).Update("consumed_by", customerID).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerPlatformIdentity{}).Where("customer_id = ?", sourceID).Update("customer_id", customerID).Error; err != nil {
			return err
		}
		now := s.now()
		if err := tx.Model(&models.CustomerSession{}).Where("customer_id = ? AND revoked_at IS NULL", sourceID).Update("revoked_at", &now).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerAccount{}).Where("id = ?", sourceID).Update("merged_into", customerID).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.CustomerAccountLink{}).
			Where("id <> ? AND status IN ? AND (initiator_id IN ? OR other_id IN ?)", link.ID, []string{"pending", "joined"}, []string{customerID, sourceID}, []string{customerID, sourceID}).
			Update("status", "cancelled").Error; err != nil {
			return err
		}
		if err := tx.Model(&link).Updates(map[string]any{"status": "confirmed", "confirmed_at": now}).Error; err != nil {
			return err
		}
		result = LinkState{ID: link.ID, Status: "confirmed", ExpiresAt: link.ExpiresAt}
		return nil
	})
	return result, err
}

func (s *Service) assertActiveCustomer(tx *gorm.DB, customerID string) error {
	var account models.CustomerAccount
	if err := tx.Where("id = ? AND merged_into IS NULL", customerID).First(&account).Error; err != nil {
		return ErrSessionUnavailable
	}
	var sessions int64
	if err := tx.Model(&models.CustomerSession{}).Where("customer_id = ? AND revoked_at IS NULL AND expires_at > ?", customerID, s.now()).Count(&sessions).Error; err != nil {
		return err
	}
	if sessions == 0 {
		return ErrSessionUnavailable
	}
	return nil
}

func (s *Service) checkMergeConflicts(tx *gorm.DB, targetID, sourceID string) error {
	var targetIdentities, sourceIdentities []models.CustomerPlatformIdentity
	if err := tx.Where("customer_id = ?", targetID).Find(&targetIdentities).Error; err != nil {
		return err
	}
	if err := tx.Where("customer_id = ?", sourceID).Find(&sourceIdentities).Error; err != nil {
		return err
	}
	for _, source := range sourceIdentities {
		for _, target := range targetIdentities {
			if source.Provider == target.Provider && source.AppID == target.AppID {
				return ErrLinkConflict
			}
		}
	}
	var targetOrders, sourceOrders []string
	if err := tx.Model(&models.CustomerAlbum{}).Where("customer_id = ?", targetID).Pluck("order_id", &targetOrders).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.CustomerAlbum{}).Where("customer_id = ?", sourceID).Pluck("order_id", &sourceOrders).Error; err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(targetOrders))
	for _, orderID := range targetOrders {
		seen[orderID] = struct{}{}
	}
	for _, orderID := range sourceOrders {
		if _, ok := seen[orderID]; ok {
			return ErrLinkConflict
		}
	}
	return nil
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
