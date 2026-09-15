package customeridentity

import (
	"errors"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrOrderOwnershipConflict indicates that a paid order is already associated
// with a different customer account. Existing ownership is never reassigned.
var ErrOrderOwnershipConflict = errors.New("paid order ownership conflicts")

// BindPaidOrder associates a verified platform identity with a paid order.
// The caller owns tx and decides whether the surrounding transaction commits
// or rolls back.
func BindPaidOrder(tx *gorm.DB, provider, appID, subject, tenantID, orderID, operatorID string) (string, error) {
	if !validIdentity(provider, appID, subject) {
		return "", ErrInvalidIdentity
	}
	if tx == nil {
		return "", gorm.ErrInvalidDB
	}

	// Writes begin with conflict-safe inserts instead of a read-then-insert
	// sequence. This avoids SQLite read-to-write deadlocks and PostgreSQL
	// unique-constraint aborts when callbacks race.
	const savepoint = "bind_paid_order"
	if err := tx.SavePoint(savepoint).Error; err != nil {
		return "", err
	}

	account := models.CustomerAccount{}
	if err := tx.Create(&account).Error; err != nil {
		return rollbackBinding(tx, savepoint, err)
	}
	identity := models.CustomerPlatformIdentity{
		Provider:   provider,
		AppID:      appID,
		Subject:    subject,
		CustomerID: account.ID,
	}
	identityInsert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity)
	if identityInsert.Error != nil {
		return rollbackBinding(tx, savepoint, identityInsert.Error)
	}

	var persistedIdentity models.CustomerPlatformIdentity
	if err := tx.Where("provider = ? AND app_id = ? AND subject = ?", provider, appID, subject).First(&persistedIdentity).Error; err != nil {
		return rollbackBinding(tx, savepoint, err)
	}
	if identityInsert.RowsAffected == 0 {
		// The identity already existed, so the provisional account is unused.
		// Hard-delete it inside the savepoint rather than leaving an orphan row.
		if err := tx.Unscoped().Delete(&account).Error; err != nil {
			return rollbackBinding(tx, savepoint, err)
		}
	}

	album := models.CustomerAlbum{
		TenantID:   tenantID,
		OrderID:    orderID,
		CustomerID: persistedIdentity.CustomerID,
		OperatorID: operatorID,
	}
	albumInsert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&album)
	if albumInsert.Error != nil {
		return rollbackBinding(tx, savepoint, albumInsert.Error)
	}

	var persistedAlbum models.CustomerAlbum
	if err := tx.Where("tenant_id = ? AND order_id = ?", tenantID, orderID).First(&persistedAlbum).Error; err != nil {
		return rollbackBinding(tx, savepoint, err)
	}
	if persistedAlbum.CustomerID != persistedIdentity.CustomerID {
		return rollbackBinding(tx, savepoint, ErrOrderOwnershipConflict)
	}
	return persistedIdentity.CustomerID, nil
}

func rollbackBinding(tx *gorm.DB, savepoint string, err error) (string, error) {
	if rollbackErr := tx.RollbackTo(savepoint).Error; rollbackErr != nil {
		return "", rollbackErr
	}
	return "", err
}
