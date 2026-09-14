package database

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestEnsureDefaultSuperAdminDoesNothingWithoutExplicitCredentials(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_USERNAME", "")
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_PASSWORD", "")

	require.NoError(t, EnsureDefaultSuperAdmin())

	var users int64
	require.NoError(t, db.Model(&models.User{}).Count(&users).Error)
	require.Zero(t, users)
	var tenants int64
	require.NoError(t, db.Model(&models.Tenant{}).Count(&tenants).Error)
	require.Zero(t, tenants)
}

func TestEnsureDefaultSuperAdminUsesExplicitUsernameAndPassword(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_USERNAME", "platform-admin")
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_PASSWORD", "local-bootstrap-password")

	require.NoError(t, EnsureDefaultSuperAdmin())

	var user models.User
	require.NoError(t, db.Where("role = ?", "super_admin").First(&user).Error)
	require.Equal(t, "platform-admin", user.Email)
	require.True(t, user.PasswordChangeRequired)
	require.NotNil(t, user.PasswordHash)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte("local-bootstrap-password")))
	require.Empty(t, user.TenantID)

	var tenants int64
	require.NoError(t, db.Model(&models.Tenant{}).Count(&tenants).Error)
	require.Zero(t, tenants)
}

func TestEnsureDefaultSuperAdminDetachesExistingRootsAndRemovesSyntheticPlatformTenant(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_USERNAME", "")
	t.Setenv("FRAME_BOOTSTRAP_ADMIN_PASSWORD", "")

	require.NoError(t, db.Create(&models.Tenant{ID: "platform-tenant", Slug: syntheticPlatformSlug, Name: syntheticPlatformName, Description: syntheticPlatformNote}).Error)
	require.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root", Role: "super_admin", TenantID: "platform-tenant"}).Error)

	require.NoError(t, EnsureDefaultSuperAdmin())

	var user models.User
	require.NoError(t, db.First(&user, "id = ?", "root-user").Error)
	require.Empty(t, user.TenantID)
	var platformTenants int64
	require.NoError(t, db.Model(&models.Tenant{}).Where("slug = ?", "platform").Count(&platformTenants).Error)
	require.Zero(t, platformTenants)
}

func TestEnsureDefaultSuperAdminDoesNotOverwriteExistingRoot(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))

	hash, err := bcrypt.GenerateFromPassword([]byte("existing-secret"), bcrypt.DefaultCost)
	require.NoError(t, err)
	hashStr := string(hash)
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A"}).Error)
	require.NoError(t, db.Create(&models.User{
		ID:           "root-user",
		Email:        "root",
		TenantID:     "tenant-a",
		Role:         "super_admin",
		PasswordHash: &hashStr,
	}).Error)

	require.NoError(t, EnsureDefaultSuperAdmin())

	var users int64
	require.NoError(t, db.Model(&models.User{}).Where("role = ?", "super_admin").Count(&users).Error)
	require.EqualValues(t, 1, users)

	var user models.User
	require.NoError(t, db.First(&user, "id = ?", "root-user").Error)
	require.False(t, user.PasswordChangeRequired)
	require.Empty(t, user.TenantID)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte("existing-secret")))
}
