package database

import (
	"log"

	"github.com/besscroft/picimpact/backend/internal/models"
	"golang.org/x/crypto/bcrypt"
)

// SeedDevUser creates a default development user if it doesn't exist
func SeedDevUser() error {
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
	if err := DB.Where("email = ? AND tenant_id = ?", "dev@my-photo.xyz", defaultTenant.ID).First(&existingUser).Error; err == nil {
		log.Println("Development user already exists")
		return nil
	}

	// 3. Create dev user
	password := "password123"
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	hashedPasswordStr := string(hashedPassword)
	devUser := models.User{
		Email:        "dev@my-photo.xyz",
		PasswordHash: &hashedPasswordStr,
		TenantID:     defaultTenant.ID,
		Role:         "admin",
	}

	if err := DB.Create(&devUser).Error; err != nil {
		return err
	}

	log.Println("✅ Created development user:")
	log.Println("   Username: dev")
	log.Println("   Password: password123")
	log.Println("   Tenant: Default Distributor")
	return nil
}
