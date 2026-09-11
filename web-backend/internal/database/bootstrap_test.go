package database

import (
	"testing"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestEnsureDefaultSuperAdminCreatesTemporaryPasswordUser(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}))

	require.NoError(t, EnsureDefaultSuperAdmin())

	var user models.User
	require.NoError(t, db.Where("role = ?", "super_admin").First(&user).Error)
	require.Equal(t, DefaultSuperAdminUsername, user.Email)
	require.True(t, user.PasswordChangeRequired)
	require.NotNil(t, user.PasswordHash)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(defaultSuperAdminPassword)))

	var tenant models.Tenant
	require.NoError(t, db.First(&tenant, "id = ?", user.TenantID).Error)
	require.Equal(t, defaultSuperAdminTenant, tenant.Slug)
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
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte("existing-secret")))
}
