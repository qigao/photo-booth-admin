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
	err := godotenv.Load()
	if err != nil {
		log.Println("Error loading .env file")
	}

	dsn := os.Getenv("DATABASE_URL")
	if err := database.ValidateMainDatabaseDSN(dsn); err != nil {
		log.Fatal(err)
	}

	if err := database.Connect(dsn); err != nil {
		log.Fatal(err)
	}

	if err := database.Migrate(); err != nil {
		log.Fatal(err)
	}

	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", "default").First(&tenant).Error; err != nil {
		log.Fatal("Default tenant not found. Please run seeds first.")
	}

	gateways := []string{"alipay", "wechat"}
	for _, gw := range gateways {
		var config models.PaymentConfig
		err := database.DB.Where("tenant_id = ? AND gateway_type = ?", tenant.ID, gw).First(&config).Error

		config.TenantID = tenant.ID
		config.GatewayType = gw
		config.IsEnabled = true
		config.AppID = "MOCK_APP_ID_" + gw
		config.IsProduction = false

		if err != nil {
			if err := database.DB.Create(&config).Error; err != nil {
				log.Printf("Failed to create %s config: %v", gw, err)
			} else {
				log.Printf("Created %s config for default tenant", gw)
			}
		} else {
			if err := database.DB.Save(&config).Error; err != nil {
				log.Printf("Failed to update %s config: %v", gw, err)
			} else {
				log.Printf("Enabled %s config for default tenant", gw)
			}
		}
	}

	log.Println("Payment setup completed successfully!")
}
