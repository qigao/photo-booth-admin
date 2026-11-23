package api

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type operationAttachmentObjectStore interface {
	GeneratePresignedPutURL(context.Context, string, string) (string, error)
	GeneratePresignedAttachmentGetURL(context.Context, string) (string, error)
	Stat(context.Context, string) (storage.ObjectInfo, error)
}

var operationAttachmentStorage operationAttachmentObjectStore

func SetOperationAttachmentStorage(store operationAttachmentObjectStore) {
	operationAttachmentStorage = store
}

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
		scopeKey := strings.TrimSpace(station.TenantID) + "\x00" + locationID
		if locationID == "" || seen[scopeKey] {
			continue
		}
		seen[scopeKey] = true
		setting := defaultOperationSetting(station.TenantID, locationID)
		var stored models.OperationSetting
		if err := operationTenantQuery(c, database.DB.Model(&models.OperationSetting{})).Where("tenant_id = ? AND location_id = ?", station.TenantID, locationID).First(&stored).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
		} else {
			setting = stored
		}
		settings = append(settings, setting)
	}
	return settings, nil
}

func recordOperationAudit(tx *gorm.DB, c *gin.Context, tenantID, action, resource, metadata string) error {
	return tx.Create(&models.AuditLog{UserID: strings.TrimSpace(c.GetString("user_id")), TenantID: tenantID, Action: action, Resource: resource, Status: "success", IPAddress: c.ClientIP(), UserAgent: c.GetHeader("User-Agent"), Metadata: metadata}).Error
}

func recordOperationTicketEvent(tx *gorm.DB, ticket models.OperationTicket, actorID, action, reason string) error {
	if !tx.Migrator().HasTable(&models.OperationTicketEvent{}) {
		return nil
	}
	return tx.Create(&models.OperationTicketEvent{TenantID: ticket.TenantID, TicketID: ticket.ID, ActorID: strings.TrimSpace(actorID), Action: action, Reason: strings.TrimSpace(reason)}).Error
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

func operationSettingFor(c *gin.Context, tenantID, locationID string) models.OperationSetting {
	setting := defaultOperationSetting(tenantID, locationID)
	if !database.DB.Migrator().HasTable(&models.OperationSetting{}) {
		return setting
	}
	var stored models.OperationSetting
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationSetting{})).Where("tenant_id = ? AND location_id = ?", tenantID, locationID).First(&stored).Error; err == nil {
		setting = stored
	}
	return setting
}

func operationNotification(c *gin.Context, alert models.OperationAlert, kind, key string, now time.Time) error {
	notification, err := insertOperationNotification(database.DB, alert, kind, key, now)
	if notification != nil {
		broadcastOperationNotificationToRealtime(*notification, alert)
	}
	return err
}

func insertOperationNotification(db *gorm.DB, alert models.OperationAlert, kind, key string, now time.Time) (*models.OperationNotification, error) {
	if !db.Migrator().HasTable(&models.OperationNotification{}) {
		return nil, nil
	}
	notification := models.OperationNotification{TenantID: alert.TenantID, LocationID: alert.LocationID, AlertID: alert.ID, Kind: kind, DedupeKey: alert.ID + ":" + key, CreatedAt: now}
	result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&notification)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &notification, nil
}

type operationNotificationView struct {
	ID         string                `json:"id"`
	TenantID   string                `json:"tenant_id"`
	TenantName string                `json:"tenant_name,omitempty"`
	LocationID string                `json:"location_id"`
	AlertID    string                `json:"alert_id"`
	Kind       string                `json:"kind"`
	CreatedAt  time.Time             `json:"created_at"`
	ReadAt     *time.Time            `json:"read_at,omitempty"`
	Alert      models.OperationAlert `json:"alert"`
}

func operationNotificationPage(c *gin.Context) int {
	page, err := strconv.Atoi(strings.TrimSpace(c.Query("notification_page")))
	if err != nil || page < 1 {
		return 1
	}
	if page > 100000 {
		return 100000
	}
	return page
}

func operationNotificationsForVisible(c *gin.Context, limit int) ([]operationNotificationView, int, int, error) {
	if !database.DB.Migrator().HasTable(&models.OperationNotification{}) {
		return []operationNotificationView{}, 0, 0, nil
	}
	if limit < 1 || limit > 500 {
		limit = 100
	}
	baseQuery := operationTenantQuery(c, database.DB.Model(&models.OperationNotification{}))
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		baseQuery = baseQuery.Where("location_id = ?", locationID)
	}
	var totalCount int64
	if err := baseQuery.Session(&gorm.Session{}).Count(&totalCount).Error; err != nil {
		return nil, 0, 0, err
	}

	// The response is intentionally bounded, but the alert-bar badge must not
	// undercount older unread rows that fall beyond the first page. Count unread
	// rows independently from the page query and keep the user scope in both
	// statements.
	unreadQuery := baseQuery.Session(&gorm.Session{})
	readQuery := database.DB.Model(&models.OperationNotificationRead{}).
		Select("1").
		Where("operation_notification_reads.notification_id = operation_notifications.id").
		Where("operation_notification_reads.user_id = ?", strings.TrimSpace(c.GetString("user_id")))
	var unreadCount int64
	if err := unreadQuery.Where("NOT EXISTS (?)", readQuery).Count(&unreadCount).Error; err != nil {
		return nil, 0, 0, err
	}

	page := operationNotificationPage(c)
	query := baseQuery.Order("created_at DESC, id DESC").Offset((page - 1) * limit).Limit(limit)
	var notifications []models.OperationNotification
	if err := query.Find(&notifications).Error; err != nil {
		return nil, 0, 0, err
	}
	alertIDs := make([]string, 0, len(notifications))
	rowIDs := make([]string, 0, len(notifications))
	tenantIDs := make([]string, 0, len(notifications))
	for _, notification := range notifications {
		alertIDs = append(alertIDs, notification.AlertID)
		rowIDs = append(rowIDs, notification.ID)
		tenantIDs = append(tenantIDs, notification.TenantID)
	}
	var alerts []models.OperationAlert
	if len(alertIDs) != 0 {
		if err := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{})).Where("id IN ?", alertIDs).Find(&alerts).Error; err != nil {
			return nil, 0, 0, err
		}
	}
	alertByID := make(map[string]models.OperationAlert, len(alerts))
	for _, alert := range alerts {
		alertByID[alert.ID] = alert
	}
	var reads []models.OperationNotificationRead
	if len(rowIDs) != 0 {
		if err := database.DB.Where("notification_id IN ? AND user_id = ?", rowIDs, strings.TrimSpace(c.GetString("user_id"))).Find(&reads).Error; err != nil {
			return nil, 0, 0, err
		}
	}
	readByID := make(map[string]time.Time, len(reads))
	for _, read := range reads {
		readByID[read.NotificationID] = read.ReadAt
	}
	tenantNames, err := operationFeedTenantNames(c, tenantIDs)
	if err != nil {
		return nil, 0, 0, err
	}
	rows := make([]operationNotificationView, 0, len(notifications))
	for _, notification := range notifications {
		alert, ok := alertByID[notification.AlertID]
		if !ok || alert.TenantID != notification.TenantID {
			continue
		}
		row := operationNotificationView{ID: notification.ID, TenantID: notification.TenantID, TenantName: tenantNames[notification.TenantID],
			LocationID: notification.LocationID, AlertID: notification.AlertID, Kind: notification.Kind, CreatedAt: notification.CreatedAt, Alert: alert}
		if readAt, ok := readByID[notification.ID]; ok {
			row.ReadAt = &readAt
		}
		rows = append(rows, row)
	}
	return rows, int(unreadCount), int(totalCount), nil
}

func syncOperationAlerts(c *gin.Context) error {
	return syncOperationAlertsAt(c, time.Now())
}

// SyncAllOperationAlerts is used by the server evaluator. The HTTP endpoint
// also invokes the same evaluator so the UI remains immediately consistent.
func SyncAllOperationAlerts() error {
	c := &gin.Context{Request: httptest.NewRequest(http.MethodGet, "/api/v1/operator/operations", nil)}
	c.Set("user_role", "super_admin")
	c.Set("user_id", "system:operations")
	return syncOperationAlerts(c)
}

func syncOperationAlertsAt(c *gin.Context, now time.Time) error {
	var stations []models.Station
	query := operationTenantQuery(c, database.DB.Model(&models.Station{}))
	if err := query.Where("deleted_at IS NULL").Find(&stations).Error; err != nil {
		return err
	}
	for _, station := range stations {
		bad := strings.EqualFold(strings.TrimSpace(station.Status), "offline") || strings.EqualFold(strings.TrimSpace(station.Status), "error") || strings.EqualFold(strings.TrimSpace(station.Status), "maintenance")
		if station.LastSeen == nil || now.Sub(*station.LastSeen) > 2*time.Minute {
			bad = true
		}
		locationID := strings.TrimSpace(station.Location)
		source := "device"
		if station.Type == "simulation" {
			source = "simulation"
		}
		setting := operationSettingFor(c, station.TenantID, locationID)
		if database.DB.Migrator().HasTable(&models.OperationCondition{}) {
			var condition models.OperationCondition
			conditionQuery := database.DB.Where("tenant_id = ? AND location_id = ? AND device_id = ? AND source = ? AND kind = ?", station.TenantID, locationID, station.ID, source, "offline")
			findCondition := conditionQuery.First(&condition)
			if errors.Is(findCondition.Error, gorm.ErrRecordNotFound) {
				condition = models.OperationCondition{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, Source: source, Kind: "offline", LastAt: now}
			} else if findCondition.Error != nil {
				return findCondition.Error
			}
			if !condition.LastAt.IsZero() && (now.Before(condition.LastAt) || now.Sub(condition.LastAt) > 10*time.Minute) {
				condition.BadSince = nil
				condition.GoodSince = nil
			}
			condition.LastAt = now
			if bad {
				if condition.BadSince == nil {
					condition.BadSince = &now
				}
				condition.GoodSince = nil
			} else {
				condition.BadSince = nil
				if condition.GoodSince == nil {
					condition.GoodSince = &now
				}
			}
			if err := database.DB.Save(&condition).Error; err != nil {
				return err
			}
			if condition.BadSince != nil && now.Sub(*condition.BadSince) < time.Duration(setting.DelaySeconds)*time.Second {
				continue
			}
			if !bad && condition.GoodSince != nil && now.Sub(*condition.GoodSince) < time.Duration(setting.RecoverySeconds)*time.Second {
				continue
			}
		}
		var alert models.OperationAlert
		find := database.DB.Where("tenant_id = ? AND device_id = ? AND kind = ? AND source = ? AND status <> ?", station.TenantID, station.ID, "offline", source, "resolved").First(&alert)
		if bad {
			if find.Error == nil {
				if setting.EscalationSeconds > 0 && now.Sub(alert.CreatedAt) >= time.Duration(setting.EscalationSeconds)*time.Second {
					if err := operationNotification(c, alert, "escalated", "escalated", now); err != nil {
						return err
					}
					if setting.ReminderSeconds > 0 {
						bucket := int((now.Sub(alert.CreatedAt) - time.Duration(setting.EscalationSeconds)*time.Second) / (time.Duration(setting.ReminderSeconds) * time.Second))
						if bucket > 0 && bucket < 100 {
							if err := operationNotification(c, alert, "reminder", fmt.Sprintf("reminder:%d", bucket), now); err != nil {
								return err
							}
						}
					}
				}
				continue
			}
			if !errors.Is(find.Error, gorm.ErrRecordNotFound) {
				return find.Error
			}
			alert = models.OperationAlert{TenantID: station.TenantID, LocationID: locationID, LocationName: locationID, DeviceID: station.ID, DeviceName: station.Name, Kind: "offline", Source: source, Status: "open", Reason: "设备心跳超时", CreatedAt: now, UpdatedAt: now}
			if err := database.DB.Create(&alert).Error; err != nil {
				return err
			}
			if err := operationNotification(c, alert, "opened", "opened", now); err != nil {
				return err
			}
			continue
		}
		if find.Error == nil && !bad {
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
	alertsQuery := operationTenantQuery(c, database.DB.Model(&models.OperationAlert{}))
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		alertsQuery = alertsQuery.Where("status = ?", status)
	}
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		alertsQuery = alertsQuery.Where("location_id = ?", locationID)
	}
	alertsPage, alertsPageSize := boundedNamedPageQuery(c, "alerts", 20, 100)
	var alertsTotal int64
	if err := alertsQuery.Count(&alertsTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation alerts"})
		return
	}
	if err := alertsQuery.Order("updated_at DESC, id DESC").Offset((alertsPage - 1) * alertsPageSize).Limit(alertsPageSize).Find(&alerts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation alerts"})
		return
	}

	var tickets []models.OperationTicket
	ticketsQuery := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{}))
	if status := strings.TrimSpace(c.Query("ticket_status")); status != "" {
		ticketsQuery = ticketsQuery.Where("status = ?", status)
	}
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		ticketsQuery = ticketsQuery.Where("location_id = ?", locationID)
	}
	ticketsPage, ticketsPageSize := boundedNamedPageQuery(c, "tickets", 20, 100)
	var ticketsTotal int64
	if err := ticketsQuery.Count(&ticketsTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation tickets"})
		return
	}
	if err := ticketsQuery.Order("updated_at DESC, id DESC").Offset((ticketsPage - 1) * ticketsPageSize).Limit(ticketsPageSize).Find(&tickets).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation tickets"})
		return
	}

	stationsPage, stationsPageSize := boundedNamedPageQuery(c, "stations", 100, 100)
	stationsQuery := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("deleted_at IS NULL")
	var stationsTotal int64
	if err := stationsQuery.Count(&stationsTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation devices"})
		return
	}
	var stations []models.Station
	if err := stationsQuery.Order("name ASC, id ASC").Offset((stationsPage - 1) * stationsPageSize).Limit(stationsPageSize).Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation devices"})
		return
	}
	settings, err := operationSettingsForVisible(c, stations)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation settings"})
		return
	}
	assigneesPage, assigneesPageSize := boundedNamedPageQuery(c, "assignees", 100, 100)
	assigneesQuery := operationTenantQuery(c, database.DB.Model(&models.User{})).Where("deleted_at IS NULL AND role <> ?", "super_admin")
	var assigneesTotal int64
	if err := assigneesQuery.Count(&assigneesTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation assignees"})
		return
	}
	var users []models.User
	if err := assigneesQuery.Select("id, email, role").Order("email ASC, id ASC").Offset((assigneesPage - 1) * assigneesPageSize).Limit(assigneesPageSize).Find(&users).Error; err != nil {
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
	_, notificationPageSize := boundedNamedPageQuery(c, "notification", 100, 100)
	notifications, unreadNotifications, notificationTotal, err := operationNotificationsForVisible(c, notificationPageSize)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation notifications"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"alerts": alerts, "tickets": tickets, "stations": stations, "assignees": assignees, "settings": settings, "notifications": notifications, "unread_notifications": unreadNotifications, "notification_page": operationNotificationPage(c), "notification_page_size": notificationPageSize, "notification_total": notificationTotal, "pagination": gin.H{
		"alerts":    gin.H{"total": alertsTotal, "page": alertsPage, "page_size": alertsPageSize, "pages": paginationPages(alertsTotal, alertsPageSize)},
		"tickets":   gin.H{"total": ticketsTotal, "page": ticketsPage, "page_size": ticketsPageSize, "pages": paginationPages(ticketsTotal, ticketsPageSize)},
		"stations":  gin.H{"total": stationsTotal, "page": stationsPage, "page_size": stationsPageSize, "pages": paginationPages(stationsTotal, stationsPageSize)},
		"assignees": gin.H{"total": assigneesTotal, "page": assigneesPage, "page_size": assigneesPageSize, "pages": paginationPages(assigneesTotal, assigneesPageSize)},
	}})
}

// ListOperationNotifications is the read-only feed used by the global alert
// bar. It deliberately does not run syncOperationAlerts: reading a badge or
// opening the modal must not mutate alert state. The daemon and the full
// operations page remain responsible for evaluating fresh device observations.
func ListOperationNotifications(c *gin.Context) {
	if c.Query("feed") == "events" {
		listOperationDeviceEvents(c)
		return
	}
	_, pageSize := boundedNamedPageQuery(c, "notification", 100, 100)
	notifications, unreadNotifications, notificationTotal, err := operationNotificationsForVisible(c, pageSize)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation notifications"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"notifications": notifications, "unread_notifications": unreadNotifications, "notification_page": operationNotificationPage(c), "notification_page_size": pageSize, "notification_total": notificationTotal, "notification_pages": paginationPages(int64(notificationTotal), pageSize)})
}

func ReadOperationNotification(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	if !database.DB.Migrator().HasTable(&models.OperationNotification{}) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation notification not found"})
		return
	}
	var notification models.OperationNotification
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationNotification{})).Where("id = ?", c.Param("id")).First(&notification).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation notification not found"})
		return
	}
	read := models.OperationNotificationRead{NotificationID: notification.ID, UserID: strings.TrimSpace(c.GetString("user_id")), ReadAt: time.Now()}
	if err := database.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&read).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to mark notification read"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": notification.ID, "read": true, "read_at": read.ReadAt})
}

func UpdateOperationSettings(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		TenantID          string `json:"tenant_id"`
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
	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" {
		tenantID = strings.TrimSpace(input.TenantID)
		if tenantID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Operator is required for platform-wide settings"})
			return
		}
	}
	var station models.Station
	if err := operationTenantQuery(c, database.DB.Model(&models.Station{})).Where("tenant_id = ? AND location = ? AND deleted_at IS NULL", tenantID, input.LocationID).First(&station).Error; err != nil {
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
	QR          string `json:"qr"`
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
	input.QR = strings.TrimSpace(input.QR)
	if input.Title == "" || len(input.Title) > 200 || input.Description == "" || len(input.Description) > 2000 || (input.Source != "device" && input.Source != "simulation") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid operation ticket fields"})
		return
	}
	if err := ValidateFieldDeviceQR(c, input.DeviceID, input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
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
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&ticket).Error; err != nil {
			return err
		}
		return recordOperationTicketEvent(tx, ticket, actorID, "created", ticket.Description)
	}); err != nil {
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
		Reason string `json:"reason"`
		QR     string `json:"qr"`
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
	if err := ValidateFieldDeviceQR(c, ticket.DeviceID, input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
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
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ticket).Update("status", input.Status).Error; err != nil {
			return err
		}
		return recordOperationTicketEvent(tx, ticket, c.GetString("user_id"), "status_changed", input.Reason)
	}); err != nil {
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
		Reason string `json:"reason"`
		QR     string `json:"qr"`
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
	if err := ValidateFieldDeviceQR(c, ticket.DeviceID, input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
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
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ticket).Updates(map[string]interface{}{"assignee_id": assignee.ID, "status": gorm.Expr("CASE WHEN status = 'open' THEN 'assigned' ELSE status END")}).Error; err != nil {
			return err
		}
		return recordOperationTicketEvent(tx, ticket, c.GetString("user_id"), "assigned", input.Reason)
	}); err != nil {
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

type operationTicketDetail struct {
	models.OperationTicket
	History              []models.OperationTicketEvent `json:"history"`
	Attachments          []models.OperationAttachment  `json:"attachments"`
	HistoryPagination    gin.H                         `json:"history_pagination"`
	AttachmentPagination gin.H                         `json:"attachment_pagination"`
}

func operationTicketForRequest(c *gin.Context) (models.OperationTicket, bool) {
	var ticket models.OperationTicket
	if err := operationTenantQuery(c, database.DB.Model(&models.OperationTicket{})).Where("id = ?", c.Param("id")).First(&ticket).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation ticket not found"})
		return ticket, false
	}
	return ticket, true
}

func GetOperationTicket(c *gin.Context) {
	ticket, ok := operationTicketForRequest(c)
	if !ok {
		return
	}
	detail := operationTicketDetail{OperationTicket: ticket, History: []models.OperationTicketEvent{}, Attachments: []models.OperationAttachment{}}
	historyPage, historyPageSize := boundedNamedPageQuery(c, "history", 20, 100)
	if database.DB.Migrator().HasTable(&models.OperationTicketEvent{}) {
		query := database.DB.Model(&models.OperationTicketEvent{}).Where("tenant_id = ? AND ticket_id = ?", ticket.TenantID, ticket.ID)
		var total int64
		if err := query.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation ticket history"})
			return
		}
		if err := query.Order("created_at DESC, id DESC").Offset((historyPage - 1) * historyPageSize).Limit(historyPageSize).Find(&detail.History).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation ticket history"})
			return
		}
		detail.HistoryPagination = gin.H{"total": total, "page": historyPage, "page_size": historyPageSize, "pages": paginationPages(total, historyPageSize)}
	} else {
		detail.HistoryPagination = gin.H{"total": 0, "page": historyPage, "page_size": historyPageSize, "pages": 0}
	}
	attachmentPage, attachmentPageSize := boundedNamedPageQuery(c, "attachment", 20, 100)
	if database.DB.Migrator().HasTable(&models.OperationAttachment{}) {
		query := database.DB.Model(&models.OperationAttachment{}).Where("tenant_id = ? AND ticket_id = ? AND status = ?", ticket.TenantID, ticket.ID, "ready")
		var total int64
		if err := query.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count operation ticket attachments"})
			return
		}
		if err := query.Select("id, tenant_id, ticket_id, name, mime, size, created_at").Order("created_at DESC, id DESC").Offset((attachmentPage - 1) * attachmentPageSize).Limit(attachmentPageSize).Find(&detail.Attachments).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch operation ticket attachments"})
			return
		}
		detail.AttachmentPagination = gin.H{"total": total, "page": attachmentPage, "page_size": attachmentPageSize, "pages": paginationPages(total, attachmentPageSize)}
	} else {
		detail.AttachmentPagination = gin.H{"total": 0, "page": attachmentPage, "page_size": attachmentPageSize, "pages": 0}
	}
	c.JSON(http.StatusOK, detail)
}

func AddOperationTicketNote(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	ticket, ok := operationTicketForRequest(c)
	if !ok {
		return
	}
	var input struct {
		Note string `json:"note" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Note) == "" || len(input.Note) > 2000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid ticket note"})
		return
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ticket).Update("updated_at", time.Now()).Error; err != nil {
			return err
		}
		return recordOperationTicketEvent(tx, ticket, c.GetString("user_id"), "note_added", input.Note)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add ticket note"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"ticket_id": ticket.ID, "note": strings.TrimSpace(input.Note)})
}

func AddOperationTicketAttachment(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	ticket, ok := operationTicketForRequest(c)
	if !ok {
		return
	}
	if operationAttachmentStorage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "RustFS attachment storage is unavailable"})
		return
	}
	var input struct {
		Name   string `json:"name" binding:"required"`
		MIME   string `json:"mime" binding:"required"`
		Size   int64  `json:"size" binding:"required"`
		SHA256 string `json:"sha256" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid attachment"})
		return
	}
	name := strings.TrimSpace(input.Name)
	name = strings.Map(func(r rune) rune {
		if r == '\\' || r == '/' || r == '"' || r < 32 {
			return '_'
		}
		return r
	}, name)
	if name == "" || len(name) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid attachment name"})
		return
	}
	switch input.MIME {
	case "image/png", "image/jpeg", "application/pdf":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported attachment type"})
		return
	}
	if input.Size <= 0 || input.Size > 2*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid attachment size"})
		return
	}
	digest := strings.ToLower(strings.TrimSpace(input.SHA256))
	digestBytes, err := hex.DecodeString(digest)
	if err != nil || len(digestBytes) != 32 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid attachment digest"})
		return
	}
	var existing models.OperationAttachment
	err = database.DB.Where("tenant_id = ? AND ticket_id = ? AND digest = ?", ticket.TenantID, ticket.ID, digest).First(&existing).Error
	if err == nil {
		if existing.StorageKey == "" {
			c.JSON(http.StatusConflict, gin.H{"error": "Legacy attachment requires a separate migration"})
			return
		}
		if existing.Status == "ready" {
			c.JSON(http.StatusOK, gin.H{"attachment": existing})
			return
		}
		uploadURL, signErr := operationAttachmentStorage.GeneratePresignedPutURL(c.Request.Context(), existing.StorageKey, existing.MIME)
		if signErr != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create attachment upload URL"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"attachment": existing, "upload_url": uploadURL, "content_type": existing.MIME})
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to inspect attachments"})
		return
	}
	var count int64
	if err := database.DB.Model(&models.OperationAttachment{}).Where("tenant_id = ? AND ticket_id = ?", ticket.TenantID, ticket.ID).Count(&count).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to inspect attachments"})
		return
	}
	var total int64
	if err := database.DB.Model(&models.OperationAttachment{}).Where("tenant_id = ? AND ticket_id = ?", ticket.TenantID, ticket.ID).Select("COALESCE(SUM(size), 0)").Scan(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to inspect attachments"})
		return
	}
	if count >= 10 || total+input.Size > 20*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Attachment limit exceeded"})
		return
	}
	attachment := models.OperationAttachment{
		ID: models.NewID(), TenantID: ticket.TenantID, TicketID: ticket.ID,
		Name: name, MIME: input.MIME, Size: int(input.Size), Digest: digest,
		Body: []byte{}, Status: "pending",
	}
	attachment.StorageKey = fmt.Sprintf("operators/%s/operations/%s/attachments/%s/%s", ticket.TenantID, ticket.ID, attachment.ID, name)
	uploadURL, err := operationAttachmentStorage.GeneratePresignedPutURL(c.Request.Context(), attachment.StorageKey, attachment.MIME)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create attachment upload URL"})
		return
	}
	if err := database.DB.Create(&attachment).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save attachment upload session"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"attachment": attachment, "upload_url": uploadURL, "content_type": attachment.MIME})
}

func CompleteOperationTicketAttachment(c *gin.Context) {
	if !canManageOperations(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	ticket, ok := operationTicketForRequest(c)
	if !ok {
		return
	}
	if operationAttachmentStorage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "RustFS attachment storage is unavailable"})
		return
	}
	var attachment models.OperationAttachment
	if err := database.DB.Where("id = ? AND tenant_id = ? AND ticket_id = ?", c.Param("attachment_id"), ticket.TenantID, ticket.ID).First(&attachment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Attachment upload session not found"})
		return
	}
	if attachment.Status == "ready" {
		c.JSON(http.StatusOK, attachment)
		return
	}
	if attachment.Status != "pending" || attachment.StorageKey == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "Invalid attachment upload state"})
		return
	}
	info, err := operationAttachmentStorage.Stat(c.Request.Context(), attachment.StorageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Uploaded attachment object not found"})
		return
	}
	if info.Size != int64(attachment.Size) || info.ContentType != attachment.MIME {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Uploaded attachment metadata does not match session"})
		return
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&attachment).Update("status", "ready").Error; err != nil {
			return err
		}
		if err := tx.Model(&ticket).Update("updated_at", time.Now()).Error; err != nil {
			return err
		}
		return recordOperationTicketEvent(tx, ticket, c.GetString("user_id"), "attachment_added", attachment.Name)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to finalize attachment"})
		return
	}
	c.JSON(http.StatusCreated, attachment)
}

func GetOperationAttachment(c *gin.Context) {
	if operationAttachmentStorage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "RustFS attachment storage is unavailable"})
		return
	}
	var attachment models.OperationAttachment
	query := operationTenantQuery(c, database.DB.Model(&models.OperationAttachment{})).Where("id = ? AND status = ?", c.Param("id"), "ready")
	if err := query.First(&attachment).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Operation attachment not found"})
		return
	}
	if attachment.StorageKey == "" {
		c.JSON(http.StatusConflict, gin.H{"error": "Legacy attachment requires a separate migration"})
		return
	}
	downloadURL, err := operationAttachmentStorage.GeneratePresignedAttachmentGetURL(c.Request.Context(), attachment.StorageKey)
	if err != nil || strings.TrimSpace(downloadURL) == "" {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create attachment download URL"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"url": downloadURL, "file_name": attachment.Name})
}
