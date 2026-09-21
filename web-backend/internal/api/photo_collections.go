package api

import (
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func photoCollectionScope(c *gin.Context) *gorm.DB {
	return operationTenantQuery(c, database.DB.Model(&models.CameraUploadSession{}))
}

func allowPhotoCollections(c *gin.Context) bool {
	role := c.GetString("user_role")
	if role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return false
	}
	if role == "super_admin" && strings.TrimSpace(c.Query("tenant_id")) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Select an operator to view photo collections"})
		return false
	}
	return true
}

func (h *ImageHandler) ListPhotoCollections(c *gin.Context) {
	if !allowPhotoCollections(c) {
		return
	}
	query := photoCollectionScope(c)
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		query = query.Where("order_id LIKE ? OR station_id LIKE ?", "%"+search+"%", "%"+search+"%")
	}
	if station := strings.TrimSpace(c.Query("device_id")); station != "" {
		query = query.Where("station_id = ?", station)
	}
	page, size := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count photo collections"})
		return
	}
	var sessions []models.CameraUploadSession
	if err := query.Order("created_at DESC, order_id DESC").Offset((page - 1) * size).Limit(size).Find(&sessions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo collections"})
		return
	}
	collections := make([]gin.H, 0, len(sessions))
	for _, session := range sessions {
		var counts struct {
			Photos     int64
			Thumbnails int64
			Originals  int64
		}
		err := database.DB.Table("camera_photos AS photos").Select("COUNT(*) AS photos, COALESCE(SUM(CASE WHEN images.thumbnail_storage_key <> '' THEN 1 ELSE 0 END), 0) AS thumbnails, COALESCE(SUM(CASE WHEN images.storage_key <> '' THEN 1 ELSE 0 END), 0) AS originals").Joins("LEFT JOIN images ON images.id = photos.id AND images.tenant_id = ? AND images.deleted_at IS NULL", session.TenantID).Where("photos.order_id = ? AND photos.deleted = ?", session.OrderID, false).Scan(&counts).Error
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo upload state"})
			return
		}
		collections = append(collections, gin.H{"id": session.OrderID, "device_id": session.StationID, "created_at": session.CreatedAt, "photo_count": counts.Photos, "thumbnail_count": counts.Thumbnails, "original_count": counts.Originals})
	}
	c.JSON(http.StatusOK, gin.H{"collections": collections, "total": total, "page": page, "page_size": size})
}

func (h *ImageHandler) GetPhotoCollectionImages(c *gin.Context) {
	if !allowPhotoCollections(c) {
		return
	}
	var session models.CameraUploadSession
	if err := photoCollectionScope(c).Where("order_id = ?", c.Param("id")).First(&session).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "Photo collection not found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo collection"})
		}
		return
	}
	if h.storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Photo storage unavailable"})
		return
	}
	query := database.DB.Model(&models.Image{}).Where("tenant_id = ? AND id IN (?)", session.TenantID, database.DB.Model(&models.CameraPhoto{}).Select("id").Where("order_id = ? AND deleted = ?", session.OrderID, false))
	page, size := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count photos"})
		return
	}
	var images []models.Image
	if err := query.Order("created_at, id").Offset((page - 1) * size).Limit(size).Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photos"})
		return
	}
	photos := make([]gin.H, 0, len(images))
	for _, img := range images {
		thumbnail, original := "", ""
		var err error
		if img.ThumbnailStorageKey != "" {
			thumbnail, err = h.storage.GeneratePresignedGetURL(c.Request.Context(), img.ThumbnailStorageKey)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to authorize thumbnail access"})
				return
			}
		}
		if img.StorageKey != "" {
			original, err = h.storage.GeneratePresignedGetURL(c.Request.Context(), img.StorageKey)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to authorize photo access"})
				return
			}
		}
		photos = append(photos, gin.H{"id": img.ID, "title": img.Title, "thumbnail_url": thumbnail, "url": original, "original_ready": img.StorageKey != ""})
	}
	c.JSON(http.StatusOK, gin.H{"images": photos, "total": total, "page": page, "page_size": size})
}
