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

func photoDeliveryCollectionState(orderStatus string, claimActive bool) string {
	if strings.EqualFold(strings.TrimSpace(orderStatus), "cancelled") {
		return "unavailable"
	}
	return "available"
}

type photoDeliveryClaim struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

func photoDeliveryCollection(order models.PrintOrder, claim *models.CustomerAlbumClaim) gin.H {
	availablePhotos := 0
	for _, item := range order.Items {
		if strings.TrimSpace(item.Image.StorageKey) != "" {
			availablePhotos++
		}
	}
	var station gin.H
	if order.Station != nil {
		station = gin.H{"id": order.Station.ID, "name": order.Station.Name, "serial": order.Station.Serial, "location": order.Station.Location}
	}
	var safeClaim *photoDeliveryClaim
	if claim != nil {
		safeClaim = &photoDeliveryClaim{ID: claim.ID, ExpiresAt: claim.ExpiresAt, CreatedAt: claim.CreatedAt}
	}
	return gin.H{
		"order_id":         order.ID,
		"order_status":     order.Status,
		"collection_state": photoDeliveryCollectionState(order.Status, claim != nil),
		"device_id":        order.DeviceID,
		"station":          station,
		"created_at":       order.CreatedAt,
		"updated_at":       order.UpdatedAt,
		"photo_count":      len(order.Items),
		"available_photos": availablePhotos,
		"claim":            safeClaim,
	}
}

func ListPhotoDeliveryCollections(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	query := operationTenantQuery(c, database.DB.Model(&models.PrintOrder{})).Where("deleted_at IS NULL")
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		like := "%" + search + "%"
		query = query.Where("id LIKE ? OR device_id LIKE ?", like, like)
	}
	var orders []models.PrintOrder
	if err := query.Preload("Station").Preload("Items").Preload("Items.Image").Order("created_at DESC").Find(&orders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collections"})
		return
	}

	status := strings.TrimSpace(c.DefaultQuery("status", "all"))
	if status != "all" && status != "available" && status != "unavailable" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported photo delivery status; retention states are not migrated yet"})
		return
	}
	now := time.Now()
	collections := make([]gin.H, 0, len(orders))
	for _, order := range orders {
		var claim models.CustomerAlbumClaim
		claimErr := database.DB.Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL AND expires_at > ?", order.TenantID, order.ID, now).Order("created_at DESC").First(&claim).Error
		if claimErr != nil && !errors.Is(claimErr, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery access state"})
			return
		}
		var activeClaim *models.CustomerAlbumClaim
		if claimErr == nil {
			activeClaim = &claim
		}
		collection := photoDeliveryCollection(order, activeClaim)
		if status != "all" && collection["collection_state"] != status {
			continue
		}
		collections = append(collections, collection)
	}

	page := pageFromQuery(c)
	pageSize := pageSizeFromQuery(c)
	total := len(collections)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	c.JSON(http.StatusOK, gin.H{"collections": collections[start:end], "total": total, "page": page, "page_size": pageSize, "contract_note": "Customer claim access is migrated; retention holds and cleanup are not yet supported by the Go backend."})
}

func GetPhotoDeliveryCollection(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var order models.PrintOrder
	if err := operationTenantQuery(c, database.DB.Model(&models.PrintOrder{})).Where("id = ? AND deleted_at IS NULL", strings.TrimSpace(c.Param("id"))).Preload("Station").Preload("Items").Preload("Items.Image").First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Photo delivery collection not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collection"})
		return
	}
	var claim models.CustomerAlbumClaim
	claimErr := database.DB.Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL AND expires_at > ?", order.TenantID, order.ID, time.Now()).Order("created_at DESC").First(&claim).Error
	if claimErr != nil && !errors.Is(claimErr, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery access state"})
		return
	}
	var activeClaim *models.CustomerAlbumClaim
	if claimErr == nil {
		activeClaim = &claim
	}
	c.JSON(http.StatusOK, gin.H{"collection": photoDeliveryCollection(order, activeClaim), "contract_note": "Customer claim access is migrated; retention holds and cleanup are not yet supported by the Go backend."})
}
