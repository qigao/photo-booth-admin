package resourcescope

import (
	"errors"
	"fmt"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/deviceformat"
	"gorm.io/gorm"
)

type Scope struct {
	RegionID string
	GroupID  string
}

type DeviceOwner struct {
	TenantID   string
	OwnerType  string
	OwnerID    string
	DeviceName string
	Scope      Scope
}

func New(regionID, groupID string) (Scope, error) {
	regionID = strings.TrimSpace(regionID)
	groupID = strings.TrimSpace(groupID)
	if _, err := deviceformat.StorageGroupPrefix(regionID, groupID); err != nil {
		return Scope{}, fmt.Errorf("invalid region/group scope: %w", err)
	}
	return Scope{RegionID: regionID, GroupID: groupID}, nil
}

func LoadForTenant(db *gorm.DB, tenantID string) (Scope, error) {
	if db == nil {
		return Scope{}, errors.New("database connection is required")
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		return Scope{}, errors.New("business owner id is required")
	}
	var tenant models.Tenant
	if err := db.Select("id", "region_id", "group_id").First(&tenant, "id = ?", tenantID).Error; err != nil {
		return Scope{}, fmt.Errorf("load region/group scope: %w", err)
	}
	scope, err := New(tenant.RegionID, tenant.GroupID)
	if err != nil {
		return Scope{}, fmt.Errorf("business owner %q has no valid region/group scope: %w", tenantID, err)
	}
	return scope, nil
}

func ResolveDevice(db *gorm.DB, groupID, clientID string) (DeviceOwner, error) {
	if db == nil {
		return DeviceOwner{}, errors.New("database connection is required")
	}
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return DeviceOwner{}, errors.New("device MQTT group id is required")
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return DeviceOwner{}, errors.New("device MQTT client id is required")
	}
	owner, err := ResolveDeviceByClientID(db, clientID)
	if err != nil {
		return DeviceOwner{}, err
	}
	if owner.Scope.GroupID != groupID {
		return DeviceOwner{}, gorm.ErrRecordNotFound
	}
	return owner, nil
}

// ResolveDeviceByClientID resolves the service-topic Client ID against the
// PicImpact principal fact source and derives its Tenant scope from that row.
func ResolveDeviceByClientID(db *gorm.DB, clientID string) (DeviceOwner, error) {
	if db == nil {
		return DeviceOwner{}, errors.New("database connection is required")
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return DeviceOwner{}, errors.New("device MQTT client id is required")
	}

	var principal models.MQTTPrincipal
	if err := db.First(&principal, "id = ?", clientID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return DeviceOwner{}, gorm.ErrRecordNotFound
		}
		return DeviceOwner{}, fmt.Errorf("resolve service topic owner: %w", err)
	}
	if principal.OwnerType != models.MQTTPrincipalOwnerStation && principal.OwnerType != models.MQTTPrincipalOwnerPrinter {
		return DeviceOwner{}, fmt.Errorf("mqtt principal %q is not a device owner", principal.OwnerType)
	}
	scope, err := LoadForTenant(db, principal.TenantID)
	if err != nil {
		return DeviceOwner{}, err
	}
	return DeviceOwner{
		TenantID: principal.TenantID, OwnerType: principal.OwnerType, OwnerID: principal.OwnerID,
		DeviceName: principal.Username, Scope: scope,
	}, nil
}
