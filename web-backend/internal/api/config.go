package api

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

var publicConfigKeys = map[string]struct{}{
	"access_matrix": {},
}

var providerConfigKeys = map[string]struct{}{
	"PAYMENT_RETURN_URL":    {},
	"WECHAT_WEBHOOK_SECRET": {},
	"ALIPAY_WEBHOOK_SECRET": {},
}

func requireSystemConfigManager(c *gin.Context) bool {
	switch c.GetString("user_role") {
	case "admin", "super_admin":
		return true
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": "Only administrators can update system configuration"})
		return false
	}
}

func requireProviderConfigManager(c *gin.Context) bool {
	if c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only super admins can manage provider configuration"})
		return false
	}
	return true
}

func GetSystemConfig(c *gin.Context) {
	configMap, err := getConfigsByKeys(publicConfigKeys)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch configurations"})
		return
	}

	c.JSON(http.StatusOK, configMap)
}

func GetProviderConfig(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}

	configMap, err := getConfigsByKeys(providerConfigKeys)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch provider configurations"})
		return
	}

	c.JSON(http.StatusOK, configMap)
}

func UpdateSystemConfig(c *gin.Context) {
	if !requireSystemConfigManager(c) {
		return
	}

	if err := upsertConfigs(c, publicConfigKeys); err != nil {
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func UpdateProviderConfig(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}

	if err := upsertConfigs(c, providerConfigKeys); err != nil {
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

func TestProviderConnection(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}

	var input struct {
		Type     string            `json:"type" binding:"required"` // "database" or "storage"
		Settings map[string]string `json:"settings" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if input.Type == "database" {
		dsn := input.Settings["DATABASE_URL"]
		if err := database.ValidateMainDatabaseDSN(dsn); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		testDB, err := database.Open(dsn)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Connection failed: " + err.Error()})
			return
		}

		sqlDB, _ := testDB.DB()
		defer sqlDB.Close()
		if err := sqlDB.Ping(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Ping failed: " + err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Database connection successful!"})
		return
	}

	if input.Type == "storage" {
		storageType := strings.ToLower(strings.TrimSpace(input.Settings["STORAGE_TYPE"]))
		if storageType == "local" {
			path := input.Settings["CONTENT_PATH"]
			if path == "" {
				path = "./uploads"
			}
			if _, err := os.Stat(path); os.IsNotExist(err) {
				if err := os.MkdirAll(path, 0755); err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to create directory: " + err.Error()})
					return
				}
			}
			c.JSON(http.StatusOK, gin.H{"message": "Local storage path is accessible!"})
			return
		}
	}

	c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported test type"})
}

func getConfigsByKeys(allowed map[string]struct{}) (map[string]string, error) {
	var configs []models.SystemConfig
	if err := database.ConfigDB.Find(&configs).Error; err != nil {
		return nil, err
	}

	configMap := make(map[string]string)
	for _, cfg := range configs {
		if !isConfigKeyAllowed(allowed, cfg.Key) {
			continue
		}
		configMap[cfg.Key] = cfg.Value
	}

	return configMap, nil
}

func upsertConfigs(c *gin.Context, allowed map[string]struct{}) error {
	var updates map[string]string
	if err := c.ShouldBindJSON(&updates); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return err
	}

	for key, value := range updates {
		if !isConfigKeyAllowed(allowed, key) {
			c.JSON(http.StatusForbidden, gin.H{"error": "This configuration key is not writable from this endpoint"})
			return errForbiddenConfigKey
		}
		if key == "DATABASE_URL" {
			if err := database.ValidateMainDatabaseDSN(value); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return err
			}
		}

		cfg := models.SystemConfig{Key: key, Value: value}
		err := database.ConfigDB.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).Create(&cfg).Error
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update config"})
			return err
		}
	}

	return nil
}

func isConfigKeyAllowed(allowed map[string]struct{}, key string) bool {
	_, ok := allowed[key]
	return ok
}

var errForbiddenConfigKey = errors.New("forbidden config key")
