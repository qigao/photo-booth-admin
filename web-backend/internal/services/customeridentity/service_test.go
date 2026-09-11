package customeridentity

import (
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newIdentityTestService(t *testing.T) (*Service, *gorm.DB, *time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CustomerAccount{}, &models.CustomerPlatformIdentity{}, &models.CustomerSession{}, &models.CustomerAlbumClaim{}, &models.CustomerAlbum{}, &models.CustomerAccountLink{}))
	now := time.Unix(1_700_000_000, 0)
	clock := &now
	return New(db, func() time.Time { return *clock }), db, clock
}

func TestLoginReusesVerifiedPlatformIdentityWithoutPersistingRawToken(t *testing.T) {
	service, db, _ := newIdentityTestService(t)

	first, err := service.Login("wechat", "miniapp-id", "openid-1")
	require.NoError(t, err)
	second, err := service.Login("wechat", "miniapp-id", "openid-1")
	require.NoError(t, err)

	require.Equal(t, first.CustomerID, second.CustomerID)
	require.NotEqual(t, first.Token, second.Token)
	require.Len(t, first.Token, 43)
	require.NotContains(t, first.Token, first.CustomerID)

	var stored models.CustomerSession
	require.NoError(t, db.First(&stored, "id = ?", first.SessionID).Error)
	require.NotEqual(t, first.Token, stored.TokenHash)
	require.Len(t, stored.TokenHash, 64)
	require.NotEmpty(t, stored.CSRF)

	active, err := service.Session(first.Token)
	require.NoError(t, err)
	require.Equal(t, first.CustomerID, active.CustomerID)
}

func TestSessionRejectsExpiredAndRevokedTokens(t *testing.T) {
	service, _, now := newIdentityTestService(t)
	session, err := service.Login("alipay", "app-id", "subject-1")
	require.NoError(t, err)

	*now = now.Add(8 * 24 * time.Hour)
	_, err = service.Session(session.Token)
	require.ErrorIs(t, err, ErrSessionUnavailable)

	*now = time.Unix(1_700_000_000, 0)
	require.NoError(t, service.Revoke(session.Token))
	_, err = service.Session(session.Token)
	require.ErrorIs(t, err, ErrSessionUnavailable)
}

func TestLoginRejectsUnverifiedIdentityShape(t *testing.T) {
	service, _, _ := newIdentityTestService(t)

	_, err := service.Login("wechat", "", "openid-1")
	require.ErrorIs(t, err, ErrInvalidIdentity)
	_, err = service.Login("unknown", "app-id", "subject-1")
	require.ErrorIs(t, err, ErrInvalidIdentity)
}

func TestAccountLinkRequiresSecondIdentityAndRevokesMergedAccountSessions(t *testing.T) {
	service, _, _ := newIdentityTestService(t)
	first, err := service.Login("wechat", "wechat-app", "wechat-subject")
	require.NoError(t, err)
	second, err := service.Login("alipay", "alipay-app", "alipay-subject")
	require.NoError(t, err)

	link, err := service.CreateLink(first.CustomerID)
	require.NoError(t, err)
	require.Len(t, link.Token, 43)
	joined, err := service.JoinLink(second.CustomerID, link.Token)
	require.NoError(t, err)
	require.Equal(t, "joined", joined.Status)

	state, err := service.Link(first.CustomerID, link.ID)
	require.NoError(t, err)
	require.Equal(t, "joined", state.Status)
	require.Equal(t, []string{"alipay"}, state.OtherProviders)

	confirmed, err := service.ConfirmLink(first.CustomerID, link.ID)
	require.NoError(t, err)
	require.Equal(t, "confirmed", confirmed.Status)
	_, err = service.Session(second.Token)
	require.ErrorIs(t, err, ErrSessionUnavailable)

	relogged, err := service.Login("alipay", "alipay-app", "alipay-subject")
	require.NoError(t, err)
	require.Equal(t, first.CustomerID, relogged.CustomerID)
}
