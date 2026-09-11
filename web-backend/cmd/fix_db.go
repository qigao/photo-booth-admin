//go:build ignore

package main

import (
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/joho/godotenv"
	"log"
	"os"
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

	hash := "$2a$10$A.LbMslQneXb6bjJYNWOjOHVpULA0aR4WUaq3gOwmeitFAHvreNFm"

	// 1. Reset all passwords to 'password123' across ALL tenants
	err = db.Model(&models.User{}).Where("1 = 1").Updates(map[string]interface{}{
		"password_hash": hash,
	}).Error

	if err != nil {
		log.Fatal("Update failed:", err)
	}

	log.Println("Database fixed. All users across all tenants now have password 'password123'")
}
