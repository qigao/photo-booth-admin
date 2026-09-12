package migration

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
)

func TestValidateSnapshotRejectsEmailShapedUsername(t *testing.T) {
	snapshot := Snapshot{
		Version: 1,
		Source:  "legacy-node",
		Operators: []Operator{{
			ID: "operator-a", Name: "Studio A", Slug: "studio-a",
		}},
		Users: []User{{ID: "user-a", OperatorID: "operator-a", Username: "owner@example.com", Role: "admin"}},
	}

	require.ErrorContains(t, ValidateSnapshot(snapshot, "my-photo.xyz"), "must not include a domain")
}

func TestImportSnapshotIsDryRunAndIdempotent(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Station{}))

	snapshot := Snapshot{
		Version: 1,
		Source:  "legacy-node",
		Operators: []Operator{{
			ID: "operator-a", Name: "Studio A", Slug: "studio-a",
		}},
		Users:     []User{{ID: "user-a", OperatorID: "operator-a", Username: "owner", Role: "admin"}},
		Locations: []Location{{ID: "location-a", OperatorID: "operator-a", Name: "Lobby", Address: "Main Street"}},
		Devices:   []Device{{ID: "device-a", OperatorID: "operator-a", LocationID: "location-a", Name: "Booth A", Serial: "A-001", Model: "Mini", Status: "online"}},
	}

	report, err := ImportSnapshot(db, snapshot, ImportOptions{DryRun: true, AccountDomain: "my-photo.xyz"})
	require.NoError(t, err)
	require.Equal(t, 1, report.OperatorsCreated)
	require.Equal(t, 1, report.UsersCreated)
	var tenants int64
	require.NoError(t, db.Model(&models.Tenant{}).Count(&tenants).Error)
	require.Zero(t, tenants)

	report, err = ImportSnapshot(db, snapshot, ImportOptions{AccountDomain: "my-photo.xyz"})
	require.NoError(t, err)
	require.Equal(t, 1, report.OperatorsCreated)
	require.Equal(t, 1, report.UsersCreated)
	require.Equal(t, 1, report.StationsCreated)

	var user models.User
	require.NoError(t, db.First(&user, "id = ?", "user-a").Error)
	require.Equal(t, "owner@my-photo.xyz", user.Email)
	require.Nil(t, user.PasswordHash)
	require.True(t, user.PasswordChangeRequired)

	report, err = ImportSnapshot(db, snapshot, ImportOptions{AccountDomain: "my-photo.xyz"})
	require.NoError(t, err)
	require.Zero(t, report.OperatorsCreated)
	require.Zero(t, report.UsersCreated)
	require.Zero(t, report.StationsCreated)
}

func TestImportSnapshotRejectsConflictingExistingIdentity(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Station{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "operator-a", Name: "Different", Slug: "studio-a"}).Error)

	snapshot := Snapshot{
		Version:   1,
		Source:    "legacy-node",
		Operators: []Operator{{ID: "operator-a", Name: "Studio A", Slug: "studio-a"}},
	}

	_, err = ImportSnapshot(db, snapshot, ImportOptions{AccountDomain: "my-photo.xyz"})
	require.ErrorContains(t, err, "conflicts")
}
