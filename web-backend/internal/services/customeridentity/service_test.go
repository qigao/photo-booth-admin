package customeridentity

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

var identityTestDBCounter atomic.Uint64

func newIdentityTestService(t *testing.T) (*Service, *gorm.DB, *time.Time) {
	t.Helper()
	databaseName := "customeridentity-" + strconv.FormatUint(identityTestDBCounter.Add(1), 10)
	db, err := gorm.Open(sqlite.Open("file:"+databaseName+"?mode=memory&cache=shared&_pragma=busy_timeout(5000)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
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

func TestBindPaidOrderCreatesAndReusesCustomerAlbumBinding(t *testing.T) {
	_, db, _ := newIdentityTestService(t)

	var firstCustomerID string
	for _, tc := range []struct {
		name     string
		expected string
		operator string
	}{
		{name: "first binding", expected: "new", operator: "operator-1"},
		{name: "idempotent replay", expected: "same", operator: "operator-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var customerID string
			err := db.Transaction(func(tx *gorm.DB) error {
				var err error
				customerID, err = BindPaidOrder(tx, ProviderWechat, "miniapp-id", "openid-1", "tenant-1", "order-1", tc.operator)
				return err
			})
			require.NoError(t, err)
			if tc.expected == "new" {
				firstCustomerID = customerID
			} else {
				require.Equal(t, firstCustomerID, customerID)
			}
		})
	}

	var accounts []models.CustomerAccount
	require.NoError(t, db.Find(&accounts).Error)
	require.Len(t, accounts, 1)
	var identities []models.CustomerPlatformIdentity
	require.NoError(t, db.Find(&identities).Error)
	require.Len(t, identities, 1)
	var albums []models.CustomerAlbum
	require.NoError(t, db.Find(&albums).Error)
	require.Len(t, albums, 1)
	require.Equal(t, firstCustomerID, albums[0].CustomerID)
	require.Equal(t, "operator-1", albums[0].OperatorID)
}

func TestBindPaidOrderRejectsMalformedIdentityFields(t *testing.T) {
	_, db, _ := newIdentityTestService(t)
	longAppID := strings.Repeat("a", 257)
	longSubject := strings.Repeat("s", 513)

	for _, tc := range []struct {
		name     string
		provider string
		appID    string
		subject  string
	}{
		{name: "unknown provider", provider: "other", appID: "miniapp-id", subject: "openid-1"},
		{name: "blank app id", provider: ProviderWechat, appID: "", subject: "openid-1"},
		{name: "whitespace app id", provider: ProviderWechat, appID: " miniapp-id", subject: "openid-1"},
		{name: "oversized app id", provider: ProviderWechat, appID: longAppID, subject: "openid-1"},
		{name: "blank subject", provider: ProviderWechat, appID: "miniapp-id", subject: ""},
		{name: "oversized subject", provider: ProviderWechat, appID: "miniapp-id", subject: longSubject},
		{name: "control character", provider: ProviderWechat, appID: "miniapp-id", subject: "openid\n1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := db.Transaction(func(tx *gorm.DB) error {
				_, err := BindPaidOrder(tx, tc.provider, tc.appID, tc.subject, "tenant-1", "order-1", "operator-1")
				return err
			})
			require.ErrorIs(t, err, ErrInvalidIdentity)
		})
	}

	var accountCount, identityCount, albumCount int64
	require.NoError(t, db.Model(&models.CustomerAccount{}).Count(&accountCount).Error)
	require.NoError(t, db.Model(&models.CustomerPlatformIdentity{}).Count(&identityCount).Error)
	require.NoError(t, db.Model(&models.CustomerAlbum{}).Count(&albumCount).Error)
	require.Zero(t, accountCount)
	require.Zero(t, identityCount)
	require.Zero(t, albumCount)
}

func TestBindPaidOrderRejectsExistingAlbumOwnedByAnotherCustomer(t *testing.T) {
	_, db, _ := newIdentityTestService(t)
	otherCustomer := models.CustomerAccount{}
	require.NoError(t, db.Create(&otherCustomer).Error)
	original := models.CustomerAlbum{
		TenantID: "tenant-1", OrderID: "order-1", CustomerID: otherCustomer.ID, OperatorID: "legacy-operator",
	}
	require.NoError(t, db.Create(&original).Error)

	var returnedID string
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		returnedID, err = BindPaidOrder(tx, ProviderWechat, "miniapp-id", "openid-1", "tenant-1", "order-1", "operator-1")
		return err
	})
	require.ErrorIs(t, err, ErrOrderOwnershipConflict)
	require.Empty(t, returnedID)

	var actual models.CustomerAlbum
	require.NoError(t, db.Where("tenant_id = ? AND order_id = ?", "tenant-1", "order-1").First(&actual).Error)
	require.Equal(t, original.CustomerID, actual.CustomerID)
	require.Equal(t, original.OperatorID, actual.OperatorID)
	var accounts []models.CustomerAccount
	require.NoError(t, db.Find(&accounts).Error)
	require.Len(t, accounts, 1)
	var identities []models.CustomerPlatformIdentity
	require.NoError(t, db.Find(&identities).Error)
	require.Empty(t, identities)
}

func TestBindPaidOrderRejectsExistingAlbumAndDifferentIdentityWithoutMutation(t *testing.T) {
	_, db, _ := newIdentityTestService(t)
	orderOwner := models.CustomerAccount{}
	identityOwner := models.CustomerAccount{}
	require.NoError(t, db.Create(&orderOwner).Error)
	require.NoError(t, db.Create(&identityOwner).Error)
	originalIdentity := models.CustomerPlatformIdentity{
		Provider: ProviderWechat, AppID: "miniapp-id", Subject: "openid-1", CustomerID: identityOwner.ID,
	}
	require.NoError(t, db.Create(&originalIdentity).Error)
	originalAlbum := models.CustomerAlbum{
		TenantID: "tenant-1", OrderID: "order-1", CustomerID: orderOwner.ID, OperatorID: "legacy-operator",
	}
	require.NoError(t, db.Create(&originalAlbum).Error)

	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := BindPaidOrder(tx, ProviderWechat, "miniapp-id", "openid-1", "tenant-1", "order-1", "operator-1")
		require.ErrorIs(t, err, ErrOrderOwnershipConflict)
		var usable int
		return tx.Raw("SELECT 1").Scan(&usable).Error
	})
	require.NoError(t, err)

	var actualIdentity models.CustomerPlatformIdentity
	require.NoError(t, db.Where("provider = ? AND app_id = ? AND subject = ?", ProviderWechat, "miniapp-id", "openid-1").First(&actualIdentity).Error)
	require.Equal(t, originalIdentity.Provider, actualIdentity.Provider)
	require.Equal(t, originalIdentity.AppID, actualIdentity.AppID)
	require.Equal(t, originalIdentity.Subject, actualIdentity.Subject)
	require.Equal(t, originalIdentity.CustomerID, actualIdentity.CustomerID)
	var actualAlbum models.CustomerAlbum
	require.NoError(t, db.Where("tenant_id = ? AND order_id = ?", "tenant-1", "order-1").First(&actualAlbum).Error)
	require.Equal(t, originalAlbum.ID, actualAlbum.ID)
	require.Equal(t, originalAlbum.TenantID, actualAlbum.TenantID)
	require.Equal(t, originalAlbum.OrderID, actualAlbum.OrderID)
	require.Equal(t, originalAlbum.CustomerID, actualAlbum.CustomerID)
	require.Equal(t, originalAlbum.OperatorID, actualAlbum.OperatorID)
}

type bindPaidOrderResult struct {
	customerID string
	err        error
}

func runConcurrentPaidOrderBindings(t *testing.T, db *gorm.DB, identities []string) []bindPaidOrderResult {
	t.Helper()
	start := make(chan struct{})
	results := make(chan bindPaidOrderResult, len(identities))
	var wg sync.WaitGroup
	for _, subject := range identities {
		wg.Add(1)
		go func(subject string) {
			defer wg.Done()
			<-start
			var result bindPaidOrderResult
			result.err = db.Transaction(func(tx *gorm.DB) error {
				var err error
				result.customerID, err = BindPaidOrder(tx, ProviderWechat, "miniapp-id", subject, "tenant-1", "order-1", "operator-1")
				return err
			})
			results <- result
		}(subject)
	}
	close(start)
	wg.Wait()
	close(results)
	output := make([]bindPaidOrderResult, 0, len(identities))
	for result := range results {
		output = append(output, result)
	}
	return output
}

func TestBindPaidOrderConcurrentSameIdentityIsIdempotent(t *testing.T) {
	_, db, _ := newIdentityTestService(t)
	results := runConcurrentPaidOrderBindings(t, db, []string{"openid-1", "openid-1"})
	require.Len(t, results, 2)
	for _, result := range results {
		require.NoError(t, result.err)
	}
	require.NotEmpty(t, results[0].customerID)
	require.Equal(t, results[0].customerID, results[1].customerID)

	var accounts, identities, albums int64
	require.NoError(t, db.Model(&models.CustomerAccount{}).Count(&accounts).Error)
	require.NoError(t, db.Model(&models.CustomerPlatformIdentity{}).Count(&identities).Error)
	require.NoError(t, db.Model(&models.CustomerAlbum{}).Count(&albums).Error)
	require.EqualValues(t, 1, accounts)
	require.EqualValues(t, 1, identities)
	require.EqualValues(t, 1, albums)
}

func TestBindPaidOrderConcurrentDifferentIdentitiesReturnsOwnershipConflict(t *testing.T) {
	_, db, _ := newIdentityTestService(t)
	results := runConcurrentPaidOrderBindings(t, db, []string{"openid-1", "openid-2"})
	require.Len(t, results, 2)
	var successCount, conflictCount int
	for _, result := range results {
		switch {
		case result.err == nil:
			successCount++
		case errors.Is(result.err, ErrOrderOwnershipConflict):
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent binding error: %v", result.err)
		}
	}
	require.Equal(t, 1, successCount)
	require.Equal(t, 1, conflictCount)

	var accounts, identities, albums int64
	require.NoError(t, db.Model(&models.CustomerAccount{}).Count(&accounts).Error)
	require.NoError(t, db.Model(&models.CustomerPlatformIdentity{}).Count(&identities).Error)
	require.NoError(t, db.Model(&models.CustomerAlbum{}).Count(&albums).Error)
	require.EqualValues(t, 1, accounts)
	require.EqualValues(t, 1, identities)
	require.EqualValues(t, 1, albums)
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
