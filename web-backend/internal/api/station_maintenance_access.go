package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maintenanceAccessKey = "retro_maintenance_enabled"

func GetStationMaintenanceAccess(c *gin.Context) {
	db := database.DB.WithContext(c.Request.Context())
	var station models.Station
	if err := maintenanceStationQuery(c, db).First(&station).Error; err != nil {
		maintenanceLoadError(c, err)
		return
	}
	config, err := readStationMaintenanceConfig(station.Config)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "设备现有运维配置无法读取"})
		return
	}
	_, canManage := resourcePermission(db, station.TenantID, c.GetString("user_role"), "devices")
	c.JSON(http.StatusOK, gin.H{"enabled": config.enabled(), "can_manage": canManage})
}

func UpdateStationMaintenanceAccess(c *gin.Context) {
	var input struct {
		Enabled *bool `json:"enabled" binding:"required"`
	}
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请指定远程运维启用状态"})
		return
	}
	enabled := *input.Enabled
	err := database.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := maintenanceStationQuery(c, tx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&station).Error; err != nil {
			return err
		}
		invalidConfig := &stationCommandDispatchError{Status: http.StatusConflict, Message: "设备现有运维配置无法读取"}
		config, err := readStationMaintenanceConfig(station.Config)
		if err != nil {
			return invalidConfig
		}
		if config.Enabled != nil && *config.Enabled == enabled {
			return nil
		}
		var fields map[string]json.RawMessage
		if len(station.Config) > 0 && json.Unmarshal(station.Config, &fields) != nil {
			return invalidConfig
		}
		if fields == nil {
			fields = make(map[string]json.RawMessage)
		}
		value := strconv.FormatBool(enabled)
		fields[maintenanceAccessKey] = json.RawMessage(value)
		encoded, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		if err := tx.Model(&station).Update("config", datatypes.JSON(encoded)).Error; err != nil {
			return err
		}
		return tx.Create(&models.AuditLog{
			TenantID: station.TenantID, UserID: c.GetString("user_id"), UserEmail: c.GetString("email"),
			Action: "station.maintenance_access", Resource: station.ID, Status: "success",
			Metadata: `{"enabled":` + value + `}`,
		}).Error
	})
	if err != nil {
		var failure *stationCommandDispatchError
		switch {
		case errors.As(err, &failure):
			c.JSON(failure.Status, gin.H{"error": failure.Message})
		case errors.Is(err, gorm.ErrRecordNotFound):
			maintenanceLoadError(c, err)
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "无法保存远程运维状态"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": enabled, "can_manage": true})
}
