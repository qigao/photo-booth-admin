package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/besscroft/picimpact/backend/internal/services/storagekeys"
	"github.com/disintegration/imaging"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type MediaPackageHandler struct {
	storage storage.Storage
}

type mediaPackageWriteInput struct {
	TenantID      string                           `json:"tenant_id"`
	Name          string                           `json:"name" binding:"required"`
	Description   *string                          `json:"description"`
	Version       string                           `json:"version"`
	Status        string                           `json:"status"`
	Visibility    string                           `json:"visibility_scope"`
	ZipStorageKey string                           `json:"zip_storage_key" binding:"required"`
	ZipURL        string                           `json:"zip_url"`
	ZipSize       int64                            `json:"zip_size"`
	SHA256        string                           `json:"sha256"`
	Manifest      map[string]interface{}           `json:"manifest"`
	PreviewItems  []models.MediaPackagePreviewItem `json:"preview_items"`
}

type mediaPackageUploadInput struct {
	TenantID    string  `form:"tenant_id"`
	Name        string  `form:"name" binding:"required"`
	Description *string `form:"description"`
	Version     string  `form:"version"`
	Kind        string  `form:"kind"`
	Target      string  `form:"target"`
	ServiceName string  `form:"service_name"`
	TargetRoot  string  `form:"target_app_root"`
	Status      string  `form:"status"`
	Visibility  string  `form:"visibility_scope"`
}

type mediaPackageUploadSessionInput struct {
	TenantID string `json:"tenant_id"`
	Filename string `json:"filename" binding:"required"`
	FileSize int64  `json:"file_size" binding:"required"`
	Kind     string `json:"kind"`
}

type mediaPackageUploadCompleteInput struct {
	TenantID    string  `json:"tenant_id"`
	Name        string  `json:"name" binding:"required"`
	Description *string `json:"description"`
	Version     string  `json:"version"`
	Kind        string  `json:"kind"`
	Target      string  `json:"target"`
	ServiceName string  `json:"service_name"`
	TargetRoot  string  `json:"target_app_root"`
	Status      string  `json:"status"`
	Visibility  string  `json:"visibility_scope"`
}

type publishMediaPackageInput struct {
	TenantID    string   `json:"tenant_id"`
	StationIDs  []string `json:"station_ids"`
	AllStations bool     `json:"all_stations"`
}

type mediaPackageDownloadClaims struct {
	PackageID string `json:"package_id"`
	StationID string `json:"station_id"`
	TenantID  string `json:"tenant_id"`
	jwt.RegisteredClaims
}

type mediaPackageDispatchPackageSummary struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Version         string `json:"version"`
	VisibilityScope string `json:"visibility_scope"`
	TenantID        string `json:"tenant_id"`
}

type mediaPackageDispatchStationSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	TenantID string `json:"tenant_id"`
}

type mediaPackageDispatchUserSummary struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	TenantID string `json:"tenant_id"`
}

type mediaPackageDispatchResponse struct {
	ID                string                             `json:"id"`
	MediaPackageID    string                             `json:"media_package_id"`
	MediaPackage      mediaPackageDispatchPackageSummary `json:"media_package"`
	StationID         string                             `json:"station_id"`
	Station           mediaPackageDispatchStationSummary `json:"station"`
	TenantID          string                             `json:"tenant_id"`
	RequestedByUserID string                             `json:"requested_by_user_id"`
	RequestedByUser   mediaPackageDispatchUserSummary    `json:"requested_by_user"`
	Status            string                             `json:"status"`
	LastError         *string                            `json:"last_error,omitempty"`
	CreatedAt         time.Time                          `json:"created_at"`
	UpdatedAt         time.Time                          `json:"updated_at"`
}

func NewMediaPackageHandler(storageSvc storage.Storage) *MediaPackageHandler {
	return &MediaPackageHandler{storage: storageSvc}
}

func canManageMediaPackages(role string) bool {
	switch role {
	case "admin", "super_admin", "network_node":
		return true
	default:
		return false
	}
}

func isGlobalMediaPackage(pkg *models.MediaPackage) bool {
	return pkg != nil && strings.EqualFold(strings.TrimSpace(pkg.VisibilityScope), "global")
}

func canTenantAccessMediaPackage(pkg *models.MediaPackage, tenantID string) bool {
	if pkg == nil {
		return false
	}
	if isGlobalMediaPackage(pkg) {
		return true
	}
	return pkg.TenantID == tenantID
}

func (h *MediaPackageHandler) requireMediaPackageManager(c *gin.Context) bool {
	if canManageMediaPackages(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func (h *MediaPackageHandler) resolveWritableTenantID(c *gin.Context, override string) (string, bool) {
	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(override) != "" {
		tenantID = strings.TrimSpace(override)
	}
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id is required"})
		return "", false
	}
	return tenantID, true
}

func resolveMediaPackageCreatorUserID(c *gin.Context, tenantID string) (string, error) {
	actorID := strings.TrimSpace(c.GetString("user_id"))
	if actorID == "" {
		return "", errors.New("user_id is required")
	}
	if c.GetString("user_role") != "network_node" {
		return actorID, nil
	}

	var actor models.User
	if err := database.DB.Select("id").Where("id = ? AND tenant_id = ?", actorID, tenantID).First(&actor).Error; err == nil {
		return actor.ID, nil
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	var tenantAdmin models.User
	if err := database.DB.Select("id").
		Where("tenant_id = ? AND role IN ?", tenantID, []string{"admin", "super_admin"}).
		Order("created_at ASC").
		First(&tenantAdmin).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", errors.New("no tenant administrator available to own media package")
		}
		return "", err
	}
	return tenantAdmin.ID, nil
}

func (h *MediaPackageHandler) scopedMediaPackages(c *gin.Context) *gorm.DB {
	query := database.DB.Model(&models.MediaPackage{}).Preload("CreatedByUser")
	if c.GetString("user_role") == "super_admin" {
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			return query.Where("tenant_id = ?", tenantID)
		}
		return query
	}
	return query.Where("(tenant_id = ? OR visibility_scope = ?)", GetTenantID(c), "global")
}

func (h *MediaPackageHandler) findPackageForMutation(c *gin.Context, id string, tenantID string) (*models.MediaPackage, error) {
	var pkg models.MediaPackage
	query := database.DB.Preload("CreatedByUser").Where("id = ?", id)
	if c.GetString("user_role") != "super_admin" {
		query = query.Where("tenant_id = ? AND visibility_scope = ?", tenantID, "tenant")
	} else if tenantID != "" {
		query = query.Where("tenant_id = ?", tenantID)
	}
	if err := query.First(&pkg).Error; err != nil {
		return nil, err
	}
	return &pkg, nil
}

func (h *MediaPackageHandler) findPackageForPublish(c *gin.Context, id string) (*models.MediaPackage, error) {
	var pkg models.MediaPackage
	query := database.DB.Preload("CreatedByUser").Where("id = ?", id)
	if c.GetString("user_role") != "super_admin" {
		tenantID := GetTenantID(c)
		query = query.Where("(tenant_id = ? OR visibility_scope = ?)", tenantID, "global")
	}
	if err := query.First(&pkg).Error; err != nil {
		return nil, err
	}
	return &pkg, nil
}

func (h *MediaPackageHandler) scopedMediaPackageDispatches(c *gin.Context) *gorm.DB {
	query := database.DB.Model(&models.MediaPackageDispatch{}).
		Preload("MediaPackage").
		Preload("Station").
		Preload("RequestedByUser")
	if c.GetString("user_role") == "super_admin" {
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			return query.Where("media_package_dispatches.tenant_id = ?", tenantID)
		}
		return query
	}
	return query.Where("media_package_dispatches.tenant_id = ?", GetTenantID(c))
}

func buildMediaPackageDispatchResponse(dispatch models.MediaPackageDispatch) mediaPackageDispatchResponse {
	return mediaPackageDispatchResponse{
		ID:             dispatch.ID,
		MediaPackageID: dispatch.MediaPackageID,
		MediaPackage: mediaPackageDispatchPackageSummary{
			ID:              dispatch.MediaPackage.ID,
			Name:            dispatch.MediaPackage.Name,
			Version:         dispatch.MediaPackage.Version,
			VisibilityScope: dispatch.MediaPackage.VisibilityScope,
			TenantID:        dispatch.MediaPackage.TenantID,
		},
		StationID: dispatch.StationID,
		Station: mediaPackageDispatchStationSummary{
			ID:       dispatch.Station.ID,
			Name:     dispatch.Station.Name,
			TenantID: dispatch.Station.TenantID,
		},
		TenantID:          dispatch.TenantID,
		RequestedByUserID: dispatch.RequestedByUserID,
		RequestedByUser: mediaPackageDispatchUserSummary{
			ID:       dispatch.RequestedByUser.ID,
			Email:    dispatch.RequestedByUser.Email,
			Role:     dispatch.RequestedByUser.Role,
			TenantID: dispatch.RequestedByUser.TenantID,
		},
		Status:    dispatch.Status,
		LastError: dispatch.LastError,
		CreatedAt: dispatch.CreatedAt,
		UpdatedAt: dispatch.UpdatedAt,
	}
}

func (h *MediaPackageHandler) ListMediaPackages(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "10"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 10
	}

	query := h.scopedMediaPackages(c)
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if kind := strings.TrimSpace(c.DefaultQuery("kind", c.Query("resource_type"))); kind != "" {
		query = applyMediaPackageKindFilter(query, kind)
	}
	if rawQuery := strings.TrimSpace(c.Query("q")); rawQuery != "" {
		like := "%" + rawQuery + "%"
		query = query.Where("name LIKE ? OR description LIKE ? OR version LIKE ? OR sha256 LIKE ?", like, like, like, like)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count media packages"})
		return
	}

	var packages []models.MediaPackage
	offset := (page - 1) * pageSize
	if err := query.Order("created_at DESC").Limit(pageSize).Offset(offset).Find(&packages).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media packages"})
		return
	}
	for i := range packages {
		h.hydratePackageThumbnailURL(c.Request.Context(), &packages[i])
	}

	c.JSON(http.StatusOK, gin.H{
		"packages":  packages,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func applyMediaPackageKindFilter(query *gorm.DB, kind string) *gorm.DB {
	switch normalizeMediaPackageKind(kind) {
	case "album":
		return query.Where(mediaPackageKindSQL("= ?"), "album")
	case "screen":
		return query.Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategoryScreensaver)
	case "photo_templates":
		return query.Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategoryPhoto)
	case "background":
		return query.Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategoryBackground)
	case "config":
		return query.Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategoryConfig)
	case "setup":
		return query.Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategorySetup)
	case "package":
		return query.
			Where(mediaPackageStorageCategorySQL("= ?"), storagekeys.PackageCategoryPackage).
			Where(mediaPackageKindSQL("NOT IN ?"), []string{"album"})
	default:
		return query
	}
}

func mediaPackageKindSQL(operator string) string {
	kindExpr := "COALESCE(NULLIF(LOWER(TRIM(CAST(json_extract(manifest, '$.kind') AS TEXT))), ''), 'package')"
	if database.DB != nil && database.DB.Dialector.Name() == "postgres" {
		kindExpr = "COALESCE(NULLIF(LOWER(TRIM(manifest->>'kind')), ''), 'package')"
	}
	return "CASE " +
		"WHEN " + kindExpr + " IN ('photo_templates', 'photo_template', 'photo-template', 'photo templates', 'template-package', 'template_package', 'template package') THEN 'photo_templates' " +
		"WHEN " + kindExpr + " IN ('screensaver', 'screen_saver', 'screen-saver', 'screen saver') THEN 'screen' " +
		"WHEN " + kindExpr + " IN ('background_image', 'background-image', 'display_background', 'display-background') THEN 'background' " +
		"WHEN " + kindExpr + " IN ('configs', 'configuration', 'config_package', 'config-package') THEN 'config' " +
		"WHEN " + kindExpr + " IN ('setup_package', 'setup-package', 'setup package', 'installer', 'installation') THEN 'setup' " +
		"ELSE " + kindExpr + " END " + operator
}

func mediaPackageStorageCategorySQL(operator string) string {
	keyExpr := "LOWER(TRIM(zip_storage_key))"
	return "CASE " +
		"WHEN " + keyExpr + " LIKE '%/%/package/%' THEN 'package' " +
		"WHEN " + keyExpr + " LIKE '%/%/screensaver/%' THEN 'screensaver' " +
		"WHEN " + keyExpr + " LIKE '%/%/photo/%' THEN 'photo' " +
		"WHEN " + keyExpr + " LIKE '%/%/background/%' THEN 'background' " +
		"WHEN " + keyExpr + " LIKE '%/%/config/%' THEN 'config' " +
		"WHEN " + keyExpr + " LIKE '%/%/setup-package/%' THEN 'setup-package' " +
		"ELSE '' END " + operator
}

func (h *MediaPackageHandler) GetMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	query := h.scopedMediaPackages(c)
	var pkg models.MediaPackage
	if err := query.Where("id = ?", c.Param("id")).First(&pkg).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media package"})
		return
	}
	h.hydratePackageThumbnailURL(c.Request.Context(), &pkg)

	c.JSON(http.StatusOK, gin.H{"package": pkg})
}

func (h *MediaPackageHandler) ListMediaPackageDispatches(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	query := h.scopedMediaPackageDispatches(c)
	if packageID := strings.TrimSpace(c.Query("package_id")); packageID != "" {
		query = query.Where("media_package_dispatches.media_package_id = ?", packageID)
	}
	if stationID := strings.TrimSpace(c.Query("station_id")); stationID != "" {
		query = query.Where("media_package_dispatches.station_id = ?", stationID)
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		query = query.Where("media_package_dispatches.status = ?", status)
	}
	if rawQuery := strings.TrimSpace(c.Query("q")); rawQuery != "" {
		pattern := "%" + rawQuery + "%"
		query = query.
			Joins("LEFT JOIN media_packages ON media_packages.id = media_package_dispatches.media_package_id").
			Joins("LEFT JOIN stations ON stations.id = media_package_dispatches.station_id").
			Where(
				"media_package_dispatches.id LIKE ? OR media_package_dispatches.status LIKE ? OR media_packages.name LIKE ? OR stations.name LIKE ?",
				pattern,
				pattern,
				pattern,
				pattern,
				pattern,
			)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count media package dispatches"})
		return
	}

	var dispatches []models.MediaPackageDispatch
	offset := (page - 1) * pageSize
	if err := query.Order("media_package_dispatches.created_at DESC").Limit(pageSize).Offset(offset).Find(&dispatches).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media package dispatches"})
		return
	}

	response := make([]mediaPackageDispatchResponse, 0, len(dispatches))
	for _, dispatch := range dispatches {
		response = append(response, buildMediaPackageDispatchResponse(dispatch))
	}

	c.JSON(http.StatusOK, gin.H{
		"dispatches": response,
		"total":      total,
		"page":       page,
		"page_size":  pageSize,
	})
}

func (h *MediaPackageHandler) CreateMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input mediaPackageWriteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID, ok := h.resolveWritableTenantID(c, input.TenantID)
	if !ok {
		return
	}
	creatorUserID, err := resolveMediaPackageCreatorUserID(c, tenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	pkg, err := h.buildMediaPackageModel(c, input, tenantID, "")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if pkg.ID == "" {
		pkg.ID = models.NewID()
	}
	pkg.CreatedByUserID = creatorUserID

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&pkg).Error; err != nil {
			return err
		}
		return h.upsertPackageZipAsset(tx, &pkg, creatorUserID)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create media package"})
		return
	}
	_, _, _ = h.refreshPackageThumbnail(c.Request.Context(), &pkg, creatorUserID)
	if err := database.DB.Preload("CreatedByUser").First(&pkg, "id = ?", pkg.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload media package"})
		return
	}
	h.hydratePackageThumbnailURL(c.Request.Context(), &pkg)

	c.JSON(http.StatusCreated, gin.H{"package": pkg})
}

func (h *MediaPackageHandler) UploadMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input mediaPackageUploadInput
	if err := c.ShouldBind(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	file, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file is required"})
		return
	}

	tenantID, ok := h.resolveWritableTenantID(c, input.TenantID)
	if !ok {
		return
	}
	creatorUserID, err := resolveMediaPackageCreatorUserID(c, tenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	opened, err := file.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to open uploaded package"})
		return
	}
	defer opened.Close()
	if file.Size <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "uploaded package is empty"})
		return
	}
	packageID := models.NewID()
	manifestKind := normalizeMediaPackageKind(input.Kind)
	storageKey, err := mediaPackageUploadStorageKey(tenantID, packageID, manifestKind)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	hash := sha256.New()
	zipURL, err := h.storage.Upload(c.Request.Context(), storageKey, io.TeeReader(opened, hash), file.Size, "application/zip")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to upload package to storage"})
		return
	}
	sum := hash.Sum(nil)

	manifest := map[string]interface{}{
		"kind":        manifestKind,
		"source":      "admin_upload",
		"file_name":   file.Filename,
		"uploaded_at": time.Now().UTC().Format(time.RFC3339),
	}
	if target := strings.TrimSpace(input.Target); target != "" {
		manifest["target"] = target
	}
	if serviceName := strings.TrimSpace(input.ServiceName); serviceName != "" {
		manifest["service_name"] = serviceName
	}
	if targetRoot := strings.TrimSpace(input.TargetRoot); targetRoot != "" {
		manifest["target_app_root"] = targetRoot
	}

	writeInput := mediaPackageWriteInput{
		TenantID:      input.TenantID,
		Name:          input.Name,
		Description:   input.Description,
		Version:       input.Version,
		Status:        input.Status,
		Visibility:    input.Visibility,
		ZipStorageKey: storageKey,
		ZipURL:        zipURL,
		ZipSize:       file.Size,
		SHA256:        hex.EncodeToString(sum),
		Manifest:      manifest,
	}
	pkg, err := h.buildMediaPackageModel(c, writeInput, tenantID, packageID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	pkg.CreatedByUserID = creatorUserID

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&pkg).Error; err != nil {
			return err
		}
		return h.upsertPackageZipAsset(tx, &pkg, creatorUserID)
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create media package"})
		return
	}
	_, _, _ = h.refreshPackageThumbnail(c.Request.Context(), &pkg, creatorUserID)
	if err := database.DB.Preload("CreatedByUser").First(&pkg, "id = ?", pkg.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to reload media package"})
		return
	}
	h.hydratePackageThumbnailURL(c.Request.Context(), &pkg)

	c.JSON(http.StatusCreated, gin.H{"package": pkg})
}

func (h *MediaPackageHandler) StartMediaPackageUploadSession(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input mediaPackageUploadSessionInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if input.FileSize <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file_size must be greater than 0"})
		return
	}
	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(input.Filename)), ".zip") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only .zip packages are supported"})
		return
	}

	tenantID, ok := h.resolveWritableTenantID(c, input.TenantID)
	if !ok {
		return
	}
	creatorUserID, err := resolveMediaPackageCreatorUserID(c, tenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	packageID := models.NewID()
	manifestKind := normalizeMediaPackageKind(input.Kind)
	storageKey, err := mediaPackageUploadStorageKey(tenantID, packageID, manifestKind)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	uploadURL, err := h.storage.GeneratePresignedPutURL(c.Request.Context(), storageKey, "application/zip")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create package upload session"})
		return
	}

	asset := models.StorageAsset{
		TenantID:        tenantID,
		OwnerType:       models.StorageAssetOwnerMediaPackage,
		OwnerID:         packageID,
		AssetType:       models.StorageAssetTypePackageZip,
		Bucket:          storageAssetBucket(),
		StorageKey:      storageKey,
		ContentType:     "application/zip",
		SizeBytes:       input.FileSize,
		Status:          models.StorageAssetStatusPending,
		Visibility:      models.StorageAssetVisibilityPrivate,
		CreatedByUserID: creatorUserID,
	}
	if err := database.DB.Create(&asset).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to persist package upload session"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"asset_id":     asset.ID,
		"package_id":   packageID,
		"storage_key":  storageKey,
		"upload_url":   uploadURL,
		"content_type": "application/zip",
		"expires_in":   storage.ExpiresInSeconds(storage.PresignedPutTTL()),
	})
}

func (h *MediaPackageHandler) CompleteMediaPackageUploadSession(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input mediaPackageUploadCompleteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	tenantID, ok := h.resolveWritableTenantID(c, input.TenantID)
	if !ok {
		return
	}
	creatorUserID, err := resolveMediaPackageCreatorUserID(c, tenantID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var asset models.StorageAsset
	if err := database.DB.Where(
		"id = ? AND tenant_id = ? AND asset_type = ? AND owner_type = ?",
		c.Param("asset_id"),
		tenantID,
		models.StorageAssetTypePackageZip,
		models.StorageAssetOwnerMediaPackage,
	).First(&asset).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Package upload session not found"})
		return
	}
	if asset.Status == models.StorageAssetStatusReady && strings.TrimSpace(asset.SourceResourceID) != "" {
		var existing models.MediaPackage
		if err := database.DB.Preload("CreatedByUser").First(&existing, "id = ?", asset.SourceResourceID).Error; err == nil {
			h.hydratePackageThumbnailURL(c.Request.Context(), &existing)
			c.JSON(http.StatusOK, gin.H{"package": existing, "asset_id": asset.ID})
			return
		}
	}
	expectedCategory := mediaPackageStorageCategory(input.Kind)
	if category, ok := mediaPackageStorageKeyCategory(asset.StorageKey); !ok || category != expectedCategory {
		c.JSON(http.StatusBadRequest, gin.H{"error": "package kind does not match upload session"})
		return
	}

	reader, err := h.storage.Get(c.Request.Context(), asset.StorageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Uploaded package object not found"})
		return
	}
	defer reader.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify uploaded package"})
		return
	}
	if size <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "uploaded package is empty"})
		return
	}
	if asset.SizeBytes > 0 && asset.SizeBytes != size {
		c.JSON(http.StatusBadRequest, gin.H{"error": "uploaded package size does not match upload session"})
		return
	}
	sum := hex.EncodeToString(hash.Sum(nil))
	manifestKind := normalizeMediaPackageKind(input.Kind)
	manifest := map[string]interface{}{
		"kind":        manifestKind,
		"source":      "direct_upload",
		"uploaded_at": time.Now().UTC().Format(time.RFC3339),
	}
	if target := strings.TrimSpace(input.Target); target != "" {
		manifest["target"] = target
	}
	if serviceName := strings.TrimSpace(input.ServiceName); serviceName != "" {
		manifest["service_name"] = serviceName
	}
	if targetRoot := strings.TrimSpace(input.TargetRoot); targetRoot != "" {
		manifest["target_app_root"] = targetRoot
	}
	zipURL, err := h.storage.GetURL(c.Request.Context(), asset.StorageKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resolve package URL"})
		return
	}
	writeInput := mediaPackageWriteInput{
		TenantID:      input.TenantID,
		Name:          input.Name,
		Description:   input.Description,
		Version:       input.Version,
		Status:        input.Status,
		Visibility:    input.Visibility,
		ZipStorageKey: asset.StorageKey,
		ZipURL:        zipURL,
		ZipSize:       size,
		SHA256:        sum,
		Manifest:      manifest,
	}
	pkg, err := h.buildMediaPackageModel(c, writeInput, tenantID, asset.OwnerID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	pkg.CreatedByUserID = creatorUserID

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&pkg).Error; err != nil {
			return err
		}
		return tx.Model(&asset).Updates(map[string]interface{}{
			"status":               models.StorageAssetStatusReady,
			"size_bytes":           size,
			"sha256":               sum,
			"source_resource_type": "media_package",
			"source_resource_id":   pkg.ID,
		}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to finalize package upload"})
		return
	}
	_, _, _ = h.refreshPackageThumbnail(c.Request.Context(), &pkg, creatorUserID)
	if err := database.DB.Preload("CreatedByUser").First(&pkg, "id = ?", pkg.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload media package"})
		return
	}
	h.hydratePackageThumbnailURL(c.Request.Context(), &pkg)

	c.JSON(http.StatusCreated, gin.H{"package": pkg, "asset_id": asset.ID})
}

func (h *MediaPackageHandler) UpdateMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input mediaPackageWriteInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" {
		tenantID = strings.TrimSpace(input.TenantID)
	} else {
		var ok bool
		tenantID, ok = h.resolveWritableTenantID(c, input.TenantID)
		if !ok {
			return
		}
	}

	existing, err := h.findPackageForMutation(c, c.Param("id"), tenantID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media package"})
		return
	}
	if strings.TrimSpace(input.Visibility) == "" {
		input.Visibility = existing.VisibilityScope
	}

	pkg, err := h.buildMediaPackageModel(c, input, existing.TenantID, existing.ID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	pkg.CreatedByUserID = existing.CreatedByUserID
	zipChanged := pkg.ZipStorageKey != existing.ZipStorageKey

	updates := map[string]interface{}{
		"name":            pkg.Name,
		"description":     pkg.Description,
		"version":         pkg.Version,
		"status":          pkg.Status,
		"zip_storage_key": pkg.ZipStorageKey,
		"zip_url":         pkg.ZipURL,
		"zip_size":        pkg.ZipSize,
		"sha256":          pkg.SHA256,
		"preview_count":   pkg.PreviewCount,
		"manifest":        pkg.Manifest,
		"preview_items":   pkg.PreviewItems,
	}
	if zipChanged {
		updates["thumbnail_storage_key"] = ""
		updates["thumbnail_url"] = ""
	}
	if err := database.DB.Model(existing).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update media package"})
		return
	}
	existing.ZipStorageKey = pkg.ZipStorageKey
	existing.ZipSize = pkg.ZipSize
	existing.SHA256 = pkg.SHA256
	if zipChanged {
		existing.ThumbnailStorageKey = ""
		existing.ThumbnailURL = ""
	}
	if err := h.upsertPackageZipAsset(database.DB, existing, c.GetString("user_id")); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update media package asset"})
		return
	}
	if zipChanged || strings.TrimSpace(existing.ThumbnailURL) == "" {
		_, _, _ = h.refreshPackageThumbnail(c.Request.Context(), existing, c.GetString("user_id"))
	}

	if err := database.DB.Preload("CreatedByUser").First(existing, "id = ?", existing.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reload media package"})
		return
	}
	h.hydratePackageThumbnailURL(c.Request.Context(), existing)

	c.JSON(http.StatusOK, gin.H{"package": existing})
}

func (h *MediaPackageHandler) DeleteMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	tenantID := GetTenantID(c)
	if c.GetString("user_role") == "super_admin" {
		tenantID = strings.TrimSpace(c.Query("tenant_id"))
	} else {
		var ok bool
		tenantID, ok = h.resolveWritableTenantID(c, c.Query("tenant_id"))
		if !ok {
			return
		}
	}

	pkg, err := h.findPackageForMutation(c, c.Param("id"), tenantID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media package"})
		return
	}

	if err := database.DB.Delete(pkg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete media package"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Media package deleted successfully"})
}

func (h *MediaPackageHandler) PublishMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	var input publishMediaPackageInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	targetTenantID, ok := h.resolveWritableTenantID(c, input.TenantID)
	if !ok {
		return
	}

	pkg, err := h.findPackageForPublish(c, c.Param("id"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load media package"})
		return
	}

	stations, err := h.resolvePublishStations(targetTenantID, input)
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	requesterID := c.GetString("user_id")
	results := make([]gin.H, 0, len(stations))
	sentCount := 0
	failedCount := 0

	for _, station := range stations {
		dispatch := models.MediaPackageDispatch{
			ID:                models.NewID(),
			MediaPackageID:    pkg.ID,
			StationID:         station.ID,
			TenantID:          station.TenantID,
			RequestedByUserID: requesterID,
			Status:            "queued",
		}

		payload, payloadJSON, commandType, err := h.buildMediaResourceDispatchPayload(c.Request.Context(), pkg, &station)
		if err != nil {
			failedCount++
			results = append(results, gin.H{
				"station_id":  station.ID,
				"dispatch_id": dispatch.ID,
				"status":      "failed",
				"error":       err.Error(),
			})
			continue
		}

		dispatch.CommandPayload = payloadJSON
		if err := database.DB.Create(&dispatch).Error; err != nil {
			failedCount++
			results = append(results, gin.H{
				"station_id":  station.ID,
				"dispatch_id": dispatch.ID,
				"status":      "failed",
				"error":       "Failed to persist dispatch record",
			})
			continue
		}

		envelope, err := buildStationCommandEnvelope(station.ID, commandType, payload)
		if err == nil {
			err = publishStationCommand(station.TenantID, station.ID, envelope)
		}
		if err != nil {
			failedCount++
			errorText := err.Error()
			_ = database.DB.Model(&dispatch).Updates(map[string]interface{}{
				"status":     "failed",
				"last_error": errorText,
			}).Error
			results = append(results, gin.H{
				"station_id":  station.ID,
				"dispatch_id": dispatch.ID,
				"status":      "failed",
				"error":       errorText,
			})
			continue
		}

		sentCount++
		_ = database.DB.Model(&dispatch).Update("status", "sent").Error
		results = append(results, gin.H{
			"station_id":  station.ID,
			"dispatch_id": dispatch.ID,
			"status":      "sent",
			"download":    payload["download_url"],
		})
	}

	statusCode := http.StatusOK
	if sentCount == 0 && failedCount > 0 {
		statusCode = http.StatusBadGateway
	}

	c.JSON(statusCode, gin.H{
		"package_id": pkg.ID,
		"sent":       sentCount,
		"failed":     failedCount,
		"results":    results,
	})
}

func (h *MediaPackageHandler) resolvePublishStations(targetTenantID string, input publishMediaPackageInput) ([]models.Station, error) {
	var stations []models.Station
	if input.AllStations {
		if err := database.DB.Where("tenant_id = ?", targetTenantID).Order("created_at ASC").Find(&stations).Error; err != nil {
			return nil, fmt.Errorf("failed to load stations")
		}
		if len(stations) == 0 {
			return nil, fmt.Errorf("no stations found in the tenant: %w", gorm.ErrRecordNotFound)
		}
		return stations, nil
	}

	stationIDs := uniqueTrimmedStrings(input.StationIDs)
	if len(stationIDs) == 0 {
		return nil, fmt.Errorf("station_ids is required unless all_stations is true")
	}
	if err := database.DB.Where("tenant_id = ? AND id IN ?", targetTenantID, stationIDs).Find(&stations).Error; err != nil {
		return nil, fmt.Errorf("failed to load stations")
	}
	if len(stations) != len(stationIDs) {
		return nil, fmt.Errorf("one or more stations were not found in the tenant: %w", gorm.ErrRecordNotFound)
	}
	return stations, nil
}

func (h *MediaPackageHandler) PreviewMediaPackage(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}

	packageID := strings.TrimSpace(c.Param("id"))
	if packageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "package id is required"})
		return
	}

	var pkg models.MediaPackage
	if err := h.scopedMediaPackages(c).Where("id = ?", packageID).First(&pkg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
		return
	}

	previewBytes, contentType, err := h.resolvePackageThumbnail(c.Request.Context(), &pkg, c.GetString("user_id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Preview image not found in package zip"})
		return
	}

	c.Header("Cache-Control", "private, max-age=3600")
	c.Data(http.StatusOK, contentType, previewBytes)
}

func (h *MediaPackageHandler) DownloadMediaPackage(c *gin.Context) {
	packageID := strings.TrimSpace(c.Param("id"))
	token := strings.TrimSpace(c.Query("token"))
	if packageID == "" || token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Download token is required"})
		return
	}

	claims, err := h.parseDownloadToken(token, packageID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid download token"})
		return
	}

	var pkg models.MediaPackage
	if err := database.DB.Where("id = ?", claims.PackageID).First(&pkg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
		return
	}
	if !canTenantAccessMediaPackage(&pkg, claims.TenantID) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Package is not visible to this tenant"})
		return
	}

	var station models.Station
	if err := database.DB.Where("id = ? AND tenant_id = ?", claims.StationID, claims.TenantID).First(&station).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid station binding"})
		return
	}

	h.streamMediaPackageZip(c, &pkg)
}

func (h *MediaPackageHandler) DownloadMediaPackageForAdmin(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}
	packageID := strings.TrimSpace(c.Param("id"))
	if packageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "package id is required"})
		return
	}

	var pkg models.MediaPackage
	if err := h.scopedMediaPackages(c).Where("id = ?", packageID).First(&pkg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
		return
	}

	h.streamMediaPackageZip(c, &pkg)
}

func (h *MediaPackageHandler) GetMediaPackageAdminDownloadURL(c *gin.Context) {
	if !h.requireMediaPackageManager(c) {
		return
	}
	packageID := strings.TrimSpace(c.Param("id"))
	if packageID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "package id is required"})
		return
	}

	var pkg models.MediaPackage
	if err := h.scopedMediaPackages(c).Where("id = ?", packageID).First(&pkg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Media package not found"})
		return
	}
	if strings.TrimSpace(pkg.ZipStorageKey) == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Package object not found"})
		return
	}

	downloadURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), pkg.ZipStorageKey)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to create package download URL"})
		return
	}
	filename := sanitizeDownloadFilename(pkg.Name)
	if !strings.HasSuffix(strings.ToLower(filename), ".zip") {
		filename += ".zip"
	}
	c.JSON(http.StatusOK, gin.H{
		"url":          downloadURL,
		"storage_key":  pkg.ZipStorageKey,
		"file_name":    filename,
		"content_type": "application/zip",
		"expires_in":   storage.ExpiresInSeconds(storage.PresignedGetTTL()),
	})
}

func (h *MediaPackageHandler) streamMediaPackageZip(c *gin.Context, pkg *models.MediaPackage) {
	reader, err := h.storage.Get(c.Request.Context(), pkg.ZipStorageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Package object not found"})
		return
	}
	defer reader.Close()

	filename := sanitizeDownloadFilename(pkg.Name)
	if !strings.HasSuffix(strings.ToLower(filename), ".zip") {
		filename += ".zip"
	}

	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	c.DataFromReader(http.StatusOK, pkg.ZipSize, "application/zip", reader, nil)
}

func (h *MediaPackageHandler) upsertPackageZipAsset(tx *gorm.DB, pkg *models.MediaPackage, actorID string) error {
	if pkg == nil || strings.TrimSpace(pkg.ZipStorageKey) == "" {
		return nil
	}
	return upsertStorageAsset(tx, models.StorageAsset{
		TenantID:           pkg.TenantID,
		OwnerType:          models.StorageAssetOwnerMediaPackage,
		OwnerID:            pkg.ID,
		AssetType:          models.StorageAssetTypePackageZip,
		Bucket:             storageAssetBucket(),
		StorageKey:         pkg.ZipStorageKey,
		ContentType:        "application/zip",
		SizeBytes:          pkg.ZipSize,
		SHA256:             strings.TrimSpace(pkg.SHA256),
		Visibility:         models.StorageAssetVisibilityPrivate,
		SourceResourceType: "media_package",
		SourceResourceID:   pkg.ID,
		CreatedByUserID:    actorID,
	})
}

func (h *MediaPackageHandler) upsertPackageThumbnailAsset(tx *gorm.DB, pkg *models.MediaPackage, actorID, contentType string, size int64) error {
	if pkg == nil || strings.TrimSpace(pkg.ThumbnailStorageKey) == "" {
		return nil
	}
	return upsertStorageAsset(tx, models.StorageAsset{
		TenantID:           pkg.TenantID,
		OwnerType:          models.StorageAssetOwnerMediaPackage,
		OwnerID:            pkg.ID,
		AssetType:          models.StorageAssetTypePackageThumbnail,
		Bucket:             storageAssetBucket(),
		StorageKey:         pkg.ThumbnailStorageKey,
		ContentType:        contentType,
		SizeBytes:          size,
		Status:             models.StorageAssetStatusReady,
		Visibility:         models.StorageAssetVisibilityPrivate,
		SourceResourceType: "media_package",
		SourceResourceID:   pkg.ID,
		CreatedByUserID:    actorID,
	})
}

func (h *MediaPackageHandler) resolvePackageThumbnail(ctx context.Context, pkg *models.MediaPackage, actorID string) ([]byte, string, error) {
	if strings.TrimSpace(pkg.ThumbnailStorageKey) != "" {
		if data, contentType, err := h.readStoredPackageThumbnail(ctx, pkg.ThumbnailStorageKey); err == nil {
			return data, contentType, nil
		}
	}
	return h.refreshPackageThumbnail(ctx, pkg, actorID)
}

func (h *MediaPackageHandler) readStoredPackageThumbnail(ctx context.Context, storageKey string) ([]byte, string, error) {
	reader, err := h.storage.Get(ctx, storageKey)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", errors.New("stored package thumbnail is empty")
	}

	contentType := http.DetectContentType(data)
	if strings.TrimSpace(contentType) == "" || contentType == "application/octet-stream" {
		contentType = previewContentTypeByName(storageKey)
	}
	return data, contentType, nil
}

func (h *MediaPackageHandler) refreshPackageThumbnail(ctx context.Context, pkg *models.MediaPackage, actorID string) ([]byte, string, error) {
	if pkg == nil || strings.TrimSpace(pkg.ID) == "" || strings.TrimSpace(pkg.ZipStorageKey) == "" {
		return nil, "", errors.New("package thumbnail source is incomplete")
	}

	reader, err := h.storage.Get(ctx, pkg.ZipStorageKey)
	if err != nil {
		return nil, "", err
	}
	defer reader.Close()

	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, "", err
	}

	sourceBytes, sourceName, sourceContentType, err := firstPreviewImageFileFromZip(raw)
	if err != nil {
		return nil, "", err
	}

	thumbnailBytes, contentType, ext := buildPackageThumbnail(sourceBytes, sourceName, sourceContentType)
	thumbnailStorageKey := packageThumbnailStorageKey(pkg.TenantID, pkg.ID, ext)
	if _, err := h.storage.Upload(
		ctx,
		thumbnailStorageKey,
		bytes.NewReader(thumbnailBytes),
		int64(len(thumbnailBytes)),
		contentType,
	); err != nil {
		return thumbnailBytes, contentType, nil
	}
	thumbnailURL := packagePreviewURL(pkg.ID)

	pkg.ThumbnailStorageKey = thumbnailStorageKey
	pkg.ThumbnailURL = thumbnailURL
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.MediaPackage{}).
			Where("id = ?", pkg.ID).
			Updates(map[string]interface{}{
				"thumbnail_storage_key": thumbnailStorageKey,
				"thumbnail_url":         thumbnailURL,
			}).Error; err != nil {
			return err
		}
		return h.upsertPackageThumbnailAsset(tx, pkg, actorID, contentType, int64(len(thumbnailBytes)))
	}); err != nil {
		return thumbnailBytes, contentType, nil
	}

	return thumbnailBytes, contentType, nil
}

func (h *MediaPackageHandler) buildMediaPackageModel(c *gin.Context, input mediaPackageWriteInput, tenantID, existingID string) (models.MediaPackage, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return models.MediaPackage{}, errors.New("name is required")
	}
	zipStorageKey := strings.TrimSpace(input.ZipStorageKey)
	if zipStorageKey == "" {
		return models.MediaPackage{}, errors.New("zip_storage_key is required")
	}

	status := strings.TrimSpace(input.Status)
	if status == "" {
		status = "ready"
	}
	visibility := strings.TrimSpace(strings.ToLower(input.Visibility))
	if visibility == "" {
		visibility = "tenant"
	}
	switch visibility {
	case "tenant", "global":
	default:
		return models.MediaPackage{}, errors.New("visibility_scope must be either tenant or global")
	}
	if visibility == "global" && c.GetString("user_role") != "super_admin" {
		return models.MediaPackage{}, errors.New("only system administrators can create public packages")
	}

	version := strings.TrimSpace(input.Version)
	if version == "" {
		version = "1"
	}

	manifestJSON, err := marshalJSONField(input.Manifest, false)
	if err != nil {
		return models.MediaPackage{}, fmt.Errorf("invalid manifest: %w", err)
	}
	previewJSON, err := marshalJSONField(input.PreviewItems, true)
	if err != nil {
		return models.MediaPackage{}, fmt.Errorf("invalid preview_items: %w", err)
	}

	zipURL := strings.TrimSpace(input.ZipURL)
	if zipURL == "" {
		derivedURL, err := h.storage.GetURL(c.Request.Context(), zipStorageKey)
		if err != nil {
			return models.MediaPackage{}, fmt.Errorf("failed to derive zip_url: %w", err)
		}
		zipURL = derivedURL
	}

	return models.MediaPackage{
		ID:              existingID,
		Name:            name,
		Description:     normalizeOptionalString(input.Description),
		Version:         version,
		Status:          status,
		VisibilityScope: visibility,
		ZipStorageKey:   zipStorageKey,
		ZipURL:          zipURL,
		ZipSize:         input.ZipSize,
		SHA256:          strings.TrimSpace(input.SHA256),
		PreviewCount:    len(input.PreviewItems),
		Manifest:        manifestJSON,
		PreviewItems:    previewJSON,
		CreatedByUserID: c.GetString("user_id"),
		TenantID:        tenantID,
	}, nil
}

func firstPreviewImageFromZip(raw []byte) ([]byte, string, error) {
	content, _, contentType, err := firstPreviewImageFileFromZip(raw)
	return content, contentType, err
}

func firstPreviewImageFileFromZip(raw []byte) ([]byte, string, string, error) {
	archiveReader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, "", "", err
	}

	for _, file := range archiveReader.File {
		if file.FileInfo().IsDir() || !isSupportedPreviewImage(file.Name) {
			continue
		}

		fileReader, err := file.Open()
		if err != nil {
			return nil, "", "", err
		}
		content, err := io.ReadAll(fileReader)
		closeErr := fileReader.Close()
		if err != nil {
			return nil, "", "", err
		}
		if closeErr != nil {
			return nil, "", "", closeErr
		}
		contentType := http.DetectContentType(content)
		if strings.TrimSpace(contentType) == "" || contentType == "application/octet-stream" {
			contentType = previewContentTypeByName(file.Name)
		}
		return content, file.Name, contentType, nil
	}

	return nil, "", "", errors.New("no previewable image found")
}

func isSupportedPreviewImage(name string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func buildPackageThumbnail(source []byte, sourceName, sourceContentType string) ([]byte, string, string) {
	img, _, err := image.Decode(bytes.NewReader(source))
	if err != nil {
		contentType := strings.TrimSpace(sourceContentType)
		if contentType == "" || contentType == "application/octet-stream" {
			contentType = http.DetectContentType(source)
		}
		if contentType == "" || contentType == "application/octet-stream" {
			contentType = previewContentTypeByName(sourceName)
		}
		return source, contentType, previewExtensionByContentType(contentType, sourceName)
	}

	thumbnail := imaging.Fit(img, 360, 360, imaging.Lanczos)
	buffer := bytes.NewBuffer(nil)
	if err := imaging.Encode(buffer, thumbnail, imaging.JPEG, imaging.JPEGQuality(82)); err != nil {
		contentType := previewContentTypeByName(sourceName)
		return source, contentType, previewExtensionByContentType(contentType, sourceName)
	}

	return buffer.Bytes(), "image/jpeg", ".jpg"
}

func packageThumbnailStorageKey(tenantID, packageID, ext string) string {
	extension := strings.ToLower(strings.TrimSpace(ext))
	if extension == "" || !strings.HasPrefix(extension, ".") {
		extension = ".jpg"
	}
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		return ""
	}
	groupPrefix, err := storagekeys.GroupPrefix(scope.RegionID, scope.GroupID)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%spackages/%s/thumbnail%s", groupPrefix, strings.TrimSpace(packageID), extension)
}

func packagePreviewURL(packageID string) string {
	return "/api/media-packages/" + url.PathEscape(strings.TrimSpace(packageID)) + "/preview"
}

func (h *MediaPackageHandler) hydratePackageThumbnailURL(ctx context.Context, pkg *models.MediaPackage) {
	if pkg == nil || strings.TrimSpace(pkg.ID) == "" {
		return
	}
	if strings.TrimSpace(pkg.ThumbnailStorageKey) != "" {
		if signedURL, err := h.storage.GeneratePresignedGetURL(ctx, pkg.ThumbnailStorageKey); err == nil && strings.TrimSpace(signedURL) != "" {
			pkg.ThumbnailURL = signedURL
			return
		}
	}
	if strings.TrimSpace(pkg.ZipStorageKey) != "" {
		pkg.ThumbnailURL = packagePreviewURL(pkg.ID)
	}
}

func previewExtensionByContentType(contentType, sourceName string) string {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/bmp":
		return ".bmp"
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(sourceName)))
	if ext == "" {
		return ".jpg"
	}
	return ext
}

func previewContentTypeByName(name string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	default:
		return "application/octet-stream"
	}
}

func mediaPackageKind(pkg *models.MediaPackage) string {
	if pkg == nil {
		return "package"
	}
	manifestPayload, err := decodeJSONField(pkg.Manifest, false)
	if err != nil {
		return "package"
	}
	manifestMap, ok := manifestPayload.(map[string]interface{})
	if !ok {
		return "package"
	}
	kind, _ := manifestMap["kind"].(string)
	return normalizeMediaPackageKind(kind)
}

func normalizeMediaPackageKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "":
		return "package"
	case "photo_templates", "photo_template", "photo-template", "photo templates", "template-package", "template_package", "template package":
		return "photo_templates"
	case "screensaver", "screen_saver", "screen-saver", "screen saver":
		return "screen"
	case "background", "background_image", "background-image", "display_background", "display-background":
		return "background"
	case "config", "configs", "configuration", "config_package", "config-package":
		return "config"
	case "setup", "setup_package", "setup-package", "setup package", "installer", "installation":
		return "setup"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func mediaPackageDispatchResourceType(kind string) string {
	switch normalizeMediaPackageKind(kind) {
	case "screen":
		return "screensaver"
	default:
		return normalizeMediaPackageKind(kind)
	}
}

func mediaPackageStorageCategory(kind string) string {
	switch normalizeMediaPackageKind(kind) {
	case "screen":
		return storagekeys.PackageCategoryScreensaver
	case "photo_templates":
		return storagekeys.PackageCategoryPhoto
	case "background":
		return storagekeys.PackageCategoryBackground
	case "config":
		return storagekeys.PackageCategoryConfig
	case "setup":
		return storagekeys.PackageCategorySetup
	default:
		return storagekeys.PackageCategoryPackage
	}
}

func mediaPackageUploadStorageKey(tenantID, packageID, kind string) (string, error) {
	scope, err := resourcescope.LoadForTenant(database.DB, tenantID)
	if err != nil {
		return "", err
	}
	return storagekeys.GroupPackageBundle(scope.RegionID, scope.GroupID, mediaPackageStorageCategory(kind), packageID)
}

func mediaPackageStorageKeyCategory(storageKey string) (string, bool) {
	parts := strings.Split(strings.Trim(strings.TrimSpace(storageKey), "/"), "/")
	if len(parts) != 4 || !strings.HasSuffix(strings.ToLower(parts[3]), ".zip") {
		return "", false
	}
	return parts[2], true
}

func (h *MediaPackageHandler) buildMediaResourceDispatchPayload(ctx context.Context, pkg *models.MediaPackage, station *models.Station) (map[string]interface{}, datatypes.JSON, string, error) {
	if mediaPackageKind(pkg) == "photo_templates" {
		payload, raw, err := h.buildPhotoTemplateSyncPayload(ctx, pkg, station)
		return payload, raw, "photo_templates.sync", err
	}
	payload, raw, err := h.buildPackageSyncPayload(ctx, pkg, station)
	return payload, raw, "package_sync", err
}

func (h *MediaPackageHandler) buildMediaPackageDownloadURL(ctx context.Context, pkg *models.MediaPackage) (string, error) {
	if h == nil || h.storage == nil {
		return "", errors.New("storage service unavailable")
	}
	if pkg == nil || strings.TrimSpace(pkg.ZipStorageKey) == "" {
		return "", errors.New("package storage key is required")
	}

	downloadURL, err := h.storage.GeneratePresignedGetURL(ctx, pkg.ZipStorageKey)
	if err != nil {
		return "", fmt.Errorf("create package download URL: %w", err)
	}
	if strings.TrimSpace(downloadURL) == "" {
		return "", errors.New("storage returned an empty package download URL")
	}
	return downloadURL, nil
}

func (h *MediaPackageHandler) buildPhotoTemplateSyncPayload(ctx context.Context, pkg *models.MediaPackage, station *models.Station) (map[string]interface{}, datatypes.JSON, error) {
	manifestPayload, err := decodeJSONField(pkg.Manifest, false)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid manifest payload")
	}
	downloadURL, err := h.buildMediaPackageDownloadURL(ctx, pkg)
	if err != nil {
		return nil, nil, err
	}

	payload := map[string]interface{}{
		"template_id":      pkg.ID,
		"template_name":    pkg.Name,
		"download_url":     downloadURL,
		"storage_key":      pkg.ZipStorageKey,
		"tenant_id":        station.TenantID,
		"station_id":       station.ID,
		"version":          pkg.Version,
		"status":           pkg.Status,
		"visibility_scope": pkg.VisibilityScope,
		"sha256":           pkg.SHA256,
		"zip_size":         pkg.ZipSize,
		"resource_type":    "photo_templates",
		"manifest":         manifestPayload,
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	return payload, datatypes.JSON(raw), nil
}

func (h *MediaPackageHandler) buildPackageSyncPayload(ctx context.Context, pkg *models.MediaPackage, station *models.Station) (map[string]interface{}, datatypes.JSON, error) {
	manifestPayload, err := decodeJSONField(pkg.Manifest, false)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid manifest payload")
	}
	manifestMap, _ := manifestPayload.(map[string]interface{})
	dispatchSource := packageDispatchSource(manifestMap)
	kind := mediaPackageKind(pkg)

	downloadURL, err := h.buildMediaPackageDownloadURL(ctx, pkg)
	if err != nil {
		return nil, nil, err
	}

	payload := map[string]interface{}{
		"package_id":        pkg.ID,
		"package_name":      filepath.Base(pkg.ZipStorageKey),
		"display_name":      pkg.Name,
		"target":            packageSyncTarget(kind, dispatchSource),
		"resource_type":     mediaPackageDispatchResourceType(kind),
		"file_name":         filepath.Base(pkg.ZipStorageKey),
		"tenant_id":         station.TenantID,
		"station_id":        station.ID,
		"version":           pkg.Version,
		"status":            pkg.Status,
		"visibility_scope":  pkg.VisibilityScope,
		"package_tenant_id": pkg.TenantID,
		"sha256":            pkg.SHA256,
		"zip_size":          pkg.ZipSize,
		"zip_storage_key":   pkg.ZipStorageKey,
		"download_url":      downloadURL,
		"preview_count":     pkg.PreviewCount,
		"manifest":          manifestPayload,
	}
	mergePackageSyncManifestFields(payload, manifestMap)

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	return payload, datatypes.JSON(raw), nil
}

func (h *MediaPackageHandler) signDownloadToken(packageID, stationID, tenantID string) (string, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return "", errors.New("JWT_SECRET is required")
	}

	claims := mediaPackageDownloadClaims{
		PackageID: packageID,
		StationID: stationID,
		TenantID:  tenantID,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(storage.PresignedGetTTL())),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func (h *MediaPackageHandler) parseDownloadToken(tokenString, expectedPackageID string) (*mediaPackageDownloadClaims, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return nil, errors.New("JWT_SECRET is required")
	}

	token, err := jwt.ParseWithClaims(tokenString, &mediaPackageDownloadClaims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	claims, ok := token.Claims.(*mediaPackageDownloadClaims)
	if !ok {
		return nil, errors.New("invalid claims")
	}
	if claims.PackageID != expectedPackageID {
		return nil, errors.New("package mismatch")
	}
	return claims, nil
}

func mergePackageSyncManifestFields(payload map[string]interface{}, manifestPayload map[string]interface{}) {
	if payload == nil || manifestPayload == nil {
		return
	}

	source := packageDispatchSource(manifestPayload)

	allowedKeys := []string{
		"target",
		"resource_type",
		"target_app_root",
		"service_name",
		"file_name",
		"target_path",
		"output_path",
		"local_path",
		"destination_path",
		"background_path",
		"background_root",
		"resource_root",
		"package_root",
		"root_dir",
		"screensaver_root",
		"stop_command",
		"start_command",
		"stop_commands",
		"start_commands",
		"windows",
		"linux",
	}
	for _, key := range allowedKeys {
		value, ok := source[key]
		if !ok || value == nil {
			continue
		}
		payload[key] = value
	}

}

func packageDispatchSource(manifestPayload map[string]interface{}) map[string]interface{} {
	if rawDispatch, ok := manifestPayload["dispatch"]; ok {
		if dispatchMap, ok := rawDispatch.(map[string]interface{}); ok {
			return dispatchMap
		}
	}
	return manifestPayload
}

func packageSyncTarget(kind string, source map[string]interface{}) string {
	if target, ok := source["target"].(string); ok && strings.TrimSpace(target) != "" {
		return strings.TrimSpace(target)
	}
	switch normalizeMediaPackageKind(kind) {
	case "screen":
		return "screensaver"
	case "background":
		return "camera"
	default:
		return "trident"
	}
}

func marshalJSONField(value interface{}, arrayDefault bool) (datatypes.JSON, error) {
	if value == nil {
		if arrayDefault {
			return datatypes.JSON([]byte("[]")), nil
		}
		return datatypes.JSON([]byte("{}")), nil
	}

	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return datatypes.JSON(raw), nil
}

func decodeJSONField(raw datatypes.JSON, arrayDefault bool) (interface{}, error) {
	if len(raw) == 0 {
		if arrayDefault {
			return []interface{}{}, nil
		}
		return map[string]interface{}{}, nil
	}

	if arrayDefault {
		var arr []interface{}
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	return obj, nil
}

func normalizeOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func sanitizeDownloadFilename(name string) string {
	base := strings.TrimSpace(filepath.Base(name))
	if base == "" || base == "." {
		return "package.zip"
	}
	base = strings.ReplaceAll(base, "\\", "_")
	base = strings.ReplaceAll(base, "/", "_")
	return base
}

func uniqueTrimmedStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}
