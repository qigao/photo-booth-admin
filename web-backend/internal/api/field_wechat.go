package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type FieldWechatHandler struct {
	auth CustomerAuthenticator
	db   *gorm.DB
}

func NewFieldWechatHandler(auth CustomerAuthenticator) *FieldWechatHandler {
	return &FieldWechatHandler{auth: auth, db: database.DB}
}

type fieldWechatLoginRequest struct {
	Code         string `json:"code" binding:"required"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	OperatorSlug string `json:"operator_slug"`
}

// Login verifies wx.login on the server. A first login must also prove control
// of an existing field account; the verified OpenID is then linked to it.
func (h *FieldWechatHandler) Login(c *gin.Context) {
	var req fieldWechatLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "微信登录 code 无效"})
		return
	}
	if h.auth == nil || !h.auth.Configured(customeridentity.ProviderWechat) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "微信登录尚未配置"})
		return
	}
	verified, err := h.auth.Exchange(c.Request.Context(), customeridentity.ProviderWechat, strings.TrimSpace(req.Code))
	if err != nil || verified.Subject == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "微信身份验证失败"})
		return
	}
	var account models.OpenIDAccount
	err = h.db.Where("issuer = ? AND subject = ?", customeridentity.ProviderWechat, verified.Subject).First(&account).Error
	var user models.User
	if err == nil {
		if err := h.db.Where("id = ? AND deleted_at IS NULL", account.UserID).First(&user).Error; err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "运维账号不存在"})
			return
		}
	} else if !errorsIsNotFound(err) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定失败"})
		return
	} else {
		if strings.TrimSpace(req.Username) == "" || req.Password == "" {
			c.JSON(http.StatusConflict, gin.H{"error": "该微信尚未绑定运维账号", "code": "field_account_binding_required"})
			return
		}
		identifier, tenant, resolveErr := tenantLoginEmail(strings.TrimSpace(req.Username), tenantSlugFromRequest(c, strings.TrimSpace(req.OperatorSlug)))
		if resolveErr != nil || tenant == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "运维账号或运营商无效"})
			return
		}
		if err := h.db.Where("lower(email) = ? AND tenant_id = ? AND deleted_at IS NULL", strings.ToLower(identifier), tenant.ID).First(&user).Error; err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "运维账号或密码错误"})
			return
		}
		if user.Role != "printer_store" && user.Role != "admin" && user.Role != "super_admin" {
			c.JSON(http.StatusForbidden, gin.H{"error": "账号没有现场运维权限"})
			return
		}
		if user.PasswordHash == nil || bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte(req.Password)) != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "运维账号或密码错误"})
			return
		}
		account = models.OpenIDAccount{UserID: user.ID, Subject: verified.Subject, Issuer: customeridentity.ProviderWechat, TenantID: user.TenantID}
		if err := h.db.Create(&account).Error; err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "微信账号已绑定其他运维账号"})
			return
		}
	}
	if user.Role != "printer_store" && user.Role != "admin" && user.Role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "账号没有现场运维权限"})
		return
	}
	jwtToken, err := middleware.GenerateToken(user.ID, user.Email, operatorScopeID(user), user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成登录会话失败"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"token": jwtToken, "user": authUserResponse(user), "wechat_bound": true})
}

func errorsIsNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }
