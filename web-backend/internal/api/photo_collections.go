package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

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

	stations := operationTenantQuery(c, database.DB.Model(&models.Station{}))
	if name := strings.TrimSpace(c.Query("name")); name != "" {
		stations = stations.Where("name LIKE ?", "%"+name+"%")
	}
	if location := strings.TrimSpace(c.Query("location")); location != "" {
		stations = stations.Where("location LIKE ?", "%"+location+"%")
	}
	if c.Query("name") != "" || c.Query("location") != "" {
		query = query.Where("station_id IN (?)", stations.Select("id"))
	}
	var from, to time.Time
	for _, bound := range []struct {
		name  string
		value *time.Time
	}{{"from", &from}, {"to", &to}} {
		if raw := c.Query(bound.name); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid photo collection time range"})
				return
			}
			*bound.value = parsed
		}
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Start time must precede end time"})
		return
	}
	if !from.IsZero() {
		query = query.Where("created_at >= ?", from)
	}
	if !to.IsZero() {
		query = query.Where("created_at < ?", to)
	}
	page, size := boundedPageQuery(c, 10, 100)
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

		var station models.Station
		err = database.DB.Where("id = ? AND tenant_id = ?", session.StationID, session.TenantID).First(&station).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo device"})
			return
		}
		var cover models.Image
		err = database.DB.Where("tenant_id = ? AND thumbnail_storage_key <> '' AND id IN (?)", session.TenantID, database.DB.Model(&models.CameraPhoto{}).Select("id").Where("order_id = ? AND deleted = ?", session.OrderID, false)).Order("created_at, id").First(&cover).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo preview"})
			return
		}
		preview := ""
		if cover.ThumbnailStorageKey != "" {
			if h.storage == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Photo storage unavailable"})
				return
			}
			preview, err = h.storage.GeneratePresignedGetURL(c.Request.Context(), cover.ThumbnailStorageKey)
			if err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to authorize photo preview"})
				return
			}
		}
		collections = append(collections, gin.H{"id": session.OrderID, "device_id": session.StationID, "device_name": station.Name, "location": station.Location, "preview_url": preview, "created_at": session.CreatedAt, "photo_count": counts.Photos, "thumbnail_count": counts.Thumbnails, "original_count": counts.Originals})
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
