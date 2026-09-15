package models

import "time"

// RolePermission is the tenant-scoped permission matrix entry. Actions are
// intentionally coarse-grained: read controls visibility/query access and
// manage controls mutations. Route handlers can compose these checks without
// duplicating role-name conditionals.
type RolePermission struct {
	TenantID  string    `gorm:"primaryKey;uniqueIndex:uq_role_permission,priority:1;index" json:"tenant_id"`
	Role      string    `gorm:"primaryKey;uniqueIndex:uq_role_permission,priority:2" json:"role"`
	Resource  string    `gorm:"primaryKey;uniqueIndex:uq_role_permission,priority:3" json:"resource"`
	CanRead   bool      `gorm:"not null;default:false" json:"can_read"`
	CanManage bool      `gorm:"not null;default:false" json:"can_manage"`
	UpdatedBy string    `json:"updated_by"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
