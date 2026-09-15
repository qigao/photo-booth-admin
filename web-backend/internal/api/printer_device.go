package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type printerDeviceInput struct {
	TenantID       string `json:"tenant_id"`
	StoreID        string `json:"store_id"`
	Name           string `json:"name" binding:"required"`
	Identifier     string `json:"identifier" binding:"required"`
	ConnectionType string `json:"connection_type"`
	Endpoint       string `json:"endpoint"`
	DriverName     string `json:"driver_name"`
	Status         string `json:"status"`
	IsDefault      bool   `json:"is_default"`
	Config         string `json:"config"`
}

type printerDeviceUpdateInput struct {
	Name           *string `json:"name"`
	ConnectionType *string `json:"connection_type"`
	Endpoint       *string `json:"endpoint"`
	DriverName     *string `json:"driver_name"`
	Status         *string `json:"status"`
	IsDefault      *bool   `json:"is_default"`
	Config         *string `json:"config"`
}

type printerDeviceHeartbeatInput struct {
	Status *string `json:"status"`
}

func isValidPrinterDeviceHeartbeatStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case "active", "busy", "printing", "error", "offline":
		return true
	default:
		return false
	}
}

func canManagePrinterDevices(role string) bool {
	switch role {
	case "super_admin", "admin", "printer_store":
		return true
	default:
		return false
	}
}

func requirePrinterDeviceManager(c *gin.Context) bool {
	if canManagePrinterDevices(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func scopedPrinterDevices(c *gin.Context) *gorm.DB {
	query := database.DB.Model(&models.PrinterDevice{}).Preload("Store")
	role := c.GetString("user_role")
	switch role {
	case "super_admin":
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			query = query.Where("tenant_id = ?", tenantID)
		}
		if storeID := strings.TrimSpace(c.Query("store_id")); storeID != "" {
			query = query.Where("store_id = ?", storeID)
		}
	case "admin":
		query = query.Where("tenant_id = ?", GetTenantID(c))
		if storeID := strings.TrimSpace(c.Query("store_id")); storeID != "" {
			query = query.Where("store_id = ?", storeID)
		}
	default:
		query = query.Where("tenant_id = ? AND store_id = ?", GetTenantID(c), c.GetString("user_id"))
	}
	return query
}

func resolvePrinterDeviceOwnership(c *gin.Context, inputTenantID, inputStoreID string) (string, string, bool) {
	role := c.GetString("user_role")
	tenantID := GetTenantID(c)
	storeID := strings.TrimSpace(inputStoreID)

	if role == "super_admin" && strings.TrimSpace(inputTenantID) != "" {
		tenantID = strings.TrimSpace(inputTenantID)
	}

	if role == "printer_store" {
		storeID = c.GetString("user_id")
	}

	if tenantID == "" || storeID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id and store_id are required"})
		return "", "", false
	}

	var store models.User
	query := database.DB.Where("id = ? AND tenant_id = ? AND role = ?", storeID, tenantID, "printer_store")
	if err := query.First(&store).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid printer store"})
		return "", "", false
	}

	return tenantID, storeID, true
}

func setPrinterDeviceDefault(tx *gorm.DB, tenantID, storeID string, isDefault bool, exceptID string) error {
	if !isDefault {
		return nil
	}
	query := tx.Model(&models.PrinterDevice{}).
		Where("tenant_id = ? AND store_id = ?", tenantID, storeID)
	if strings.TrimSpace(exceptID) != "" {
		query = query.Where("id <> ?", exceptID)
	}
	return query.Update("is_default", false).Error
}

func ListPrinterDevices(c *gin.Context) {
	if !requirePrinterDeviceManager(c) {
		return
	}

	page, pageSize := boundedPageQuery(c, 20, 100)
	query := scopedPrinterDevices(c)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count printer devices"})
		return
	}
	var devices []models.PrinterDevice
	if err := query.Order("is_default DESC, created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&devices).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch printer devices"})
		return
	}
	if err := mqttsync.AttachStoredPrincipalsToPrinterDevices(database.DB, devices); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load printer MQTT credentials", "details": err.Error()})
		return
	}
	sanitizePrinterDevicesMQTT(devices)
	for index := range devices {
		devices[index].FieldQR = printerQR(devices[index].TenantID, devices[index].ID)
	}

	c.JSON(http.StatusOK, gin.H{"devices": devices, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

func CreatePrinterDevice(c *gin.Context) {
	if !requirePrinterDeviceManager(c) {
		return
	}

	var input printerDeviceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, storeID, ok := resolvePrinterDeviceOwnership(c, input.TenantID, input.StoreID)
	if !ok {
		return
	}

	device := models.PrinterDevice{
		TenantID:       tenantID,
		StoreID:        storeID,
		Name:           strings.TrimSpace(input.Name),
		Identifier:     strings.TrimSpace(input.Identifier),
		ConnectionType: strings.TrimSpace(input.ConnectionType),
		Endpoint:       strings.TrimSpace(input.Endpoint),
		DriverName:     strings.TrimSpace(input.DriverName),
		Status:         strings.TrimSpace(input.Status),
		IsDefault:      input.IsDefault,
		Config:         datatypes.JSON([]byte(input.Config)),
	}
	if device.ConnectionType == "" {
		device.ConnectionType = "web"
	}
	if device.Status == "" {
		device.Status = "active"
	}

	tx := database.DB.Begin()
	if err := setPrinterDeviceDefault(tx, tenantID, storeID, device.IsDefault, ""); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer defaults"})
		return
	}
	if err := tx.Create(&device).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to create printer device"})
		return
	}
	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save printer device"})
		return
	}
	principal, err := mqttsync.EnsurePrincipalForPrinterDevice(database.DB, device)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to prepare printer MQTT credentials"})
		return
	}
	if principal != nil {
		if err := mqttsync.SyncPrincipal(c.Request.Context(), database.DB, principal); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Printer device created but MQTT sync failed", "details": err.Error()})
			return
		}
		device.MQTT = principal
	}
	sanitizePrinterDeviceMQTT(&device)

	c.JSON(http.StatusCreated, gin.H{"device": device})
}

func UpdatePrinterDevice(c *gin.Context) {
	if !requirePrinterDeviceManager(c) {
		return
	}

	var device models.PrinterDevice
	if err := scopedPrinterDevices(c).Where("id = ?", c.Param("id")).First(&device).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Printer device not found"})
		return
	}

	var input printerDeviceUpdateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]interface{}{}
	if input.Name != nil {
		updates["name"] = strings.TrimSpace(*input.Name)
	}
	if input.ConnectionType != nil {
		updates["connection_type"] = strings.TrimSpace(*input.ConnectionType)
	}
	if input.Endpoint != nil {
		updates["endpoint"] = strings.TrimSpace(*input.Endpoint)
	}
	if input.DriverName != nil {
		updates["driver_name"] = strings.TrimSpace(*input.DriverName)
	}
	if input.Status != nil {
		updates["status"] = strings.TrimSpace(*input.Status)
	}
	if input.Config != nil {
		updates["config"] = datatypes.JSON([]byte(*input.Config))
	}
	if input.IsDefault != nil {
		updates["is_default"] = *input.IsDefault
	}

	tx := database.DB.Begin()
	if err := setPrinterDeviceDefault(tx, device.TenantID, device.StoreID, input.IsDefault != nil && *input.IsDefault, device.ID); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer defaults"})
		return
	}
	if err := tx.Model(&device).Updates(updates).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device"})
		return
	}
	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save printer device"})
		return
	}
	if err := scopedPrinterDevices(c).Where("id = ?", device.ID).First(&device).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload printer device"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Printer device updated"})
}

func DeletePrinterDevice(c *gin.Context) {
	if !requirePrinterDeviceManager(c) {
		return
	}
	var device models.PrinterDevice
	if err := scopedPrinterDevices(c).Select("id").Where("id = ?", c.Param("id")).First(&device).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Printer device not found"})
		return
	}

	if err := mqttsync.DeletePrincipalForOwner(c.Request.Context(), database.DB, models.MQTTPrincipalOwnerPrinter, device.ID); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to revoke printer MQTT credentials", "details": err.Error()})
		return
	}

	result := scopedPrinterDevices(c).Where("id = ?", device.ID).Delete(&models.PrinterDevice{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete printer device"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Printer device deleted"})
}

func HeartbeatPrinterDevice(c *gin.Context) {
	if !requirePrinterDeviceManager(c) {
		return
	}

	var device models.PrinterDevice
	if err := scopedPrinterDevices(c).Where("id = ?", c.Param("id")).First(&device).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Printer device not found"})
		return
	}

	var input printerDeviceHeartbeatInput
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	status := "active"
	if input.Status != nil {
		status = strings.TrimSpace(*input.Status)
		if !isValidPrinterDeviceHeartbeatStatus(status) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid printer device status"})
			return
		}
	}

	now := time.Now()
	if err := database.DB.Model(&device).Updates(map[string]interface{}{
		"status":    status,
		"last_seen": now,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device heartbeat"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"device_id": device.ID,
		"status":    status,
		"last_seen": now,
		"message":   "Printer device heartbeat recorded",
	})
}
