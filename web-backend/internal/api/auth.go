package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type LoginRequest struct {
	// Email is accepted only by the legacy /api compatibility routes.
	Email        string `json:"email" form:"email"`
	Username     string `json:"username" form:"username"`
	OperatorSlug string `json:"operator_slug" form:"operator_slug"`
	TenantSlug   string `json:"tenant_slug" form:"tenant_slug"`
	Password     string `json:"password" form:"password" binding:"required"`
	ReturnTo     string `json:"return_to" form:"return_to"`
}

type PaymentAccessRequest struct {
	PaymentID string `json:"payment_id"`
	Provider  string `json:"provider"`
	Account   string `json:"account"`
	TenantID  string `json:"tenant_id"`
}

// Register handles user registration
func Register(c *gin.Context) {
	c.JSON(http.StatusForbidden, gin.H{
		"error": "Self-registration is disabled. Accounts must be created by an administrator.",
	})
}

// Login handles user login
func Login(c *gin.Context) {
	var req LoginRequest
	browserForm := isBrowserFormRequest(c)
	var bindErr error
	if browserForm {
		bindErr = c.ShouldBind(&req)
	} else {
		bindErr = c.ShouldBindJSON(&req)
	}
	if bindErr != nil {
		respondLoginError(c, browserForm, http.StatusBadRequest, bindErr.Error())
		return
	}

	identifier := strings.TrimSpace(req.Username)
	if identifier == "" && !isVersionedAPIRequest(c) {
		identifier = strings.TrimSpace(req.Email)
	}
	if identifier == "" {
		respondLoginError(c, browserForm, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	scopeSlug := strings.TrimSpace(req.OperatorSlug)
	if scopeSlug == "" {
		scopeSlug = strings.TrimSpace(req.TenantSlug)
	}
	email, tenant, err := tenantLoginEmail(identifier, tenantSlugFromRequest(c, scopeSlug))
	if err != nil {
		LogSecurityEvent(c, "", identifier, "", "login", "denied", "Invalid operator or username")
		respondLoginError(c, browserForm, tenantNotFoundStatus(err), "Invalid credentials")
		return
	}

	// Find user
	var user models.User
	query := database.DB.Where("lower(email) = ?", strings.ToLower(email))
	if tenant != nil {
		query = query.Where("tenant_id = ?", tenant.ID)
	} else {
		query = query.Where("role = ?", "super_admin")
	}
	if err := query.First(&user).Error; err != nil {
		fmt.Printf("Login failed for %s: %v\n", email, err)
		LogSecurityEvent(c, "", email, "", "login", "denied", "User not found")
		respondLoginError(c, browserForm, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if tenant == nil && user.Role != "super_admin" {
		LogSecurityEvent(c, user.ID, user.Email, user.TenantID, "login", "denied", "Operator context missing")
		respondLoginError(c, browserForm, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	// Check password
	if user.PasswordHash == nil {
		respondLoginError(c, browserForm, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(req.Password)); err != nil {
		LogSecurityEvent(c, user.ID, user.Email, user.TenantID, "login", "denied", "Invalid password")
		respondLoginError(c, browserForm, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	LogSecurityEvent(c, user.ID, user.Email, user.TenantID, "login", "success", "")

	if !c.GetBool(businessAccountScopeKey) {
		if err := attachStoredUserMQTTPrincipal(&user); err != nil {
			respondLoginError(c, browserForm, http.StatusInternalServerError, "Failed to load MQTT principal")
			return
		}
	}

	// Platform administrators authenticate globally and never carry an
	// operator scope in either their token or response payload.
	token, err := middleware.GenerateToken(user.ID, user.Email, operatorScopeID(user), user.Role)
	if err != nil {
		respondLoginError(c, browserForm, http.StatusInternalServerError, "Failed to generate token")
		return
	}
	setAuthCookie(c, token)
	if browserForm {
		c.Redirect(http.StatusSeeOther, safeBrowserReturnTo(req.ReturnTo))
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  authUserResponse(user),
	})
}

func isBrowserFormRequest(c *gin.Context) bool {
	contentType := strings.ToLower(c.ContentType())
	return contentType == "application/x-www-form-urlencoded" || strings.HasPrefix(contentType, "multipart/form-data")
}

func respondLoginError(c *gin.Context, browserForm bool, status int, message string) {
	if browserForm {
		code := "invalid_credentials"
		if status >= http.StatusInternalServerError {
			code = "unavailable"
		}
		query := url.Values{"login_error": {code}}
		rawReturnTo := strings.TrimSpace(c.PostForm("return_to"))
		if returnTo := safeBrowserReturnTo(rawReturnTo); rawReturnTo != "" && (returnTo != "/" || rawReturnTo == "/") {
			query.Set("return_to", returnTo)
		}
		c.Redirect(http.StatusSeeOther, "/login?"+query.Encode())
		return
	}
	c.JSON(status, gin.H{"error": message})
}

func safeBrowserReturnTo(candidate string) string {
	candidate = strings.TrimSpace(candidate)
	if !strings.HasPrefix(candidate, "/") || strings.HasPrefix(candidate, "//") || strings.Contains(candidate, "\\") {
		return "/"
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") {
		return "/"
	}
	return parsed.String()
}

func PaymentAccessLogin(c *gin.Context) {
	var req PaymentAccessRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusForbidden, gin.H{
		"error": "Payment access login requires a verified login session",
	})
}

// Logout handles user logout and logging
func Logout(c *gin.Context) {
	clearAuthCookie(c)
	LogSecurityEvent(c, "", "", "", "logout", "success", "")
	if isBrowserFormRequest(c) {
		c.Redirect(http.StatusSeeOther, "/login")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Logged out successfully"})
}

// GetCurrentUser returns the authenticated user's information
func GetCurrentUser(c *gin.Context) {
	userID, _ := c.Get("user_id")

	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			clearAuthCookie(c)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Session is no longer valid"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load current user"})
		return
	}
	if !c.GetBool(businessAccountScopeKey) {
		if err := attachStoredUserMQTTPrincipal(&user); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT principal"})
			return
		}
	}

	resp := authUserResponse(user)
	resp["contact_name"] = user.ContactName
	resp["phone"] = user.Phone
	resp["address"] = user.Address
	resp["created_at"] = user.CreatedAt
	c.JSON(http.StatusOK, resp)
}

func authUserResponse(user models.User) gin.H {
	operatorID := operatorScopeID(user)
	resp := gin.H{
		"id":                       user.ID,
		"username":                 usernameFromStoredIdentifier(user.Email),
		"email":                    user.Email,
		"tenant_id":                operatorID,
		"operator_id":              operatorID,
		"role":                     user.Role,
		"contact_name":             user.ContactName,
		"phone":                    user.Phone,
		"totp_enabled":             user.TOTPEnabled,
		"password_change_required": user.PasswordChangeRequired,
	}
	if user.MQTT != nil {
		resp["mqtt"] = sanitizeMQTTPrincipal(user.MQTT)
	}
	return resp
}

func operatorScopeID(user models.User) string {
	if user.Role == "super_admin" {
		return ""
	}
	return user.TenantID
}

// usernameFromStoredIdentifier exposes the new account vocabulary while the
// existing email-shaped storage value remains available to legacy clients.
func usernameFromStoredIdentifier(identifier string) string {
	value := strings.TrimSpace(identifier)
	if at := strings.Index(value, "@"); at > 0 {
		return value[:at]
	}
	return value
}

func GetCurrentUserMQTTCredentials(c *gin.Context) {
	userID := c.GetString("user_id")
	if strings.TrimSpace(userID) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}

	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "MQTT credentials not found"})
		return
	}
	if !mqttsync.UserRoleNeedsPrincipal(user.Role) {
		c.JSON(http.StatusNotFound, gin.H{"error": "MQTT credentials not found"})
		return
	}

	if err := attachStoredUserMQTTPrincipal(&user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT credentials"})
		return
	}
	if user.MQTT == nil || !user.MQTT.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": "MQTT credentials not found"})
		return
	}
	if user.MQTT.SyncStatus != models.MQTTPrincipalSyncSynced {
		c.JSON(http.StatusConflict, gin.H{"error": "MQTT credentials have not been synchronized by an administrator"})
		return
	}

	credential, err := newMQTTCredentialResponse(user.MQTT)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "MQTT credentials are invalid", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"mqtt": credential})
}

func attachStoredUserMQTTPrincipal(user *models.User) error {
	if user == nil {
		return nil
	}
	if !mqttsync.UserRoleNeedsPrincipal(user.Role) {
		user.MQTT = nil
		return nil
	}

	users := []models.User{*user}
	if err := mqttsync.AttachStoredPrincipalsToUsers(database.DB, users); err != nil {
		return err
	}
	user.MQTT = users[0].MQTT
	return nil
}

func setAuthCookie(c *gin.Context, token string) {
	maxAge := int(middleware.TokenExpiryDuration().Seconds())
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(middleware.AuthCookieName, token, maxAge, "/", "", shouldSecureAuthCookie(c), true)
}

func clearAuthCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(middleware.AuthCookieName, "", -1, "/", "", shouldSecureAuthCookie(c), true)
}

func shouldSecureAuthCookie(c *gin.Context) bool {
	if c.Request != nil && c.Request.TLS != nil {
		return true
	}
	return strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
}

type managedUserResponse struct {
	models.User
	Username   string `json:"username"`
	OperatorID string `json:"operator_id"`
}

func newManagedUserResponse(user models.User) managedUserResponse {
	return managedUserResponse{
		User:       user,
		Username:   usernameFromStoredIdentifier(user.Email),
		OperatorID: user.TenantID,
	}
}

// ListUsers returns all users in the current operator scope.
func ListUsers(c *gin.Context) {
	currentUserRole := c.GetString("user_role")
	if currentUserRole != "admin" && currentUserRole != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only admins can list users"})
		return
	}

	var users []models.User
	queryBase := database.DB
	if currentUserRole == "admin" {
		queryBase = TenantDB(c)
	}
	query := tenantUserQuery(queryBase)
	if currentUserRole == "admin" {
		query = query.Where("role = ?", "printer_store")
	} else if targetTenantID := strings.TrimSpace(c.Query("target_tenant_id")); targetTenantID != "" {
		query = query.Where("tenant_id = ?", targetTenantID)
	}
	if role := strings.TrimSpace(c.Query("role")); role != "" && currentUserRole == "super_admin" {
		query = query.Where("role = ?", role)
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count users"})
		return
	}
	if err := query.Order("created_at DESC").Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch users"})
		return
	}
	if !c.GetBool(businessAccountScopeKey) {
		if err := mqttsync.AttachStoredPrincipalsToUsers(database.DB, users); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT principals", "details": err.Error()})
			return
		}
		sanitizeUsersMQTT(users)
	}

	responseUsers := make([]managedUserResponse, 0, len(users))
	for _, user := range users {
		responseUsers = append(responseUsers, newManagedUserResponse(user))
	}
	c.JSON(http.StatusOK, gin.H{"users": responseUsers, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// ListAllUsers returns all users in the system (Super Admin only)
func ListAllUsers(c *gin.Context) {
	if c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only super admins can list all users"})
		return
	}

	type UserWithTenant struct {
		models.User
		Username     string `json:"username"`
		TenantName   string `json:"tenant_name"`
		TenantSlug   string `json:"tenant_slug"`
		OperatorName string `json:"operator_name"`
		OperatorSlug string `json:"operator_slug"`
		OperatorID   string `json:"operator_id"`
	}

	page, pageSize := boundedPageQuery(c, 20, 100)
	baseQuery := tenantUserQuery(database.DB)
	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count all users"})
		return
	}

	var users []UserWithTenant
	if err := baseQuery.
		Select("users.*, tenants.name as tenant_name, tenants.slug as tenant_slug").
		Joins("left join tenants on users.tenant_id = tenants.id").
		Order("users.created_at DESC").Order("users.id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&users).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch all users"})
		return
	}
	if !c.GetBool(businessAccountScopeKey) {
		baseUsers := make([]models.User, 0, len(users))
		for _, user := range users {
			baseUsers = append(baseUsers, user.User)
		}
		if err := mqttsync.AttachStoredPrincipalsToUsers(database.DB, baseUsers); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT principals", "details": err.Error()})
			return
		}
		for idx := range users {
			users[idx].User = baseUsers[idx]
			sanitizeUserMQTT(&users[idx].User)
		}
	}
	for idx := range users {
		users[idx].OperatorID = users[idx].TenantID
		users[idx].OperatorName = users[idx].TenantName
		users[idx].OperatorSlug = users[idx].TenantSlug
		users[idx].Username = usernameFromStoredIdentifier(users[idx].Email)
	}

	c.JSON(http.StatusOK, gin.H{"users": users, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// AuthMiddleware is re-exported from middleware package
func AuthMiddleware() gin.HandlerFunc {
	return middleware.AuthMiddleware()
}

// AdminMiddleware is re-exported from middleware package
func AdminMiddleware() gin.HandlerFunc {
	return middleware.AdminOnly()
}

// SuperAdminMiddleware is re-exported from middleware package
func SuperAdminMiddleware() gin.HandlerFunc {
	return middleware.SuperAdminOnly()
}

// RoleMiddleware is re-exported from middleware package for explicit route-level role checks.
func RoleMiddleware(roles ...string) gin.HandlerFunc {
	return middleware.RoleCheck(roles...)
}

func TenantAdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetString("user_role") != "admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "Only tenant admins can access this resource"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// UpdateUserRole updates a user's role
func UpdateUserRole(c *gin.Context) {
	targetUserID := c.Param("id")
	var input struct {
		Role string `json:"role" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !isAssignableUserRole(input.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid role"})
		return
	}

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

	// Permission checks
	if !isAdminManagedUserRole(input.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid role"})
		return
	}
	if !canActorManageUser(currentUserRole, currentTenantID, targetUser) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Insufficient permissions to change this user's role"})
		return
	}
	if !canActorAssignManagedRole(currentUserRole, input.Role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "This actor cannot assign the requested role"})
		return
	}
	if currentUserRole == "admin" && !canTenantAdminManageRole(targetUser.Role, input.Role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Tenant admins can only manage printer store accounts"})
		return
	}

	roleChanged := targetUser.Role != input.Role
	principalRevoked := false
	if roleChanged && !c.GetBool(businessAccountScopeKey) {
		var err error
		principalRevoked, err = revokeManagedUserPrincipalForRoleChange(c.Request.Context(), targetUser.ID)
		if err != nil {
			LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "role_change", "error", "mqtt_principal_revoke: "+err.Error())
			c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to revoke the user's MQTT principal before changing role"})
			return
		}
	}

	if err := database.DB.Model(&targetUser).Update("role", input.Role).Error; err != nil {
		LogSecurityEvent(c, "", "", "", "role_change", "error", "Target: "+targetUserID+" New Role: "+input.Role)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update user role"})
		return
	}

	response := gin.H{"message": "User role updated successfully"}
	if roleChanged && principalRevoked {
		updatedUser := targetUser
		updatedUser.Role = input.Role
		result, syncErr := syncManagedUserPrincipals(c.Request.Context(), &updatedUser)
		if syncErr != nil {
			LogSecurityEvent(c, targetUser.ID, targetUser.Email, targetUser.TenantID, "role_change_principal_sync", "warning", syncErr.Error())
			response["principal_sync_errors"] = result.Errors
		} else {
			response["principal_sync"] = "synced"
		}
	}

	LogSecurityEvent(c, "", "", "", "role_change", "success", "Target: "+targetUserID+" New Role: "+input.Role)
	c.JSON(http.StatusOK, response)
}

// UpdateProfile updates the current user's profile
func UpdateProfile(c *gin.Context) {
	userID, _ := c.Get("user_id")
	var req struct {
		Username string `json:"username"`
		// Email is accepted only by the legacy /api compatibility routes.
		Email       string `json:"email"`
		ContactName string `json:"contact_name"`
		Phone       string `json:"phone"`
		Address     string `json:"address"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]interface{}{}
	username := strings.TrimSpace(req.Username)
	if username == "" && isVersionedAPIRequest(c) && strings.TrimSpace(req.Email) != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username is required"})
		return
	}
	if username == "" && !isVersionedAPIRequest(c) {
		username = strings.TrimSpace(req.Email)
	}
	if username != "" {
		var user models.User
		if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
			return
		}
		username = strings.ToLower(username)
		if strings.Contains(username, "@") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "username must not include a domain"})
			return
		}
		if user.Role == "super_admin" {
			updates["email"] = username
		} else {
			email, err := normalizeManagedUserEmail(username, user.TenantID)
			if err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			updates["email"] = email
		}
	}
	updates["contact_name"] = req.ContactName
	updates["phone"] = req.Phone
	updates["address"] = req.Address

	if err := database.DB.Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update profile"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Profile updated successfully"})
}

// ChangePassword updates the current user's password
func ChangePassword(c *gin.Context) {
	userID, _ := c.Get("user_id")
	var req struct {
		OldPassword string `json:"old_password" binding:"required"`
		NewPassword string `json:"new_password" binding:"required,min=8"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var user models.User
	if err := database.DB.First(&user, "id = ?", userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	if user.PasswordHash == nil || *user.PasswordHash == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Password login is not enabled for this account"})
		return
	}

	// Verify old password
	if err := bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(req.OldPassword)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid old password"})
		return
	}

	// Hash new password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash password"})
		return
	}

	hashedPasswordStr := string(hashedPassword)
	if err := database.DB.Model(&user).Updates(map[string]any{
		"password_hash":            hashedPasswordStr,
		"password_change_required": false,
	}).Error; err != nil {
		LogSecurityEvent(c, "", "", "", "password_change", "error", "")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update password"})
		return
	}

	LogSecurityEvent(c, "", "", "", "password_change", "success", "")
	c.JSON(http.StatusOK, gin.H{"message": "Password updated successfully", "password_change_required": false})
}
