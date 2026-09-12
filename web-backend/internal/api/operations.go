package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var operationTransitions = map[string][]string{
	"open":        {"assigned"},
	"assigned":    {"in_progress"},
	"in_progress": {"resolved"},
	"resolved":    {"closed", "open"},
	"closed":      {"open"},
}

func isValidOperationTransition(current, next string) bool {
	for _, candidate := range operationTransitions[current] {
		if candidate == next {
			return true
		}
	}
	return false
}

func canManageOperations(role string) bool {
	return role == "admin" || role == "super_admin"
}

func defaultOperationSetting(tenantID, locationID string) models.OperationSetting {
	return models.OperationSetting{TenantID: tenantID, LocationID: locationID, DelaySeconds: models.OperationDefaultAlertDelaySeconds, RecoverySeconds: models.OperationDefaultRecoverySeconds, EscalationSeconds: models.OperationDefaultEscalationSeconds, ReminderSeconds: models.OperationDefaultReminderSeconds}
}

func operationSettingsForVisible(c *gin.Context, stations []models.Station) ([]models.OperationSetting, error) {
	if !database.DB.Migrator().HasTable(&models.OperationSetting{}) {
		return []models.OperationSetting{}, nil
	}
	seen := map[string]bool{}
	settings := make([]models.OperationSetting, 0, len(stations))
	for _, station := range stations {
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" || seen[locationID] {
			continue
		}
		seen[locationID] = true
		setting := defaultOperationSetting(station.TenantID, locationID)
		if err := operationTenantQuery(c, database.DB.Model(&models.OperationSetting{})).Where("location_id = ?", locationID).First(&setting).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		settings = append(settings, setting)
	}
	return settings, nil
}

func recordOperationAudit(tx *gorm.DB, c *gin.Context, tenantID, action, resource, metadata string) error {
	return tx.Create(&models.AuditLog{UserID: strings.TrimSpace(c.GetString("user_id")), TenantID: tenantID, Action: action, Resource: resource, Status: "success", IPAddress: c.ClientIP(), UserAgent: c.GetHeader("User-Agent"), Metadata: metadata}).Error
}

func operationTenantQuery(c *gin.Context, query *gorm.DB) *gorm.DB {
	if c.GetString("user_role") == "super_admin" {
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			return query.Where("tenant_id = ?", tenantID)
		}
		return query
	}
	return query.Where("tenant_id = ?", GetTenantID(c))
}

func syncOperationAlerts(c *gin.Context) error {
	var stations []models.Station
	query := operationTenantQuery(c, database.DB.Model(&models.Station{}))
	if err := query.Where("deleted_at IS NULL").Find(&stations).Error; err != nil {
		return err
	}
	now := time.Now()
	for _, station := range stations {
		bad := strings.EqualFold(strings.TrimSpace(station.Status), "offline") || strings.EqualFold(strings.TrimSpace(station.Status), "error") || strings.EqualFold(strings.TrimSpace(station.Status), "maintenance")
		if station.LastSeen == nil || now.Sub(*station.LastSeen) > 2*time.Minute {
			bad = true
		}
		var alert models.OperationAlert
		find := database.DB.Where("tenant_id = ? AND device_id = ? AND kind = ? AND source = ? AND status <> ?", station.TenantID, station.ID, "offline", "device", "resolved").First(&alert)
		if bad {
			if find.Error == nil {
				continue
			}
			if !errors.Is(find.Error, gorm.ErrRecordNotFound) {
				return find.Error
			}
			alert = models.OperationAlert{TenantID: station.TenantID, LocationID: strings.TrimSpace(station.Location), LocationName: strings.TrimSpace(station.Location), DeviceID: station.ID, DeviceName: station.Name, Kind: "offline", Source: "device", Status: "open", Reason: "设备心跳超时"}
			if err := database.DB.Create(&alert).Error; err != nil {
				return err
			}
			continue
		}
		if find.Error == nil {
			resolvedAt := now
			if err := database.DB.Model(&alert).Updates(map[string]interface{}{"status": "resolved", "resolved_at": resolvedAt}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func ListOperations(c *gin.Context) {
	if err := syncOperationAlerts(c); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to refresh operation alerts"})
		return
	}
	var alerts []models.OperationAlert
	alertsQuery := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{})).Order("updated_at DESC").Limit(1000)
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		alertsQuery = alertsQuery.Where("status = ?", status)
	}
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		alertsQuery = alertsQuery.Where("location_id = ?", locationID)
	}
	if err := alertsQuery.Find(&alerts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation alerts"})
		return
	}

	var tickets []models.OperationTicket
	ticketsQuery := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Order("updated_at DESC").Limit(1000)
	if status := strings.TrimSpace(c.Query("ticket_status")); status != "" {
		ticketsQuery = ticketsQuery.Where("status = ?", status)
	}
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		ticketsQuery = ticketsQuery.Where("location_id = ?", locationID)
	}
	if err := ticketsQuery.Find(&tickets).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation tickets"})
		return
	}

	var stations []models.Station
	if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("deleted_at IS NULL").Order("name ASC").Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation devices"})
		return
	}
	settings, err := operationSettingsForVisible(c, stations)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation settings"})
		return
	}
	var users []models.User
	if err := operationTenantQuery(c, database.DB.Model(&models.User{})).Select("id, email, role").Where("deleted_at IS NULL AND role <> ?", "super_admin").Order("email ASC").Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation assignees"})
		return
	}
	assignees := make([]gin.H, 0, len(users))
	for _, user := range users {
		username := strings.TrimSpace(user.Email)
		if at := strings.Index(username, "@"); at > 0 {
			username = username[:at]
		}
		assignees = append(assignees, gin.H{"id": user.ID, "username": username, "role": user.Role})
	}
	c.JSON(http.StatusOK, gin.H{"alerts": alerts, "tickets": tickets, "stations": stations, "assignees": assignees, "settings": settings})
}

func UpdateOperationSettings(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		LocationID        string `json:"location_id"`
		DelaySeconds      int    `json:"delay_seconds"`
		RecoverySeconds   int    `json:"recovery_seconds"`
		EscalationSeconds int    `json:"escalation_seconds"`
		ReminderSeconds   int    `json:"reminder_seconds"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid operation settings"})
		return
	}
	input.LocationID = strings.TrimSpace(input.LocationID)
	if input.LocationID == "" || input.DelaySeconds < 1 || input.DelaySeconds > 86400 || input.RecoverySeconds < 1 || input.RecoverySeconds > 86400 || input.EscalationSeconds < 0 || input.EscalationSeconds > 86400 || input.ReminderSeconds < 60 || input.ReminderSeconds > 86400 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Operation setting values are outside allowed bounds"})
		return
	}
	var station models.Station
	if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("location = ? AND deleted_at IS NULL", input.LocationID).First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Location not found"})
		return
	}
	setting := models.OperationSetting{TenantID: station.TenantID, LocationID: input.LocationID, DelaySeconds: input.DelaySeconds, RecoverySeconds: input.RecoverySeconds, EscalationSeconds: input.EscalationSeconds, ReminderSeconds: input.ReminderSeconds, UpdatedBy: strings.TrimSpace(c.GetString("user_id"))}
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "location_id"}}, DoUpdates: clause.AssignmentColumns([]string{"delay_seconds", "recovery_seconds", "escalation_seconds", "reminder_seconds", "updated_by", "updated_at"})}).Create(&setting).Error; err != nil {
			return err
		}
		return recordOperationAudit(tx, c, setting.TenantID, "operation_settings_updated", setting.LocationID, fmt.Sprintf("{\"delay_seconds\":%d}", setting.DelaySeconds))
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update operation settings"})
		return
	}
	c.JSON(http.StatusOK, setting)
}

type operationTicketInput struct {
	DeviceID    string `json:"device_id" binding:"required"`
	Title       string `json:"title" binding:"required"`
	Description string `json:"description" binding:"required"`
	Source      string `json:"source" binding:"required"`
	AlertID     string `json:"alert_id"`
}

func CreateOperationTicket(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input operationTicketInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	input.Source = strings.TrimSpace(input.Source)
	if input.Title == "" || len(input.Title) > 200 || input.Description == "" || len(input.Description) > 2000 || (input.Source != "device" && input.Source != "simulation") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid operation ticket fields"})
		return
	}
	var station models.Station
	stationQuery := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("id = ? AND deleted_at IS NULL", strings.TrimSpace(input.DeviceID))
	if err := stationQuery.First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Device not found"})
		return
	}
	if input.Source == "simulation" && station.Type != "simulation" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
		return
	}
	if input.Source == "device" && station.Type == "simulation" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Source does not match device"})
		return
	}
	actorID := c.GetString("user_id")
	ticket := models.OperationTicket{TenantID: station.TenantID, LocationID: strings.TrimSpace(station.Location), LocationName: strings.TrimSpace(station.Location), DeviceID: station.ID, DeviceName: station.Name, Source: input.Source, Title: input.Title, Description: input.Description, Status: "open", CreatedByID: actorID}
	if strings.TrimSpace(input.AlertID) != "" {
		var alert models.OperationAlert
		if err := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{})).Where("id = ? AND device_id = ?", strings.TrimSpace(input.AlertID), station.ID).First(&alert).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Alert not found"})
			return
		}
		ticket.AlertID = &alert.ID
	}
	if err := database.DB.Create(&ticket).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create operation ticket"})
		return
	}
	LogSecurityEvent(c, actorID, "", ticket.TenantID, "operation_ticket_created", "success", ticket.ID)
	c.JSON(http.StatusCreated, ticket)
}

func UpdateOperationTicketStatus(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Status = strings.TrimSpace(input.Status)
	var ticket models.OperationTicket
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("id = ?", c.Param("id")).First(&ticket).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation ticket not found"})
		return
	}
	if !isValidOperationTransition(ticket.Status, input.Status) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid operation ticket transition"})
		return
	}
	if (input.Status == "in_progress" || input.Status == "resolved") && ticket.AssigneeID == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Assign a member before progressing the ticket"})
		return
	}
	if err := database.DB.Model(&ticket).Update("status", input.Status).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update operation ticket"})
		return
	}
	ticket.Status = input.Status
	c.JSON(http.StatusOK, ticket)
}

func AssignOperationTicket(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		UserID string `json:"user_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var ticket models.OperationTicket
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("id = ?", c.Param("id")).First(&ticket).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation ticket not found"})
		return
	}
	var assignee models.User
	if err := operationTenantQuery(c, database.DB.Model(&models.User{})).Where("id = ? AND deleted_at IS NULL", strings.TrimSpace(input.UserID)).First(&assignee).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Assignee not found"})
		return
	}
	if assignee.Role == "super_admin" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid assignee"})
		return
	}
	if err := database.DB.Model(&ticket).Updates(map[string]interface{}{"assignee_id": assignee.ID, "status": gorm.Expr("CASE WHEN status = 'open' THEN 'assigned' ELSE status END")}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to assign operation ticket"})
		return
	}
	ticket.AssigneeID = &assignee.ID
	if ticket.Status == "open" {
		ticket.Status = "assigned"
	}
	c.JSON(http.StatusOK, ticket)
}

func AcknowledgeOperationAlert(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var alert models.OperationAlert
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{})).Where("id = ?", c.Param("id")).First(&alert).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation alert not found"})
		return
	}
	actorID := c.GetString("user_id")
	if err := database.DB.Model(&alert).Updates(map[string]interface{}{"status": "acknowledged", "acknowledged_by": actorID}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to acknowledge operation alert"})
		return
	}
	alert.Status = "acknowledged"
	alert.AcknowledgedBy = &actorID
	c.JSON(http.StatusOK, alert)
}

func SilenceOperationAlert(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Until  string `json:"until" binding:"required"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	until, err := time.Parse(time.RFC3339, strings.TrimSpace(input.Until))
	if err != nil || until.Before(time.Now()) || until.After(time.Now().Add(30*24*time.Hour)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid silence deadline"})
		return
	}
	var alert models.OperationAlert
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{})).Where("id = ?", c.Param("id")).First(&alert).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation alert not found"})
		return
	}
	if err := database.DB.Model(&alert).Updates(map[string]interface{}{"silence_until": until, "reason": strings.TrimSpace(input.Reason)}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to silence operation alert"})
		return
	}
	alert.SilenceUntil = &until
	alert.Reason = strings.TrimSpace(input.Reason)
	c.JSON(http.StatusOK, alert)
}
