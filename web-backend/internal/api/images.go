package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ImageHandler struct {
	storage storage.Storage
}

func NewImageHandler(storage storage.Storage) *ImageHandler {
	return &ImageHandler{storage: storage}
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

func (h *ImageHandler) hydrateImageAccessURLs(c *gin.Context, images ...*models.Image) {
	for _, img := range images {
		if img == nil {
			continue
		}
		if img.StorageKey != "" {
			if signedURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), img.StorageKey); err == nil && strings.TrimSpace(signedURL) != "" {
				img.URL = signedURL
			} else {
				img.URL = ""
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
	h.imageAccessURL(c, false)
}

func (h *ImageHandler) GetImageDownloadURL(c *gin.Context) {
	h.imageAccessURL(c, true)
}

// GetOrderImageViewURL signs an image only after proving it belongs to an
// order the current account may read. Printer stores can therefore preview
// assigned work without gaining access to the tenant-wide gallery.
func (h *ImageHandler) GetOrderImageViewURL(c *gin.Context) {
	orderID := strings.TrimSpace(c.Param("id"))
	imageID := strings.TrimSpace(c.Param("imageId"))
	if orderID == "" || imageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "order id and image id are required"})
		return
	}

	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)
	orderQuery := database.DB.Model(&models.PrintOrder{}).Where("id = ?", orderID)
	switch userRole {
	case "admin":
		orderQuery = orderQuery.Where("tenant_id = ?", tenantID)
	case "printer_store":
		orderQuery = orderQuery.Where("tenant_id = ? AND store_id = ?", tenantID, userID)
	case "user":
		orderQuery = orderQuery.Where("tenant_id = ? AND user_id = ?", tenantID, userID)
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var order models.PrintOrder
	if err := orderQuery.First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order image not found"})
		return
	}
	var item models.PrintOrderItem
	if err := database.DB.Where("print_order_id = ? AND image_id = ?", order.ID, imageID).First(&item).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order image not found"})
		return
	}
	var img models.Image
	if err := database.DB.Where("id = ? AND tenant_id = ?", imageID, order.TenantID).First(&img).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order image not found"})
		return
	}

	storageKey := strings.TrimSpace(img.StorageKey)
	originalReady := storageKey != ""
	if storageKey == "" {
		storageKey = strings.TrimSpace(img.ThumbnailStorageKey)
	}
	if storageKey == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image storage object not found"})
		return
	}
	accessURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), storageKey)
	if err != nil || strings.TrimSpace(accessURL) == "" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create image access URL"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"url":            accessURL,
		"original_ready": originalReady,
		"expires_in":     storage.ExpiresInSeconds(storage.PresignedGetTTL()),
	})
}

func (h *ImageHandler) imageAccessURL(c *gin.Context, download bool) {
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
	storageKey := strings.TrimSpace(img.StorageKey)
	variant := strings.TrimSpace(c.Query("variant"))
	if variant != "" && variant != "original" && variant != "thumbnail" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid image variant"})
		return
	}
	if variant == "thumbnail" {
		if download {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Thumbnail downloads are unsupported"})
			return
		}
		if strings.TrimSpace(img.ThumbnailStorageKey) != "" {
			storageKey = img.ThumbnailStorageKey
		}
	}
	if storageKey == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image storage object not found"})
		return
	}

	var accessURL string
	var err error
	if download {
		signer, ok := h.storage.(interface {
			GeneratePresignedAttachmentGetURL(context.Context, string) (string, error)
		})
		if !ok {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Image download signing is unavailable"})
			return
		}
		accessURL, err = signer.GeneratePresignedAttachmentGetURL(c.Request.Context(), storageKey)
	} else {
		accessURL, err = h.storage.GeneratePresignedGetURL(c.Request.Context(), storageKey)
	}
	if err != nil || strings.TrimSpace(accessURL) == "" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create image access URL"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"url":         accessURL,
		"storage_key": storageKey,
		"expires_in":  storage.ExpiresInSeconds(storage.PresignedGetTTL()),
	})
}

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
