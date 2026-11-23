package api

import (
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var permissionRoles = []string{"admin", "accountant", "printer_store", "operations"}
var permissionResources = []string{"overview", "devices", "printer", "operations", "supplies", "orders", "finance", "users", "settings"}

// PermissionMiddleware is shared by web and field routes. Stored tenant
// overrides are consulted first; otherwise the safe role defaults apply.
func PermissionMiddleware(resource string, manage bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		role := c.GetString("principal_role")
		if role == "" {
			role = c.GetString("user_role")
		}
		read, canManage := resourcePermission(database.DB, GetTenantID(c), role, resource)
		if (!manage && read) || (manage && canManage) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "当前角色没有此功能权限"})
	}
}

func resourcePermission(db *gorm.DB, tenantID, role, resource string) (bool, bool) {
	if role == "super_admin" {
		return true, true
	}
	read, manage := defaultPermission(role, resource)
	if tenantID != "" && db.Migrator().HasTable(&models.RolePermission{}) {
		var item models.RolePermission
		if err := db.Where("tenant_id = ? AND role = ? AND resource = ?", tenantID, role, resource).First(&item).Error; err == nil {
			return item.CanRead, item.CanManage
		}
	}
	return read, manage
}

func defaultPermission(role, resource string) (bool, bool) {
	switch role {
	case "admin":
		return true, resource != "overview"
	case "accountant":
		return resource == "overview" || resource == "orders" || resource == "finance", resource == "finance"
	case "printer_store":
		return resource == "overview" || resource == "devices" || resource == "printer" || resource == "orders", resource == "printer" || resource == "devices"
	case "operations":
		return resource == "overview" || resource == "devices" || resource == "printer" || resource == "operations" || resource == "supplies", resource == "operations" || resource == "supplies"
	default:
		return false, false
	}
}

func permissionTenantID(c *gin.Context) string {
	if c.GetString("user_role") == "super_admin" {
		return strings.TrimSpace(c.Query("tenant_id"))
	}
	return strings.TrimSpace(GetTenantID(c))
}

func permissionDefaults(tenantID string) []models.RolePermission {
	items := make([]models.RolePermission, 0, len(permissionRoles)*len(permissionResources))
	for _, role := range permissionRoles {
		for _, resource := range permissionResources {
			read, manage := defaultPermission(role, resource)
			items = append(items, models.RolePermission{TenantID: tenantID, Role: role, Resource: resource, CanRead: read, CanManage: manage})
		}
	}
	return items
}

func GetPermissions(c *gin.Context) {
	tenantID := permissionTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	var tenant models.Tenant
	if err := database.DB.Where("id = ? AND deleted_at IS NULL", tenantID).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运营商不存在"})
		return
	}
	items := permissionDefaults(tenantID)
	if database.DB.Migrator().HasTable(&models.RolePermission{}) {
		var stored []models.RolePermission
		if err := database.DB.Where("tenant_id = ?", tenantID).Find(&stored).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取权限矩阵失败"})
			return
		}
		byKey := make(map[string]models.RolePermission, len(stored))
		for _, item := range stored {
			byKey[item.Role+"\x00"+item.Resource] = item
		}
		for i := range items {
			if storedItem, ok := byKey[items[i].Role+"\x00"+items[i].Resource]; ok {
				items[i] = storedItem
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"tenant_id": tenantID, "tenant_name": tenant.Name, "roles": permissionRoles, "resources": permissionResources, "items": items})
}

type permissionInput struct {
	Role      string `json:"role" binding:"required"`
	Resource  string `json:"resource" binding:"required"`
	CanRead   bool   `json:"can_read"`
	CanManage bool   `json:"can_manage"`
}

func SavePermissions(c *gin.Context) {
	tenantID := permissionTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择运营商"})
		return
	}
	var req struct {
		Items []permissionInput `json:"items" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Items) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "权限矩阵不能为空"})
		return
	}
	roleSet := make(map[string]bool, len(permissionRoles))
	for _, role := range permissionRoles {
		roleSet[role] = true
	}
	resourceSet := make(map[string]bool, len(permissionResources))
	for _, resource := range permissionResources {
		resourceSet[resource] = true
	}
	seen := make(map[string]bool, len(req.Items))
	items := make([]models.RolePermission, 0, len(req.Items))
	for _, input := range req.Items {
		input.Role, input.Resource = strings.TrimSpace(input.Role), strings.TrimSpace(input.Resource)
		key := input.Role + "\x00" + input.Resource
		if !roleSet[input.Role] || !resourceSet[input.Resource] || seen[key] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "权限矩阵包含无效或重复项"})
			return
		}
		if input.CanManage {
			input.CanRead = true
		}
		seen[key] = true
		items = append(items, models.RolePermission{TenantID: tenantID, Role: input.Role, Resource: input.Resource, CanRead: input.CanRead, CanManage: input.CanManage, UpdatedBy: c.GetString("user_id")})
	}
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "role"}, {Name: "resource"}}, DoUpdates: clause.AssignmentColumns([]string{"can_read", "can_manage", "updated_by", "updated_at"})}).Create(&items).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存权限矩阵失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tenant_id": tenantID, "items": items})
}
