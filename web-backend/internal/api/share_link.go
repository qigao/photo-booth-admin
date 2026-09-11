package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type ShareLinkHandler struct {
	storage storage.Storage
}

type createShareLinkInput struct {
	ResourceType   string     `json:"resource_type" binding:"required"`
	ResourceID     string     `json:"resource_id" binding:"required"`
	ExpiresAt      *time.Time `json:"expires_at"`
	MaxAccessCount *int       `json:"max_access_count"`
}

func NewShareLinkHandler(storageSvc storage.Storage) *ShareLinkHandler {
	return &ShareLinkHandler{storage: storageSvc}
}

func canManageShareLinks(role string) bool {
	switch role {
	case "user", "admin", "super_admin":
		return true
	default:
		return false
	}
}

func requireShareLinkManager(c *gin.Context) bool {
	if canManageShareLinks(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func hashShareToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

func generateShareToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (h *ShareLinkHandler) findShareableImage(c *gin.Context, imageID string) (*models.Image, error) {
	var image models.Image
	if err := buildReadableImageAccessQuery(c).Where("id = ?", strings.TrimSpace(imageID)).First(&image).Error; err != nil {
		return nil, err
	}
	return &image, nil
}

func (h *ShareLinkHandler) CreateShareLink(c *gin.Context) {
	if !requireShareLinkManager(c) {
		return
	}

	var input createShareLinkInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if input.MaxAccessCount != nil && *input.MaxAccessCount <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "max_access_count must be greater than zero"})
		return
	}
	if input.ExpiresAt != nil && input.ExpiresAt.Before(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "expires_at must be in the future"})
		return
	}

	resourceType := strings.TrimSpace(input.ResourceType)
	resourceID := strings.TrimSpace(input.ResourceID)
	if resourceType != models.ShareLinkResourceImage {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported resource_type"})
		return
	}

	image, err := h.findShareableImage(c, resourceID)
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load image"})
		return
	}

	var assetID *string
	var asset models.StorageAsset
	if err := database.DB.Where(
		"tenant_id = ? AND source_resource_type = ? AND source_resource_id = ?",
		image.TenantID,
		"image",
		image.ID,
	).First(&asset).Error; err == nil {
		assetID = &asset.ID
	}

	token, err := generateShareToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate share token"})
		return
	}

	link := models.ShareLink{
		TenantID:        image.TenantID,
		AssetID:         assetID,
		ResourceType:    resourceType,
		ResourceID:      resourceID,
		CreatedByUserID: c.GetString("user_id"),
		Permission:      models.ShareLinkPermissionRead,
		TokenHash:       hashShareToken(token),
		ExpiresAt:       input.ExpiresAt,
		MaxAccessCount:  input.MaxAccessCount,
	}

	if err := database.DB.Create(&link).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create share link"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"share_link": link,
		"token":      token,
		"share_url":  fmt.Sprintf("/s/%s", token),
	})
}

func (h *ShareLinkHandler) DeleteShareLink(c *gin.Context) {
	if !requireShareLinkManager(c) {
		return
	}

	query := database.DB.Where("id = ? AND tenant_id = ?", c.Param("id"), GetTenantID(c))
	if !hasTenantWideMediaAccess(c.GetString("user_role")) {
		query = query.Where("created_by_user_id = ?", c.GetString("user_id"))
	}

	var link models.ShareLink
	if err := query.First(&link).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Share link not found"})
		return
	}

	now := time.Now()
	if err := database.DB.Model(&link).Update("revoked_at", &now).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to revoke share link"})
		return
	}
	link.RevokedAt = &now

	c.JSON(http.StatusOK, gin.H{"share_link": link})
}

func (h *ShareLinkHandler) ResolveShareLink(c *gin.Context) {
	token := strings.TrimSpace(c.Param("token"))
	if token == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Share link not found"})
		return
	}

	var link models.ShareLink
	if err := database.DB.Where("token_hash = ?", hashShareToken(token)).First(&link).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Share link not found"})
		return
	}

	now := time.Now()
	if link.RevokedAt != nil {
		c.JSON(http.StatusGone, gin.H{"error": "Share link revoked"})
		return
	}
	if link.ExpiresAt != nil && now.After(*link.ExpiresAt) {
		c.JSON(http.StatusGone, gin.H{"error": "Share link expired"})
		return
	}
	if link.MaxAccessCount != nil && link.AccessCount >= *link.MaxAccessCount {
		c.JSON(http.StatusGone, gin.H{"error": "Share link exhausted"})
		return
	}

	switch link.ResourceType {
	case models.ShareLinkResourceImage:
		h.serveSharedImage(c, &link)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported share link resource"})
	}
}

func (h *ShareLinkHandler) serveSharedImage(c *gin.Context, link *models.ShareLink) {
	var image models.Image
	if err := database.DB.Where("id = ? AND tenant_id = ?", link.ResourceID, link.TenantID).First(&image).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Image not found"})
		return
	}

	updates := map[string]any{
		"access_count": gorm.Expr("access_count + 1"),
	}
	if err := database.DB.Model(&models.ShareLink{}).Where("id = ?", link.ID).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to record share access"})
		return
	}

	if presignedURL, err := h.storage.GeneratePresignedGetURL(c.Request.Context(), image.StorageKey); err == nil && strings.TrimSpace(presignedURL) != "" {
		c.Redirect(http.StatusFound, presignedURL)
		return
	}

	reader, err := h.storage.Get(c.Request.Context(), image.StorageKey)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Shared object not found"})
		return
	}
	defer reader.Close()

	payload, err := io.ReadAll(reader)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read shared object"})
		return
	}

	contentType := http.DetectContentType(payload)
	c.Data(http.StatusOK, contentType, payload)
}
