package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
)

// ListAuditLogs returns global audit logs (Super Admin only)
func ListAuditLogs(c *gin.Context) {
	if c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var logs []models.AuditLog
	var total int64

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	query := database.DB.Model(&models.AuditLog{})

	// Filters
	if tenantID := c.Query("tenant_id"); tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	userID := c.Query("user_id")
	if userID == "" {
		userID = c.Query("actor_id")
	}
	if userID == "" {
		userID = c.Query("actorId")
	}
	if userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	if action := c.Query("action"); action != "" {
		query = query.Where("action LIKE ?", "%"+action+"%")
	}
	status := c.Query("status")
	if status == "" {
		status = c.Query("outcome")
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	resource := strings.TrimSpace(c.Query("resource"))
	if resource == "" {
		resource = strings.TrimSpace(c.Query("target"))
	}
	if resource != "" {
		query = query.Where("resource = ?", resource)
	}
	if ip := c.Query("ip_address"); ip != "" {
		query = query.Where("ip_address = ?", ip)
	}
	if email := c.Query("email"); email != "" {
		query = query.Where("user_email LIKE ?", "%"+email+"%")
	}
	startDate := c.Query("start_date")
	if startDate == "" {
		startDate = c.Query("from")
	}
	if startDate != "" {
		query = query.Where("created_at >= ?", startDate)
	}
	endDate := c.Query("end_date")
	if endDate == "" {
		endDate = c.Query("to")
	}
	if endDate != "" {
		query = query.Where("created_at <= ?", endDate+" 23:59:59")
	}

	// Count total records for pagination
	query.Count(&total)

	// Fetch paginated data
	offset := (page - 1) * pageSize
	if err := query.Order("created_at DESC").Limit(pageSize).Offset(offset).Find(&logs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch audit logs"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"logs":      logs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// LogSecurityEvent is a helper up record security actions
func LogSecurityEvent(c *gin.Context, userID, email, tenantID, action, status, metadata string) {
	if userID == "" {
		v, _ := c.Get("user_id")
		userID = getString(v)
	}
	if email == "" {
		v, _ := c.Get("email")
		email = getString(v)
	}
	if tenantID == "" {
		v, _ := c.Get("tenant_id")
		tenantID = getString(v)
	}

	logEntry := models.AuditLog{
		UserID:    userID,
		UserEmail: email,
		TenantID:  tenantID,
		Action:    action,
		Status:    status,
		IPAddress: c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
		Metadata:  metadata,
	}

	database.DB.Create(&logEntry)
}

func getString(v interface{}) string {
	if v == nil {
		return ""
	}
	return v.(string)
}
