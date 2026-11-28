package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

const businessAccountScopeKey = "frame.business_account_scope"

func BusinessAccountScope(c *gin.Context) {
	c.Set(businessAccountScopeKey, true)
	c.Next()
}

type CreateUserRequest struct {
	Username string `json:"username"`
	// Email is accepted only by the legacy /api compatibility routes.
	Email            string `json:"email"`
	Password         string `json:"password"`
	Role             string `json:"role" binding:"required"`
	ContactName      string `json:"contact_name"`
	Phone            string `json:"phone"`
	Address          string `json:"address"`
	TargetOperatorID string `json:"target_operator_id"`
	TargetTenantID   string `json:"target_tenant_id"`
}

type UpdateUserRequest struct {
	Username *string `json:"username"`
	// Email is accepted only by the legacy /api compatibility routes.
	Email       *string `json:"email"`
	Password    *string `json:"password"`
	Role        *string `json:"role"`
	ContactName *string `json:"contact_name"`
	Phone       *string `json:"phone"`
	Address     *string `json:"address"`
}

// GetUserMQTTToken reveals only the managed user's MQTT token to an authorized administrator.
// MQTT credentials remain backend-only and are never part of this response.
func GetUserMQTTToken(c *gin.Context) {
	targetUserID := c.Param("id")
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)

	var targetUser models.User
	if err := database.DB.First(&targetUser, "id = ?", targetUserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to view this user's MQTT token"})
		return
	}
	if !mqttsync.UserRoleNeedsPrincipal(targetUser.Role) {
		c.JSON(http.StatusNotFound, gin.H{"error": "MQTT token not found"})
		return
	}

	if err := attachStoredUserMQTTPrincipal(&targetUser); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT token"})
		return
	}
	principal := targetUser.MQTT
	if principal == nil || !principal.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "MQTT token not found"})
		return
	}
	if principal.SyncStatus != models.MQTTPrincipalSyncSynced {
		c.JSON(http.StatusConflict, gin.H{"error": "MQTT token has not been synchronized by a superadmin"})
		return
	}

	credential, err := newMQTTCredentialResponse(principal)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "MQTT token is invalid"})
		return
	}
	LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_mqtt_token_reveal", "success", "")
	c.JSON(http.StatusOK, gin.H{"mqtt": gin.H{"token": credential.Token}})
}

func CreateUser(c *gin.Context) {
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)

	var req CreateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	role := strings.TrimSpace(req.Role)
	if !isAdminManagedUserRole(role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid role"})
		return
	}
	if !canActorAssignManagedRole(currentUserRole, role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "This actor cannot create the requested role"})
		return
	}

	requestedOperatorID := req.TargetOperatorID
	if strings.TrimSpace(requestedOperatorID) == "" {
		requestedOperatorID = req.TargetTenantID
	}
	targetTenantID, status, err := resolveManagedTenantID(currentUserRole, currentTenantID, requestedOperatorID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if err := ensureTenantExists(targetTenantID); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}

	if role == "printer_store" {
		if strings.TrimSpace(req.ContactName) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "username is required"})
			return
		}
		if strings.TrimSpace(req.Phone) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "phone is required"})
			return
		}
	}
	identifier := req.Username
	if strings.TrimSpace(identifier) == "" && !isVersionedAPIRequest(c) {
		identifier = req.Email
	}
	email, err := normalizeManagedUserEmail(identifier, targetTenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	duplicate, err := managedUserEmailExists(email, targetTenantID, "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate username uniqueness"})
		return
	}
	if duplicate {
		c.JSON(http.StatusConflict, gin.H{"error": "User with this username already exists"})
		return
	}

	var passwordHash *string
	hashedPassword, err := hashManagedUserPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	passwordHash = &hashedPassword

	user := models.User{
		Email:        email,
		PasswordHash: passwordHash,
		TenantID:     targetTenantID,
		Role:         role,
		ContactName:  strings.TrimSpace(req.ContactName),
		Phone:        strings.TrimSpace(req.Phone),
		Address:      strings.TrimSpace(req.Address),
	}

	if err := database.DB.Create(&user).Error; err != nil {
		LogSecurityEvent(c, "", email, targetTenantID, "user_create", "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create user"})
		return
	}

	LogSecurityEvent(c, user.ID, user.Email, user.TenantID, "user_create", "success", "role="+user.Role)
	response := gin.H{"user": newManagedUserResponse(user)}
	if !c.GetBool(businessAccountScopeKey) && canActorSyncManagedUserPrincipals(currentUserRole) {
		syncResult, syncErr := syncManagedUserPrincipals(c.Request.Context(), &user)
		sanitizeUserMQTT(&user)
		response["user"] = newManagedUserResponse(user)
		if syncErr != nil {
			LogSecurityEvent(c, user.ID, user.Email, user.TenantID, "user_principal_sync", "warning", syncErr.Error())
			response["principal_sync_errors"] = syncResult.Errors
		}
	}
	c.JSON(http.StatusCreated, response)
}

func UpdateUser(c *gin.Context) {
	targetUserID := c.Param("id")
	currentUserID := c.GetString("user_id")
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)

	if currentUserID != "" && currentUserID == targetUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "Use profile endpoints to update your own account"})
		return
	}

	var targetUser models.User
	if err := database.DB.First(&targetUser, "id = ?", targetUserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to update this user"})
		return
	}

	var req UpdateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]any{}
	roleChanged := false
	principalRevoked := false
	identifier := req.Username
	if identifier == nil && isVersionedAPIRequest(c) && req.Email != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username is required"})
		return
	}
	if identifier == nil && !isVersionedAPIRequest(c) {
		identifier = req.Email
	}
	if identifier != nil {
		email, err := normalizeManagedUserEmail(*identifier, targetUser.TenantID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		duplicate, err := managedUserEmailExists(email, targetUser.TenantID, targetUser.ID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate username uniqueness"})
			return
		}
		if duplicate {
			c.JSON(http.StatusConflict, gin.H{"error": "User with this username already exists"})
			return
		}
		updates["email"] = email
	}
	if req.Role != nil {
		role := strings.TrimSpace(*req.Role)
		if !isAdminManagedUserRole(role) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid role"})
			return
		}
		if !canActorAssignManagedRole(currentUserRole, role) {
			c.JSON(http.StatusForbidden, gin.H{"error": "This actor cannot assign the requested role"})
			return
		}
		if currentUserRole == "admin" && !canTenantAdminManageRole(targetUser.Role, role) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Tenant admins can only manage printer store accounts"})
			return
		}
		roleChanged = targetUser.Role != role
		updates["role"] = role
	}
	if req.Password != nil {
		hashedPassword, err := hashManagedUserPassword(*req.Password)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		updates["password_hash"] = &hashedPassword
	}
	if req.Address != nil {
		updates["address"] = strings.TrimSpace(*req.Address)
	}
	if req.ContactName != nil {
		updates["contact_name"] = strings.TrimSpace(*req.ContactName)
	}
	if req.Phone != nil {
		updates["phone"] = strings.TrimSpace(*req.Phone)
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No updates provided"})
		return
	}

	if roleChanged && !c.GetBool(businessAccountScopeKey) {
		var err error
		principalRevoked, err = revokeManagedUserPrincipalForRoleChange(c.Request.Context(), targetUser.ID)
		if err != nil {
			LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_update", "error", "mqtt_principal_revoke: "+err.Error())
			c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to revoke the user's MQTT principal before changing role"})
			return
		}
	}

	if err := database.DB.Model(&targetUser).Updates(updates).Error; err != nil {
		LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_update", "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update user"})
		return
	}

	var updatedUser models.User
	if err := database.DB.First(&updatedUser, "id = ?", targetUser.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload updated user"})
		return
	}

	response := gin.H{"user": updatedUser}
	if roleChanged && principalRevoked {
		result, syncErr := syncManagedUserPrincipals(c.Request.Context(), &updatedUser)
		sanitizeUserMQTT(&updatedUser)
		response["user"] = updatedUser
		if syncErr != nil {
			LogSecurityEvent(c, updatedUser.ID, updatedUser.Email, updatedUser.TenantID, "user_update_principal_sync", "warning", syncErr.Error())
			response["principal_sync_errors"] = result.Errors
		} else {
			response["principal_sync"] = "synced"
		}
	}

	LogSecurityEvent(c, updatedUser.ID, updatedUser.Email, updatedUser.TenantID, "user_update", "success", "")
	c.JSON(http.StatusOK, response)
}

func DeleteUser(c *gin.Context) {
	targetUserID := c.Param("id")
	currentUserID := c.GetString("user_id")
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)

	if currentUserID != "" && currentUserID == targetUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "You cannot delete your own account"})
		return
	}
	if !canActorSyncManagedUserPrincipals(currentUserRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only superadmins can delete users"})
		return
	}

	var targetUser models.User
	if err := database.DB.First(&targetUser, "id = ?", targetUserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to delete this user"})
		return
	}

	var relatedOrders int64
	if err := database.DB.Model(&models.PrintOrder{}).
		Where("user_id = ? OR store_id = ?", targetUser.ID, targetUser.ID).
		Count(&relatedOrders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate user dependencies"})
		return
	}
	if relatedOrders > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "User has related print orders and cannot be deleted"})
		return
	}
	if !c.GetBool(businessAccountScopeKey) {
		if result, err := deleteManagedUserPrincipals(c.Request.Context(), targetUser.ID); err != nil {
			LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_delete", "warning", "principal_delete_failed: "+err.Error())
			c.JSON(http.StatusBadGateway, gin.H{
				"error":       "Failed to revoke user principals",
				"details":     err.Error(),
				"sync_errors": result.Errors,
			})
			return
		}
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&models.Tag{}) {
			if err := tx.Where("user_id = ?", targetUser.ID).Delete(&models.Tag{}).Error; err != nil {
				return err
			}
		}
		tombstoneEmail := fmt.Sprintf("deleted+%s@picimpact.local", targetUser.ID)
		if err := tx.Model(&targetUser).Updates(map[string]any{
			"email":         tombstoneEmail,
			"password_hash": nil,
		}).Error; err != nil {
			return err
		}
		return tx.Delete(&targetUser).Error
	}); err != nil {
		LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_delete", "error", err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete user"})
		return
	}

	LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_delete", "success", "")
	c.JSON(http.StatusOK, gin.H{"message": "User deleted successfully"})
}

func DeleteUserPrincipals(c *gin.Context) {
	targetUserID := c.Param("id")
	currentUserID := c.GetString("user_id")
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)
	if !canActorSyncManagedUserPrincipals(currentUserRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only superadmins can delete user principals"})
		return
	}

	if currentUserID != "" && currentUserID == targetUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "You cannot delete your own principals"})
		return
	}

	var targetUser models.User
	if err := database.DB.First(&targetUser, "id = ?", targetUserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to delete this user's principals"})
		return
	}

	result, err := deleteManagedUserPrincipals(c.Request.Context(), targetUser.ID)
	if err != nil {
		LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_principal_delete", "warning", err.Error())
		c.JSON(http.StatusBadGateway, gin.H{
			"error":       "User principal delete failed",
			"sync_errors": result.Errors,
		})
		return
	}

	targetUser.MQTT = nil
	targetUser.Storage = nil
	LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_principal_delete", "success", "")
	c.JSON(http.StatusOK, gin.H{"user": targetUser})
}

func SyncUserPrincipals(c *gin.Context) {
	targetUserID := c.Param("id")
	currentUserRole := c.GetString("user_role")
	currentTenantID := GetTenantID(c)
	if !canActorSyncManagedUserPrincipals(currentUserRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only superadmins can synchronize user principals"})
		return
	}

	var targetUser models.User
	if err := database.DB.First(&targetUser, "id = ?", targetUserID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to sync this user"})
		return
	}

	result, err := syncManagedUserPrincipals(c.Request.Context(), &targetUser)
	sanitizeUserMQTT(&targetUser)
	if err != nil {
		LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_principal_sync", "warning", err.Error())
		c.JSON(http.StatusBadGateway, gin.H{
			"user":        targetUser,
			"error":       "User principal sync failed",
			"sync_errors": result.Errors,
		})
		return
	}

	LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "user_principal_sync", "success", "")
	c.JSON(http.StatusOK, gin.H{"user": targetUser})
}

type managedUserPrincipalSyncResult struct {
	Errors map[string]string
}

// revokeManagedUserPrincipalForRoleChange removes the old broker identity
// before a mutable role is written. Reusing an MQTT principal across a role
// transition would leave its remote ACL valid until a later manual sync.
// Returning false for an absent principal preserves the existing lazy-create
// behavior for accounts that have never been synchronized.
func revokeManagedUserPrincipalForRoleChange(ctx context.Context, userID string) (bool, error) {
	var principal models.MQTTPrincipal
	err := database.DB.Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerUser, userID).First(&principal).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := mqttsync.DeletePrincipalForOwner(ctx, database.DB, models.MQTTPrincipalOwnerUser, userID); err != nil {
		return true, err
	}
	return true, nil
}

func deleteManagedUserPrincipals(ctx context.Context, userID string) (managedUserPrincipalSyncResult, error) {
	result := managedUserPrincipalSyncResult{Errors: map[string]string{}}
	if err := mqttsync.DeletePrincipalForOwner(ctx, database.DB, models.MQTTPrincipalOwnerUser, userID); err != nil {
		result.Errors["mqtt"] = err.Error()
		return result, principalSyncError(result.Errors)
	}
	return result, nil
}

func syncManagedUserPrincipals(ctx context.Context, user *models.User) (managedUserPrincipalSyncResult, error) {
	result := managedUserPrincipalSyncResult{Errors: map[string]string{}}
	if user == nil {
		return result, nil
	}
	if !mqttsync.UserRoleNeedsPrincipal(user.Role) {
		if err := mqttsync.DeletePrincipalForOwner(ctx, database.DB, models.MQTTPrincipalOwnerUser, user.ID); err != nil {
			result.Errors["mqtt"] = err.Error()
		}
		return result, principalSyncError(result.Errors)
	}

	mqttPrincipal, err := mqttsync.EnsurePrincipalForUser(database.DB, *user)
	if err != nil {
		result.Errors["mqtt"] = err.Error()
	} else if mqttPrincipal != nil {
		if err := mqttsync.SyncPrincipal(ctx, database.DB, mqttPrincipal); err != nil {
			result.Errors["mqtt"] = err.Error()
		}
		user.MQTT = mqttPrincipal
	}
	if err := principalSyncError(result.Errors); err != nil {
		return result, err
	}

	return result, principalSyncError(result.Errors)
}

func principalSyncError(syncErrors map[string]string) error {
	if len(syncErrors) == 0 {
		return nil
	}
	errs := make([]error, 0, len(syncErrors))
	for target, message := range syncErrors {
		errs = append(errs, fmt.Errorf("%s: %s", target, message))
	}
	return errors.Join(errs...)
}

func normalizeManagedUserEmail(email, tenantID string) (string, error) {
	identifier := strings.ToLower(strings.TrimSpace(email))
	if identifier == "" {
		return "", errors.New("username is required")
	}
	if strings.Contains(identifier, "@") {
		return "", errors.New("username must not include a domain")
	}

	if err := ensureTenantExists(strings.TrimSpace(tenantID)); err != nil {
		return "", errors.New("operator not found")
	}
	return managedLoginEmail(identifier), nil
}

func hashManagedUserPassword(password string) (string, error) {
	if len(strings.TrimSpace(password)) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", errors.New("failed to hash password")
	}
	return string(hashedPassword), nil
}

func managedUserEmailExists(email, tenantID, excludeUserID string) (bool, error) {
	query := database.DB.Model(&models.User{}).
		Where("lower(email) = ? AND tenant_id = ?", strings.ToLower(email), strings.TrimSpace(tenantID))
	if excludeUserID != "" {
		query = query.Where("id <> ?", excludeUserID)
	}

	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func resolveManagedTenantID(actorRole, currentTenantID, requestedTenantID string) (string, int, error) {
	if actorRole == "super_admin" {
		tenantID := strings.TrimSpace(requestedTenantID)
		if tenantID == "" {
			return "", http.StatusBadRequest, errors.New("target_operator_id is required")
		}
		return tenantID, http.StatusOK, nil
	}

	if actorRole != "admin" {
		return "", http.StatusForbidden, errors.New("Only admins can manage users")
	}
	if strings.TrimSpace(currentTenantID) == "" {
		return "", http.StatusUnauthorized, errors.New("Operator context missing")
	}
	return currentTenantID, http.StatusOK, nil
}

func ensureTenantExists(tenantID string) error {
	var count int64
	if err := database.DB.Model(&models.Tenant{}).Where("id = ?", tenantID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}
