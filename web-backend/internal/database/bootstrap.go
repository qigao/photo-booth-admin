package database

import (
	"errors"
	"fmt"
	"log"

	"github.com/besscroft/picimpact/backend/internal/models"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	DefaultSuperAdminUsername = "superadmin"
	defaultSuperAdminPassword = "ChangeMe123!"
	defaultSuperAdminTenant   = "platform"
)

// EnsureDefaultSuperAdmin bootstraps the first platform administrator.
// The username is a system invariant, not deployment configuration. The initial
// password is immediately marked as temporary and must be changed after login.
func EnsureDefaultSuperAdmin() error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&models.User{}).Where("role = ?", "super_admin").Count(&count).Error; err != nil {
			return fmt.Errorf("failed to inspect super admin users: %w", err)
		}
		if count > 0 {
			return nil
		}

		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(defaultSuperAdminPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash default super admin password: %w", err)
		}
		hashedPasswordStr := string(hashedPassword)

		var tenant models.Tenant
		if err := tx.Where("slug = ?", defaultSuperAdminTenant).First(&tenant).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("failed to inspect platform tenant: %w", err)
			}
			tenant = models.Tenant{
				Name:        "Platform Administration",
				Slug:        defaultSuperAdminTenant,
				Description: "System tenant for platform-level administrators",
			}
			if err := tx.Create(&tenant).Error; err != nil {
				return fmt.Errorf("failed to create platform tenant: %w", err)
			}
		}

		user := models.User{
			Email:                  DefaultSuperAdminUsername,
			PasswordHash:           &hashedPasswordStr,
			PasswordChangeRequired: true,
			TenantID:               tenant.ID,
			Role:                   "super_admin",
			ContactName:            "Super Admin",
		}
		if err := tx.Create(&user).Error; err != nil {
			return fmt.Errorf("failed to create default super admin: %w", err)
		}
		log.Printf("Created default super admin user %q; password change is required", DefaultSuperAdminUsername)
		return nil
	})
}
