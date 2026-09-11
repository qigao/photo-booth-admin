package database

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func setupTestDB(t *testing.T) *gorm.DB {
	db, err := NewTestConnection()
	if err != nil {
		t.Fatalf("Failed to connect to test database: %v", err)
	}

	err = db.AutoMigrate(
		&models.User{},
		&models.Image{},
		&models.Tag{},
		&models.Album{},
		&models.SystemConfig{},
	)
	if err != nil {
		t.Fatalf("Failed to run migrations: %v", err)
	}
	if err := db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))").Error; err != nil {
		t.Fatalf("Failed to create image_tags join table: %v", err)
	}
	if err := db.Exec("CREATE TABLE IF NOT EXISTS album_images (album_id text NOT NULL, image_id text NOT NULL, PRIMARY KEY (album_id, image_id))").Error; err != nil {
		t.Fatalf("Failed to create album_images join table: %v", err)
	}

	return db
}

func TestSoftDelete(t *testing.T) {
	db := setupTestDB(t)

	// 1. Create a user
	user := models.User{ID: "test-user", Email: "test@example.com"}
	db.Create(&user)

	// 2. Create an image
	img := models.Image{
		ID:     "img-1",
		UserID: user.ID,
		URL:    "http://example.com/1.jpg",
		Title:  func(s string) *string { return &s }("Test Image"),
	}
	db.Create(&img)

	// 3. Soft delete
	db.Delete(&img)

	// 4. Verify it's not found in normal query
	var findImg models.Image
	err := db.First(&findImg, "id = ?", "img-1").Error
	assert.Equal(t, gorm.ErrRecordNotFound, err)

	// 5. Verify it's found in unscoped query
	var unscopedImg models.Image
	err = db.Unscoped().First(&unscopedImg, "id = ?", "img-1").Error
	assert.Nil(t, err)
	assert.NotNil(t, unscopedImg.DeletedAt)
	assert.Equal(t, "img-1", unscopedImg.ID)
}

func TestGORMUpsert(t *testing.T) {
	db := setupTestDB(t)

	key := "STORAGE_TYPE"
	value1 := "local"
	value2 := "minio"

	// 1. Initial insert
	cfg := models.SystemConfig{Key: key, Value: value1}
	err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&cfg).Error
	assert.Nil(t, err)

	// 2. Perform upsert (update)
	cfg2 := models.SystemConfig{Key: key, Value: value2}
	err = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&cfg2).Error
	assert.Nil(t, err)

	// 3. Verify value is updated
	var result models.SystemConfig
	db.First(&result, "key = ?", key)
	assert.Equal(t, value2, result.Value)
}

func TestGORMTransaction(t *testing.T) {
	db := setupTestDB(t)

	err := db.Transaction(func(tx *gorm.DB) error {
		user := models.User{ID: "tx-user", Email: "tx@example.com"}
		if err := tx.Create(&user).Error; err != nil {
			return err
		}

		// Simulate error to trigger rollback
		return gorm.ErrInvalidData
	})

	assert.Equal(t, gorm.ErrInvalidData, err)

	// Verify user was NOT created due to rollback
	var user models.User
	err = db.First(&user, "id = ?", "tx-user").Error
	assert.Equal(t, gorm.ErrRecordNotFound, err)
}

func TestComplexJoins(t *testing.T) {
	db := setupTestDB(t)

	// Setup data
	user := models.User{ID: "u1", Email: "u1@test.com"}
	db.Create(&user)

	img := models.Image{ID: "i1", UserID: "u1", Title: func(s string) *string { return &s }("Img1"), URL: "url1"}
	db.Create(&img)

	tag := models.Tag{ID: "t1", Name: "nature", UserID: "u1"}
	db.Create(&tag)

	// Link image and tag
	db.Model(&img).Association("Tags").Append(&tag)

	// Test Join and Count
	var count int64
	db.Model(&models.Image{}).
		Joins("JOIN image_tags ON image_tags.image_id = images.id").
		Where("images.user_id = ?", "u1").
		Count(&count)

	assert.Equal(t, int64(1), count)

	// Test Preload
	var findImg models.Image
	db.Preload("Tags").First(&findImg, "id = ?", "i1")
	assert.Equal(t, 1, len(findImg.Tags))
	assert.Equal(t, "nature", findImg.Tags[0].Name)
}

func TestDateDialectLogic(t *testing.T) {
	db := setupTestDB(t)

	// In memory sqlite
	assert.Equal(t, "sqlite", db.Dialector.Name())

	dateFunc := "strftime('%Y-%m', created_at)"
	if db.Dialector.Name() == "postgres" {
		dateFunc = "to_char(created_at, 'YYYY-MM')"
	}

	assert.Equal(t, "strftime('%Y-%m', created_at)", dateFunc)

	// Create image to test the query
	db.Create(&models.Image{
		ID:        "date-test",
		UserID:    "u1",
		URL:       "url",
		CreatedAt: time.Date(2023, 10, 15, 0, 0, 0, 0, time.UTC),
	})

	type MonthlyCount struct {
		Month string `gorm:"column:month"`
		Count int64  `gorm:"column:count"`
	}
	var result MonthlyCount
	db.Model(&models.Image{}).
		Select(dateFunc + " as month, COUNT(*) as count").
		Group("month").
		Scan(&result)

	assert.Equal(t, "2023-10", result.Month)
	assert.Equal(t, int64(1), result.Count)
}

func TestStorageAssetMigrationAndUniqueObject(t *testing.T) {
	db := setupTestDB(t)
	assert.NoError(t, db.AutoMigrate(&models.StorageAsset{}))

	asset := models.StorageAsset{
		TenantID:           "tenant-a",
		OwnerType:          models.StorageAssetOwnerUser,
		OwnerID:            "user-a",
		AssetType:          models.StorageAssetTypePhoto,
		Bucket:             "bucket-a",
		StorageKey:         "beijing/great-wall/users/user-a/photos/2026/04/19/img-a.jpg",
		Visibility:         models.StorageAssetVisibilityPrivate,
		SourceResourceType: "image",
		SourceResourceID:   "img-a",
	}
	assert.NoError(t, db.Create(&asset).Error)

	duplicate := asset
	duplicate.ID = ""
	duplicate.SourceResourceID = "img-b"
	assert.Error(t, db.Create(&duplicate).Error)
}

func TestImageThumbnailURLAlwaysTracksURL(t *testing.T) {
	db := setupTestDB(t)

	user := models.User{ID: "sync-user", Email: "sync@test.com"}
	assert.NoError(t, db.Create(&user).Error)

	title := "Synced"
	img := models.Image{
		ID:     "sync-image",
		UserID: user.ID,
		URL:    "https://example.com/original.jpg",
		// Intentionally divergent input to verify the model hook collapses it back to URL.
		ThumbnailURL: "https://example.com/other-thumb.jpg",
		Title:        &title,
	}
	assert.NoError(t, db.Create(&img).Error)

	var stored models.Image
	assert.NoError(t, db.First(&stored, "id = ?", img.ID).Error)
	assert.Equal(t, stored.URL, stored.ThumbnailURL)

	assert.NoError(t, db.Model(&stored).Update("url", "https://example.com/updated.jpg").Error)
	assert.NoError(t, db.First(&stored, "id = ?", img.ID).Error)
	assert.Equal(t, stored.URL, stored.ThumbnailURL)

	assert.NoError(t, db.Model(&stored).Updates(map[string]any{"url": "https://example.com/updated-again.jpg"}).Error)
	assert.NoError(t, db.First(&stored, "id = ?", img.ID).Error)
	assert.Equal(t, stored.URL, stored.ThumbnailURL)
}

func TestValidateMainDatabaseDSN(t *testing.T) {
	t.Run("accepts sqlite file path", func(t *testing.T) {
		err := ValidateMainDatabaseDSN("./picimpact.db")
		assert.NoError(t, err)
	})

	t.Run("accepts sqlite scheme", func(t *testing.T) {
		err := ValidateMainDatabaseDSN("sqlite:///tmp/picimpact.db")
		assert.NoError(t, err)
	})

	t.Run("accepts postgres dsn", func(t *testing.T) {
		err := ValidateMainDatabaseDSN("postgresql://picimpact:secret@localhost:5432/picimpact?sslmode=disable")
		assert.NoError(t, err)
	})
}

func TestPostgresBindVariableIgnoresQueryModeControlArgument(t *testing.T) {
	stmt := &gorm.Statement{Vars: []any{pgx.QueryExecModeSimpleProtocol, 1}}
	var placeholder strings.Builder

	postgres.Dialector{}.BindVarTo(&placeholder, stmt, 1)

	assert.Equal(t, "$1", placeholder.String())
}

func TestOpenSupportsSQLiteMainDatabase(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "picimpact.db"))
	assert.NoError(t, err)
	if assert.NotNil(t, db) {
		assert.Equal(t, "sqlite", db.Dialector.Name())
		sqlDB, sqlErr := db.DB()
		assert.NoError(t, sqlErr)
		if sqlErr == nil {
			assert.NoError(t, sqlDB.Close())
		}
	}
}
