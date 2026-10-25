package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestCreateShareLinkForReadableImage(t *testing.T) {
	r, _ := setupTestRouter()
	handler := NewShareLinkHandler(&MockStorage{Objects: map[string][]byte{}})
	r.POST("/api/share-links", func(c *gin.Context) {
		c.Set("user_id", "test-user")
		c.Set("user_role", "user")
		c.Set("tenant_id", "test-tenant")
		handler.CreateShareLink(c)
	})

	title := "Owned Photo"
	image := models.Image{
		ID:         "image-share-1",
		UserID:     "test-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/beijing/great-wall/users/test-user/photos/file.jpg",
		StorageKey: "beijing/great-wall/users/test-user/photos/file.jpg",
	}
	assert.NoError(t, database.DB.Create(&image).Error)

	reqBody := bytes.NewBufferString(`{"resource_type":"image","resource_id":"image-share-1"}`)
	req, _ := http.NewRequest(http.MethodPost, "/api/share-links", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var resp struct {
		ShareLink models.ShareLink `json:"share_link"`
		Token     string           `json:"token"`
		ShareURL  string           `json:"share_url"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, models.ShareLinkResourceImage, resp.ShareLink.ResourceType)
	assert.NotEmpty(t, resp.Token)
	assert.Equal(t, "/s/"+resp.Token, resp.ShareURL)
}

func TestCreateShareLinkRejectsUnreadableImage(t *testing.T) {
	r, _ := setupTestRouter()
	handler := NewShareLinkHandler(&MockStorage{Objects: map[string][]byte{}})
	r.POST("/api/share-links", func(c *gin.Context) {
		c.Set("user_id", "test-user")
		c.Set("user_role", "user")
		c.Set("tenant_id", "test-tenant")
		handler.CreateShareLink(c)
	})

	title := "Foreign Photo"
	image := models.Image{
		ID:         "image-share-foreign",
		UserID:     "other-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/beijing/great-wall/users/other-user/photos/file.jpg",
		StorageKey: "beijing/great-wall/users/other-user/photos/file.jpg",
	}
	assert.NoError(t, database.DB.Create(&image).Error)

	reqBody := bytes.NewBufferString(`{"resource_type":"image","resource_id":"image-share-foreign"}`)
	req, _ := http.NewRequest(http.MethodPost, "/api/share-links", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestResolveShareLinkRedirectsToPresignedGetURL(t *testing.T) {
	r, _ := setupTestRouter()
	storage := &MockStorage{Objects: map[string][]byte{}}
	handler := NewShareLinkHandler(storage)
	r.GET("/s/:token", handler.ResolveShareLink)

	title := "Shared Photo"
	image := models.Image{
		ID:         "image-share-2",
		UserID:     "test-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/beijing/great-wall/users/test-user/photos/file.jpg",
		StorageKey: "beijing/great-wall/users/test-user/photos/file.jpg",
	}
	assert.NoError(t, database.DB.Create(&image).Error)

	token := "token-share-redirect"
	link := models.ShareLink{
		TenantID:        "test-tenant",
		ResourceType:    models.ShareLinkResourceImage,
		ResourceID:      image.ID,
		CreatedByUserID: "test-user",
		TokenHash:       hashShareToken(token),
	}
	assert.NoError(t, database.DB.Create(&link).Error)

	req, _ := http.NewRequest(http.MethodGet, "/s/"+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "http://mock.com/presigned-get/"+image.StorageKey, w.Header().Get("Location"))
	storage.PresignedGetErr = errors.New("RustFS unavailable")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadGateway, w.Code)

	var stored models.ShareLink
	assert.NoError(t, database.DB.First(&stored, "id = ?", link.ID).Error)
	assert.Equal(t, 1, stored.AccessCount)
}

func TestResolveShareLinkReturnsGoneWhenRevokedOrExpired(t *testing.T) {
	r, _ := setupTestRouter()
	handler := NewShareLinkHandler(&MockStorage{Objects: map[string][]byte{}})
	r.GET("/s/:token", handler.ResolveShareLink)

	title := "Shared Photo"
	image := models.Image{
		ID:         "image-share-3",
		UserID:     "test-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/beijing/great-wall/users/test-user/photos/file.jpg",
		StorageKey: "beijing/great-wall/users/test-user/photos/file.jpg",
	}
	assert.NoError(t, database.DB.Create(&image).Error)

	expiredAt := time.Now().Add(-time.Minute)
	token := "token-share-expired"
	link := models.ShareLink{
		TenantID:        "test-tenant",
		ResourceType:    models.ShareLinkResourceImage,
		ResourceID:      image.ID,
		CreatedByUserID: "test-user",
		TokenHash:       hashShareToken(token),
		ExpiresAt:       &expiredAt,
	}
	assert.NoError(t, database.DB.Create(&link).Error)

	req, _ := http.NewRequest(http.MethodGet, "/s/"+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusGone, w.Code)

	now := time.Now()
	assert.NoError(t, database.DB.Model(&link).Update("revoked_at", &now).Error)

	req, _ = http.NewRequest(http.MethodGet, "/s/"+token, nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusGone, w.Code)
}

func TestDeleteShareLinkRevokesOwnedLink(t *testing.T) {
	r, _ := setupTestRouter()
	handler := NewShareLinkHandler(&MockStorage{Objects: map[string][]byte{}})
	r.DELETE("/api/share-links/:id", func(c *gin.Context) {
		c.Set("user_id", "test-user")
		c.Set("user_role", "user")
		c.Set("tenant_id", "test-tenant")
		handler.DeleteShareLink(c)
	})

	link := models.ShareLink{
		ID:              "share-link-delete-1",
		TenantID:        "test-tenant",
		ResourceType:    models.ShareLinkResourceImage,
		ResourceID:      "image-share-delete",
		CreatedByUserID: "test-user",
		TokenHash:       strings.Repeat("a", 64),
	}
	assert.NoError(t, database.DB.Create(&link).Error)

	req, _ := http.NewRequest(http.MethodDelete, "/api/share-links/"+link.ID, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var stored models.ShareLink
	assert.NoError(t, database.DB.First(&stored, "id = ?", link.ID).Error)
	assert.NotNil(t, stored.RevokedAt)
}
