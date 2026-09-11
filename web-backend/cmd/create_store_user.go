//go:build ignore

package main

import (
	"log"
	"os"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	_ = godotenv.Load()

	dsn := os.Getenv("DATABASE_URL")
	if err := database.ValidateMainDatabaseDSN(dsn); err != nil {
		log.Fatal(err)
	}

	db, err := database.Open(dsn)
	if err != nil {
		log.Fatal(err)
	}

	// 1. Get Default Tenant
	var tenant models.Tenant
	if err := db.Where("slug = ?", "default").First(&tenant).Error; err != nil {
		// Create default tenant if missing (unlikely)
		tenant = models.Tenant{Name: "Default Tenant", Slug: "default"}
		db.Create(&tenant)
	}

	// 2. Hash Password
	hashedPassword, _ := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.DefaultCost)
	pw := string(hashedPassword)

	// 3. Create Printer Store User
	storeUser := models.User{
		Email:        "store@my-photo.xyz",
		PasswordHash: &pw,
		Role:         "printer_store",
		TenantID:     tenant.ID,
		TOTPEnabled:  false,
	}

	if err := db.Where("email = ?", storeUser.Email).FirstOrCreate(&storeUser).Error; err != nil {
		log.Fatal("Failed to create store user:", err)
	}

	log.Printf("Successfully created Printer Store user:\nUsername: store\nPassword: password123\nRole: %s\n", storeUser.Role)

	// 4. Update bootstrap super admin to be in same tenant for this debug helper.
	var devUser models.User
	if err := db.Where("email = ?", database.DefaultSuperAdminUsername).First(&devUser).Error; err == nil {
		devUser.TenantID = tenant.ID
		db.Save(&devUser)
		log.Printf("Updated %s to Tenant: %s\n", database.DefaultSuperAdminUsername, tenant.ID)
	}
}
