package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var serviceRequestTransitions = map[string]map[string]string{
	"submitted": {"confirm": "confirmed", "reject": "rejected", "cancel": "cancelled"},
	"confirmed": {"ship": "shipped", "cancel": "cancelled"},
	"shipped":   {"receive": "received", "cancel": "cancelled"},
	"received":  {},
	"rejected":  {},
	"cancelled": {},
}

func serviceRequestStatus(current, action string) (string, bool) {
	next, ok := serviceRequestTransitions[current][action]
	return next, ok
}

func canManageService(role string) bool {
	return role == "admin" || role == "super_admin"
}

func serviceSource(value string) bool {
	return value == "device" || value == "simulation"
}

func serviceSourceForStation(station models.Station) string {
	if strings.EqualFold(strings.TrimSpace(station.Type), "simulation") {
		return "simulation"
	}
	return "device"
}

func serviceLocation(station models.Station) (string, string) {
	location := strings.TrimSpace(station.Location)
	if location == "" {
		return "unassigned", "未设置位置"
	}
	return location, location
}

func latestServiceWarranty(tenantID, deviceID, source string) (*models.ServiceWarranty, error) {
	var warranty models.ServiceWarranty
	if err := database.DB.Where("tenant_id = ? AND device_id = ? AND source = ?", tenantID, deviceID, source).Order("revision DESC").First(&warranty).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &warranty, nil
}

func warrantyStatus(warranty *models.ServiceWarranty, now time.Time) string {
	if warranty == nil {
		return "unknown"
	}
	today := now.UTC().Format("2006-01-02")
	if today < warranty.StartDate {
		return "upcoming"
	}
	if today > warranty.EndDate {
		return "expired"
	}
	return "active"
}

func ListServiceRecords(c *gin.Context) {
	if err := listServiceRecords(c, strings.TrimSpace(c.Param("id")) != ""); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service record not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch service records"})
	}
}

func listServiceRecords(c *gin.Context, detail bool) error {
	source := strings.TrimSpace(c.DefaultQuery("source", "device"))
	if !serviceSource(source) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service source"})
		return nil
	}
	locationFilter := strings.TrimSpace(c.Query("location_id"))
	deviceFilter := strings.TrimSpace(c.Query("device_id"))
	if pathID := strings.TrimSpace(c.Param("id")); pathID != "" {
		deviceFilter = pathID
	}
	var stations []models.Station
	query := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("deleted_at IS NULL")
	if deviceFilter != "" {
		query = query.Where("id = ?", deviceFilter)
	}
	if err := query.Order("name ASC").Find(&stations).Error; err != nil {
		return err
	}
	devices := make([]gin.H, 0, len(stations))
	locationsByID := map[string]gin.H{}
	var detailStation *models.Station
	var detailDevice gin.H
	for _, station := range stations {
		if serviceSourceForStation(station) != source {
			continue
		}
		locationID, locationName := serviceLocation(station)
		if locationFilter != "" && locationFilter != locationID {
			continue
		}
		locationsByID[locationID] = gin.H{"id": locationID, "name": locationName}
		warranty, err := latestServiceWarranty(station.TenantID, station.ID, source)
		if err != nil {
			return err
		}
		device := gin.H{
			"device_id": station.ID, "device_name": station.Name, "device_serial": station.Serial, "location_id": locationID, "location_name": locationName,
			"model": station.Type, "source": source, "current": true, "warranty": warranty, "warranty_status": warrantyStatus(warranty, time.Now().UTC()),
		}
		devices = append(devices, device)
		if detail && station.ID == deviceFilter {
			stationCopy, deviceCopy := station, device
			detailStation, detailDevice = &stationCopy, deviceCopy
		}
	}

	var serviceRequests []models.ServiceRequest
	requestQuery := operationTenantQuery(c, database.DB.Model(&models.ServiceRequest{})).Where("source = ?", source).Order("created_at DESC")
	if locationFilter != "" {
		requestQuery = requestQuery.Where("location_id = ?", locationFilter)
	}
	if deviceFilter != "" {
		requestQuery = requestQuery.Where("device_id = ?", deviceFilter)
	}
	if err := requestQuery.Find(&serviceRequests).Error; err != nil {
		return err
	}
	requests := make([]gin.H, 0, len(serviceRequests))
	for _, request := range serviceRequests {
		var events []models.ServiceRequestEvent
		if err := database.DB.Where("request_id = ?", request.ID).Order("created_at ASC").Find(&events).Error; err != nil {
			return err
		}
		requests = append(requests, gin.H{"id": request.ID, "tenant_id": request.TenantID, "location_id": request.LocationID, "device_id": request.DeviceID, "model": request.Model, "source": request.Source, "paper": request.Paper, "ribbon": request.Ribbon, "reason": request.Reason, "status": request.Status, "revision": request.Revision, "created_at": request.CreatedAt, "updated_at": request.UpdatedAt, "history": events})
	}
	if detail {
		if detailStation != nil {
			return writeServiceDevice(c, *detailStation, source, detailDevice, locationsByID, requests)
		}
		return gorm.ErrRecordNotFound
	}
	c.JSON(http.StatusOK, gin.H{"source": source, "locations": orderedServiceLocations(locationsByID), "devices": devices, "device_total": len(devices), "requests": requests, "total": len(requests), "page": 1, "page_size": 50})
	return nil
}

func orderedServiceLocations(values map[string]gin.H) []gin.H {
	locations := make([]gin.H, 0, len(values))
	for _, value := range values {
		locations = append(locations, value)
	}
	// The UI sorts the small list after normalization; keeping the backend output
	// deterministic is unnecessary for correctness and avoids locale assumptions.
	return locations
}

func writeServiceDevice(c *gin.Context, station models.Station, source string, device gin.H, locations map[string]gin.H, requests []gin.H) error {
	var history []models.ServiceWarranty
	if err := database.DB.Where("tenant_id = ? AND device_id = ? AND source = ?", station.TenantID, station.ID, source).Order("revision DESC").Find(&history).Error; err != nil {
		return err
	}
	c.JSON(http.StatusOK, gin.H{"source": source, "locations": orderedServiceLocations(locations), "device": device, "devices": []gin.H{device}, "device_total": 1, "warranty_history": history, "warranty_total": len(history), "requests": requests, "total": len(requests), "page": 1, "page_size": 50})
	return nil
}

type serviceWarrantyInput struct {
	DeviceID         string `json:"device_id" binding:"required"`
	Source           string `json:"source" binding:"required"`
	StartDate        string `json:"start_date" binding:"required"`
	EndDate          string `json:"end_date" binding:"required"`
	ContactName      string `json:"contact_name"`
	ContactEmail     string `json:"contact_email"`
	ContactPhone     string `json:"contact_phone"`
	Notes            string `json:"notes"`
	Reason           string `json:"reason" binding:"required"`
	ExpectedRevision int    `json:"expected_revision"`
}

func SaveServiceWarranty(c *gin.Context) {
	if !canManageService(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input serviceWarrantyInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	input.Source = strings.TrimSpace(input.Source)
	input.StartDate = strings.TrimSpace(input.StartDate)
	input.EndDate = strings.TrimSpace(input.EndDate)
	input.Reason = strings.TrimSpace(input.Reason)
	if !serviceSource(input.Source) || input.Reason == "" || len(input.Reason) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid warranty fields"})
		return
	}
	start, startErr := time.Parse("2006-01-02", input.StartDate)
	end, endErr := time.Parse("2006-01-02", input.EndDate)
	if startErr != nil || endErr != nil || start.After(end) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid warranty date range"})
		return
	}
	if input.ContactEmail != "" && !regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`).MatchString(strings.TrimSpace(input.ContactEmail)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid contact email"})
		return
	}
	var station models.Station
	if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("id = ? AND deleted_at IS NULL", input.DeviceID).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
		return
	}
	if serviceSourceForStation(station) != input.Source {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
		return
	}
	old, err := latestServiceWarranty(station.TenantID, station.ID, input.Source)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read warranty history"})
		return
	}
	currentRevision := 0
	if old != nil {
		currentRevision = old.Revision
	}
	if input.ExpectedRevision != currentRevision {
		c.JSON(http.StatusConflict, gin.H{"error": "Stale warranty revision"})
		return
	}
	locationID, _ := serviceLocation(station)
	warranty := models.ServiceWarranty{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, Source: input.Source, StartDate: input.StartDate, EndDate: input.EndDate, ContactName: strings.TrimSpace(input.ContactName), ContactEmail: strings.TrimSpace(input.ContactEmail), ContactPhone: strings.TrimSpace(input.ContactPhone), Notes: strings.TrimSpace(input.Notes), Revision: currentRevision + 1, ActorID: c.GetString("user_id"), Reason: input.Reason}
	if err := database.DB.Create(&warranty).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save warranty"})
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", station.TenantID, "service_warranty_saved", "success", warranty.ID)
	c.JSON(http.StatusCreated, warranty)
}

type serviceRequestInput struct {
	LocationID string `json:"location_id"`
	DeviceID   string `json:"device_id"`
	Model      string `json:"model" binding:"required"`
	Source     string `json:"source" binding:"required"`
	Paper      int    `json:"paper"`
	Ribbon     int    `json:"ribbon"`
	Reason     string `json:"reason" binding:"required"`
}

func CreateServiceRequest(c *gin.Context) {
	if !canManageService(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input serviceRequestInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.LocationID, input.DeviceID, input.Model, input.Source, input.Reason = strings.TrimSpace(input.LocationID), strings.TrimSpace(input.DeviceID), strings.TrimSpace(input.Model), strings.TrimSpace(input.Source), strings.TrimSpace(input.Reason)
	if !serviceSource(input.Source) || input.Model == "" || len(input.Model) > 100 || input.Reason == "" || len(input.Reason) > 1000 || input.Paper < 0 || input.Ribbon < 0 || input.Paper == 0 && input.Ribbon == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service request fields"})
		return
	}
	var station models.Station
	if input.DeviceID != "" {
		if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("id = ? AND deleted_at IS NULL", input.DeviceID).First(&station).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
			return
		}
		if serviceSourceForStation(station) != input.Source {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
			return
		}
		input.Model = station.Type
		input.LocationID, _ = serviceLocation(station)
	} else if input.LocationID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Location is required"})
		return
	}
	tenantID := GetTenantID(c)
	if station.ID == "" {
		locationQuery := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("deleted_at IS NULL")
		if input.LocationID == "unassigned" {
			locationQuery = locationQuery.Where("location IS NULL OR TRIM(location) = ''")
		} else {
			locationQuery = locationQuery.Where("location = ?", input.LocationID)
		}
		if err := locationQuery.Order("id ASC").First(&station).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "Location not found"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate location"})
			return
		}
	}
	if c.GetString("user_role") == "super_admin" && station.ID != "" {
		tenantID = station.TenantID
	}
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Operator context is required"})
		return
	}
	var deviceID *string
	if input.DeviceID != "" {
		deviceID = &input.DeviceID
	}
	request := models.ServiceRequest{TenantID: tenantID, LocationID: input.LocationID, DeviceID: deviceID, Model: input.Model, Source: input.Source, Paper: input.Paper, Ribbon: input.Ribbon, Reason: input.Reason, Status: "submitted", Revision: 1, CreatedByID: c.GetString("user_id")}
	if err := database.DB.Create(&request).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create service request"})
		return
	}
	event := models.ServiceRequestEvent{TenantID: tenantID, RequestID: request.ID, Action: "submitted", Status: request.Status, ActorID: c.GetString("user_id"), Reason: input.Reason}
	if err := database.DB.Create(&event).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record service request history"})
		return
	}
	c.JSON(http.StatusCreated, request)
}

func UpdateServiceRequestStatus(c *gin.Context) {
	if !canManageService(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Action    string `json:"action"`
		Reason    string `json:"reason" binding:"required"`
		Reference string `json:"reference"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Action, input.Reason, input.Reference = strings.TrimSpace(input.Action), strings.TrimSpace(input.Reason), strings.TrimSpace(input.Reference)
	if input.Action == "" || input.Reason == "" || len(input.Reason) > 1000 || len(input.Reference) > 256 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service transition fields"})
		return
	}
	var request models.ServiceRequest
	if err := operationTenantQuery(c, database.DB.Model(&models.ServiceRequest{})).Where("id = ?", c.Param("id")).First(&request).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Service request not found"})
		return
	}
	next, ok := serviceRequestStatus(request.Status, input.Action)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service request transition"})
		return
	}
	request.Status, request.Revision = next, request.Revision+1
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.ServiceRequest{}).Where("id = ? AND revision = ?", request.ID, request.Revision-1).Updates(map[string]interface{}{"status": request.Status, "revision": request.Revision}).Error; err != nil {
			return err
		}
		return tx.Create(&models.ServiceRequestEvent{TenantID: request.TenantID, RequestID: request.ID, Action: input.Action, Status: request.Status, ActorID: c.GetString("user_id"), Reason: input.Reason, Reference: input.Reference}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update service request"})
		return
	}
	c.JSON(http.StatusOK, request)
}
