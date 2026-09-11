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

	// 1. Get bootstrap super admin user for this debug order.
	var devUser models.User
	if err := db.Where("email = ?", database.DefaultSuperAdminUsername).First(&devUser).Error; err != nil {
		log.Fatal("Bootstrap super admin user not found:", err)
	}

	// 2. Get an Image
	var image models.Image
	if err := db.Where("user_id = ?", devUser.ID).First(&image).Error; err != nil {
		log.Println("No images found for dev user. Creating a dummy one (record only)...")
		title := "Test Image"
		image = models.Image{
			UserID:   devUser.ID,
			TenantID: devUser.TenantID,
			Title:    &title,
			URL:      "https://via.placeholder.com/150",
		}
		db.Create(&image)
	}

	// 2a. Create Album
	albumName := "Test Print Album"
	album := models.Album{
		Name:     albumName,
		UserID:   devUser.ID,
		TenantID: devUser.TenantID,
	}
	if err := db.Create(&album).Error; err != nil {
		log.Fatal("Failed to create album:", err)
	}

	// 2b. Add Image to Album
	if err := db.Model(&album).Association("Images").Append(&image); err != nil {
		log.Fatal("Failed to link image to album:", err)
	}

	// 3. Create Order
	order := models.PrintOrder{
		UserID:          devUser.ID,
		TenantID:        devUser.TenantID,
		Status:          "created",
		ShippingAddress: "123 Test Lane, Debug City",
		AlbumID:         album.ID,
	}

	if err := db.Create(&order).Error; err != nil {
		log.Fatal("Failed to create order:", err)
	}

	for i := 0; i < 1; i++ { // Just 1 item
		item := models.PrintOrderItem{
			PrintOrderID: order.ID,
			ImageID:      image.ID,
			Quantity:     1,
			Size:         "4x6",
		}
		db.Create(&item)
	}

	log.Printf("Created Test Order: %s for User: %s (Tenant: %s)", order.ID, devUser.Email, devUser.TenantID)
}
