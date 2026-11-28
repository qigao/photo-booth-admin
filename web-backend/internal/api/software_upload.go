package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const softwareZIPMaxBytes = 512 << 20
const softwareSignedZIPMaxBytes = 128 << 20
const softwareUploadPending = "pending"
const softwareUploadStored = "uploaded"

var softwareVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,79}$`)

type softwareUploadStorage interface {
	storage.ObjectInspector
	PresignNewZIP(context.Context, string, int64) (string, error)
	OpenObject(context.Context, string) (io.ReadCloser, error)
	GeneratePresignedAttachmentGetURL(context.Context, string) (string, error)
}

type SoftwareUploadHandler struct {
	storage softwareUploadStorage
	checks  chan struct{}
}

func NewSoftwareUploadHandler(store storage.Storage) *SoftwareUploadHandler {
	archives, _ := store.(softwareUploadStorage)
	return &SoftwareUploadHandler{storage: archives, checks: make(chan struct{}, 4)}
}

func softwareUploadScope(c *gin.Context) (string, bool) {
	if c.GetString("user_role") == "super_admin" {
		return "", true
	}
	if tenant := GetTenantID(c); c.GetString("user_role") == "admin" && tenant != "" {
		return tenant, true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "当前账号无权访问软件包"})
	return "", false
}

var softwareResourceComponents = []string{"screensaver", "photo_templates", "background"}

func softwarePackageKind(component string) string {
	switch component {
	case "screensaver", "photo_templates", "background":
		return component
	default:
		return "app"
	}
}

func softwareUploadKey(id string) string { return "software-uploads/" + id + ".zip" }

func softwarePackageKey(record models.SoftwareUpload) string {
	if kind := softwarePackageKind(record.Component); kind != "app" {
		return "software-uploads/" + kind + "/" + record.ID + ".zip"
	}
	return softwareUploadKey(record.ID)
}

func filterSoftwarePackageKind(db *gorm.DB, kind string) *gorm.DB {
	if kind == "app" {
		return db.Where("component NOT IN ?", softwareResourceComponents)
	}
	return db.Where("component = ?", kind)
}

func visibleSoftwareUploads(db *gorm.DB, scope string) *gorm.DB {
	if scope == "" {
		return db.Where("tenant_id = ?", scope)
	}
	return db.Where("(tenant_id = ? OR (tenant_id = ? AND status = ?))", scope, "", softwareUploadStored)
}

func (h *SoftwareUploadHandler) List(c *gin.Context) {
	scope, ok := softwareUploadScope(c)
	if !ok {
		return
	}
	page, size := pageFromQuery(c), pageSizeFromQuery(c)
	if page > math.MaxInt/size {
		c.JSON(http.StatusBadRequest, gin.H{"error": "上传历史页码超出范围"})
		return
	}
	db := database.DB.WithContext(c.Request.Context()).Model(&models.SoftwareUpload{})
	if scope != "" {
		db = visibleSoftwareUploads(db, scope)
	}
	switch kind := c.Query("kind"); kind {
	case "app", "screensaver", "photo_templates", "background":
		db = filterSoftwarePackageKind(db, kind)
	case "":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "包分类无效"})
		return
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取软件上传历史"})
		return
	}
	type uploadHistoryRow struct {
		models.SoftwareUpload
		OperatorID   string `gorm:"-" json:"operator_id,omitempty"`
		OperatorName string `json:"operator_name,omitempty"`
		CanComplete  bool   `json:"can_complete"`
		CanDownload  bool   `json:"can_download"`
		Shared       bool   `json:"shared"`
	}
	if scope == "" {
		db = db.Select("software_uploads.*, COALESCE(tenants.name, '') AS operator_name").
			Joins("LEFT JOIN tenants ON tenants.id = software_uploads.tenant_id AND tenants.deleted_at IS NULL")
	} else {
		db = db.Select("software_uploads.*")
	}
	history := make([]uploadHistoryRow, 0)
	if err := db.Order("software_uploads.created_at DESC, software_uploads.id DESC").Offset((page - 1) * size).Limit(size).Find(&history).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取软件上传历史"})
		return
	}
	for i := range history {
		item := &history[i]
		item.Shared = item.TenantID == "" && item.Status == softwareUploadStored
		if scope == "" {
			item.OperatorID = item.TenantID
		}
		if item.Shared && scope != "" {
			item.UploadedBy = ""
		}
		item.CanComplete = item.TenantID == scope && item.Status == softwareUploadPending && item.UserID == c.GetString("user_id")
		item.CanDownload = item.Status == softwareUploadStored && (item.TenantID == scope || (scope != "" && item.Shared))
	}
	c.JSON(http.StatusOK, gin.H{"items": history, "total": total, "page": page, "page_size": size})
}

func (h *SoftwareUploadHandler) DownloadURL(c *gin.Context) {
	scope, ok := softwareUploadScope(c)
	if !ok {
		return
	}
	db := visibleSoftwareUploads(database.DB.WithContext(c.Request.Context()), scope)
	var record models.SoftwareUpload
	if err := db.Where("id = ? AND status = ?", c.Param("id"), softwareUploadStored).First(&record).Error; err != nil {
		softwareUploadReadError(c, err)
		return
	}
	if h.storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "软件包存储不可用"})
		return
	}
	url, err := h.storage.GeneratePresignedAttachmentGetURL(c.Request.Context(), softwarePackageKey(record))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "无法签发 S3 下载地址"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"download_url": url})
}

type softwareUploadInput struct {
	ID        string `json:"id" binding:"required"`
	Model     string `json:"model" binding:"required"`
	Component string `json:"component" binding:"required,oneof=camera trident image-mcp manager screensaver photo_templates background"`
	Platform  string `json:"platform" binding:"required,oneof=windows-x64 windows-arm64 android-arm64"`
	Version   string `json:"version" binding:"required"`
	Filename  string `json:"filename" binding:"required,max=240"`
	SizeBytes int64  `json:"size_bytes" binding:"required,min=22"`
	Signature string `json:"signature" binding:"max=16384"`
}

func (h *SoftwareUploadHandler) Start(c *gin.Context) {
	scope, ok := softwareUploadScope(c)
	if !ok {
		return
	}
	var input softwareUploadInput
	if c.ShouldBindJSON(&input) != nil || !softwareVersion.MatchString(input.Version) ||
		!strings.HasSuffix(strings.ToLower(input.Filename), ".zip") || strings.ContainsAny(input.Filename, "/\\\x00\r\n") ||
		input.SizeBytes > softwareZIPMaxBytes || c.GetString("user_id") == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写有效的软件版本和 ZIP 文件。单包上限为 512 MiB"})
		return
	}
	id, err := uuid.Parse(input.ID)
	if err != nil || id.Version() != 4 || id.String() != input.ID || input.Platform == "android-arm64" && input.Component != "camera" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "软件上传标识或目标组合无效"})
		return
	}
	if input.Signature != "" {
		decoded, err := base64.StdEncoding.Strict().DecodeString(input.Signature)
		if err != nil || base64.StdEncoding.EncodeToString(decoded) != input.Signature ||
			input.Platform == "android-arm64" || softwarePackageKind(input.Component) != "app" ||
			input.SizeBytes > softwareSignedZIPMaxBytes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "远程升级包需要 Windows 软件 ZIP（最大 128 MiB）及 Base64 发布签名"})
			return
		}
	}
	if h.storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "软件包存储不可用"})
		return
	}
	catalog, err := loadDeviceModels()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取设备型号"})
		return
	}
	var modelFound bool
	for _, model := range catalog {
		if model.Code == input.Model && model.Enabled {
			modelFound = true
			break
		}
	}
	if !modelFound {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择已启用的设备型号"})
		return
	}
	actor := c.GetString("user_id")
	name := c.GetString("email")
	if name == "" {
		name = actor
	}
	record := models.SoftwareUpload{ID: input.ID, TenantID: scope, UserID: actor, UploadedBy: name,
		Model: input.Model, Component: input.Component, Platform: input.Platform, Version: input.Version,
		Filename: input.Filename, SizeBytes: input.SizeBytes, Signature: input.Signature,
		Status: softwareUploadPending, CreatedAt: time.Now().UTC()}
	db := database.DB.WithContext(c.Request.Context())
	if err := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).Create(&record).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法保存上传记录"})
		return
	}
	var saved models.SoftwareUpload
	if err := db.First(&saved, "id = ? AND tenant_id = ? AND user_id = ?", input.ID, scope, actor).Error; err != nil {
		softwareUploadReadError(c, err)
		return
	}
	if saved.Model != input.Model || saved.Platform != input.Platform || saved.Component != input.Component ||
		saved.Version != input.Version || saved.Filename != input.Filename || saved.SizeBytes != input.SizeBytes ||
		saved.Signature != input.Signature {
		c.JSON(http.StatusConflict, gin.H{"error": "该上传记录已绑定其他文件或目标"})
		return
	}
	c.Header("Cache-Control", "no-store")
	if saved.Status == softwareUploadStored {
		c.JSON(http.StatusOK, gin.H{"upload": saved})
		return
	}
	if saved.Status != softwareUploadPending {
		c.JSON(http.StatusConflict, gin.H{"error": "上传记录状态无效"})
		return
	}
	url, err := h.storage.PresignNewZIP(c.Request.Context(), softwarePackageKey(saved), saved.SizeBytes)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "无法签发 S3 上传地址"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"upload": saved, "upload_url": url})
}

func (h *SoftwareUploadHandler) Complete(c *gin.Context) {
	scope, ok := softwareUploadScope(c)
	if !ok {
		return
	}
	db := database.DB.WithContext(c.Request.Context())
	var record models.SoftwareUpload
	if err := db.First(&record, "id = ? AND tenant_id = ? AND user_id = ?", c.Param("id"), scope, c.GetString("user_id")).Error; err != nil {
		softwareUploadReadError(c, err)
		return
	}
	if record.Status == softwareUploadStored {
		c.JSON(http.StatusOK, record)
		return
	}
	if record.Status != softwareUploadPending {
		c.JSON(http.StatusConflict, gin.H{"error": "上传记录状态无效"})
		return
	}
	if h.storage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "软件包存储不可用"})
		return
	}
	select {
	case h.checks <- struct{}{}:
		defer func() { <-h.checks }()
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "软件核验任务已满，请稍后再试"})
		return
	}
	key := softwarePackageKey(record)
	info, err := h.storage.Stat(c.Request.Context(), key)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "无法核验 S3 文件，请确认 ZIP 已上传"})
		return
	}
	if info.Size != record.SizeBytes || !strings.EqualFold(info.ContentType, "application/zip") {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "S3 文件大小或类型与上传记录不符"})
		return
	}
	stream, err := h.storage.OpenObject(c.Request.Context(), key)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "无法读取 S3 文件"})
		return
	}
	defer stream.Close()
	sha256, err := checksumSoftwareZIP(stream, record.SizeBytes)
	if errors.Is(err, errInvalidSoftwareZIP) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "S3 文件缺少 ZIP 文件头或大小不符"})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "读取 S3 文件时中断"})
		return
	}
	if err := db.Model(&record).Where("status = ?", softwareUploadPending).Updates(map[string]interface{}{
		"sha256": sha256, "status": softwareUploadStored, "uploaded_at": time.Now().UTC(),
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法更新软件上传记录"})
		return
	}
	if err := db.First(&record, "id = ?", record.ID).Error; err != nil {
		softwareUploadReadError(c, err)
		return
	}
	c.JSON(http.StatusOK, record)
}

var errInvalidSoftwareZIP = errors.New("invalid ZIP prefix or size")

func checksumSoftwareZIP(stream io.Reader, size int64) (string, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(stream, prefix[:]); err != nil {
		return "", err
	}
	if string(prefix[:]) != "PK\x03\x04" {
		return "", errInvalidSoftwareZIP
	}
	digest := sha256.New()
	_, _ = digest.Write(prefix[:])
	remaining := size - int64(len(prefix))
	read, err := io.Copy(digest, io.LimitReader(stream, remaining+1))
	if err != nil {
		return "", err
	}
	if read != remaining {
		return "", errInvalidSoftwareZIP
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func softwareUploadReadError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "找不到该上传记录"})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "无法读取软件上传记录"})
}
