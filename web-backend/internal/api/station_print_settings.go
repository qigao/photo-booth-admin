package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type stationPrintSettingsInput struct {
	Mode             string `json:"mode"`
	Copies           int    `json:"copies"`
	EnabledPrinter   bool   `json:"enabledPrinter"`
	ExpectedRevision int    `json:"expectedRevision"`
}

var errStationPrintSettingsConflict = errors.New("station print settings revision conflict")

func stationPrintSettingsScopeDB(c *gin.Context) *gorm.DB {
	db := database.DB.Session(&gorm.Session{NewDB: true})
	if c.GetString("user_role") != "super_admin" && strings.TrimSpace(c.GetString("tenant_id")) != "" {
		db = db.Where("tenant_id = ?", c.GetString("tenant_id"))
	}
	return db
}

func defaultStationPrintSetting(deviceID, tenantID string) models.DevicePrintSetting {
	return models.DevicePrintSetting{DeviceID: deviceID, TenantID: tenantID, Mode: "immediate", Copies: 2, Revision: 0}
}

func loadDevicePrintSetting(db *gorm.DB, deviceID, tenantID string) (models.DevicePrintSetting, error) {
	var setting models.DevicePrintSetting
	err := db.Model(&models.DevicePrintSetting{}).Where("device_id = ? AND tenant_id = ?", deviceID, tenantID).First(&setting).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return defaultStationPrintSetting(deviceID, tenantID), nil
	}
	return setting, err
}

func loadStationPrintSetting(db *gorm.DB, station models.Station) (models.DevicePrintSetting, error) {
	return loadDevicePrintSetting(db, station.ID, station.TenantID)
}

func GetStationPrintSettings(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}
	stationID := strings.TrimSpace(c.Param("id"))
	var station models.Station
	if err := stationPrintSettingsScopeDB(c).Where("id = ?", stationID).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
		return
	}
	setting, err := loadStationPrintSetting(database.DB, station)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load print settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"settings": setting})
}

func UpdateStationPrintSettings(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}
	var input stationPrintSettingsInput
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&trailing) != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid print settings"})
		return
	}
	if input.Mode != "immediate" && input.Mode != "deferred" || input.Copies < 1 || input.Copies > 20 || input.ExpectedRevision < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid print settings"})
		return
	}
	stationID := strings.TrimSpace(c.Param("id"))
	db := stationPrintSettingsScopeDB(c)
	var station models.Station
	if err := db.Where("id = ?", stationID).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Station not found"})
		return
	}
	var saved models.DevicePrintSetting
	err := database.DB.Session(&gorm.Session{NewDB: true}).Transaction(func(tx *gorm.DB) error {
		current, err := loadStationPrintSetting(tx, station)
		if err != nil {
			return err
		}
		if current.Revision != input.ExpectedRevision {
			return errStationPrintSettingsConflict
		}
		saved = models.DevicePrintSetting{
			DeviceID: station.ID, TenantID: station.TenantID, Mode: input.Mode, Copies: input.Copies,
			EnabledPrinter: input.EnabledPrinter, Revision: current.Revision + 1, OperatorID: c.GetString("user_id"),
		}
		if err := tx.Save(&saved).Error; err != nil {
			return err
		}
		return nil
	})
	if errors.Is(err, errStationPrintSettingsConflict) {
		c.JSON(http.StatusConflict, gin.H{"error": "Print settings changed; refresh first"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save print settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"settings": saved})
}
