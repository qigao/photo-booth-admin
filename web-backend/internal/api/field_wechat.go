package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/gin-gonic/gin"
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
	Code string `json:"code" binding:"required"`
}

type fieldWechatBindRequest struct {
	Code string `json:"code" binding:"required"`
	QR   string `json:"qr" binding:"required"`
}

// Login verifies wx.login on the server. An unbound identity is recorded as a
// pending request; only an administrator can approve it for an existing user.
func (h *FieldWechatHandler) Login(c *gin.Context) {
	h.login(c, customeridentity.ProviderWechat, "微信")
}

func (h *FieldWechatHandler) AlipayLogin(c *gin.Context) {
	h.login(c, customeridentity.ProviderAlipay, "支付宝")
}

func (h *FieldWechatHandler) login(c *gin.Context, provider, label string) {
	var req fieldWechatLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": label + "登录 code 无效"})
		return
	}
	if h.auth == nil || !h.auth.Configured(provider) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": label + "登录尚未配置"})
		return
	}
	verified, err := h.auth.Exchange(c.Request.Context(), provider, strings.TrimSpace(req.Code))
	if err != nil || verified.Subject == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": label + "身份验证失败"})
		return
	}
	var account models.OpenIDAccount
	err = h.db.Where("issuer = ? AND subject = ?", provider, verified.Subject).First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var pending models.FieldWechatBindingRequest
		pendingErr := h.db.Where("issuer = ? AND subject = ? AND status = ?", provider, verified.Subject, models.FieldWechatBindingPending).First(&pending).Error
		if pendingErr != nil && !errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取" + label + "绑定申请失败"})
			return
		}
		if errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			pending = models.FieldWechatBindingRequest{Issuer: provider, Subject: verified.Subject, Status: models.FieldWechatBindingPending}
			if err := h.db.Create(&pending).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "创建" + label + "绑定申请失败"})
				return
			}
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusAccepted, gin.H{"status": models.FieldWechatBindingPending, "request_id": pending.ID, "message": label + "身份已提交，等待管理员绑定运维账号"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取" + label + "绑定失败"})
		return
	}
	var user models.User
	if err := h.db.Where("id = ? AND deleted_at IS NULL", account.UserID).First(&user).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "运维账号不存在"})
		return
	}
	if !isFieldOperatorRole(user.Role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "账号没有现场运维权限"})
		return
	}
	jwtToken, err := middleware.GenerateToken(user.ID, user.Email, operatorScopeID(user), user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成登录会话失败"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"token": jwtToken, "user": authUserResponse(user), "wechat_bound": provider == customeridentity.ProviderWechat})
}

// BindWithOperatorQR verifies a WeChat login and binds it to the operator encoded
// in an operator QR code. Device and printer QRs are for routing after login;
// they must not be used to select a tenant during account creation.
func (h *FieldWechatHandler) BindWithOperatorQR(c *gin.Context) {
	var req fieldWechatBindRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" || strings.TrimSpace(req.QR) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "微信登录 code 或运营商二维码无效"})
		return
	}
	if h.auth == nil || !h.auth.Configured(customeridentity.ProviderWechat) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "微信登录尚未配置"})
		return
	}
	tenantID := operatorIdentityFromQR(strings.TrimSpace(req.QR))
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请扫描运营商二维码进行运维绑定"})
		return
	}
	var tenant models.Tenant
	if err := h.db.Where("id = ? AND deleted_at IS NULL", tenantID).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运营商不存在或已停用"})
		return
	}
	verified, err := h.auth.Exchange(c.Request.Context(), customeridentity.ProviderWechat, strings.TrimSpace(req.Code))
	if err != nil || verified.Subject == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "微信身份验证失败"})
		return
	}

	var account models.OpenIDAccount
	accountErr := h.db.Where("issuer = ? AND subject = ?", customeridentity.ProviderWechat, verified.Subject).First(&account).Error
	var user models.User
	if accountErr == nil {
		if err := h.db.Where("id = ? AND deleted_at IS NULL", account.UserID).First(&user).Error; err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "微信运维账号不存在"})
			return
		}
		if user.TenantID != tenant.ID {
			c.JSON(http.StatusConflict, gin.H{"error": "该微信账号已绑定其它运营商"})
			return
		}
	} else if errors.Is(accountErr, gorm.ErrRecordNotFound) {
		// A QR-bound identity is a passwordless field account. The deterministic
		// identifier makes rescans idempotent while keeping the OpenID private.
		hash := sha256.Sum256([]byte(verified.Subject))
		identifier := "wechat-" + hex.EncodeToString(hash[:])[:24]
		user = models.User{Email: identifier + "@field.invalid", TenantID: tenant.ID, Role: "operations", ContactName: "微信运维"}
		err = h.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("email = ? AND tenant_id = ? AND deleted_at IS NULL", user.Email, user.TenantID).First(&user).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				if err := tx.Create(&user).Error; err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			return tx.Create(&models.OpenIDAccount{UserID: user.ID, Subject: verified.Subject, Issuer: customeridentity.ProviderWechat, TenantID: tenant.ID}).Error
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "创建微信运维账号失败"})
			return
		}
	} else {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信运维账号失败"})
		return
	}
	if user.TenantID != tenant.ID || user.Role != "operations" {
		c.JSON(http.StatusForbidden, gin.H{"error": "微信账号不属于该运营商的运维角色"})
		return
	}
	jwtToken, err := middleware.GenerateToken(user.ID, user.Email, tenant.ID, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成登录会话失败"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"token": jwtToken, "user": authUserResponse(user), "wechat_bound": true, "operator": gin.H{"id": tenant.ID, "name": tenant.Name}})
}

func operatorIdentityFromQR(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if parsed, err := url.Parse(value); err == nil && (parsed.Scheme != "" || parsed.Host != "") {
		q := parsed.Query()
		if parsed.Host != "operator" && parsed.Scheme != "operator" {
			return ""
		}
		for _, key := range []string{"operator_id", "tenant_id", "id"} {
			if id := strings.TrimSpace(q.Get(key)); id != "" {
				return id
			}
		}
		path := strings.Trim(parsed.Path, "/")
		if path != "" {
			return path
		}
		return ""
	}
	if strings.HasPrefix(value, "operator:") {
		return strings.TrimSpace(strings.SplitN(value, ":", 2)[1])
	}
	return ""
}

// BindWithCameraQR is retained as a source-compatible alias for integrations
// that still use the old handler name. It now accepts operator QR payloads.
func (h *FieldWechatHandler) BindWithCameraQR(c *gin.Context) { h.BindWithOperatorQR(c) }

func isFieldOperatorRole(role string) bool {
	return role == "printer_store" || role == "operations" || role == "admin" || role == "super_admin"
}

// ListBindings returns pending (or explicitly requested) binding requests for
// the admin approval screen/API.
func (h *FieldWechatHandler) ListBindings(c *gin.Context) {
	status := strings.TrimSpace(c.DefaultQuery("status", models.FieldWechatBindingPending))
	if status != models.FieldWechatBindingPending && status != models.FieldWechatBindingApproved && status != models.FieldWechatBindingRejected {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的绑定申请状态"})
		return
	}
	var requests []models.FieldWechatBindingRequest
	query := h.db.Where("status = ?", status).Order("created_at DESC")
	if c.GetString("user_role") == "admin" {
		query = query.Where("tenant_id = ? OR tenant_id = ''", GetTenantID(c))
	}
	if err := query.Find(&requests).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定申请失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": requests, "total": len(requests)})
}

type fieldWechatBindingDecision struct {
	UserID string `json:"user_id" binding:"required"`
	Reason string `json:"reason"`
}

func (h *FieldWechatHandler) Approve(c *gin.Context) {
	var decision fieldWechatBindingDecision
	if err := c.ShouldBindJSON(&decision); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var request models.FieldWechatBindingRequest
	if err := h.db.Where("id = ? AND status = ?", c.Param("id"), models.FieldWechatBindingPending).First(&request).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "微信绑定申请不存在或已处理"})
		return
	}
	var user models.User
	if err := h.db.Where("id = ? AND deleted_at IS NULL", decision.UserID).First(&user).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运维账号不存在"})
		return
	}
	if !isFieldOperatorRole(user.Role) {
		c.JSON(http.StatusForbidden, gin.H{"error": "目标账号没有现场运维权限"})
		return
	}
	if c.GetString("user_role") == "admin" && GetTenantID(c) != user.TenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "不能绑定其它运营商的运维账号"})
		return
	}
	now := time.Now().UTC()
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var existing models.OpenIDAccount
		if err := tx.Where("issuer = ? AND subject = ?", request.Issuer, request.Subject).First(&existing).Error; err == nil {
			return gorm.ErrDuplicatedKey
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Create(&models.OpenIDAccount{UserID: user.ID, Subject: request.Subject, Issuer: request.Issuer, TenantID: user.TenantID}).Error; err != nil {
			return err
		}
		return tx.Model(&request).Updates(map[string]any{"status": models.FieldWechatBindingApproved, "user_id": user.ID, "tenant_id": user.TenantID, "reviewed_by": c.GetString("user_id"), "review_reason": strings.TrimSpace(decision.Reason), "reviewed_at": now}).Error
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			c.JSON(http.StatusConflict, gin.H{"error": "微信账号已绑定其它运维账号"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "批准微信绑定失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": models.FieldWechatBindingApproved, "request_id": request.ID, "user_id": user.ID})
}

func (h *FieldWechatHandler) Reject(c *gin.Context) {
	var input struct {
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	result := h.db.Model(&models.FieldWechatBindingRequest{}).Where("id = ? AND status = ?", c.Param("id"), models.FieldWechatBindingPending).Updates(map[string]any{"status": models.FieldWechatBindingRejected, "reviewed_by": c.GetString("user_id"), "review_reason": strings.TrimSpace(input.Reason), "reviewed_at": time.Now().UTC()})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "拒绝微信绑定失败"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "微信绑定申请不存在或已处理"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": models.FieldWechatBindingRejected, "request_id": c.Param("id")})
}
