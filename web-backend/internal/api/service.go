package api

import (
	"errors"
	"fmt"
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

type serviceCustody struct {
	ID        string
	StartedAt time.Time
	EndedAt   *time.Time
}

func currentServiceCustody(station models.Station) (serviceCustody, error) {
	var history models.DeviceOwnershipHistory
	err := database.DB.Where("station_id = ? AND tenant_id = ? AND ended_at IS NULL", station.ID, station.TenantID).Order("started_at DESC, id DESC").First(&history).Error
	if err == nil {
		return serviceCustody{ID: history.ID, StartedAt: history.StartedAt, EndedAt: history.EndedAt}, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return serviceCustody{}, err
	}
	return serviceCustody{ID: fmt.Sprintf("legacy:%d", station.CreatedAt.UTC().UnixNano()), StartedAt: station.CreatedAt.UTC()}, nil
}

func serviceWarrantyScope(query *gorm.DB, custodyID string) *gorm.DB {
	if strings.HasPrefix(custodyID, "legacy:") {
		return query.Where("custody_id = ? OR custody_id = ''", custodyID)
	}
	return query.Where("custody_id = ?", custodyID)
}

func latestServiceWarranty(tenantID, deviceID, source, custodyID string) (*models.ServiceWarranty, error) {
	var warranty models.ServiceWarranty
	query := database.DB.Where("tenant_id = ? AND device_id = ? AND source = ?", tenantID, deviceID, source)
	if custodyID != "" {
		query = serviceWarrantyScope(query, custodyID)
	}
	if err := query.Order("revision DESC").First(&warranty).Error; err != nil {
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
	devicesPage, devicesPageSize := boundedNamedPageQuery(c, "devices", 20, 100)
	requestsPage, requestsPageSize := boundedNamedPageQuery(c, "requests", 20, 100)
	requestEventsPage, requestEventsPageSize := boundedNamedPageQuery(c, "request_events", 20, 100)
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
		custody, err := currentServiceCustody(station)
		if err != nil {
			return err
		}
		warranty, err := latestServiceWarranty(station.TenantID, station.ID, source, custody.ID)
		if err != nil {
			return err
		}
		device := gin.H{
			"device_id": station.ID, "device_name": station.Name, "device_serial": station.Serial, "location_id": locationID, "location_name": locationName,
			"model": station.Type, "source": source, "current": true, "custody_id": custody.ID, "warranty": warranty, "warranty_status": warrantyStatus(warranty, time.Now().UTC()),
		}
		links, candidates, err := serviceTicketContext(c, station.TenantID, locationID, "device", station.ID, station.ID, custody.ID, source)
		if err != nil {
			return err
		}
		device["ticket_links"], device["ticket_candidates"] = links, candidates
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
	var requestsTotal int64
	if err := requestQuery.Count(&requestsTotal).Error; err != nil {
		return err
	}
	if err := requestQuery.Offset((requestsPage - 1) * requestsPageSize).Limit(requestsPageSize).Find(&serviceRequests).Error; err != nil {
		return err
	}
	requests := make([]gin.H, 0, len(serviceRequests))
	for _, request := range serviceRequests {
		eventsQuery := database.DB.Model(&models.ServiceRequestEvent{}).Where("request_id = ?", request.ID)
		var eventsTotal int64
		if err := eventsQuery.Count(&eventsTotal).Error; err != nil {
			return err
		}
		var events []models.ServiceRequestEvent
		if err := eventsQuery.Order("created_at DESC, id DESC").Offset((requestEventsPage - 1) * requestEventsPageSize).Limit(requestEventsPageSize).Find(&events).Error; err != nil {
			return err
		}
		deviceID := ""
		if request.DeviceID != nil {
			deviceID = *request.DeviceID
		}
		links, candidates, err := serviceTicketContext(c, request.TenantID, request.LocationID, "request", request.ID, deviceID, request.CustodyID, request.Source)
		if err != nil {
			return err
		}
		requests = append(requests, gin.H{"id": request.ID, "tenant_id": request.TenantID, "location_id": request.LocationID, "device_id": request.DeviceID, "custody_id": request.CustodyID, "model": request.Model, "source": request.Source, "paper": request.Paper, "ribbon": request.Ribbon, "reason": request.Reason, "status": request.Status, "revision": request.Revision, "created_at": request.CreatedAt, "updated_at": request.UpdatedAt, "history": events, "history_pagination": gin.H{"total": eventsTotal, "page": requestEventsPage, "page_size": requestEventsPageSize, "pages": paginationPages(eventsTotal, requestEventsPageSize)}, "ticket_links": links, "ticket_candidates": candidates})
	}
	if detail {
		if detailStation != nil {
			return writeServiceDevice(c, *detailStation, source, detailDevice, locationsByID, requests, requestsTotal, requestsPage, requestsPageSize)
		}
		return gorm.ErrRecordNotFound
	}
	deviceTotal := len(devices)
	deviceStart := (devicesPage - 1) * devicesPageSize
	if deviceStart > deviceTotal {
		deviceStart = deviceTotal
	}
	deviceEnd := deviceStart + devicesPageSize
	if deviceEnd > deviceTotal {
		deviceEnd = deviceTotal
	}
	c.JSON(http.StatusOK, gin.H{"source": source, "locations": orderedServiceLocations(locationsByID), "devices": devices[deviceStart:deviceEnd], "device_total": deviceTotal, "requests": requests, "total": requestsTotal, "page": requestsPage, "page_size": requestsPageSize, "pagination": gin.H{"devices": gin.H{"total": deviceTotal, "page": devicesPage, "page_size": devicesPageSize, "pages": paginationPages(int64(deviceTotal), devicesPageSize)}, "requests": gin.H{"total": requestsTotal, "page": requestsPage, "page_size": requestsPageSize, "pages": paginationPages(requestsTotal, requestsPageSize)}}})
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

func writeServiceDevice(c *gin.Context, station models.Station, source string, device gin.H, locations map[string]gin.H, requests []gin.H, requestsTotal int64, requestsPage, requestsPageSize int) error {
	custody, err := currentServiceCustody(station)
	if err != nil {
		return err
	}
	var history []models.ServiceWarranty
	historyQuery := database.DB.Where("tenant_id = ? AND device_id = ? AND source = ?", station.TenantID, station.ID, source)
	historyQuery = serviceWarrantyScope(historyQuery, custody.ID)
	warrantyPage, warrantyPageSize := boundedNamedPageQuery(c, "warranty", 20, 100)
	var warrantyTotal int64
	if err := historyQuery.Model(&models.ServiceWarranty{}).Count(&warrantyTotal).Error; err != nil {
		return err
	}
	if err := historyQuery.Order("revision DESC").Offset((warrantyPage - 1) * warrantyPageSize).Limit(warrantyPageSize).Find(&history).Error; err != nil {
		return err
	}
	locationID, _ := serviceLocation(station)
	links, candidates, err := serviceTicketContext(c, station.TenantID, locationID, "device", station.ID, station.ID, custody.ID, source)
	if err != nil {
		return err
	}
	device["custody_id"], device["ticket_links"], device["ticket_candidates"] = custody.ID, links, candidates
	c.JSON(http.StatusOK, gin.H{"source": source, "locations": orderedServiceLocations(locations), "device": device, "devices": []gin.H{device}, "device_total": 1, "warranty_history": history, "warranty_total": warrantyTotal, "requests": requests, "total": requestsTotal, "page": requestsPage, "page_size": requestsPageSize, "pagination": gin.H{"warranty": gin.H{"total": warrantyTotal, "page": warrantyPage, "page_size": warrantyPageSize, "pages": paginationPages(warrantyTotal, warrantyPageSize)}, "requests": gin.H{"total": requestsTotal, "page": requestsPage, "page_size": requestsPageSize, "pages": paginationPages(requestsTotal, requestsPageSize)}}})
	return nil
}

func serviceTicketContext(c *gin.Context, tenantID, locationID, targetKind, targetID, deviceID, custodyID, source string) ([]gin.H, []gin.H, error) {
	links := []gin.H{}
	candidates := []gin.H{}
	if !database.DB.Migrator().HasTable(&models.OperationTicket{}) {
		return links, candidates, nil
	}
	ticketQuery := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("location_id = ? AND source = ?", locationID, source)
	if deviceID != "" {
		ticketQuery = ticketQuery.Where("device_id = ?", deviceID)
	}
	var tickets []models.OperationTicket
	if err := ticketQuery.Order("created_at DESC").Limit(100).Find(&tickets).Error; err != nil {
		return nil, nil, err
	}
	for _, ticket := range tickets {
		if deviceID != "" {
			belongs, err := ticketInServiceCustody(tenantID, deviceID, custodyID, ticket.CreatedAt)
			if err != nil {
				return nil, nil, err
			}
			if !belongs {
				continue
			}
		}
		candidates = append(candidates, gin.H{"id": ticket.ID, "title": ticket.Title, "status": ticket.Status})
	}
	if !database.DB.Migrator().HasTable(&models.ServiceTicketLink{}) {
		return links, candidates, nil
	}
	var records []models.ServiceTicketLink
	linkQuery := database.DB.Where("tenant_id = ? AND location_id = ? AND source = ? AND target_kind = ? AND target_id = ?", tenantID, locationID, source, targetKind, targetID)
	if custodyID != "" {
		if strings.HasPrefix(custodyID, "legacy:") {
			linkQuery = linkQuery.Where("custody_id = ? OR custody_id = ''", custodyID)
		} else {
			linkQuery = linkQuery.Where("custody_id = ?", custodyID)
		}
	}
	if err := linkQuery.Order("created_at DESC").Find(&records).Error; err != nil {
		return nil, nil, err
	}
	for _, record := range records {
		var ticket models.OperationTicket
		if err := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("id = ?", record.TicketID).First(&ticket).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return nil, nil, err
		}
		links = append(links, gin.H{"id": record.ID, "ticket_id": ticket.ID, "title": ticket.Title, "status": ticket.Status, "target_kind": record.TargetKind, "target_id": record.TargetID, "revision": record.Revision, "created_at": record.CreatedAt})
	}
	return links, candidates, nil
}

func ticketInServiceCustody(tenantID, deviceID, custodyID string, createdAt time.Time) (bool, error) {
	if custodyID == "" {
		return true, nil
	}
	var history models.DeviceOwnershipHistory
	if !strings.HasPrefix(custodyID, "legacy:") {
		if err := database.DB.Where("id = ? AND station_id = ? AND tenant_id = ?", custodyID, deviceID, tenantID).First(&history).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil
			}
			return false, err
		}
	} else {
		var station models.Station
		if err := database.DB.Where("id = ? AND tenant_id = ?", deviceID, tenantID).First(&station).Error; err != nil {
			return false, err
		}
		history.StartedAt = station.CreatedAt
	}
	if createdAt.Before(history.StartedAt) {
		return false, nil
	}
	return history.EndedAt == nil || createdAt.Before(*history.EndedAt), nil
}

type serviceWarrantyInput struct {
	DeviceID          string `json:"device_id" binding:"required"`
	Source            string `json:"source" binding:"required"`
	ExpectedCustodyID string `json:"expected_custody_id"`
	StartDate         string `json:"start_date" binding:"required"`
	EndDate           string `json:"end_date" binding:"required"`
	ContactName       string `json:"contact_name"`
	ContactEmail      string `json:"contact_email"`
	ContactPhone      string `json:"contact_phone"`
	Notes             string `json:"notes"`
	Reason            string `json:"reason" binding:"required"`
	ExpectedRevision  int    `json:"expected_revision"`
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
	input.ExpectedCustodyID = strings.TrimSpace(input.ExpectedCustodyID)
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
	custody, err := currentServiceCustody(station)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read device custody"})
		return
	}
	if input.ExpectedCustodyID != custody.ID {
		c.JSON(http.StatusConflict, gin.H{"error": "Stale device custody"})
		return
	}
	old, err := latestServiceWarranty(station.TenantID, station.ID, input.Source, custody.ID)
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
	warranty := models.ServiceWarranty{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, CustodyID: custody.ID, Source: input.Source, StartDate: input.StartDate, EndDate: input.EndDate, ContactName: strings.TrimSpace(input.ContactName), ContactEmail: strings.TrimSpace(input.ContactEmail), ContactPhone: strings.TrimSpace(input.ContactPhone), Notes: strings.TrimSpace(input.Notes), Revision: currentRevision + 1, ActorID: c.GetString("user_id"), Reason: input.Reason}
	if err := database.DB.Create(&warranty).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save warranty"})
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", station.TenantID, "service_warranty_saved", "success", warranty.ID)
	c.JSON(http.StatusCreated, warranty)
}

type serviceRequestInput struct {
	LocationID        string `json:"location_id"`
	DeviceID          string `json:"device_id"`
	ExpectedCustodyID string `json:"expected_custody_id"`
	Model             string `json:"model" binding:"required"`
	Source            string `json:"source" binding:"required"`
	Paper             int    `json:"paper"`
	Ribbon            int    `json:"ribbon"`
	Reason            string `json:"reason" binding:"required"`
	QR                string `json:"qr"`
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
	input.LocationID, input.DeviceID, input.ExpectedCustodyID, input.Model, input.Source, input.Reason = strings.TrimSpace(input.LocationID), strings.TrimSpace(input.DeviceID), strings.TrimSpace(input.ExpectedCustodyID), strings.TrimSpace(input.Model), strings.TrimSpace(input.Source), strings.TrimSpace(input.Reason)
	input.QR = strings.TrimSpace(input.QR)
	if !serviceSource(input.Source) || input.Model == "" || len(input.Model) > 100 || input.Reason == "" || len(input.Reason) > 1000 || input.Paper < 0 || input.Ribbon < 0 || input.Paper == 0 && input.Ribbon == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service request fields"})
		return
	}
	var station models.Station
	if input.DeviceID != "" {
		if err := ValidateFieldDeviceQR(c, input.DeviceID, input.QR); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
		if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("id = ? AND deleted_at IS NULL", input.DeviceID).First(&station).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
			return
		}
		if serviceSourceForStation(station) != input.Source {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
			return
		}
		custody, err := currentServiceCustody(station)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read device custody"})
			return
		}
		if input.ExpectedCustodyID != custody.ID {
			c.JSON(http.StatusConflict, gin.H{"error": "Stale device custody"})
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
	custodyID := "none"
	if input.DeviceID != "" {
		deviceID = &input.DeviceID
		custody, err := currentServiceCustody(station)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read device custody"})
			return
		}
		custodyID = custody.ID
	}
	request := models.ServiceRequest{TenantID: tenantID, LocationID: input.LocationID, DeviceID: deviceID, CustodyID: custodyID, Model: input.Model, Source: input.Source, Paper: input.Paper, Ribbon: input.Ribbon, Reason: input.Reason, Status: "submitted", Revision: 1, CreatedByID: c.GetString("user_id")}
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
		QR        string `json:"qr"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Action, input.Reason, input.Reference = strings.TrimSpace(input.Action), strings.TrimSpace(input.Reason), strings.TrimSpace(input.Reference)
	input.QR = strings.TrimSpace(input.QR)
	if input.Action == "" || input.Reason == "" || len(input.Reason) > 1000 || len(input.Reference) > 256 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service transition fields"})
		return
	}
	var request models.ServiceRequest
	if err := operationTenantQuery(c, database.DB.Model(&models.ServiceRequest{})).Where("id = ?", c.Param("id")).First(&request).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Service request not found"})
		return
	}
	if request.DeviceID != nil {
		if err := ValidateFieldDeviceQR(c, *request.DeviceID, input.QR); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
			return
		}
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

func LinkServiceTicket(c *gin.Context) {
	if !canManageService(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		DeviceID          string `json:"device_id"`
		RequestID         string `json:"request_id"`
		TicketID          string `json:"ticket_id" binding:"required"`
		Source            string `json:"source" binding:"required"`
		ExpectedRevision  int    `json:"expected_revision"`
		Reason            string `json:"reason" binding:"required"`
		ExpectedCustodyID string `json:"expected_custody_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ticket link"})
		return
	}
	input.DeviceID, input.RequestID, input.TicketID, input.Source, input.ExpectedCustodyID, input.Reason = strings.TrimSpace(input.DeviceID), strings.TrimSpace(input.RequestID), strings.TrimSpace(input.TicketID), strings.TrimSpace(input.Source), strings.TrimSpace(input.ExpectedCustodyID), strings.TrimSpace(input.Reason)
	if (input.DeviceID == "") == (input.RequestID == "") || !serviceSource(input.Source) || input.TicketID == "" || input.Reason == "" || len(input.Reason) > 1000 || input.ExpectedRevision < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Choose exactly one service target and provide a reason"})
		return
	}
	tenantID, locationID, targetID, targetKind, custodyID, currentRevision := "", "", "", "", "", 0
	var deviceID *string
	if input.DeviceID != "" {
		var station models.Station
		if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("id = ? AND deleted_at IS NULL", input.DeviceID).First(&station).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
			return
		}
		if serviceSourceForStation(station) != input.Source {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
			return
		}
		serviceLocationID, _ := serviceLocation(station)
		custody, err := currentServiceCustody(station)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read device custody"})
			return
		}
		tenantID, locationID, targetID, targetKind, custodyID = station.TenantID, serviceLocationID, station.ID, "device", custody.ID
		deviceID = &station.ID
		if input.ExpectedCustodyID != custody.ID {
			c.JSON(http.StatusConflict, gin.H{"error": "Stale device custody"})
			return
		}
		warranty, err := latestServiceWarranty(tenantID, station.ID, input.Source, custody.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read warranty revision"})
			return
		}
		if warranty != nil {
			currentRevision = warranty.Revision
		}
	} else {
		var request models.ServiceRequest
		if err := operationTenantQuery(c, database.DB.Model(&models.ServiceRequest{})).Where("id = ?", input.RequestID).First(&request).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service request not found"})
			return
		}
		if request.Source != input.Source {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match request"})
			return
		}
		tenantID, locationID, targetID, targetKind, custodyID, currentRevision = request.TenantID, request.LocationID, request.ID, "request", request.CustodyID, request.Revision
		deviceID = request.DeviceID
		if input.ExpectedCustodyID != custodyID {
			c.JSON(http.StatusConflict, gin.H{"error": "Stale service custody"})
			return
		}
	}
	if input.ExpectedRevision != currentRevision {
		c.JSON(http.StatusConflict, gin.H{"error": "Stale service revision"})
		return
	}
	var ticket models.OperationTicket
	ticketQuery := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("id = ? AND location_id = ? AND source = ?", input.TicketID, locationID, input.Source)
	if deviceID != nil {
		ticketQuery = ticketQuery.Where("device_id = ?", *deviceID)
	}
	if err := ticketQuery.First(&ticket).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Ticket not found for this service context"})
		return
	}
	if deviceID != nil {
		belongs, err := ticketInServiceCustody(tenantID, *deviceID, custodyID, ticket.CreatedAt)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate ticket custody"})
			return
		}
		if !belongs {
			c.JSON(http.StatusNotFound, gin.H{"error": "Ticket not found for this service context"})
			return
		}
	}
	link := models.ServiceTicketLink{TenantID: tenantID, LocationID: locationID, TargetKind: targetKind, TargetID: targetID, DeviceID: deviceID, CustodyID: custodyID, Source: input.Source, TicketID: ticket.ID, Revision: currentRevision, Reason: input.Reason, CreatedByID: c.GetString("user_id")}
	if database.DB.Migrator().HasTable(&models.ServiceTicketLink{}) {
		var existing models.ServiceTicketLink
		linkQuery := database.DB.Where("tenant_id = ? AND target_kind = ? AND target_id = ? AND ticket_id = ? AND source = ?", tenantID, targetKind, targetID, ticket.ID, input.Source)
		if strings.HasPrefix(custodyID, "legacy:") {
			linkQuery = linkQuery.Where("custody_id = ? OR custody_id = ''", custodyID)
		} else {
			linkQuery = linkQuery.Where("custody_id = ?", custodyID)
		}
		if err := linkQuery.First(&existing).Error; err == nil {
			c.JSON(http.StatusOK, gin.H{"id": existing.ID, "ticket_id": ticket.ID, "title": ticket.Title, "status": ticket.Status, "target_kind": targetKind, "target_id": targetID, "revision": existing.Revision, "created_at": existing.CreatedAt})
			return
		}
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&link).Error; err != nil {
			return err
		}
		return recordOperationAudit(tx, c, tenantID, "service_ticket_linked", link.ID, input.Reason)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to link service ticket"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": link.ID, "ticket_id": ticket.ID, "title": ticket.Title, "status": ticket.Status, "target_kind": targetKind, "target_id": targetID, "revision": link.Revision, "created_at": link.CreatedAt})
}
