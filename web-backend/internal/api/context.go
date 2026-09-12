package api

import (
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const versionedAPIContextKey = "frame.versioned_api"

// MarkVersionedAPIRequest preserves the public API contract while the
// versioned router re-enters the legacy route tree internally.
func MarkVersionedAPIRequest(c *gin.Context) {
	c.Set(versionedAPIContextKey, true)
}

func isVersionedAPIRequest(c *gin.Context) bool {
	value, exists := c.Get(versionedAPIContextKey)
	return exists && value == true
}

// TenantDB returns a GORM DB instance scoped to the current tenant and user
func TenantDB(c *gin.Context) *gorm.DB {
	db := database.DB

	if tenantID := c.GetString("tenant_id"); tenantID != "" {
		db = db.Where("tenant_id = ?", tenantID)
	}

	return db
}

// GetTenantID returns the tenant ID from context
func GetTenantID(c *gin.Context) string {
	id, _ := c.Get("tenant_id")
	if id == nil {
		return ""
	}
	return id.(string)
}
