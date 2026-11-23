package api

import (
	"net/http"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
)

var operationDeviceEventTypes = []string{
	"maintenance.fault", "print.failed", "print.observed.failed", "printer.warning", "printer.error",
	"device.ready", "device.offline", "device.fault",
}

func operationFeedTenantNames(c *gin.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string)
	if c.GetString("user_role") != "super_admin" || len(ids) == 0 {
		return names, nil
	}
	var tenants []models.Tenant
	if err := database.DB.WithContext(c.Request.Context()).Select("id", "name").Find(&tenants, "id IN ?", ids).Error; err != nil {
		return nil, err
	}
	for _, tenant := range tenants {
		names[tenant.ID] = tenant.Name
	}
	return names, nil
}

type operationDeviceEvent struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	TenantName string    `json:"tenant_name,omitempty"`
	DeviceID   string    `json:"device_id"`
	DeviceName string    `json:"device_name"`
	Location   string    `json:"location"`
	EventType  string    `json:"event_type"`
	Message    string    `json:"message"`
	CreatedAt  time.Time `json:"created_at"`
}

func listOperationDeviceEvents(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看设备事件"})
		return
	}
	rows, total, err := operationDeviceEventPage(c)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取设备事件失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": rows, "total": total})
}

func operationDeviceEventPage(c *gin.Context) ([]operationDeviceEvent, int64, error) {
	_, pageSize := boundedNamedPageQuery(c, "notification", 20, 100)
	db := database.DB.WithContext(c.Request.Context())
	query := operationTenantQuery(c, db.Model(&models.DeviceRecord{})).
		Where("status = ? AND event_type IN ?", models.DeviceRecordStatusAccepted, operationDeviceEventTypes)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var records []models.DeviceRecord
	if err := query.Order("created_at DESC, id DESC").Offset((operationNotificationPage(c) - 1) * pageSize).Limit(pageSize).Find(&records).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]operationDeviceEvent, 0, len(records))
	if len(records) == 0 {
		return rows, total, nil
	}
	deviceIDs := make([]string, 0, len(records))
	tenantIDs := make([]string, 0, len(records))
	for _, record := range records {
		deviceIDs = append(deviceIDs, record.DeviceID)
		tenantIDs = append(tenantIDs, record.TenantID)
	}
	var stations []models.Station
	if err := operationTenantQuery(c, db.Model(&models.Station{})).Select("id", "tenant_id", "name", "location").
		Find(&stations, "id IN ?", deviceIDs).Error; err != nil {
		return nil, 0, err
	}
	stationByID := make(map[string]models.Station, len(stations))
	for _, station := range stations {
		stationByID[station.ID] = station
	}
	names, err := operationFeedTenantNames(c, tenantIDs)
	if err != nil {
		return nil, 0, err
	}
	for _, record := range records {
		station := stationByID[record.DeviceID]
		message, _ := stationRecordMessage(record)
		row := operationDeviceEvent{ID: record.ID, TenantID: record.TenantID, TenantName: names[record.TenantID], DeviceID: record.DeviceID,
			EventType: record.EventType, Message: message, CreatedAt: record.CreatedAt}
		if station.TenantID == record.TenantID {
			row.DeviceName, row.Location = station.Name, station.Location
		}
		rows = append(rows, row)
	}
	return rows, total, nil
}
