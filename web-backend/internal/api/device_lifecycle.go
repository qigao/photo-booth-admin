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

func lifecycleState(value string) string {
	switch value {
	case "legacy", "delivered", "active", "disabled":
		return value
	default:
		return "legacy"
	}
}

func lifecycleStationQuery(c *gin.Context, db *gorm.DB) *gorm.DB {
	query := db.Model(&models.Station{}).Where("deleted_at IS NULL")
	if c.GetString("user_role") != "super_admin" {
		query = query.Where("tenant_id = ?", GetTenantID(c))
	}
	return query
}

func loadDeviceLifecycle(db *gorm.DB, station models.Station) (models.DeviceLifecycle, error) {
	var lifecycle models.DeviceLifecycle
	err := db.Where("station_id = ? AND tenant_id = ?", station.ID, station.TenantID).First(&lifecycle).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.DeviceLifecycle{StationID: station.ID, TenantID: station.TenantID, State: "legacy", OwnershipStartedAt: station.CreatedAt}, nil
	}
	return lifecycle, err
}

func ensureOwnershipHistory(tx *gorm.DB, lifecycle models.DeviceLifecycle, station models.Station) error {
	var count int64
	if err := tx.Model(&models.DeviceOwnershipHistory{}).Where("station_id = ? AND tenant_id = ?", station.ID, station.TenantID).Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return nil
	}
	return tx.Create(&models.DeviceOwnershipHistory{StationID: station.ID, TenantID: station.TenantID, Location: strings.TrimSpace(station.Location), StartedAt: lifecycle.OwnershipStartedAt, ActorID: lifecycle.ActorID, Reason: lifecycle.Reason}).Error
}

func GetDeviceLifecycle(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}
	var station models.Station
	if err := lifecycleStationQuery(c, database.DB).Where("id = ?", strings.TrimSpace(c.Param("id"))).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
		return
	}
	lifecycle, err := loadDeviceLifecycle(database.DB, station)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load device lifecycle"})
		return
	}
	eventsPage, eventsPageSize := boundedNamedPageQuery(c, "events", 20, 100)
	eventsQuery := database.DB.Model(&models.DeviceLifecycleEvent{}).Where("station_id = ? AND tenant_id = ?", station.ID, station.TenantID)
	var eventsTotal int64
	if err := eventsQuery.Count(&eventsTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count lifecycle history"})
		return
	}
	var events []models.DeviceLifecycleEvent
	if err := eventsQuery.Order("created_at DESC, id DESC").Offset((eventsPage - 1) * eventsPageSize).Limit(eventsPageSize).Find(&events).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load lifecycle history"})
		return
	}
	ownershipPage, ownershipPageSize := boundedNamedPageQuery(c, "ownership", 20, 100)
	ownershipQuery := database.DB.Model(&models.DeviceOwnershipHistory{}).Where("station_id = ? AND tenant_id = ?", station.ID, station.TenantID)
	var ownershipTotal int64
	if err := ownershipQuery.Count(&ownershipTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count ownership history"})
		return
	}
	var history []models.DeviceOwnershipHistory
	if err := ownershipQuery.Order("started_at DESC, id DESC").Offset((ownershipPage - 1) * ownershipPageSize).Limit(ownershipPageSize).Find(&history).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load ownership history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"station": station, "lifecycle": lifecycle, "events": events, "ownership_history": history,
		"events_pagination":    gin.H{"total": eventsTotal, "page": eventsPage, "page_size": eventsPageSize, "pages": paginationPages(eventsTotal, eventsPageSize)},
		"ownership_pagination": gin.H{"total": ownershipTotal, "page": ownershipPage, "page_size": ownershipPageSize, "pages": paginationPages(ownershipTotal, ownershipPageSize)},
		"contract_note":        "Lifecycle actions are versioned and append an immutable event. Activation requires a fresh physical heartbeat after delivery.",
	})
}

type lifecycleInput struct {
	TargetLocation string `json:"target_location"`
	Reason         string `json:"reason" binding:"required"`
	QR             string `json:"qr"`
}

func UpdateDeviceLifecycle(c *gin.Context) {
	if !requireStationManager(c) {
		return
	}
	action := strings.TrimSpace(c.Param("action"))
	if action != "delivery" && action != "activate" && action != "disable" && action != "resume" && action != "relocate" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid lifecycle action"})
		return
	}
	var input lifecycleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Reason, input.TargetLocation = strings.TrimSpace(input.Reason), strings.TrimSpace(input.TargetLocation)
	input.QR = strings.TrimSpace(input.QR)
	if input.Reason == "" || len(input.Reason) > 1000 || action == "relocate" && (input.TargetLocation == "" || len(input.TargetLocation) > 100) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid lifecycle fields"})
		return
	}
	if err := ValidateFieldDeviceQR(c, c.Param("id"), input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	var saved models.DeviceLifecycle
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := lifecycleStationQuery(c, tx).Where("id = ?", strings.TrimSpace(c.Param("id"))).First(&station).Error; err != nil {
			return &supplyHTTPError{status: http.StatusNotFound, message: "Device not found"}
		}
		lifecycle, err := loadDeviceLifecycle(tx, station)
		if err != nil {
			return err
		}
		if lifecycle.ID == "" {
			lifecycle.State, lifecycle.Revision = lifecycleState(lifecycle.State), 0
			lifecycle.ActorID, lifecycle.Reason = c.GetString("user_id"), "Imported legacy lifecycle"
			if err := tx.Create(&lifecycle).Error; err != nil {
				return err
			}
		}
		previousState := lifecycleState(lifecycle.State)
		switch action {
		case "delivery":
			if previousState == "active" || previousState == "disabled" {
				return &supplyHTTPError{status: http.StatusConflict, message: "Device cannot be delivered from its current state"}
			}
			lifecycle.State = "delivered"
		case "activate":
			if previousState != "delivered" {
				return &supplyHTTPError{status: http.StatusConflict, message: "Device must be delivered before activation"}
			}
			if station.LastSeen == nil || !station.LastSeen.After(lifecycle.UpdatedAt) {
				return &supplyHTTPError{status: http.StatusConflict, message: "Fresh physical heartbeat required before activation"}
			}
			lifecycle.State = "active"
		case "disable":
			if previousState == "disabled" {
				return &supplyHTTPError{status: http.StatusConflict, message: "Device is already disabled"}
			}
			lifecycle.State = "disabled"
		case "resume":
			if previousState != "disabled" {
				return &supplyHTTPError{status: http.StatusConflict, message: "Device must be disabled before resuming"}
			}
			lifecycle.State = "delivered"
		case "relocate":
			if strings.TrimSpace(station.Location) == input.TargetLocation {
				return &supplyHTTPError{status: http.StatusConflict, message: "Device is already at this location"}
			}
			var current models.DeviceOwnershipHistory
			if err := tx.Where("station_id = ? AND tenant_id = ? AND ended_at IS NULL", station.ID, station.TenantID).Order("started_at DESC").First(&current).Error; err == nil {
				now := time.Now().UTC()
				if err := tx.Model(&current).Updates(map[string]interface{}{"ended_at": now}).Error; err != nil {
					return err
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			station.Location = input.TargetLocation
			if err := tx.Save(&station).Error; err != nil {
				return err
			}
			if err := tx.Create(&models.DeviceOwnershipHistory{StationID: station.ID, TenantID: station.TenantID, Location: input.TargetLocation, StartedAt: time.Now().UTC(), ActorID: c.GetString("user_id"), Reason: input.Reason}).Error; err != nil {
				return err
			}
		}
		lifecycle.Revision++
		lifecycle.ActorID, lifecycle.Reason = c.GetString("user_id"), input.Reason
		if err := tx.Save(&lifecycle).Error; err != nil {
			return err
		}
		if err := ensureOwnershipHistory(tx, lifecycle, station); err != nil {
			return err
		}
		if err := tx.Create(&models.DeviceLifecycleEvent{StationID: station.ID, TenantID: station.TenantID, Action: action, ActorID: c.GetString("user_id"), Reason: input.Reason}).Error; err != nil {
			return err
		}
		saved = lifecycle
		return nil
	})
	if err != nil {
		writeSupplyError(c, err, "Failed to update device lifecycle")
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), strings.TrimSpace(c.Param("id")), saved.TenantID, "device_lifecycle_updated", "success", action)
	c.JSON(http.StatusOK, saved)
}
