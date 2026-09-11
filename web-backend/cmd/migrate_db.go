//go:build ignore

package main

import (
	"log"
	"os"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/joho/godotenv"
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

	log.Println("Migrating...")
	if err := db.AutoMigrate(
		&models.PrintOrder{},
		&models.PrintOrderItem{},
	); err != nil {
		log.Fatal(err)
	}
	log.Println("Migration complete.")
}
