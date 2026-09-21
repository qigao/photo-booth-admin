package api

import (
	"context"
	"errors"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type cameraPhotoTestStorage struct {
	MockStorage
	created  []string
	verified []string
	fail     bool
}

func TestCheckoutBeforeThumbnailUpload(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CameraUploadSession{}, &models.CameraPhoto{}, &models.Image{}, &models.MQTTPrincipal{}, &models.PrintOrderItem{}))
	previousDB, previousStorage := database.DB, photoDeliveryStorage
	database.DB, photoDeliveryStorage = db, &cameraPhotoTestStorage{}
	t.Cleanup(func() { database.DB, photoDeliveryStorage = previousDB, previousStorage })
	owner := resourcescope.DeviceOwner{TenantID: "tenant-a", OwnerID: "station-a", OwnerType: models.MQTTPrincipalOwnerStation}
	require.NoError(t, db.Create(&models.MQTTPrincipal{ID: "client-a", TenantID: owner.TenantID, OwnerID: owner.OwnerID, OwnerType: owner.OwnerType, Username: "device", Enabled: true}).Error)
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return attachCameraOrderPhotos(tx, owner, "ord-session-a", map[string]interface{}{"photo_ids": []interface{}{"gen_1"}, "photo_count": float64(1)})
	}))
	var image models.Image
	require.NoError(t, db.First(&image).Error)
	require.Empty(t, image.StorageKey)
	require.Empty(t, image.ThumbnailStorageKey)
	event := stationStatusPayload{EventType: "photo.prepare", Data: map[string]interface{}{"order_id": "ord-session-a", "photo_id": "gen_1", "extension": ".png"}}
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	event.EventType = "photo.original_uploaded"
	require.Error(t, handleCameraPhotoEvent(owner, event))
	event.EventType = "photo.thumbnail_uploaded"
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	event.EventType = "photo.original_uploaded"
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	require.NoError(t, db.First(&image).Error)
	require.NotEmpty(t, image.StorageKey)
	require.NotEmpty(t, image.ThumbnailStorageKey)
}

func (s *cameraPhotoTestStorage) EnsureOrderBucket(_ context.Context, bucket string) error {
	if s.fail {
		return errors.New("storage unavailable")
	}
	s.created = append(s.created, bucket)
	return nil
}
func (s *cameraPhotoTestStorage) VerifyPhotoObject(_ context.Context, key string, _ int64) error {
	if s.fail {
		return errors.New("object missing")
	}
	s.verified = append(s.verified, key)
	return nil
}

func TestCameraPhotoLifecycle(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CameraUploadSession{}, &models.CameraPhoto{}, &models.Image{}, &models.MQTTPrincipal{}, &models.PrintOrderItem{}))
	previousDB, previousStorage := database.DB, photoDeliveryStorage
	store := &cameraPhotoTestStorage{}
	database.DB, photoDeliveryStorage = db, store
	t.Cleanup(func() { database.DB, photoDeliveryStorage = previousDB, previousStorage })
	owner := resourcescope.DeviceOwner{TenantID: "tenant-a", OwnerID: "station-a", OwnerType: models.MQTTPrincipalOwnerStation}
	require.NoError(t, db.Create(&models.MQTTPrincipal{ID: "client-a", TenantID: owner.TenantID, OwnerID: owner.OwnerID, OwnerType: owner.OwnerType, Username: "camera-a", Enabled: true}).Error)
	event := stationStatusPayload{EventType: "photo.prepare", Data: map[string]interface{}{"order_id": "ord-session-a", "photo_id": "gen_1", "extension": ".png"}}
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	var count int64
	require.NoError(t, db.Model(&models.CameraPhoto{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	event.EventType = "photo.original_uploaded"
	require.Error(t, handleCameraPhotoEvent(owner, event))
	event.EventType = "photo.thumbnail_uploaded"
	store.fail = true
	require.Error(t, handleCameraPhotoEvent(owner, event))
	require.NoError(t, db.Model(&models.Image{}).Count(&count).Error)
	require.Zero(t, count)
	store.fail = false
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	var image models.Image
	require.NoError(t, db.First(&image).Error)
	require.Empty(t, image.StorageKey)
	require.Equal(t, "s3://ord-session-a/client-a/gen_1/thumbnail.jpg", image.ThumbnailStorageKey)
	selection := map[string]interface{}{"photo_ids": []interface{}{"gen_1"}, "photo_count": float64(1), "amount": float64(10)}
	require.NoError(t, attachCameraOrderPhotos(db, owner, "ord-session-a", selection))
	require.NoError(t, attachCameraOrderPhotos(db, owner, "ord-session-a", selection))
	order := models.PrintOrder{ID: "ord-session-a", TotalAmount: 10}
	require.NoError(t, validateCameraOrderReplay(db, order, selection))
	selection["photo_ids"] = []interface{}{"gen_other"}
	require.Error(t, validateCameraOrderReplay(db, order, selection))
	require.NoError(t, db.Model(&models.PrintOrderItem{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	event.EventType = "photo.original_uploaded"
	require.NoError(t, handleCameraPhotoEvent(owner, event))
	require.NoError(t, db.First(&image).Error)
	require.Equal(t, "s3://ord-session-a/client-a/gen_1/pic.png", image.StorageKey)
	require.Equal(t, "s3://ord-session-a/client-a/gen_1/thumbnail.jpg", image.ThumbnailStorageKey)
	event.EventType = "photo.prepare"
	event.Data["extension"] = ".jpg"
	require.ErrorContains(t, handleCameraPhotoEvent(owner, event), "manifest changed")
	other := owner
	other.OwnerID = "station-b"
	require.NoError(t, db.Create(&models.MQTTPrincipal{ID: "client-b", TenantID: owner.TenantID, OwnerID: other.OwnerID, OwnerType: other.OwnerType, Username: "camera-b", Enabled: true}).Error)
	require.ErrorContains(t, handleCameraPhotoEvent(other, event), "owner mismatch")
	require.NoError(t, db.Delete(&image).Error)
	event.EventType = "photo.original_uploaded"
	require.ErrorContains(t, handleCameraPhotoEvent(owner, event), "deleted")
	require.NoError(t, deleteImageObjects(context.Background(), store, image))
	require.NoError(t, db.Unscoped().Delete(&image).Error)
	require.ErrorContains(t, handleCameraPhotoEvent(owner, event), "deleted")
}
