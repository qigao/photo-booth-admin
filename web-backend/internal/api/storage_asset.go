package api

import (
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func storageAssetBucket() string {
	return strings.TrimSpace(os.Getenv("S3_BUCKET"))
}

func upsertStorageAsset(tx *gorm.DB, asset models.StorageAsset) error {
	if asset.Bucket == "" {
		asset.Bucket = storageAssetBucket()
	}
	if asset.Visibility == "" {
		asset.Visibility = models.StorageAssetVisibilityPrivate
	}
	return tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "bucket"},
			{Name: "storage_key"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"tenant_id",
			"owner_type",
			"owner_id",
			"asset_type",
			"content_type",
			"size_bytes",
			"sha256",
			"status",
			"visibility",
			"source_resource_type",
			"source_resource_id",
			"created_by_user_id",
			"updated_at",
		}),
	}).Create(&asset).Error
}
