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
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var pending models.FieldWechatBindingRequest
		pendingErr := h.db.Where("issuer = ? AND subject = ? AND status = ?", customeridentity.ProviderWechat, verified.Subject, models.FieldWechatBindingPending).First(&pending).Error
		if pendingErr != nil && !errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定申请失败"})
			return
		}
		if errors.Is(pendingErr, gorm.ErrRecordNotFound) {
			pending = models.FieldWechatBindingRequest{Issuer: customeridentity.ProviderWechat, Subject: verified.Subject, Status: models.FieldWechatBindingPending}
			if err := h.db.Create(&pending).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "创建微信绑定申请失败"})
				return
			}
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusAccepted, gin.H{"status": models.FieldWechatBindingPending, "request_id": pending.ID, "message": "微信身份已提交，等待管理员绑定运维账号"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信绑定失败"})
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
	c.JSON(http.StatusOK, gin.H{"token": jwtToken, "user": authUserResponse(user), "wechat_bound": true})
}

// BindWithCameraQR verifies a WeChat login and binds it to the operator that
// owns the camera encoded in the QR code. Camera QR codes are physical
// credentials: they may contain a station id/serial, or a URL with one of the
// station_id, device_id, or serial query parameters. No password is accepted
// or required for this flow.
func (h *FieldWechatHandler) BindWithCameraQR(c *gin.Context) {
	var req fieldWechatBindRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Code) == "" || strings.TrimSpace(req.QR) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "微信登录 code 或相机二维码无效"})
		return
	}
	if h.auth == nil || !h.auth.Configured(customeridentity.ProviderWechat) {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "微信登录尚未配置"})
		return
	}
	stationID, serial := cameraIdentityFromQR(strings.TrimSpace(req.QR))
	if stationID == "" && serial == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "相机二维码不包含有效设备标识"})
		return
	}
	var station models.Station
	query := h.db.Where("deleted_at IS NULL")
	if stationID != "" {
		query = query.Where("id = ?", stationID)
	} else {
		query = query.Where("serial = ?", serial)
	}
	stationErr := query.First(&station).Error
	// Raw QR payloads from older cameras may contain the serial directly.
	if errors.Is(stationErr, gorm.ErrRecordNotFound) && stationID != "" {
		stationErr = h.db.Where("deleted_at IS NULL AND serial = ?", stationID).First(&station).Error
	}
	if stationErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "相机不存在或已停用"})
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
		if user.TenantID != station.TenantID {
			c.JSON(http.StatusConflict, gin.H{"error": "该微信账号已绑定其它运营商"})
			return
		}
	} else if errors.Is(accountErr, gorm.ErrRecordNotFound) {
		// A QR-bound identity is a passwordless field account. The deterministic
		// identifier makes rescans idempotent while keeping the OpenID private.
		hash := sha256.Sum256([]byte(verified.Subject))
		identifier := "wechat-" + hex.EncodeToString(hash[:])[:24]
		user = models.User{Email: identifier + "@field.invalid", TenantID: station.TenantID, Role: "operations", ContactName: "微信运维"}
		err = h.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("email = ? AND tenant_id = ? AND deleted_at IS NULL", user.Email, user.TenantID).First(&user).Error; errors.Is(err, gorm.ErrRecordNotFound) {
				if err := tx.Create(&user).Error; err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
			return tx.Create(&models.OpenIDAccount{UserID: user.ID, Subject: verified.Subject, Issuer: customeridentity.ProviderWechat, TenantID: station.TenantID}).Error
		})
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "创建微信运维账号失败"})
			return
		}
	} else {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取微信运维账号失败"})
		return
	}
	if user.TenantID != station.TenantID || user.Role != "operations" {
		c.JSON(http.StatusForbidden, gin.H{"error": "微信账号不属于该运营商的运维角色"})
		return
	}
	jwtToken, err := middleware.GenerateToken(user.ID, user.Email, station.TenantID, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成登录会话失败"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"token": jwtToken, "user": authUserResponse(user), "wechat_bound": true, "device": gin.H{"id": station.ID, "name": station.Name, "serial": station.Serial, "tenant_id": station.TenantID}})
}

func cameraIdentityFromQR(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", ""
	}
	if parsed, err := url.Parse(value); err == nil && (parsed.Scheme != "" || parsed.Host != "") {
		q := parsed.Query()
		for _, key := range []string{"station_id", "device_id", "camera_id", "id"} {
			if id := strings.TrimSpace(q.Get(key)); id != "" {
				return id, ""
			}
		}
		path := strings.Trim(parsed.Path, "/")
		parts := strings.Split(path, "/")
		if (parsed.Host == "camera" || parsed.Host == "station") && path != "" {
			return parts[len(parts)-1], ""
		}
		if len(parts) >= 2 && (parts[len(parts)-2] == "camera" || parts[len(parts)-2] == "station") {
			return parts[len(parts)-1], ""
		}
		if parsed.Scheme == "station" || parsed.Scheme == "camera" {
			return strings.Trim(path, "/"), ""
		}
		if serial := strings.TrimSpace(q.Get("serial")); serial != "" {
			return "", serial
		}
		return "", ""
	}
	if strings.HasPrefix(value, "station:") || strings.HasPrefix(value, "camera:") {
		return strings.SplitN(value, ":", 2)[1], ""
	}
	return value, ""
}

// CameraQR returns the canonical payload to print on a camera. The payload is
// intentionally opaque to the miniapp; the binding endpoint resolves it
// against the station table and derives the tenant server-side.
func (h *FieldWechatHandler) CameraQR(c *gin.Context) {
	var station models.Station
	query := h.db.Where("id = ? AND deleted_at IS NULL", c.Param("id"))
	if c.GetString("user_role") == "admin" {
		query = query.Where("tenant_id = ?", GetTenantID(c))
	}
	if err := query.First(&station).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "相机不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"qr": "frame://camera/" + station.ID, "device_id": station.ID, "tenant_id": station.TenantID})
}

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
