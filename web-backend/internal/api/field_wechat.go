package api

import (
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/middleware"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/customeridentity"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FieldWechatHandler struct {
	auth CustomerAuthenticator
	db   *gorm.DB
}

func NewFieldWechatHandler(auth CustomerAuthenticator) *FieldWechatHandler {
	return &FieldWechatHandler{auth: auth, db: database.DB}
}

type fieldWechatLoginRequest struct {
	Code         string  `json:"code" binding:"required"`
	OperatorSlug *string `json:"operator_slug" binding:"omitempty,max=80"`
	DisplayName  string  `json:"display_name" binding:"max=80"`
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
	var tenantID string
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	slug := ""
	if req.OperatorSlug != nil {
		slug = strings.TrimSpace(*req.OperatorSlug)
	}
	if slug != "" {
		var tenant models.Tenant
		if err := h.db.Select("id").First(&tenant, "slug = ?", slug).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				c.JSON(http.StatusBadRequest, gin.H{"error": "运营商标识无效"})
			} else {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取运营商"})
			}
			return
		}
		tenantID = tenant.ID
	}
	var account models.OpenIDAccount
	err = h.db.Where("issuer = ? AND subject = ?", provider, verified.Subject).First(&account).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if provider == customeridentity.ProviderWechat && req.OperatorSlug != nil && tenantID == "" {
			c.Header("Cache-Control", "no-store")
			c.JSON(http.StatusAccepted, gin.H{"status": models.FieldWechatBindingPending, "message": "请填写运营商标识和微信显示名"})
			return
		}
		if tenantID != "" && provider == customeridentity.ProviderWechat && (req.DisplayName == "" || strings.ContainsAny(req.DisplayName, "\x00\r\n")) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请填写用于审核的微信显示名"})
			return
		}
		var pending models.FieldWechatBindingRequest
		pendingErr := h.db.Where("issuer = ? AND subject = ? AND status = ? AND tenant_id = ?", provider, verified.Subject, models.FieldWechatBindingPending, tenantID).First(&pending).Error
		if pendingErr != nil && !errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取" + label + "绑定申请失败"})
			return
		}
		if errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			pending = models.FieldWechatBindingRequest{Issuer: provider, Subject: verified.Subject, Status: models.FieldWechatBindingPending, TenantID: tenantID, DisplayName: req.DisplayName}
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
	if tenantID != "" && tenantID != user.TenantID {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前微信已绑定其他运营商"})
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

func isFieldOperatorRole(role string) bool {
	return role == "printer_store" || role == "operations" || role == "admin" || role == "super_admin"
}

func (h *FieldWechatHandler) bindingScope(c *gin.Context, db *gorm.DB) *gorm.DB {
	if c.GetString("user_role") == "super_admin" {
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			return db.Where("tenant_id = ?", tenantID)
		}
		return db
	}
	if tenantID := GetTenantID(c); tenantID != "" {
		return db.Where("(tenant_id = ? OR (tenant_id = '' AND issuer = ?))", tenantID, customeridentity.ProviderAlipay)
	}
	return db.Where("1 = 0")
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
	query := h.bindingScope(c, h.db.Model(&models.FieldWechatBindingRequest{})).Where("status = ?", status)
	if issuer := c.Query("issuer"); issuer != "" {
		query = query.Where("issuer = ?", issuer)
	}
	if userID := strings.TrimSpace(c.Query("user_id")); userID != "" {
		query = query.Where("user_id = ?", userID)
	}
	var total int64
	page, size := boundedPageQuery(c, 20, 100)
	if page > math.MaxInt/size {
		c.JSON(http.StatusBadRequest, gin.H{"error": "绑定申请页码超出范围"})
		return
	}
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定申请失败"})
		return
	}
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * size).Limit(size).
		Omit("subject").Find(&requests).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定申请失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": requests, "total": total, "page": page, "page_size": size})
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
	if err := h.bindingScope(c, h.db).Where("id = ? AND status = ?", c.Param("id"), models.FieldWechatBindingPending).First(&request).Error; err != nil {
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
	if (c.GetString("user_role") == "admin" && GetTenantID(c) != user.TenantID) || (request.TenantID != "" && request.TenantID != user.TenantID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "不能绑定其它运营商的运维账号"})
		return
	}
	now := time.Now().UTC()
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := h.bindingScope(c, tx).Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&request, "id = ? AND status = ?", request.ID, models.FieldWechatBindingPending).Error; err != nil {
			return err
		}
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
		if errors.Is(err, gorm.ErrDuplicatedKey) || errors.Is(err, gorm.ErrRecordNotFound) {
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
	result := h.bindingScope(c, h.db.Model(&models.FieldWechatBindingRequest{})).Where("id = ? AND status = ?", c.Param("id"), models.FieldWechatBindingPending).Updates(map[string]any{"status": models.FieldWechatBindingRejected, "reviewed_by": c.GetString("user_id"), "review_reason": strings.TrimSpace(input.Reason), "reviewed_at": time.Now().UTC()})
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
