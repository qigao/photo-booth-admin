package database

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const (
	bootstrapAdminUsernameEnv = "FRAME_BOOTSTRAP_ADMIN_USERNAME"
	bootstrapAdminPasswordEnv = "FRAME_BOOTSTRAP_ADMIN_PASSWORD"
	syntheticPlatformSlug     = "platform"
	syntheticPlatformName     = "Platform Administration"
	syntheticPlatformNote     = "System tenant for platform-level administrators"
)

// EnsureDefaultSuperAdmin bootstraps the first platform administrator only when
// the deployment explicitly supplies the initial username and password. A
// deployable backend must never create a known account from source defaults.
func EnsureDefaultSuperAdmin() error {
	username := strings.TrimSpace(os.Getenv(bootstrapAdminUsernameEnv))
	password := os.Getenv(bootstrapAdminPasswordEnv)
	if username == "" && password != "" {
		return errors.New(bootstrapAdminUsernameEnv + " is required when " + bootstrapAdminPasswordEnv + " is set")
	}
	if username != "" && strings.Contains(username, "@") {
		return errors.New(bootstrapAdminUsernameEnv + " must be a username without an email domain")
	}
	if username != "" && len(password) < 12 {
		return errors.New(bootstrapAdminPasswordEnv + " must contain at least 12 characters")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		// Platform administrators are global identities. Detach any account made
		// by older releases from an operator before any scoped query can observe
		// it as an operator member.
		if err := tx.Model(&models.User{}).
			Where("role = ? AND tenant_id <> ?", "super_admin", "").
			Update("tenant_id", "").Error; err != nil {
			return fmt.Errorf("failed to detach platform administrators from operators: %w", err)
		}
		if err := tx.Where("slug = ? AND name = ? AND description = ?", syntheticPlatformSlug, syntheticPlatformName, syntheticPlatformNote).
			Delete(&models.Tenant{}).Error; err != nil {
			return fmt.Errorf("failed to remove synthetic platform operator: %w", err)
		}

		var count int64
		if err := tx.Model(&models.User{}).Where("role = ?", "super_admin").Count(&count).Error; err != nil {
			return fmt.Errorf("failed to inspect super admin users: %w", err)
		}
		if count > 0 || username == "" {
			return nil
		}

		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash bootstrap super admin password: %w", err)
		}
		hashedPasswordStr := string(hashedPassword)

		user := models.User{
			Email:                  username,
			PasswordHash:           &hashedPasswordStr,
			PasswordChangeRequired: true,
			TenantID:               "",
			Role:                   "super_admin",
			ContactName:            "Super Admin",
		}
		if err := tx.Create(&user).Error; err != nil {
			return fmt.Errorf("failed to create bootstrap super admin: %w", err)
		}
		log.Printf("Created explicitly configured super admin user %q; password change is required", username)
		return nil
	})
}
