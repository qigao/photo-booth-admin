package database

import (
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/besscroft/picimpact/backend/internal/models"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/datatypes"
)

type SeedData struct {
	Tenants []struct {
		Name        string `json:"name"`
		Slug        string `json:"slug"`
		RegionID    string `json:"region_id"`
		GroupID     string `json:"group_id"`
		Description string `json:"description"`
	} `json:"tenants"`
	Users []struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		TenantSlug string `json:"tenant_slug"`
		Role       string `json:"role"`
	} `json:"users"`
	Stations []struct {
		Name       string          `json:"name"`
		Identifier string          `json:"identifier"`
		TenantSlug string          `json:"tenant_slug"`
		Type       string          `json:"type"`
		Location   string          `json:"location"`
		Config     json.RawMessage `json:"config"`
	} `json:"stations"`
	Images []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
		// Optional display thumbnail URL for seed galleries.
		ThumbnailURL string   `json:"thumbnail_url"`
		UserEmail    string   `json:"user_email"`
		TenantSlug   string   `json:"tenant_slug"`
		Format       string   `json:"format"`
		Size         int64    `json:"size"`
		Tags         []string `json:"tags"`
	} `json:"images"`
	Configs map[string]any `json:"configs"`
}

// SeedFromJson reads seeds.json and populates the database
func SeedFromJson(filePath string) error {
	log.Printf("Checking for seed file at: %s", filePath)
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("seed file %s not found", filePath)
		}
		return err
	}

	log.Printf("Found seed file, parsing content...")
	var seeds SeedData
	if err := json.Unmarshal(data, &seeds); err != nil {
		return fmt.Errorf("failed to parse seeds JSON: %w", err)
	}

	// 1. Seed Tenants
	tenantMap := make(map[string]string) // slug -> ID
	for _, t := range seeds.Tenants {
		var existing models.Tenant
		if err := DB.Where("slug = ?", t.Slug).First(&existing).Error; err != nil {
			tenant := models.Tenant{
				Name:        t.Name,
				Slug:        t.Slug,
				RegionID:    t.RegionID,
				GroupID:     t.GroupID,
				Description: t.Description,
			}
			if err := DB.Create(&tenant).Error; err != nil {
				return fmt.Errorf("failed to create tenant %s: %w", t.Slug, err)
			}
			tenantMap[t.Slug] = tenant.ID
			log.Printf("Created tenant: %s", t.Slug)
		} else {
			if existing.RegionID == "" && existing.GroupID == "" && t.RegionID != "" && t.GroupID != "" {
				if err := DB.Model(&existing).Updates(map[string]any{
					"region_id": t.RegionID,
					"group_id":  t.GroupID,
				}).Error; err != nil {
					return fmt.Errorf("failed to assign tenant %s seed scope: %w", t.Slug, err)
				}
			}
			tenantMap[t.Slug] = existing.ID
		}
	}

	// 2. Seed Users
	for _, u := range seeds.Users {
		tenantID, ok := tenantMap[u.TenantSlug]
		if !ok {
			log.Printf("Warning: Skipping user %s, tenant slug %s not found", u.Email, u.TenantSlug)
			continue
		}

		var existing models.User
		if err := DB.Where("email = ? AND tenant_id = ?", u.Email, tenantID).First(&existing).Error; err != nil {
			hashedPassword, _ := bcrypt.GenerateFromPassword([]byte(u.Password), bcrypt.DefaultCost)
			hashedPasswordStr := string(hashedPassword)

			user := models.User{
				Email:        u.Email,
				PasswordHash: &hashedPasswordStr,
				TenantID:     tenantID,
				Role:         u.Role,
			}
			if err := DB.Create(&user).Error; err != nil {
				return fmt.Errorf("failed to create user %s: %w", u.Email, err)
			}
			log.Printf("Created user: %s (%s) in tenant %s", u.Email, u.Role, u.TenantSlug)
		}
	}

	// 3. Seed Stations
	for _, s := range seeds.Stations {
		tenantID, ok := tenantMap[s.TenantSlug]
		if !ok {
			log.Printf("Warning: Skipping station %s, tenant slug %s not found", s.Identifier, s.TenantSlug)
			continue
		}

		var existing models.Station
		if err := DB.Where("name = ?", s.Name).First(&existing).Error; err != nil {
			station := models.Station{
				Name:     s.Name,
				TenantID: tenantID,
				Type:     s.Type,
				Location: s.Location,
				Config:   datatypes.JSON(s.Config),
			}
			if err := DB.Create(&station).Error; err != nil {
				return fmt.Errorf("failed to create station %s: %w", s.Identifier, err)
			}
			log.Printf("Created station: %s for tenant %s", s.Identifier, s.TenantSlug)
		}
	}

	// 4. Seed Images and Tags
	for _, imgData := range seeds.Images {
		tenantID, ok := tenantMap[imgData.TenantSlug]
		if !ok {
			continue
		}

		var user models.User
		if err := DB.Where("email = ? AND tenant_id = ?", imgData.UserEmail, tenantID).First(&user).Error; err != nil {
			continue
		}

		var existing models.Image
		if err := DB.Where("url = ? AND tenant_id = ?", imgData.URL, tenantID).First(&existing).Error; err != nil {
			img := models.Image{
				Title:      &imgData.Title,
				URL:        imgData.URL,
				UserID:     user.ID,
				TenantID:   tenantID,
				Format:     imgData.Format,
				Size:       imgData.Size,
				StorageKey: "seeded/" + imgData.Title,
			}
			if err := DB.Create(&img).Error; err != nil {
				log.Printf("Failed to create seeded image %s: %v", imgData.Title, err)
				continue
			}

			// Seed associated tags
			for _, tagName := range imgData.Tags {
				var tag models.Tag
				if err := DB.Where("name = ? AND tenant_id = ?", tagName, tenantID).First(&tag).Error; err != nil {
					tag = models.Tag{
						Name:     tagName,
						UserID:   user.ID,
						TenantID: tenantID,
					}
					DB.Create(&tag)
				}
				DB.Model(&img).Association("Tags").Append(&tag)
			}
			log.Printf("Created seeded image: %s", imgData.Title)
		}
	}

	// 5. Seed System Configs
	for key, value := range seeds.Configs {
		var strValue string
		switch v := value.(type) {
		case string:
			strValue = v
		default:
			// Marshal JSON objects/arrays to string
			bytes, err := json.Marshal(v)
			if err != nil {
				log.Printf("Failed to marshal config value for %s: %v", key, err)
				continue
			}
			strValue = string(bytes)
		}

		var existing models.SystemConfig
		if err := ConfigDB.Where("key = ?", key).First(&existing).Error; err != nil {
			config := models.SystemConfig{
				Key:   key,
				Value: strValue,
			}
			if err := ConfigDB.Create(&config).Error; err != nil {
				log.Printf("Failed to create config %s: %v", key, err)
			} else {
				log.Printf("Created config: %s", key)
			}
		}
	}

	return nil
}
