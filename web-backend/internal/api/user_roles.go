package api

import (
	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

func isAssignableUserRole(role string) bool {
	switch role {
	case "super_admin", "admin", "user", "printer_store", "operations", "network_node", "accountant":
		return true
	default:
		return false
	}
}

func isAdminManagedUserRole(role string) bool {
	switch role {
	case "admin", "printer_store", "operations", "accountant":
		return true
	default:
		return false
	}
}

func tenantUserQuery(db *gorm.DB) *gorm.DB {
	return db.Model(&models.User{}).
		Where("users.deleted_at IS NULL").
		Where("users.role <> ?", "super_admin")
}

func canActorAssignManagedRole(actorRole, targetRole string) bool {
	if !isAdminManagedUserRole(targetRole) {
		return false
	}

	switch actorRole {
	case "super_admin":
		return true
	case "admin":
		return targetRole == "printer_store" || targetRole == "operations"
	default:
		return false
	}
}

func canActorInviteRole(actorRole, targetRole string) bool {
	return canActorAssignManagedRole(actorRole, targetRole)
}

func canTenantAdminManageRole(currentRole, nextRole string) bool {
	return (currentRole == "printer_store" || currentRole == "operations") && (nextRole == "printer_store" || nextRole == "operations")
}

func canActorManageUser(actorRole, actorTenantID string, targetUser models.User) bool {
	if targetUser.Role == "super_admin" {
		return false
	}

	switch actorRole {
	case "super_admin":
		return true
	case "admin":
		return targetUser.TenantID == actorTenantID && (targetUser.Role == "printer_store" || targetUser.Role == "operations")
	default:
		return false
	}
}

func canActorSyncManagedUserPrincipals(actorRole string) bool {
	return actorRole == "super_admin"
}
