package database

import (
	"errors"
	"log"
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"golang.org/x/crypto/bcrypt"
)

// SeedDevUser creates a development user only when credentials are explicitly
// supplied by the local environment. A deployable backend must never create a
// known account from source-controlled defaults.
func SeedDevUser() error {
	username := strings.TrimSpace(os.Getenv("FRAME_DEV_SEED_USERNAME"))
	if username == "" {
		return nil
	}
	if strings.Contains(username, "@") {
		return errors.New("FRAME_DEV_SEED_USERNAME must be a username without a domain")
	}
	password := os.Getenv("FRAME_DEV_SEED_PASSWORD")
	if len(password) < 12 {
		return errors.New("FRAME_DEV_SEED_PASSWORD must contain at least 12 characters")
	}
	domain := strings.TrimSpace(os.Getenv("FRAME_DEV_SEED_ACCOUNT_DOMAIN"))
	if domain == "" {
		domain = "my-photo.xyz"
	}
	identifier := strings.ToLower(username) + "@" + strings.ToLower(domain)

	// 1. Ensure a default tenant exists
	var defaultTenant models.Tenant
	if err := DB.Where("slug = ?", "default").First(&defaultTenant).Error; err != nil {
		defaultTenant = models.Tenant{
			Name: "Default Distributor",
			Slug: "default",
		}
		if err := DB.Create(&defaultTenant).Error; err != nil {
			return err
		}
		log.Println("Created default tenant")
	}

	// 2. Check if dev user already exists
	var existingUser models.User
	if err := DB.Where("email = ? AND tenant_id = ?", identifier, defaultTenant.ID).First(&existingUser).Error; err == nil {
		log.Println("Development user already exists")
		return nil
	}

	// 3. Create dev user
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	hashedPasswordStr := string(hashedPassword)
	devUser := models.User{
		Email:        identifier,
		PasswordHash: &hashedPasswordStr,
		TenantID:     defaultTenant.ID,
		Role:         "admin",
	}

	if err := DB.Create(&devUser).Error; err != nil {
		return err
	}

	log.Printf("Created explicitly configured development user %q in operator %q", username, defaultTenant.Name)
	return nil
}
