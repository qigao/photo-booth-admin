package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

const deviceModelPrefix = "device_model/"
const deviceModelLimit = 500

var deviceModelCode = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$`)

type deviceModelDefinition struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
}

// Preserve the existing registration choices until explicitly configured.
func loadDeviceModels() ([]deviceModelDefinition, error) {
	catalog := map[string]deviceModelDefinition{}
	for _, item := range []deviceModelDefinition{{"booth", "Booth", "", true}, {"mini", "Mini", "", true}, {"pro", "Pro", "", true}} {
		catalog[item.Code] = item
	}
	var rows []models.SystemConfig
	if err := database.ConfigDB.Where("key LIKE ?", deviceModelPrefix+"%").Limit(deviceModelLimit + 1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) > deviceModelLimit {
		return nil, fmt.Errorf("device model catalog exceeds limit")
	}
	for _, row := range rows {
		var item deviceModelDefinition
		if err := json.Unmarshal([]byte(row.Value), &item); err != nil {
			return nil, err
		}
		if !deviceModelCode.MatchString(item.Code) || row.Key != deviceModelPrefix+item.Code || strings.TrimSpace(item.Name) == "" {
			return nil, fmt.Errorf("invalid device model configuration")
		}
		catalog[item.Code] = item
	}
	result := make([]deviceModelDefinition, 0, len(catalog))
	for _, item := range catalog {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Code < result[j].Code })
	return result, nil
}
func ListDeviceModels(c *gin.Context) {
	if !requireSystemConfigManager(c) {
		return
	}
	items, err := loadDeviceModels()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load device models"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}
func SaveDeviceModel(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	var item deviceModelDefinition
	if err := c.ShouldBindJSON(&item); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid device model"})
		return
	}
	item.Name = strings.TrimSpace(item.Name)
	item.Description = strings.TrimSpace(item.Description)
	if item.Code != c.Param("code") || !deviceModelCode.MatchString(item.Code) || item.Name == "" || len([]rune(item.Name)) > 100 || len([]rune(item.Description)) > 500 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid model code, name or description"})
		return
	}
	var count int64
	if err := database.ConfigDB.Model(&models.SystemConfig{}).Where("key LIKE ? AND key <> ?", deviceModelPrefix+"%", deviceModelPrefix+item.Code).Count(&count).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate model catalog"})
		return
	}
	if count >= deviceModelLimit {
		c.JSON(http.StatusConflict, gin.H{"error": "Device model catalog is full"})
		return
	}
	payload, err := json.Marshal(item)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to encode device model"})
		return
	}
	row := models.SystemConfig{Key: deviceModelPrefix + item.Code, Value: string(payload)}
	if err := database.ConfigDB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"})}).Create(&row).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save device model"})
		return
	}
	c.JSON(http.StatusOK, item)
}
