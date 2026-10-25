package mqttsync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const (
	mqttPrincipalACLPolicyVersion = 4
	mqttDeviceACLPolicyVersion    = 6

	printerStoreUsernamePrefix = "store"
	tenantAdminUsernamePrefix  = "tenant-admin"
	tenantUserUsernamePrefix   = "tenant-user"
	stationUsernamePrefix      = "station"
	printerUsernamePrefix      = "printer"
)

func UserRoleNeedsPrincipal(role string) bool {
	switch strings.TrimSpace(role) {
	case "admin", "printer_store", "operations", "user", "network_node", "accountant":
		return true
	default:
		return false
	}
}

func EnsurePrincipalForUser(tx *gorm.DB, user models.User) (*models.MQTTPrincipal, error) {
	if tx == nil {
		return nil, errors.New("database transaction is required")
	}
	if !UserRoleNeedsPrincipal(user.Role) {
		return nil, nil
	}

	spec := principalSpec{
		tenantID:      userPrincipalTenantID(user),
		ownerType:     models.MQTTPrincipalOwnerUser,
		ownerID:       strings.TrimSpace(user.ID),
		username:      tenantScopedUsername(userPrincipalTenantID(user), tenantAdminUsernamePrefix, user.ID),
		policyKind:    policyKindForUserRole(user.Role),
		policyVersion: mqttPrincipalACLPolicyVersion,
	}

	switch strings.TrimSpace(user.Role) {
	case "printer_store":
		spec.username = tenantScopedUsername(userPrincipalTenantID(user), printerStoreUsernamePrefix, user.ID)
	case "operations":
		spec.username = tenantScopedUsername(userPrincipalTenantID(user), tenantUserUsernamePrefix, user.ID)
	case "admin":
		spec.username = tenantScopedUsername(userPrincipalTenantID(user), tenantAdminUsernamePrefix, user.ID)
	case "user", "network_node", "accountant":
		spec.username = tenantScopedUsername(userPrincipalTenantID(user), tenantUserUsernamePrefix, user.ID)
	default:
		return nil, nil
	}

	return ensurePrincipal(tx, spec)
}

func EnsurePrincipalForStation(tx *gorm.DB, station models.Station) (*models.MQTTPrincipal, error) {
	if tx == nil {
		return nil, errors.New("database transaction is required")
	}
	username, err := stationPrincipalUsername(tx, station)
	if err != nil {
		return nil, err
	}
	return ensurePrincipal(tx, principalSpec{
		tenantID:      strings.TrimSpace(station.TenantID),
		ownerType:     models.MQTTPrincipalOwnerStation,
		ownerID:       strings.TrimSpace(station.ID),
		username:      username,
		policyKind:    principalPolicyStation,
		policyVersion: mqttDeviceACLPolicyVersion,
	})
}

func StationUsername(name string) (string, error) {
	username := strings.TrimSpace(name)
	if !flowieACLIdentifierValid(username) {
		return "", errors.New("device name must be 1-255 characters and contain only letters, numbers, _, ., :, @, ~, or -")
	}
	return username, nil
}

func EnsurePrincipalForPrinterDevice(tx *gorm.DB, device models.PrinterDevice) (*models.MQTTPrincipal, error) {
	if tx == nil {
		return nil, errors.New("database transaction is required")
	}
	return ensurePrincipal(tx, principalSpec{
		tenantID:      strings.TrimSpace(device.TenantID),
		ownerType:     models.MQTTPrincipalOwnerPrinter,
		ownerID:       strings.TrimSpace(device.ID),
		username:      tenantScopedUsername(device.TenantID, printerUsernamePrefix, device.ID),
		policyKind:    principalPolicyPrinter,
		policyVersion: mqttDeviceACLPolicyVersion,
	})
}

func DeletePrincipalForOwner(ctx context.Context, db *gorm.DB, ownerType, ownerID string) error {
	if db == nil {
		return errors.New("database connection is required")
	}
	var principal models.MQTTPrincipal
	if err := db.Where("owner_type = ? AND owner_id = ?", ownerType, ownerID).First(&principal).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	if err := SyncDelete(ctx, db, &principal); err != nil {
		return err
	}
	// 删除即物理删除：principal 只是 Flowie 账号的本地镜像，不保留软删墓碑，
	// 避免墓碑继续占用 (owner_type, owner_id) 唯一键。
	return db.Unscoped().Delete(&principal).Error
}

func SyncPrincipal(ctx context.Context, db *gorm.DB, principal *models.MQTTPrincipal) error {
	if db == nil || principal == nil {
		return errors.New("principal sync requires database and principal")
	}
	if err := hydratePrincipalPolicy(db, principal); err != nil {
		if syncErr := markPrincipalSyncError(db, principal.ID, err); syncErr != nil {
			_ = refreshPrincipal(db, principal)
			return syncErr
		}
		return refreshPrincipal(db, principal)
	}
	client := NewFlowieClientFromRuntime(database.ConfigDB)
	if !client.Enabled() {
		err := flowieUnavailableError(client, "mqtt principal sync")
		if syncErr := markPrincipalSyncError(db, principal.ID, err); syncErr != nil {
			_ = refreshPrincipal(db, principal)
			return syncErr
		}
		return refreshPrincipal(db, principal)
	}

	persistCredential := func(password string) error {
		return persistPrincipalPassword(db, principal.ID, password)
	}
	if err := client.upsertPrincipal(ctx, principal, persistCredential); err != nil {
		if syncErr := markPrincipalSyncError(db, principal.ID, err); syncErr != nil {
			_ = refreshPrincipal(db, principal)
			return syncErr
		}
		return refreshPrincipal(db, principal)
	}
	if err := syncRustFSPrincipal(ctx, principal, false); err != nil {
		syncErr := markPrincipalSyncError(db, principal.ID, err)
		_ = refreshPrincipal(db, principal)
		return syncErr
	}
	if err := markPrincipalSynced(db, principal.ID, principal.Password); err != nil {
		return err
	}
	return refreshPrincipal(db, principal)
}

type DevicePrincipalSyncFailure struct {
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	Error     string `json:"error"`
}

type DevicePrincipalSyncResult struct {
	Total    int                          `json:"total"`
	Synced   int                          `json:"synced"`
	Failed   int                          `json:"failed"`
	Failures []DevicePrincipalSyncFailure `json:"failures"`
}

func PendingDevicePrincipalCount(db *gorm.DB) (int64, error) {
	if db == nil {
		return 0, errors.New("database connection is required")
	}
	var count int64
	err := db.Model(&models.MQTTPrincipal{}).
		Where("owner_type IN ? AND enabled = ? AND sync_status = ?", []string{
			models.MQTTPrincipalOwnerStation,
			models.MQTTPrincipalOwnerPrinter,
		}, true, models.MQTTPrincipalSyncPending).
		Count(&count).Error
	return count, err
}

func MarkDevicePrincipalsPending(db *gorm.DB) (int64, error) {
	if db == nil {
		return 0, errors.New("database connection is required")
	}
	result := db.Model(&models.MQTTPrincipal{}).
		Where("owner_type IN ? AND enabled = ?", []string{
			models.MQTTPrincipalOwnerStation,
			models.MQTTPrincipalOwnerPrinter,
		}, true).
		Updates(map[string]any{
			"sync_status":     models.MQTTPrincipalSyncPending,
			"last_sync_error": nil,
			"last_synced_at":  nil,
		})
	return result.RowsAffected, result.Error
}

func SyncDevicePrincipals(ctx context.Context, db *gorm.DB) (DevicePrincipalSyncResult, error) {
	result := DevicePrincipalSyncResult{Failures: []DevicePrincipalSyncFailure{}}
	if db == nil {
		return result, errors.New("database connection is required")
	}
	var principals []models.MQTTPrincipal
	if err := db.Where("owner_type IN ? AND enabled = ?", []string{
		models.MQTTPrincipalOwnerStation,
		models.MQTTPrincipalOwnerPrinter,
	}, true).Order("owner_type ASC, owner_id ASC").Find(&principals).Error; err != nil {
		return result, err
	}
	result.Total = len(principals)
	for idx := range principals {
		if err := SyncPrincipal(ctx, db, &principals[idx]); err != nil {
			result.Failed++
			result.Failures = append(result.Failures, DevicePrincipalSyncFailure{
				OwnerType: principals[idx].OwnerType,
				OwnerID:   principals[idx].OwnerID,
				Error:     err.Error(),
			})
			continue
		}
		result.Synced++
	}
	if result.Failed > 0 {
		return result, fmt.Errorf("%d of %d device MQTT principals failed to sync", result.Failed, result.Total)
	}
	return result, nil
}

func SyncDelete(ctx context.Context, db *gorm.DB, principal *models.MQTTPrincipal) error {
	if db == nil || principal == nil {
		return errors.New("principal delete sync requires database and principal")
	}
	if err := hydratePrincipalScopeForDelete(db, principal); err != nil {
		return markPrincipalSyncError(db, principal.ID, err)
	}
	client := NewFlowieClientFromRuntime(database.ConfigDB)
	if !client.Enabled() {
		return markPrincipalSyncError(db, principal.ID, flowieUnavailableError(client, "mqtt principal delete sync"))
	}
	if err := client.DeletePrincipal(ctx, principal); err != nil {
		return markPrincipalSyncError(db, principal.ID, err)
	}
	if err := syncRustFSPrincipal(ctx, principal, true); err != nil {
		return markPrincipalSyncError(db, principal.ID, err)
	}
	return nil
}

func syncRustFSPrincipal(ctx context.Context, principal *models.MQTTPrincipal, remove bool) error {
	client, err := rustfsadmin.FromSettings(database.ConfigDB, mqttprotocol.DomainID())
	if err != nil || client == nil {
		return err
	}
	if remove {
		return client.Delete(ctx, principal.Username)
	}
	clientID, err := ClientIDForPrincipal(principal)
	if err != nil {
		return err
	}
	return client.Sync(ctx, principal.Username, principal.Password, clientID, principal.Enabled)
}

func hydratePrincipalScopeForDelete(db *gorm.DB, principal *models.MQTTPrincipal) error {
	if principal.OwnerType == models.MQTTPrincipalOwnerService {
		return nil
	}
	var tenant models.Tenant
	if err := db.Select("region_id", "group_id").First(&tenant, "id = ?", principal.TenantID).Error; err != nil {
		return fmt.Errorf("load mqtt principal region/group scope for delete: %w", err)
	}
	principal.RegionID = strings.TrimSpace(tenant.RegionID)
	principal.GroupID = strings.TrimSpace(tenant.GroupID)
	if !flowieACLIdentifierValid(principal.RegionID) || mqttprotocol.GroupDeviceTopicFilter(principal.GroupID, mqttprotocol.SuffixCameraCommand) == "" {
		return fmt.Errorf("mqtt owner %q has an invalid region/group scope", principal.TenantID)
	}
	return nil
}

func flowieUnavailableError(client *FlowieClient, operation string) error {
	if client != nil && client.ConfigurationError() != nil {
		return fmt.Errorf("flowie is required for %s: %w", operation, client.ConfigurationError())
	}
	return fmt.Errorf("flowie is required for %s", operation)
}

func AttachStoredPrincipalsToUsers(db *gorm.DB, users []models.User) error {
	if db == nil || len(users) == 0 {
		return nil
	}
	ownerIDs := make([]string, 0, len(users))
	for _, user := range users {
		if UserRoleNeedsPrincipal(user.Role) {
			ownerIDs = append(ownerIDs, user.ID)
		}
	}
	if len(ownerIDs) == 0 {
		return nil
	}
	var principals []models.MQTTPrincipal
	if err := db.Where("owner_type = ? AND owner_id IN ?", models.MQTTPrincipalOwnerUser, ownerIDs).Find(&principals).Error; err != nil {
		return err
	}
	index := make(map[string]models.MQTTPrincipal, len(principals))
	for _, principal := range principals {
		index[principal.OwnerID] = principal
	}
	for idx := range users {
		if principal, ok := index[users[idx].ID]; ok {
			principalCopy := principal
			users[idx].MQTT = &principalCopy
		}
	}
	return nil
}

func AttachStoredPrincipalsToStations(db *gorm.DB, stations []models.Station) error {
	if db == nil || len(stations) == 0 {
		return nil
	}
	ownerIDs := make([]string, 0, len(stations))
	for _, station := range stations {
		ownerIDs = append(ownerIDs, station.ID)
	}
	var principals []models.MQTTPrincipal
	if err := db.Where("owner_type = ? AND owner_id IN ?", models.MQTTPrincipalOwnerStation, ownerIDs).Find(&principals).Error; err != nil {
		return err
	}
	index := make(map[string]models.MQTTPrincipal, len(principals))
	for _, principal := range principals {
		index[principal.OwnerID] = principal
	}
	for idx := range stations {
		if principal, ok := index[stations[idx].ID]; ok {
			principalCopy := principal
			stations[idx].MQTT = &principalCopy
		}
	}
	return nil
}

func AttachStoredPrincipalsToPrinterDevices(db *gorm.DB, devices []models.PrinterDevice) error {
	if db == nil || len(devices) == 0 {
		return nil
	}
	ownerIDs := make([]string, 0, len(devices))
	for _, device := range devices {
		ownerIDs = append(ownerIDs, device.ID)
	}
	var principals []models.MQTTPrincipal
	if err := db.Where("owner_type = ? AND owner_id IN ?", models.MQTTPrincipalOwnerPrinter, ownerIDs).Find(&principals).Error; err != nil {
		return err
	}
	index := make(map[string]models.MQTTPrincipal, len(principals))
	for _, principal := range principals {
		index[principal.OwnerID] = principal
	}
	for idx := range devices {
		if principal, ok := index[devices[idx].ID]; ok {
			principalCopy := principal
			devices[idx].MQTT = &principalCopy
		}
	}
	return nil
}

func hydratePrincipalPolicy(db *gorm.DB, principal *models.MQTTPrincipal) error {
	if db == nil || principal == nil {
		return errors.New("principal policy hydration requires database and principal")
	}
	principals := []models.MQTTPrincipal{*principal}
	if err := hydratePrincipalPolicies(db, principals); err != nil {
		return err
	}
	principal.PolicyKind = principals[0].PolicyKind
	principal.RegionID = principals[0].RegionID
	principal.GroupID = principals[0].GroupID
	principal.DeviceName = principals[0].DeviceName
	return nil
}

func hydratePrincipalPolicies(db *gorm.DB, principals []models.MQTTPrincipal) error {
	if db == nil {
		return errors.New("principal policy hydration requires a database")
	}

	userIDs := make([]string, 0, len(principals))
	stationIDs := make([]string, 0, len(principals))
	printerIDs := make([]string, 0, len(principals))
	tenantIDs := make([]string, 0, len(principals))
	for idx := range principals {
		principal := &principals[idx]
		switch principal.OwnerType {
		case models.MQTTPrincipalOwnerUser:
			userIDs = append(userIDs, principal.OwnerID)
		case models.MQTTPrincipalOwnerStation:
			principal.PolicyKind = principalPolicyStation
			stationIDs = append(stationIDs, principal.OwnerID)
		case models.MQTTPrincipalOwnerPrinter:
			principal.PolicyKind = principalPolicyPrinter
			printerIDs = append(printerIDs, principal.OwnerID)
		case models.MQTTPrincipalOwnerService:
			if principal.OwnerID != "backend" {
				return fmt.Errorf("unsupported mqtt service principal %q", principal.OwnerID)
			}
			principal.PolicyKind = principalPolicyBackendService
		default:
			return fmt.Errorf("unsupported mqtt principal owner type %q", principal.OwnerType)
		}
		if principal.OwnerType != models.MQTTPrincipalOwnerService {
			tenantIDs = append(tenantIDs, principal.TenantID)
		}
	}

	type scopeRow struct {
		ID       string
		RegionID string
		GroupID  string
	}
	var scopes []scopeRow
	if len(tenantIDs) > 0 {
		if err := db.Model(&models.Tenant{}).Select("id", "region_id", "group_id").Where("id IN ?", tenantIDs).Find(&scopes).Error; err != nil {
			return fmt.Errorf("load mqtt principal region/group scopes: %w", err)
		}
	}
	scopeByTenantID := make(map[string]scopeRow, len(scopes))
	for _, scope := range scopes {
		if !flowieACLIdentifierValid(scope.RegionID) || mqttprotocol.GroupDeviceTopicFilter(scope.GroupID, mqttprotocol.SuffixCameraCommand) == "" {
			return fmt.Errorf("mqtt owner %q has an invalid region/group scope", scope.ID)
		}
		scopeByTenantID[scope.ID] = scope
	}
	for idx := range principals {
		principal := &principals[idx]
		if principal.OwnerType == models.MQTTPrincipalOwnerService {
			continue
		}
		scope, ok := scopeByTenantID[principal.TenantID]
		if !ok {
			return fmt.Errorf("mqtt owner %q has no region/group scope", principal.TenantID)
		}
		principal.RegionID = scope.RegionID
		principal.GroupID = scope.GroupID
	}

	rolesByUserID := make(map[string]string, len(userIDs))
	if len(userIDs) > 0 {
		var users []models.User
		if err := db.Select("id", "role").Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return fmt.Errorf("load mqtt principal user roles: %w", err)
		}
		for _, user := range users {
			rolesByUserID[user.ID] = user.Role
		}
	}
	deviceIDs := make(map[string]struct{}, len(stationIDs)+len(printerIDs))
	if len(stationIDs) > 0 {
		var stations []models.Station
		if err := db.Select("id").Where("id IN ?", stationIDs).Find(&stations).Error; err != nil {
			return fmt.Errorf("load mqtt stations: %w", err)
		}
		for _, station := range stations {
			deviceIDs[models.MQTTPrincipalOwnerStation+"\x00"+station.ID] = struct{}{}
		}
	}
	if len(printerIDs) > 0 {
		var devices []models.PrinterDevice
		if err := db.Select("id").Where("id IN ?", printerIDs).Find(&devices).Error; err != nil {
			return fmt.Errorf("load mqtt printer devices: %w", err)
		}
		for _, device := range devices {
			deviceIDs[models.MQTTPrincipalOwnerPrinter+"\x00"+device.ID] = struct{}{}
		}
	}
	for idx := range principals {
		principal := &principals[idx]
		if principal.OwnerType == models.MQTTPrincipalOwnerUser {
			role, ok := rolesByUserID[principal.OwnerID]
			if !ok {
				return fmt.Errorf("mqtt principal user %q does not exist", principal.OwnerID)
			}
			principal.PolicyKind = policyKindForUserRole(role)
			if principal.PolicyKind == "" {
				return fmt.Errorf("user role %q cannot own an mqtt principal", role)
			}
		}
		if principal.OwnerType == models.MQTTPrincipalOwnerStation || principal.OwnerType == models.MQTTPrincipalOwnerPrinter {
			if _, ok := deviceIDs[principal.OwnerType+"\x00"+principal.OwnerID]; !ok {
				return fmt.Errorf("mqtt principal %s/%s has no device owner", principal.OwnerType, principal.OwnerID)
			}
			principal.DeviceName = strings.TrimSpace(principal.ID)
			if mqttprotocol.ServiceCameraEventTopic(principal.DeviceName) == "" {
				return fmt.Errorf("mqtt principal %s/%s has an invalid base client id", principal.OwnerType, principal.OwnerID)
			}
		}
	}
	return nil
}

func policyKindForUserRole(role string) string {
	switch strings.TrimSpace(role) {
	case "printer_store":
		return principalPolicyPrinterStore
	case "operations":
		return principalPolicyTenantUser
	case "admin":
		return principalPolicyTenantAdmin
	case "user", "network_node", "accountant":
		return principalPolicyTenantUser
	default:
		return ""
	}
}

type principalSpec struct {
	tenantID      string
	ownerType     string
	ownerID       string
	username      string
	policyKind    string
	policyVersion int
}

func ensurePrincipal(tx *gorm.DB, spec principalSpec) (*models.MQTTPrincipal, error) {
	if spec.tenantID == "" || spec.ownerType == "" || spec.ownerID == "" || spec.username == "" ||
		spec.policyKind == "" {
		return nil, errors.New("mqtt principal spec is incomplete")
	}

	var principal models.MQTTPrincipal
	err := tx.Where("owner_type = ? AND owner_id = ?", spec.ownerType, spec.ownerID).First(&principal).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if errors.Is(err, gorm.ErrRecordNotFound) {
		// 已删除的 principal 应物理移除；若存在历史软删墓碑（仍占用唯一键），先清掉再新建。
		if purgeErr := purgePrincipalTombstone(tx, spec.ownerType, spec.ownerID); purgeErr != nil {
			return nil, purgeErr
		}
		principal = models.MQTTPrincipal{
			TenantID:      spec.tenantID,
			OwnerType:     spec.ownerType,
			OwnerID:       spec.ownerID,
			Username:      spec.username,
			Password:      "",
			PolicyVersion: spec.policyVersion,
			PolicyKind:    spec.policyKind,
			Enabled:       true,
			SyncStatus:    models.MQTTPrincipalSyncPending,
		}
		// 并发请求可能同时为同一 owner 创建 principal；用 ON CONFLICT DO NOTHING
		// 保证只有一个写入成功，其余请求重新读取胜者，避免唯一索引 23505。
		createResult := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_type"}, {Name: "owner_id"}},
			DoNothing: true,
		}).Create(&principal)
		if createResult.Error != nil {
			return nil, createResult.Error
		}
		if createResult.RowsAffected == 0 {
			reloadErr := tx.Where("owner_type = ? AND owner_id = ?", spec.ownerType, spec.ownerID).First(&principal).Error
			if reloadErr != nil {
				if errors.Is(reloadErr, gorm.ErrRecordNotFound) {
					return nil, fmt.Errorf("mqtt principal owner (%s, %s) already exists but is not visible; a soft-deleted tombstone likely still holds the unique key",
						spec.ownerType, spec.ownerID)
				}
				return nil, reloadErr
			}
		} else {
			return &principal, nil
		}
	}

	if err := applyPrincipalSpec(tx, &principal, spec); err != nil {
		return nil, err
	}
	return &principal, nil
}

// applyPrincipalSpec 将 spec 收敛到已存在的 principal 行：字段有变化时标记为待同步并
// 清除上次同步错误，与创建路径共用同一份字段定义，避免两处各自推进状态。
func applyPrincipalSpec(tx *gorm.DB, principal *models.MQTTPrincipal, spec principalSpec) error {
	updates := map[string]any{}
	if principal.TenantID != spec.tenantID {
		updates["tenant_id"] = spec.tenantID
	}
	if principal.Username != spec.username {
		updates["username"] = spec.username
	}
	if principal.PolicyVersion != spec.policyVersion {
		updates["policy_version"] = spec.policyVersion
	}
	if !principal.Enabled {
		updates["enabled"] = true
	}
	if len(updates) > 0 {
		updates["sync_status"] = models.MQTTPrincipalSyncPending
		updates["last_sync_error"] = nil
		if updateErr := tx.Model(principal).Updates(updates).Error; updateErr != nil {
			return updateErr
		}
		if reloadErr := tx.First(principal, "id = ?", principal.ID).Error; reloadErr != nil {
			return reloadErr
		}
	}
	principal.PolicyKind = spec.policyKind
	return nil
}

// purgePrincipalTombstone 物理删除同一 owner 的历史软删墓碑，避免其继续占用唯一键。
func purgePrincipalTombstone(tx *gorm.DB, ownerType, ownerID string) error {
	var tombstone models.MQTTPrincipal
	err := tx.Unscoped().Where("owner_type = ? AND owner_id = ?", ownerType, ownerID).First(&tombstone).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if !tombstone.DeletedAt.Valid {
		return nil
	}
	return tx.Unscoped().Delete(&tombstone).Error
}

func userPrincipalTenantID(user models.User) string {
	tenantID := strings.TrimSpace(user.TenantID)
	return tenantID
}

func tenantScopedUsername(tenantID, prefix, ownerID string) string {
	scope := strings.TrimSpace(tenantID)
	if scope == "" {
		scope = "global"
	}
	return fmt.Sprintf("tenant-%s-%s-%s", scope, strings.TrimSpace(prefix), strings.TrimSpace(ownerID))
}

func stationPrincipalUsername(tx *gorm.DB, station models.Station) (string, error) {
	var existing models.MQTTPrincipal
	err := tx.Select("username").Where("owner_type = ? AND owner_id = ?",
		models.MQTTPrincipalOwnerStation, strings.TrimSpace(station.ID)).First(&existing).Error
	if err == nil {
		return existing.Username, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	return StationUsername(station.Name)
}

func markPrincipalDisabled(db *gorm.DB, principalID string) error {
	return db.Model(&models.MQTTPrincipal{}).
		Where("id = ?", principalID).
		Updates(map[string]any{
			"sync_status":     models.MQTTPrincipalSyncDisabled,
			"last_sync_error": nil,
			"last_synced_at":  nil,
		}).Error
}

func markPrincipalSynced(db *gorm.DB, principalID, password string) error {
	now := time.Now()
	return credentialWriteDB(db).Model(&models.MQTTPrincipal{}).
		Where("id = ?", principalID).
		Updates(map[string]any{
			"password":        password,
			"sync_status":     models.MQTTPrincipalSyncSynced,
			"last_sync_error": nil,
			"last_synced_at":  &now,
		}).Error
}

func persistPrincipalPassword(db *gorm.DB, principalID, password string) error {
	result := credentialWriteDB(db).Model(&models.MQTTPrincipal{}).
		Where("id = ?", principalID).
		Update("password", password)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("mqtt principal %q was not found while saving its Flowie credential", principalID)
	}
	return nil
}

func credentialWriteDB(db *gorm.DB) *gorm.DB {
	return db.Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)})
}

func markPrincipalSyncError(db *gorm.DB, principalID string, syncErr error) error {
	message := syncErr.Error()
	updateErr := db.Model(&models.MQTTPrincipal{}).
		Where("id = ?", principalID).
		Updates(map[string]any{
			"sync_status":     models.MQTTPrincipalSyncError,
			"last_sync_error": &message,
		}).Error
	if updateErr != nil {
		return fmt.Errorf("mqtt sync failed: %v; failed to persist sync error: %w", syncErr, updateErr)
	}
	return syncErr
}

func refreshPrincipal(db *gorm.DB, principal *models.MQTTPrincipal) error {
	if db == nil || principal == nil || strings.TrimSpace(principal.ID) == "" {
		return nil
	}
	return db.First(principal, "id = ?", principal.ID).Error
}
