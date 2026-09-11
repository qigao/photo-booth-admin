package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/gin-gonic/gin"
)

func ListDeviceTopicTraces(c *gin.Context) {
	query := database.DB.Model(&models.DeviceTopicTrace{})

	switch c.GetString("user_role") {
	case "admin":
		query = query.Where("tenant_id = ?", GetTenantID(c))
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	if deviceID := strings.TrimSpace(c.Query("device_id")); deviceID != "" {
		query = query.Where("device_id = ?", deviceID)
	}
	if kind := strings.TrimSpace(c.Query("kind")); kind != "" {
		if !isValidDeviceTopicKind(kind) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid topic kind"})
			return
		}
		query = query.Where("kind = ?", kind)
	}
	if direction := strings.TrimSpace(c.Query("direction")); direction != "" {
		if direction != models.DeviceTopicTraceDirectionInbound && direction != models.DeviceTopicTraceDirectionOutbound {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid direction"})
			return
		}
		query = query.Where("direction = ?", direction)
	}
	if messageKind := strings.TrimSpace(c.Query("message_kind")); messageKind != "" {
		query = query.Where("message_kind = ?", messageKind)
	}
	if correlationID := strings.TrimSpace(c.Query("correlation_id")); correlationID != "" {
		query = query.Where("correlation_id = ?", correlationID)
	}
	if operationID := strings.TrimSpace(c.Query("operation_id")); operationID != "" {
		query = query.Where("operation_id = ?", operationID)
	}
	if packageID := strings.TrimSpace(c.Query("package_id")); packageID != "" {
		query = query.Where("package_id = ?", packageID)
	}
	if orderID := strings.TrimSpace(c.Query("order_id")); orderID != "" {
		query = query.Where("order_id = ?", orderID)
	}
	if jobID := strings.TrimSpace(c.Query("job_id")); jobID != "" {
		query = query.Where("job_id = ?", jobID)
	}

	if from, ok := queryTime(c, "from", "start_date", false); ok {
		query = query.Where("created_at >= ?", from)
	}
	if to, ok := queryTime(c, "to", "end_date", true); ok {
		query = query.Where("created_at <= ?", to)
	}

	page := pageFromQuery(c)
	pageSize := pageSizeFromQuery(c)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count device topic traces"})
		return
	}

	var traces []models.DeviceTopicTrace
	if err := query.
		Order("created_at DESC").
		Limit(pageSize).
		Offset((page - 1) * pageSize).
		Find(&traces).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch device topic traces"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"traces":    traces,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func isValidDeviceTopicKind(kind string) bool {
	return mqttprotocol.KnownSuffix(kind)
}

func pageFromQuery(c *gin.Context) int {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		return 1
	}
	return page
}

func pageSizeFromQuery(c *gin.Context) int {
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "50"))
	if pageSize < 1 || pageSize > 200 {
		return 50
	}
	return pageSize
}

func queryTime(c *gin.Context, primaryKey, aliasKey string, endOfDay bool) (time.Time, bool) {
	value := strings.TrimSpace(c.Query(primaryKey))
	if value == "" {
		value = strings.TrimSpace(c.Query(aliasKey))
	}
	if value == "" {
		return time.Time{}, false
	}

	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse("2006-01-02T15:04", value); err == nil {
		return parsed, true
	}
	if parsed, err := time.Parse("2006-01-02", value); err == nil {
		if endOfDay {
			parsed = parsed.Add(24*time.Hour - time.Nanosecond)
		}
		return parsed, true
	}

	return time.Time{}, false
}
