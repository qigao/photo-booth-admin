//go:build ignore

package main

import (
	"fmt"
	"log"
	"os"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/joho/godotenv"
)

type PrintOrder struct {
	ID       string
	Status   string
	UserID   string
	TenantID string
}

type User struct {
	ID       string
	Email    string
	Role     string
	TenantID string
}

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

	var users []User
	if err := db.Find(&users).Error; err != nil {
		log.Println("Error fetching users:", err)
	} else {
		fmt.Printf("Users (%d):\n", len(users))
		for _, u := range users {
			fmt.Printf("- %s (%s) Role: %s, Tenant: %s\n", u.Email, u.ID, u.Role, u.TenantID)
		}
	}

	var orders []PrintOrder
	if err := db.Find(&orders).Error; err != nil {
		log.Println("Error fetching orders:", err)
	} else {
		fmt.Printf("\nFound %d orders:\n", len(orders))
		for _, o := range orders {
			fmt.Printf("- Order %s: %s (User: %s, Tenant: %s)\n", o.ID, o.Status, o.UserID, o.TenantID)
		}
	}
}
