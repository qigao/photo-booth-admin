package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// stationDataPageSize keeps a device history response bounded even when a
// client supplies an accidentally large page_size.
const stationDataPageSize = 25

type stationDataSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Serial   string `json:"serial"`
	Model    string `json:"model"`
	Location string `json:"location"`
	Status   string `json:"status"`
}

func stationDataIntQuery(c *gin.Context, key string, fallback, max int) int {
	value, err := strconv.Atoi(strings.TrimSpace(c.Query(key)))
	if err != nil || value < 1 {
		return fallback
	}
	if max > 0 && value > max {
		return max
	}
	return value
}

// GetStationData returns the canonical MQTT device records for one station.
// It is deliberately separate from the overview and analytics aggregates:
// those views report business summaries, while this endpoint exposes the
// device's raw, scoped operational history for troubleshooting.
func GetStationData(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}

	stationID := strings.TrimSpace(c.Param("id"))
	if stationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "station id is required"})
		return
	}

	stationQuery := stationScopeDB(c, strings.TrimSpace(c.DefaultQuery("scope", "tenant")))
	var station models.Station
	if err := stationQuery.Where("id = ?", stationID).First(&station).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch station"})
		return
	}

	page := stationDataIntQuery(c, "page", 1, 0)
	pageSize := stationDataIntQuery(c, "page_size", stationDataPageSize, 100)
	query := database.DB.Model(&models.DeviceRecord{}).
		Where("tenant_id = ? AND device_id = ?", station.TenantID, station.ID)
	for key, column := range map[string]string{
		"kind": "kind", "source": "source", "category": "category", "event_type": "event_type", "status": "status",
	} {
		if value := strings.TrimSpace(c.Query(key)); value != "" {
			query = query.Where(column+" = ?", value)
		}
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count station data"})
		return
	}
	var records []models.DeviceRecord
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&records).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch station data"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"station": stationDataSummary{ID: station.ID, Name: station.Name, Serial: station.Serial, Model: station.Type, Location: station.Location, Status: station.Status},
		"records": records,
		"total":   total, "page": page, "page_size": pageSize,
	})
}
