package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/image"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/besscroft/picimpact/backend/internal/services/storagekeys"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ImageHandler struct {
	storage   storage.Storage
	processor *image.Processor
}

type imageUploadSessionInput struct {
	StationID   string `json:"station_id"`
	Filename    string `json:"filename" binding:"required"`
	ContentType string `json:"content_type"`
}

type imageUploadCompleteInput struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

type imageUploadedObjectInput struct {
	StorageKey  string  `json:"storage_key" binding:"required"`
	StationID   string  `json:"station_id"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

const mediaRoutePrefix = "/api/media"

func NewImageHandler(storage storage.Storage, processor *image.Processor) *ImageHandler {
	return &ImageHandler{
		storage:   storage,
		processor: processor,
	}
}

func mediaURLForKey(key string) string {
	return mediaRoutePrefix + "/" + strings.TrimLeft(key, "/")
}

func normalizeUploadFilename(filename string) string {
	base := strings.TrimSpace(filepath.Base(filename))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return "image.jpg"
	}
	return strings.ReplaceAll(base, "\\", "_")
}

func originalStorageKey(tenantID, userID, imageID, filename string) (string, error) {
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		return "", err
	}
	return storagekeys.OriginalPhoto(scope.RegionID, scope.GroupID, userID, imageID, normalizeUploadFilename(filename), time.Now())
}

func stationStorageKey(tenantID, stationID, imageID, filename string) (string, error) {
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		return "", err
	}
	return storagekeys.StationOriginalPhoto(scope.RegionID, scope.GroupID, stationID, imageID, normalizeUploadFilename(filename), time.Now())
}

func normalizeExistingStorageObject(value string) (bucket string, key string, err error) {
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "s3://") {
		withoutScheme := strings.TrimPrefix(trimmed, "s3://")
		slash := strings.Index(withoutScheme, "/")
		if slash <= 0 || slash == len(withoutScheme)-1 {
			return "", "", fmt.Errorf("storage_key must include bucket and key")
		}
		bucket = strings.TrimSpace(withoutScheme[:slash])
		key = withoutScheme[slash+1:]
	} else {
		bucket = storageAssetBucket()
		key = trimmed
	}

	key = strings.TrimLeft(strings.ReplaceAll(key, "\\", "/"), "/")
	cleaned := path.Clean(key)
	if cleaned == "." || cleaned == "/" || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") || strings.Contains(cleaned, "..") {
		return "", "", fmt.Errorf("invalid storage key")
	}
	if bucket == "" {
		bucket = storageAssetBucket()
	}
	return bucket, cleaned, nil
}

func hasTenantWideMediaAccess(role string) bool {
	switch role {
	case "admin", "super_admin":
		return true
	default:
		return false
	}
}

func canReadTenantGallery(role string) bool {
	switch role {
	case "user", "admin", "super_admin":
		return true
	default:
		return false
	}
}

func isValidImageVisibilityScope(value string) bool {
	switch strings.TrimSpace(value) {
	case "", models.ImageVisibilityPrivate, models.ImageVisibilityTenantReadonly, models.ImageVisibilityPlatformReadonly:
		return true
	default:
		return false
	}
}

func normalizeImageVisibilityScope(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return models.ImageVisibilityPrivate
	}
	return trimmed
}

func isValidAlbumVisibilityScope(value string) bool {
	switch strings.TrimSpace(value) {
	case "", models.AlbumVisibilityPrivate, models.AlbumVisibilityTenantReadonly, models.AlbumVisibilityPlatformReadonly:
		return true
	default:
		return false
	}
}

func normalizeAlbumVisibilityScope(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return models.AlbumVisibilityPrivate
	}
	return trimmed
}

func canWriteTenantGallery(role string) bool {
	switch role {
	case "admin", "super_admin":
		return true
	default:
		return false
	}
}

func requireTenantGalleryReadAccess(c *gin.Context) bool {
	if canReadTenantGallery(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func requireTenantGalleryWriteAccess(c *gin.Context) bool {
	if canWriteTenantGallery(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func canManageUploadSessions(role string) bool {
	switch role {
	case "admin", "super_admin", "network_node":
		return true
	default:
		return false
	}
}

func requireUploadSessionManager(c *gin.Context) bool {
	if canManageUploadSessions(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func (h *ImageHandler) resolveUploadSessionOwner(c *gin.Context, input imageUploadSessionInput, imageID string) (models.StorageAsset, error) {
	tenantID := GetTenantID(c)
	actorID := c.GetString("user_id")
	contentType := strings.TrimSpace(input.ContentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	asset := models.StorageAsset{
		TenantID:        tenantID,
		AssetType:       models.StorageAssetTypePhoto,
		ContentType:     contentType,
		Status:          models.StorageAssetStatusPending,
		Visibility:      models.StorageAssetVisibilityPrivate,
		CreatedByUserID: actorID,
	}

	if stationID := strings.TrimSpace(input.StationID); stationID != "" {
		var station models.Station
		if err := database.DB.Where("id = ? AND tenant_id = ?", stationID, tenantID).First(&station).Error; err != nil {
			return models.StorageAsset{}, err
		}
		key, err := stationStorageKey(tenantID, station.ID, imageID, input.Filename)
		if err != nil {
			return models.StorageAsset{}, err
		}
		asset.OwnerType = models.StorageAssetOwnerStation
		asset.OwnerID = station.ID
		asset.StorageKey = key
		return asset, nil
	}

	key, err := originalStorageKey(tenantID, actorID, imageID, input.Filename)
	if err != nil {
		return models.StorageAsset{}, err
	}
	asset.OwnerType = models.StorageAssetOwnerUser
	asset.OwnerID = actorID
	asset.StorageKey = key
	return asset, nil
}

func (h *ImageHandler) StartUploadSession(c *gin.Context) {
	if !requireUploadSessionManager(c) {
		return
	}

	var input imageUploadSessionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	imageID := models.NewID()
	asset, err := h.resolveUploadSessionOwner(c, input, imageID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Station not found"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	uploadURL, err := h.storage.GeneratePresignedPutURL(c.Request.Context(), asset.StorageKey, asset.ContentType)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create upload session"})
		return
	}

	if err := database.DB.Create(&asset).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to persist upload session"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"asset_id":     asset.ID,
		"image_id":     imageID,
		"storage_key":  asset.StorageKey,
		"upload_url":   uploadURL,
		"content_type": asset.ContentType,
	})
}

func (h *ImageHandler) CompleteUploadSession(c *gin.Context) {
	if !requireUploadSessionManager(c) {
		return
	}

	var asset models.StorageAsset
	if err := database.DB.Where("id = ? AND tenant_id = ? AND asset_type = ?", c.Param("id"), GetTenantID(c), models.StorageAssetTypePhoto).First(&asset).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Upload session not found"})
		return
	}

	if asset.Status == models.StorageAssetStatusReady && strings.TrimSpace(asset.SourceResourceID) != "" {
		var existing models.Image
		if err := database.DB.First(&existing, "id = ?", asset.SourceResourceID).Error; err == nil {
			h.hydrateImageAccessURLs(c, &existing)
			c.JSON(http.StatusOK, gin.H{"image": existing, "asset_id": asset.ID})
			return
		}
	}

	var input imageUploadCompleteInput
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	reader, err := h.storage.Get(c.Request.Context(), asset.StorageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Uploaded object not found"})
		return
	}
	defer reader.Close()

	raw, err := io.ReadAll(reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read uploaded object"})
		return
	}

	processed, meta, err := h.processor.Process(bytes.NewReader(raw))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Uploaded object is not a supported image"})
		return
	}

	exifData, _ := json.Marshal(meta.EXIF)
	title := input.Title
	if title == nil {
		defaultTitle := filepath.Base(asset.StorageKey)
		title = &defaultTitle
	}
	imageModel := models.Image{
		ID:          models.NewID(),
		Title:       title,
		Description: input.Description,
		URL:         mediaURLForKey(asset.StorageKey),
		StorageKey:  asset.StorageKey,
		Placeholder: meta.Placeholder,
		Width:       meta.Width,
		Height:      meta.Height,
		Format:      meta.Format,
		Size:        int64(len(processed)),
		EXIF:        exifData,
		Latitude:    meta.Latitude,
		Longitude:   meta.Longitude,
		UserID:      asset.CreatedByUserID,
		TenantID:    asset.TenantID,
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&imageModel).Error; err != nil {
			return err
		}
		return tx.Model(&asset).Updates(map[string]interface{}{
			"status":               models.StorageAssetStatusReady,
			"size_bytes":           len(processed),
			"content_type":         http.DetectContentType(processed),
			"source_resource_type": "image",
			"source_resource_id":   imageModel.ID,
		}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to finalize upload"})
		return
	}

	h.hydrateImageAccessURLs(c, &imageModel)
	defaultRealtimeHub.broadcastToTenant(imageModel.TenantID, gin.H{
		"type":       "photo_uploaded",
		"image_id":   imageModel.ID,
		"asset_id":   asset.ID,
		"station_id": asset.OwnerID,
		"timestamp":  time.Now().Unix(),
	})

	c.JSON(http.StatusCreated, gin.H{"image": imageModel, "asset_id": asset.ID})
}

func (h *ImageHandler) RegisterUploadedObject(c *gin.Context) {
	if !requireUploadSessionManager(c) {
		return
	}

	var input imageUploadedObjectInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	bucket, storageKey, err := normalizeExistingStorageObject(input.StorageKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID := GetTenantID(c)
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid region/group scope"})
		return
	}
	groupPrefix, err := storagekeys.GroupPrefix(scope.RegionID, scope.GroupID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid region/group scope"})
		return
	}
	if !strings.HasPrefix(storageKey, groupPrefix) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Storage object is outside current tenant"})
		return
	}

	var existing models.Image
	if err := database.DB.Where("tenant_id = ? AND storage_key = ?", tenantID, storageKey).First(&existing).Error; err == nil {
		h.hydrateImageAccessURLs(c, &existing)
		c.JSON(http.StatusOK, gin.H{"image": existing})
		return
	} else if err != gorm.ErrRecordNotFound {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check existing image"})
		return
	}

	ownerType := models.StorageAssetOwnerUser
	ownerID := c.GetString("user_id")
	stationID := strings.TrimSpace(input.StationID)
	if parsed, ok := storagekeys.ParseDevicePath(storageKey); ok && len(parsed.Rest) > 0 && parsed.Rest[0] == "photos" {
		var station models.Station
		if err := database.DB.Select("id").Where("tenant_id = ? AND id = ?", tenantID, parsed.DeviceName).First(&station).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Station not found for storage device path"})
			return
		}
		stationID = station.ID
	}
	if stationID != "" {
		var station models.Station
		if err := database.DB.Where("id = ? AND tenant_id = ?", stationID, tenantID).First(&station).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Station not found"})
			return
		}
		ownerType = models.StorageAssetOwnerStation
		ownerID = station.ID
	}

	reader, err := h.storage.Get(c.Request.Context(), storageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Uploaded object not found"})
		return
	}
	defer reader.Close()

	raw, err := io.ReadAll(reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read uploaded object"})
		return
	}
	if len(raw) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Uploaded object is empty"})
		return
	}

	processed, meta, err := h.processor.Process(bytes.NewReader(raw))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Uploaded object is not a supported image"})
		return
	}

	exifData, _ := json.Marshal(meta.EXIF)
	title := input.Title
	if title == nil {
		defaultTitle := filepath.Base(storageKey)
		title = &defaultTitle
	}
	imageModel := models.Image{
		ID:          models.NewID(),
		Title:       title,
		Description: input.Description,
		URL:         mediaURLForKey(storageKey),
		StorageKey:  storageKey,
		Placeholder: meta.Placeholder,
		Width:       meta.Width,
		Height:      meta.Height,
		Format:      meta.Format,
		Size:        int64(len(processed)),
		EXIF:        exifData,
		Latitude:    meta.Latitude,
		Longitude:   meta.Longitude,
		UserID:      c.GetString("user_id"),
		TenantID:    tenantID,
	}

	asset := models.StorageAsset{
		TenantID:           tenantID,
		OwnerType:          ownerType,
		OwnerID:            ownerID,
		AssetType:          models.StorageAssetTypePhoto,
		Bucket:             bucket,
		StorageKey:         storageKey,
		ContentType:        http.DetectContentType(processed),
		SizeBytes:          int64(len(processed)),
		Status:             models.StorageAssetStatusReady,
		Visibility:         models.StorageAssetVisibilityPrivate,
		SourceResourceType: "image",
		SourceResourceID:   imageModel.ID,
		CreatedByUserID:    c.GetString("user_id"),
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&imageModel).Error; err != nil {
			return err
		}
		return upsertStorageAsset(tx, asset)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to register uploaded object"})
		return
	}

	h.hydrateImageAccessURLs(c, &imageModel)
	defaultRealtimeHub.broadcastToTenant(imageModel.TenantID, gin.H{
		"type":       "photo_uploaded",
		"image_id":   imageModel.ID,
		"station_id": stationID,
		"timestamp":  time.Now().Unix(),
	})

	c.JSON(http.StatusCreated, gin.H{"image": imageModel})
}

func sharedTenantAlbumImageIDsQuery(c *gin.Context) *gorm.DB {
	return database.DB.Table("album_images").
		Select("DISTINCT album_images.image_id").
		Joins("JOIN albums ON albums.id = album_images.album_id").
		Where("albums.tenant_id = ? AND albums.user_id IS NULL", GetTenantID(c))
}

func accessibleAlbumImageIDsQuery(c *gin.Context, albumID string) *gorm.DB {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	switch {
	case hasTenantWideMediaAccess(userRole):
		return database.DB.Table("album_images").
			Select("album_images.image_id").
			Joins("JOIN albums ON albums.id = album_images.album_id").
			Where("albums.id = ? AND albums.tenant_id = ?", albumID, tenantID)
	default:
		if !canReadTenantGallery(userRole) {
			return database.DB.Table("album_images").
				Select("album_images.image_id").
				Where("1 = 0")
		}
		return database.DB.Table("album_images").
			Select("album_images.image_id").
			Joins("JOIN albums ON albums.id = album_images.album_id").
			Where(
				"albums.id = ? AND albums.tenant_id = ? AND (albums.user_id = ? OR albums.user_id IS NULL OR albums.visibility_scope IN ?)",
				albumID,
				tenantID,
				userID,
				[]string{models.AlbumVisibilityTenantReadonly, models.AlbumVisibilityPlatformReadonly},
			)
	}
}

func buildReadableImageAccessQuery(c *gin.Context) *gorm.DB {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	query := database.DB.Model(&models.Image{})
	switch {
	case userRole == "super_admin" && strings.TrimSpace(c.Query("scope")) == "platform":
		return query.Where("visibility_scope = ?", models.ImageVisibilityPlatformReadonly)
	case hasTenantWideMediaAccess(userRole):
		return query.Where("tenant_id = ?", tenantID)
	default:
		if !canReadTenantGallery(userRole) {
			return query.Where("1 = 0")
		}
		return query.
			Where("tenant_id = ?", tenantID).
			Where(
				"(user_id = ? OR visibility_scope IN ? OR id IN (?))",
				userID,
				[]string{models.ImageVisibilityTenantReadonly, models.ImageVisibilityPlatformReadonly},
				sharedTenantAlbumImageIDsQuery(c),
			)
	}
}

func buildOperationalImageAccessQuery(c *gin.Context) *gorm.DB {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	query := TenantDB(c)
	switch {
	case hasTenantWideMediaAccess(userRole):
		return query.Where("tenant_id = ?", tenantID)
	default:
		if !canWriteTenantGallery(userRole) {
			return query.Where("1 = 0")
		}
		return query.Where("user_id = ?", userID)
	}
}

func buildAlbumReadQuery(c *gin.Context) *gorm.DB {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	query := database.DB.Model(&models.Album{})
	switch {
	case userRole == "super_admin" && strings.TrimSpace(c.Query("scope")) == "platform":
		return query.Where("visibility_scope = ?", models.AlbumVisibilityPlatformReadonly).Preload("User")
	case hasTenantWideMediaAccess(userRole):
		return query.Where("tenant_id = ?", tenantID).Preload("User")
	default:
		if !canReadTenantGallery(userRole) {
			return query.Where("1 = 0")
		}
		return query.Where(
			"tenant_id = ? AND (user_id = ? OR user_id IS NULL OR visibility_scope IN ?)",
			tenantID,
			userID,
			[]string{models.AlbumVisibilityTenantReadonly, models.AlbumVisibilityPlatformReadonly},
		)
	}
}

func buildOperationalAlbumQuery(c *gin.Context) *gorm.DB {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	query := TenantDB(c)
	switch {
	case hasTenantWideMediaAccess(userRole):
		return query.Where("tenant_id = ?", tenantID)
	default:
		if !canWriteTenantGallery(userRole) {
			return query.Where("1 = 0")
		}
		return query.Where("user_id = ?", userID)
	}
}

func albumImagePreloadScope(c *gin.Context) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB { return db }
}

func (h *ImageHandler) authorizeMediaByStorageKey(c *gin.Context, key string) (*models.Image, error) {
	if !canReadTenantGallery(c.GetString("user_role")) {
		return nil, gorm.ErrRecordNotFound
	}
	var img models.Image
	err := buildReadableImageAccessQuery(c).
		Where("storage_key = ?", key).
		First(&img).Error
	if err != nil {
		return nil, err
	}
	return &img, nil
}

func (h *ImageHandler) hydrateImageAccessURLs(c *gin.Context, images ...*models.Image) {
	for _, img := range images {
		if img == nil {
			continue
		}
		if img.StorageKey != "" {
			if signedURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), img.StorageKey); err == nil && strings.TrimSpace(signedURL) != "" {
				img.URL = signedURL
			} else {
				img.URL = mediaURLForKey(img.StorageKey)
			}
			img.ThumbnailURL = img.URL
		}
		if img.ThumbnailURL == "" {
			img.ThumbnailURL = img.URL
		}
		img.OriginalReady = img.StorageKey != "" || (img.ThumbnailStorageKey == "" && img.URL != "")
		if img.ThumbnailStorageKey != "" {
			thumbnailURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), img.ThumbnailStorageKey)
			if err != nil {
				img.ThumbnailURL = ""
			} else {
				img.ThumbnailURL = thumbnailURL
			}
			if img.StorageKey == "" {
				img.URL = img.ThumbnailURL
			}
		}
	}
}

func (h *ImageHandler) GetImageViewURL(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	imageID := strings.TrimSpace(c.Param("id"))
	if imageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image id is required"})
		return
	}

	var img models.Image
	if err := buildReadableImageAccessQuery(c).First(&img, "id = ?", imageID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}
	if strings.TrimSpace(img.StorageKey) == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image storage object not found"})
		return
	}

	viewURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), img.StorageKey)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create image view URL"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"url":         viewURL,
		"storage_key": img.StorageKey,
		"expires_in":  storage.ExpiresInSeconds(storage.PresignedGetTTL()),
	})
}

func (h *ImageHandler) persistOriginalImage(c *gin.Context, imageID, userID, tenantID, filename string, originalData []byte, meta *image.Metadata) (models.Image, error) {
	storageKey, err := originalStorageKey(tenantID, userID, imageID, filename)
	if err != nil {
		return models.Image{}, err
	}
	contentType := http.DetectContentType(originalData)
	imageURL, err := h.storage.Upload(c.Request.Context(), storageKey, bytes.NewReader(originalData), int64(len(originalData)), contentType)
	if err != nil {
		return models.Image{}, err
	}
	if imageURL == "" {
		imageURL, _ = h.storage.GetURL(c.Request.Context(), storageKey)
	}

	exifData, _ := json.Marshal(meta.EXIF)
	title := normalizeUploadFilename(filename)
	imgModel := models.Image{
		ID:          imageID,
		UserID:      userID,
		TenantID:    tenantID,
		Title:       &title,
		URL:         imageURL,
		StorageKey:  storageKey,
		Width:       meta.Width,
		Height:      meta.Height,
		Format:      meta.Format,
		Size:        int64(len(originalData)),
		EXIF:        exifData,
		Placeholder: meta.Placeholder,
		Latitude:    meta.Latitude,
		Longitude:   meta.Longitude,
	}
	h.hydrateImageAccessURLs(c, &imgModel)
	return imgModel, nil
}

// ServeMedia returns locally stored media only after image-level authorization.
func (h *ImageHandler) ServeMedia(c *gin.Context) {
	key := strings.TrimPrefix(c.Param("key"), "/")
	if key == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Media key is required"})
		return
	}

	if _, err := h.authorizeMediaByStorageKey(c, key); err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "Media not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to authorize media access"})
		return
	}

	reader, err := h.storage.Get(c.Request.Context(), key)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Media not found"})
		return
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read media"})
		return
	}

	c.Header("Cache-Control", "private, no-store")
	c.Data(http.StatusOK, http.DetectContentType(data), data)
}

// UploadImage handles image upload
func (h *ImageHandler) UploadImage(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	userID, _ := c.Get("user_id")
	userIDStr := userID.(string)

	file, err := c.FormFile("image")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No image uploaded"})
		return
	}

	src, err := file.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to open image"})
		return
	}
	defer src.Close()

	// Process image
	originalData, meta, err := h.processor.Process(src)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to process image: %v", err)})
		return
	}

	tenantID := GetTenantID(c)
	imageID := models.NewID()
	imgModel, err := h.persistOriginalImage(c, imageID, userIDStr, tenantID, file.Filename, originalData, meta)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save uploaded image"})
		return
	}

	// Use a transaction for DB operations
	err = TenantDB(c).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&imgModel).Error; err != nil {
			return err
		}
		if err := upsertStorageAsset(tx, models.StorageAsset{
			TenantID:           tenantID,
			OwnerType:          models.StorageAssetOwnerUser,
			OwnerID:            userIDStr,
			AssetType:          models.StorageAssetTypePhoto,
			Bucket:             storageAssetBucket(),
			StorageKey:         imgModel.StorageKey,
			ContentType:        http.DetectContentType(originalData),
			SizeBytes:          int64(len(originalData)),
			Status:             models.StorageAssetStatusReady,
			Visibility:         models.StorageAssetVisibilityPrivate,
			SourceResourceType: "image",
			SourceResourceID:   imgModel.ID,
			CreatedByUserID:    userIDStr,
		}); err != nil {
			return err
		}

		// 8. Associate Smart Tags
		if len(meta.Tags) > 0 {
			h.ensureSmartTags(tx, &imgModel, meta.Tags, userIDStr)
		}
		return nil
	})

	if err != nil {
		_ = h.storage.Delete(c.Request.Context(), imgModel.StorageKey)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save image metadata and tags"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"image": imgModel})
}

func (h *ImageHandler) ensureSmartTags(db *gorm.DB, img *models.Image, tagNames []string, userID string) {
	for _, name := range tagNames {
		var tag models.Tag
		// Find or create tag within the same tenant context as the image
		err := db.Where("name = ? AND user_id = ? AND tenant_id = ?", name, userID, img.TenantID).First(&tag).Error
		if err != nil {
			tag = models.Tag{
				ID:       models.NewID(),
				Name:     name,
				UserID:   userID,
				TenantID: img.TenantID,
			}
			db.Create(&tag)
		}
		// Link tag to image
		db.Model(img).Association("Tags").Append(&tag)
	}
}

// ListImages returns a list of images
func (h *ImageHandler) ListImages(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	albumID := c.Query("album_id")
	queryParam := c.Query("q")
	tagParam := c.Query("tag")
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	minSize := c.Query("min_size")
	maxSize := c.Query("max_size")
	format := c.Query("format")

	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	query := buildReadableImageAccessQuery(c).Preload("Tags")
	switch {
	case hasTenantWideMediaAccess(userRole):
		query = query.Where("tenant_id = ?", tenantID).Preload("User")
	default:
		if albumID != "" {
			query = query.Where("tenant_id = ?", tenantID).Where("id IN (?)", accessibleAlbumImageIDsQuery(c, albumID))
		}
	}

	if albumID != "" {
		// Use subquery to avoid join issues
		query = query.Where("id IN (SELECT image_id FROM album_images WHERE album_id = ?)", albumID)
	}

	if tagParam != "" {
		// Use subquery for specific tag filtering
		query = query.Where("id IN (SELECT image_id FROM image_tags it JOIN tags t ON t.id = it.tag_id WHERE t.name = ?)", tagParam)
	}

	if queryParam != "" {
		// General search: search in title, location, format OR in associated tags
		search := "%" + queryParam + "%"
		query = query.Where("title LIKE ? OR location LIKE ? OR format LIKE ? OR id IN (SELECT it.image_id FROM image_tags it JOIN tags t ON t.id = it.tag_id WHERE t.name LIKE ?)", search, search, search, search)
	}

	if startDate != "" {
		query = query.Where("created_at >= ?", startDate)
	}
	if endDate != "" {
		// If it's just a date (YYYY-MM-DD), append end of day time
		if len(endDate) == 10 {
			endDate = endDate + " 23:59:59"
		}
		query = query.Where("created_at <= ?", endDate)
	}
	if minSize != "" {
		query = query.Where("size >= ?", minSize)
	}
	if maxSize != "" {
		query = query.Where("size <= ?", maxSize)
	}
	if format != "" {
		query = query.Where("format = ?", format)
	}

	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Model(&models.Image{}).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count images"})
		return
	}
	var images []models.Image
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch images"})
		return
	}
	for i := range images {
		h.hydrateImageAccessURLs(c, &images[i])
	}

	c.JSON(http.StatusOK, gin.H{"images": images, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// GetImage returns a single image by ID
func (h *ImageHandler) GetImage(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	imageID := c.Param("id")

	var image models.Image
	db := buildReadableImageAccessQuery(c).Where("id = ?", imageID).Preload("Tags")

	if err := db.First(&image).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}
	h.hydrateImageAccessURLs(c, &image)

	c.JSON(http.StatusOK, gin.H{"image": image})
}

// UpdateImage updates an image's metadata
func (h *ImageHandler) UpdateImage(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	imageID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	var input struct {
		Title           string `json:"title"`
		Description     string `json:"description"`
		VisibilityScope string `json:"visibility_scope"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !isValidImageVisibilityScope(input.VisibilityScope) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid visibility_scope"})
		return
	}
	if strings.TrimSpace(input.VisibilityScope) == models.ImageVisibilityPlatformReadonly && userRole != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only system administrators can set platform_readonly visibility"})
		return
	}

	query := TenantDB(c).Model(&models.Image{}).Where("id = ?", imageID)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}

	updates := map[string]any{
		"title":       input.Title,
		"description": input.Description,
	}
	if strings.TrimSpace(input.VisibilityScope) != "" {
		updates["visibility_scope"] = normalizeImageVisibilityScope(input.VisibilityScope)
	}

	result := query.Updates(updates)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update image"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image updated successfully"})
}

// DeleteImage deletes an image
func (h *ImageHandler) DeleteImage(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	imageID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)
	hardDelete := c.Query("hard") == "true"

	var img models.Image
	query := TenantDB(c).Unscoped().Where("id = ?", imageID)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&img).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	if hardDelete {
		// 1. Delete from storage
		if err := deleteImageObjects(c.Request.Context(), h.storage, img); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to delete image objects"})
			return
		}

		// 2. Permanent delete from database
		if err := database.DB.Unscoped().Delete(&img).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to permanently delete image"})
			return
		}
	} else {
		// Soft delete from database
		if err := database.DB.Delete(&img).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to soft delete image"})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image deleted successfully", "hard": hardDelete})
}

// CreateTag creates a new tag
func (h *ImageHandler) CreateTag(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	userID := c.GetString("user_id")
	tenantID := GetTenantID(c)

	var input struct {
		Name  string  `json:"name" binding:"required"`
		Color *string `json:"color"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Tag name is required"})
		return
	}

	var tag models.Tag
	if err := TenantDB(c).Where("name = ? AND user_id = ? AND tenant_id = ?", name, userID, tenantID).First(&tag).Error; err == nil {
		c.JSON(http.StatusOK, gin.H{"tag": tag})
		return
	}

	tag = models.Tag{
		Name:     name,
		UserID:   userID,
		TenantID: tenantID,
		Color:    input.Color,
	}
	if err := TenantDB(c).Create(&tag).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create tag"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"tag": tag})
}

// ListTags returns all tags
func (h *ImageHandler) ListTags(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	userID, _ := c.Get("user_id")
	page, pageSize := boundedPageQuery(c, 20, 100)
	query := TenantDB(c).Model(&models.Tag{}).Where("user_id = ?", userID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count tags"})
		return
	}
	var tags []models.Tag
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&tags).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch tags"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"tags": tags, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// CreateAlbum creates a new album
func (h *ImageHandler) CreateAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	var input struct {
		Name            string `json:"name" binding:"required"`
		Description     string `json:"description"`
		IsTenantAlbum   bool   `json:"is_tenant_album"`
		VisibilityScope string `json:"visibility_scope"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !isValidAlbumVisibilityScope(input.VisibilityScope) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid visibility_scope"})
		return
	}
	if strings.TrimSpace(input.VisibilityScope) == models.AlbumVisibilityPlatformReadonly && c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only system administrators can set platform_readonly visibility"})
		return
	}

	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)
	album := models.Album{
		Name:            input.Name,
		Description:     &input.Description,
		TenantID:        tenantID,
		VisibilityScope: normalizeAlbumVisibilityScope(input.VisibilityScope),
	}

	// Only admins can create tenant-level albums
	if input.IsTenantAlbum && (userRole == "admin" || userRole == "super_admin") {
		album.UserID = nil
		if strings.TrimSpace(input.VisibilityScope) == "" {
			album.VisibilityScope = models.AlbumVisibilityTenantReadonly
		}
	} else {
		uid := userID.(string)
		album.UserID = &uid
	}

	if err := TenantDB(c).Create(&album).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create album"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"album": album})
}

// ListAlbums returns all albums for the user
func (h *ImageHandler) ListAlbums(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	var albums []models.Album
	query := buildAlbumReadQuery(c)
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Model(&models.Album{}).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count albums"})
		return
	}
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&albums).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch albums"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"albums": albums, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// GetAlbum returns a single album by ID
func (h *ImageHandler) GetAlbum(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	albumID := c.Param("id")

	var album models.Album
	db := buildAlbumReadQuery(c).Where("id = ?", albumID).Preload("Images", albumImagePreloadScope(c))

	if err := db.First(&album).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}
	for i := range album.Images {
		h.hydrateImageAccessURLs(c, &album.Images[i])
	}

	c.JSON(http.StatusOK, gin.H{"album": album})
}

// AddImageToAlbum adds an image to an album
func (h *ImageHandler) AddImageToAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	albumID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var input struct {
		ImageID string `json:"image_id" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Verify album visibility/ownership
	var album models.Album
	albumQuery := TenantDB(c).Where("id = ?", albumID)
	if userRole != "admin" && userRole != "super_admin" {
		albumQuery = albumQuery.Where("user_id = ?", userID)
	} else {
		albumQuery = albumQuery.Where("tenant_id = ?", tenantID)
	}
	if err := albumQuery.First(&album).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}

	// Verify image visibility/ownership
	var image models.Image
	imageQuery := TenantDB(c).Where("id = ?", input.ImageID)
	if userRole != "admin" && userRole != "super_admin" {
		imageQuery = imageQuery.Where("user_id = ?", userID)
	} else {
		imageQuery = imageQuery.Where("tenant_id = ?", tenantID)
	}
	if err := imageQuery.First(&image).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	// Add image to album using GORM association
	if err := TenantDB(c).Model(&album).Association("Images").Append(&image); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add image to album"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image added to album successfully"})
}

// UpdateAlbum updates an album's metadata
func (h *ImageHandler) UpdateAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	albumID := c.Param("id")
	userID, _ := c.Get("user_id")

	var input struct {
		Name            string  `json:"name"`
		Description     *string `json:"description"`
		VisibilityScope string  `json:"visibility_scope"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !isValidAlbumVisibilityScope(input.VisibilityScope) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid visibility_scope"})
		return
	}
	if strings.TrimSpace(input.VisibilityScope) == models.AlbumVisibilityPlatformReadonly && c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only system administrators can set platform_readonly visibility"})
		return
	}

	query := database.DB.Model(&models.Album{}).Where("id = ?", albumID)
	if c.GetString("user_role") != "admin" && c.GetString("user_role") != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", GetTenantID(c))
	}
	updates := map[string]any{
		"name":        input.Name,
		"description": input.Description,
	}
	if strings.TrimSpace(input.VisibilityScope) != "" {
		updates["visibility_scope"] = normalizeAlbumVisibilityScope(input.VisibilityScope)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update album"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Album updated successfully"})
}

// DeleteAlbum deletes an album
func (h *ImageHandler) DeleteAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	albumID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)
	hardDelete := c.Query("hard") == "true"

	query := database.DB.Where("id = ?", albumID)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if hardDelete {
		query = query.Unscoped()
	}

	result := query.Delete(&models.Album{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete album"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Album deleted successfully", "hard": hardDelete})
}

// RemoveImageFromAlbum removes an image from an album
func (h *ImageHandler) RemoveImageFromAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	albumID := c.Param("id")
	imageID := c.Param("imageId")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var album models.Album
	albumQuery := database.DB.Where("id = ?", albumID)
	if userRole != "admin" && userRole != "super_admin" {
		albumQuery = albumQuery.Where("user_id = ?", userID)
	} else {
		albumQuery = albumQuery.Where("tenant_id = ?", tenantID)
	}
	if err := albumQuery.First(&album).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}

	var image models.Image
	imageQuery := database.DB.Where("id = ?", imageID)
	if userRole != "admin" && userRole != "super_admin" {
		imageQuery = imageQuery.Where("user_id = ?", userID)
	} else {
		imageQuery = imageQuery.Where("tenant_id = ?", tenantID)
	}
	if err := imageQuery.First(&image).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	if err := database.DB.Model(&album).Association("Images").Delete(&image); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove image from album"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image removed from album successfully"})
}

// BatchDeleteImages deletes multiple images
func (h *ImageHandler) BatchDeleteImages(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	hardDelete := c.Query("hard") == "true"
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var input struct {
		IDs []string `json:"ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	query := TenantDB(c).Where("id IN ?", input.IDs)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if hardDelete {
		query = query.Unscoped()
	}

	var images []models.Image
	if err := query.Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch images"})
		return
	}

	if hardDelete {
		for _, img := range images {
			if err := deleteImageObjects(c.Request.Context(), h.storage, img); err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to delete image objects"})
				return
			}
		}
		if err := TenantDB(c).Unscoped().Delete(&images).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to permanently delete images"})
			return
		}
	} else {
		if err := TenantDB(c).Delete(&images).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to soft delete images"})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": fmt.Sprintf("%d images deleted successfully", len(images)),
		"hard":    hardDelete,
	})
}

// BatchAddToAlbum adds multiple images to an album
func (h *ImageHandler) BatchAddToAlbum(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	albumID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var input struct {
		ImageIDs []string `json:"image_ids" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var album models.Album
	albumQuery := TenantDB(c).Where("id = ?", albumID)
	if userRole != "admin" && userRole != "super_admin" {
		albumQuery = albumQuery.Where("user_id = ?", userID)
	} else {
		albumQuery = albumQuery.Where("tenant_id = ?", tenantID)
	}
	if err := albumQuery.First(&album).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Album not found"})
		return
	}

	var images []models.Image
	imageQuery := TenantDB(c).Where("id IN ?", input.ImageIDs)
	if userRole != "admin" && userRole != "super_admin" {
		imageQuery = imageQuery.Where("user_id = ?", userID)
	} else {
		imageQuery = imageQuery.Where("tenant_id = ?", tenantID)
	}
	if err := imageQuery.Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch images"})
		return
	}

	if err := TenantDB(c).Model(&album).Association("Images").Append(&images); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add images to album"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("%d images added to album", len(images))})
}

// ProcessImage applies transformations to an image
func (h *ImageHandler) ProcessImage(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	imageID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var input map[string]interface{}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 1. Get image metadata
	var img models.Image
	query := TenantDB(c).Where("id = ?", imageID)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&img).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	// 2. Get original data from storage
	reader, err := h.storage.Get(c.Request.Context(), img.StorageKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retrieve image from storage"})
		return
	}
	defer reader.Close()

	storedData, err := io.ReadAll(reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read image data"})
		return
	}

	// 3. Transform
	newData, err := h.processor.Transform(storedData, input)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Processing failed: %v", err)})
		return
	}

	// 4. Persist the transformed original back to the same object key.
	if _, err := h.storage.Upload(c.Request.Context(), img.StorageKey, bytes.NewReader(newData), int64(len(newData)), http.DetectContentType(newData)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save processed image"})
		return
	}

	// 5. Refresh metadata
	_, meta, err := h.processor.Process(bytes.NewReader(newData))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to refresh image metadata: %v", err)})
		return
	}

	// Update database metadata
	updates := map[string]interface{}{
		"width":       meta.Width,
		"height":      meta.Height,
		"size":        int64(len(newData)),
		"placeholder": meta.Placeholder,
		"latitude":    meta.Latitude,
		"longitude":   meta.Longitude,
	}
	if img.StorageKey != "" {
		updates["url"] = mediaURLForKey(img.StorageKey)
	}
	database.DB.Model(&img).Updates(updates)

	// Update Smart Tags (if aspects like resolution changed)
	if len(meta.Tags) > 0 {
		userIDStr := fmt.Sprintf("%v", userID)
		h.ensureSmartTags(TenantDB(c), &img, meta.Tags, userIDStr)
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image processed successfully", "width": meta.Width, "height": meta.Height})
}

// GetSmartAlbums returns auto-generated albums based on location and time
func (h *ImageHandler) GetSmartAlbums(c *gin.Context) {
	if !requireTenantGalleryReadAccess(c) {
		return
	}
	userID, _ := c.Get("user_id")

	type SmartAlbum struct {
		ID          string         `json:"id"`
		Name        string         `json:"name"`
		Type        string         `json:"type"` // "location" or "time"
		Description string         `json:"description"`
		CoverImage  string         `json:"cover_image"`
		ImageCount  int            `json:"image_count"`
		Filters     map[string]any `json:"filters"`
	}

	smartAlbums := []SmartAlbum{}

	// 1. Time-based groupings (Monthly)
	type MonthlyAgg struct {
		Month    string `gorm:"column:month"`
		Count    int    `gorm:"column:count"`
		CoverURL string `gorm:"column:cover_url"`
		MinDate  string `gorm:"column:min_date"`
		MaxDate  string `gorm:"column:max_date"`
	}
	var monthlyAggs []MonthlyAgg

	dateFunc := "strftime('%%Y-%%m', created_at)"
	if database.DB.Dialector.Name() == "postgres" {
		dateFunc = "to_char(created_at, 'YYYY-MM')"
	}

	TenantDB(c).Model(&models.Image{}).
		Where("user_id = ?", userID).
		Select(fmt.Sprintf("%s as month, COUNT(*) as count, MIN(url) as cover_url, MIN(created_at) as min_date, MAX(created_at) as max_date", dateFunc)).
		Group("month").
		Having("count >= ?", 3).
		Order("month DESC").
		Scan(&monthlyAggs)

	for _, agg := range monthlyAggs {
		smartAlbums = append(smartAlbums, SmartAlbum{
			ID:          "time-" + agg.Month,
			Name:        agg.Month,
			Type:        "time",
			Description: fmt.Sprintf("%d memories from %s", agg.Count, agg.Month),
			CoverImage:  agg.CoverURL,
			ImageCount:  agg.Count,
			Filters: map[string]any{
				"start_date": agg.MinDate,
				"end_date":   agg.MaxDate,
			},
		})
	}

	// 2. Simple Location grouping
	var geoCount int64
	var firstGeo models.Image
	TenantDB(c).Model(&models.Image{}).
		Where("user_id = ? AND latitude IS NOT NULL AND longitude IS NOT NULL", userID).
		Count(&geoCount)

	if geoCount > 0 {
		TenantDB(c).Where("user_id = ? AND latitude IS NOT NULL", userID).First(&firstGeo)
		smartAlbums = append(smartAlbums, SmartAlbum{
			ID:          "location-all",
			Name:        "Around the World",
			Type:        "location",
			Description: fmt.Sprintf("%d geotagged memories", geoCount),
			CoverImage:  firstGeo.URL,
			ImageCount:  int(geoCount),
			Filters:     map[string]any{"view": "map"},
		})
	}

	c.JSON(http.StatusOK, gin.H{"smart_albums": smartAlbums})
}

// ListTrash returns soft-deleted images
func (h *ImageHandler) ListTrash(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	userID, _ := c.Get("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	var images []models.Image
	query := TenantDB(c).Unscoped().Model(&models.Image{}).Where("deleted_at IS NOT NULL")
	switch {
	case hasTenantWideMediaAccess(userRole):
		query = query.Where("tenant_id = ?", tenantID).Preload("User")
	default:
		query = query.Where("user_id = ?", userID)
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count trash"})
		return
	}
	if err := query.Order("deleted_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch trash"})
		return
	}
	for i := range images {
		h.hydrateImageAccessURLs(c, &images[i])
	}

	c.JSON(http.StatusOK, gin.H{"images": images, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// RestoreImage restores a soft-deleted image
func (h *ImageHandler) RestoreImage(c *gin.Context) {
	if !requireTenantGalleryWriteAccess(c) {
		return
	}
	imageID := c.Param("id")
	userID, _ := c.Get("user_id")
	userRole, _ := c.Get("user_role")
	tenantID := GetTenantID(c)

	var img models.Image
	query := TenantDB(c).Unscoped().Where("id = ?", imageID)
	if userRole != "admin" && userRole != "super_admin" {
		query = query.Where("user_id = ?", userID)
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}

	if err := query.First(&img).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found in trash"})
		return
	}

	// Restore by setting deleted_at to NULL
	if err := TenantDB(c).Unscoped().Model(&img).Update("deleted_at", nil).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to restore image"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Image restored successfully"})
}
