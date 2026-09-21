package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type cameraPhotoStorage interface {
	EnsureOrderBucket(context.Context, string) error
	VerifyPhotoObject(context.Context, string, int64) error
}

var cameraOrderPattern = regexp.MustCompile(`^ord-[a-z0-9][a-z0-9-]{0,57}[a-z0-9]$`)
var cameraPhotoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

const cameraPhotoTimeout = 30 * time.Second
const cameraOriginalMaxBytes = 256 << 20
const cameraThumbnailMaxBytes = 4 << 20
const cameraMaxSelectedPhotos = 128

func cameraPhotoImageID(orderID, photoID string) string {
	sum := sha256.Sum256([]byte(orderID + "/" + photoID))
	return "camera-" + hex.EncodeToString(sum[:])
}

// The normal device record ACK is emitted only after this handler commits.
// Retransmissions verify the immutable manifest and repeat the same side effects.
func handleCameraPhotoEvent(owner resourcescope.DeviceOwner, event stationStatusPayload) error {
	if owner.OwnerType != models.MQTTPrincipalOwnerStation {
		return errors.New("camera uploads require a station")
	}
	store, ok := photoDeliveryStorage.(cameraPhotoStorage)
	if !ok {
		return errors.New("camera S3 storage is not configured")
	}
	_, details := normalizeDeviceRuntimePayload(event)
	orderID, photoID := detailString(details, "order_id"), detailString(details, "photo_id")
	if !cameraOrderPattern.MatchString(orderID) || !cameraPhotoPattern.MatchString(photoID) {
		return errors.New("invalid camera order or photo identity")
	}
	var principal models.MQTTPrincipal
	if err := database.DB.Where("owner_type = ? AND owner_id = ? AND tenant_id = ? AND enabled = ?", models.MQTTPrincipalOwnerStation, owner.OwnerID, owner.TenantID, true).First(&principal).Error; err != nil {
		return err
	}
	session := models.CameraUploadSession{OrderID: orderID, TenantID: owner.TenantID, StationID: owner.OwnerID, ClientID: principal.ID}
	if err := database.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&session).Error; err != nil {
		return err
	}
	if err := database.DB.First(&session, "order_id = ?", orderID).Error; err != nil {
		return err
	}
	if session.TenantID != owner.TenantID || session.StationID != owner.OwnerID || session.ClientID != principal.ID {
		return errors.New("camera order owner mismatch")
	}
	id := cameraPhotoImageID(orderID, photoID)
	blocked, err := photoDeliveryCollectionBlocked(database.DB, owner.TenantID, orderID)
	if err != nil {
		return err
	}
	if blocked {
		return errors.New("camera photo collection is deleted or pending deletion")
	}
	ctx, cancel := context.WithTimeout(context.Background(), cameraPhotoTimeout)
	defer cancel()
	if event.EventType == "photo.prepare" {
		extension := detailString(details, "extension")
		switch extension {
		case ".jpg", ".jpeg", ".png", ".webp", ".bmp":
		default:
			return errors.New("unsupported camera photo extension")
		}
		prefix := "s3://" + orderID + "/" + principal.ID + "/" + photoID + "/"
		expected := models.CameraPhoto{ID: id, OrderID: orderID, PhotoID: photoID, OriginalKey: prefix + "pic" + extension, ThumbnailKey: prefix + "thumbnail.jpg"}
		if err := database.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&expected).Error; err != nil {
			return err
		}
		var manifest models.CameraPhoto
		if err := database.DB.First(&manifest, "id = ?", id).Error; err != nil {
			return err
		}
		if manifest.OriginalKey != expected.OriginalKey || manifest.ThumbnailKey != expected.ThumbnailKey {
			return errors.New("camera photo manifest changed")
		}
		if manifest.Deleted {
			return errors.New("camera photo has been deleted")
		}
		return store.EnsureOrderBucket(ctx, orderID)
	}
	var manifest models.CameraPhoto
	if err := database.DB.First(&manifest, "id = ? AND order_id = ?", id, orderID).Error; err != nil {
		return err
	}
	thumbnail := event.EventType == "photo.thumbnail_uploaded"
	if !thumbnail && event.EventType != "photo.original_uploaded" {
		return errors.New("unsupported camera photo event")
	}
	key, limit := manifest.OriginalKey, int64(cameraOriginalMaxBytes)
	if thumbnail {
		key, limit = manifest.ThumbnailKey, cameraThumbnailMaxBytes
	}
	if err := store.VerifyPhotoObject(ctx, key, limit); err != nil {
		return err
	}
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var current models.CameraPhoto
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "id = ?", id).Error; err != nil {
			return err
		}
		if current.Deleted {
			return errors.New("camera photo has been deleted")
		}
		// Soft-deleted photos are never resurrected by delayed device messages.
		var image models.Image
		err := tx.Unscoped().First(&image, "id = ?", id).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err == nil && image.DeletedAt.Valid {
			return errors.New("camera photo has been deleted")
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if !thumbnail {
				return errors.New("camera thumbnail must be registered before original")
			}
			title := photoID
			image = models.Image{ID: id, Title: &title, UserID: owner.OwnerID, TenantID: owner.TenantID, ThumbnailStorageKey: key, ThumbnailURL: key, Format: strings.TrimPrefix(detailString(details, "extension"), ".")}
			return tx.Create(&image).Error
		}
		if image.TenantID != owner.TenantID {
			return errors.New("camera image owner mismatch")
		}
		if thumbnail {
			return tx.Model(&models.Image{}).Where("id = ?", id).Updates(map[string]any{
				"thumbnail_storage_key": key, "thumbnail_url": key,
			}).Error
		}
		if image.ThumbnailStorageKey == "" {
			return errors.New("camera thumbnail must be registered before original")
		}
		return tx.Model(&models.Image{}).Where("id = ?", id).Updates(map[string]any{"storage_key": key, "url": key}).Error
	})
}

// Camera manifests retain the deletion latch even after a hard Image deletion.
// Object deletion is idempotent for S3, so a partial failure remains retryable.
func deleteImageObjects(ctx context.Context, store storage.Storage, image models.Image) error {
	if store == nil {
		return errors.New("photo storage unavailable")
	}
	if strings.HasPrefix(image.ID, "camera-") {
		tombstone := models.CameraPhoto{ID: image.ID, Deleted: true}
		if err := database.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&tombstone).Error; err != nil {
			return err
		}
		if err := database.DB.Model(&models.CameraPhoto{}).Where("id = ?", image.ID).Update("deleted", true).Error; err != nil {
			return err
		}
	}
	if image.StorageKey != "" {
		if err := store.Delete(ctx, image.StorageKey); err != nil {
			return err
		}
	}
	if image.ThumbnailStorageKey != "" && image.ThumbnailStorageKey != image.StorageKey {
		return store.Delete(ctx, image.ThumbnailStorageKey)
	}
	return nil
}

func attachCameraOrderPhotos(tx *gorm.DB, owner resourcescope.DeviceOwner, orderID string, details map[string]interface{}) error {
	raw, exists := details["photo_ids"]
	if !exists {
		return nil
	} // Existing clients do not send an upload manifest.
	ids, ok := raw.([]interface{})
	if !ok || len(ids) == 0 || len(ids) > cameraMaxSelectedPhotos {
		return errors.New("invalid selected camera photos")
	}
	if count := detailUint64(details, "photo_count"); count != uint64(len(ids)) {
		return errors.New("camera photo selection count mismatch")
	}
	var principal models.MQTTPrincipal
	if err := tx.Where("tenant_id=? AND owner_type=? AND owner_id=? AND enabled=?", owner.TenantID, owner.OwnerType, owner.OwnerID, true).First(&principal).Error; err != nil {
		return err
	}
	session := models.CameraUploadSession{OrderID: orderID, TenantID: owner.TenantID, StationID: owner.OwnerID, ClientID: principal.ID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&session).Error; err != nil {
		return err
	}
	if err := tx.First(&session, "order_id=?", orderID).Error; err != nil {
		return err
	}
	if session.TenantID != owner.TenantID || session.StationID != owner.OwnerID || session.ClientID != principal.ID {
		return errors.New("camera checkout owner mismatch")
	}
	for index, value := range ids {
		photoID, ok := value.(string)
		if !ok || !cameraPhotoPattern.MatchString(photoID) {
			return errors.New("invalid selected camera photo ID")
		}
		id := cameraPhotoImageID(orderID, photoID)
		// The paid selection is independent of upload timing. URLs remain empty
		// until Trident's verified thumbnail and original facts arrive.
		image := models.Image{ID: id, Title: &photoID, UserID: owner.OwnerID, TenantID: owner.TenantID}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&image).Error; err != nil {
			return err
		}
		if err := tx.Unscoped().First(&image, "id=?", id).Error; err != nil {
			return err
		}
		if image.TenantID != owner.TenantID || image.DeletedAt.Valid {
			return errors.New("selected camera photo is deleted or belongs to another tenant")
		}
		item := models.PrintOrderItem{ID: fmt.Sprintf("%03d-%s", index, id), PrintOrderID: orderID, ImageID: id, Quantity: 1}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&item).Error; err != nil {
			return err
		}
	}
	return nil
}

func validateCameraOrderReplay(tx *gorm.DB, order models.PrintOrder, details map[string]interface{}) error {
	raw, exists := details["photo_ids"]
	if !exists {
		return nil
	}
	ids, ok := raw.([]interface{})
	if !ok || len(ids) == 0 || len(ids) > cameraMaxSelectedPhotos || detailFloat(details, "amount") != order.TotalAmount || detailUint64(details, "photo_count") != uint64(len(ids)) {
		return errors.New("camera checkout changed")
	}
	var items []models.PrintOrderItem
	if err := tx.Where("print_order_id = ?", order.ID).Find(&items).Error; err != nil {
		return err
	}
	if len(items) != len(ids) {
		return errors.New("camera checkout selection changed")
	}
	expected := make(map[string]string, len(ids))
	for index, value := range ids {
		photoID, ok := value.(string)
		if !ok {
			return errors.New("invalid camera photo ID")
		}
		id := cameraPhotoImageID(order.ID, photoID)
		expected[fmt.Sprintf("%03d-%s", index, id)] = id
	}
	for _, item := range items {
		if expected[item.ID] != item.ImageID {
			return errors.New("camera checkout selection changed")
		}
	}
	return nil
}
