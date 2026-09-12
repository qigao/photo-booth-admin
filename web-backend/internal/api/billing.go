package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
)

func canViewTenantBilling(role string) bool {
	switch role {
	case "super_admin", "admin", "accountant":
		return true
	default:
		return false
	}
}

// GetTenantBilling returns usage info for the current tenant
func GetTenantBilling(c *gin.Context) {
	if !canViewTenantBilling(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" {
		if requestedTenantID := strings.TrimSpace(c.Query("tenant_id")); requestedTenantID != "" {
			tenantID = requestedTenantID
		}
	}
	if strings.TrimSpace(tenantID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return
	}
	var tenant models.Tenant
	if err := database.DB.First(&tenant, "id = ?", tenantID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}

	var storageUsed int64
	database.DB.Model(&models.Image{}).
		Where("tenant_id = ? AND deleted_at IS NULL", tenantID).
		Select("COALESCE(SUM(size), 0)").
		Row().Scan(&storageUsed)

	usagePercent := 0.0
	if tenant.StorageQuota > 0 {
		usagePercent = (float64(storageUsed) / float64(tenant.StorageQuota)) * 100
	}

	c.JSON(http.StatusOK, gin.H{
		"plan":          tenant.BillingPlan,
		"status":        tenant.SubscriptionStatus,
		"storage_quota": tenant.StorageQuota,
		"storage_used":  storageUsed,
		"usage_percent": usagePercent,
		"next_billing":  tenant.CreatedAt.AddDate(0, 1, 0).Format(time.RFC3339), // Simulated monthly billing
	})
}
