package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bytes"
	"context"
	"io"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

type MockStorage struct {
	Objects         map[string][]byte
	PresignedGetErr error
}

func (m *MockStorage) Stat(_ context.Context, key string) (storage.ObjectInfo, error) {
	data, ok := m.Objects[key]
	if !ok {
		return storage.ObjectInfo{}, fmt.Errorf("object not found")
	}
	contentType := "application/zip"
	if strings.HasSuffix(key, ".jpg") {
		contentType = "image/jpeg"
	}
	return storage.ObjectInfo{Size: int64(len(data)), ContentType: contentType}, nil
}

func (m *MockStorage) Upload(ctx context.Context, key string, reader io.Reader, size int64, contentType string) (string, error) {
	if m.Objects == nil {
		m.Objects = map[string][]byte{}
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	m.Objects[key] = data
	return "http://mock.com/" + key, nil
}
func (m *MockStorage) Delete(ctx context.Context, key string) error {
	delete(m.Objects, key)
	return nil
}
func (m *MockStorage) GetURL(ctx context.Context, key string) (string, error) {
	return "http://mock.com/" + key, nil
}
func (m *MockStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if data, ok := m.Objects[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	return io.NopCloser(bytes.NewReader(nil)), nil
}
func (m *MockStorage) GeneratePresignedPutURL(ctx context.Context, key string, contentType string) (string, error) {
	return "http://mock.com/presigned/" + key, nil
}
func (m *MockStorage) GeneratePresignedGetURL(ctx context.Context, key string) (string, error) {
	if m.PresignedGetErr != nil {
		return "", m.PresignedGetErr
	}
	return "http://mock.com/presigned-get/" + key, nil
}

func (m *MockStorage) GeneratePresignedAttachmentGetURL(_ context.Context, key string) (string, error) {
	if m.PresignedGetErr != nil {
		return "", m.PresignedGetErr
	}
	return "http://mock.com/presigned-attachment/" + key, nil
}

func setupTestRouter() (*gin.Engine, *ImageHandler) {
	gin.SetMode(gin.TestMode)
	r := gin.Default()

	// Setup DB
	db, _ := database.NewTestConnection()
	database.DB = db
	db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.Station{},
		&models.StorageAsset{},
		&models.ShareLink{},
		&models.Image{},
		&models.Tag{},
		&models.Album{},
		&models.PrintOrder{},
		&models.PrintOrderItem{},
	)
	db.Exec("CREATE TABLE IF NOT EXISTS album_images (album_id text NOT NULL, image_id text NOT NULL, PRIMARY KEY (album_id, image_id))")
	db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))")
	db.Create(&models.Tenant{
		ID: "test-tenant", Slug: "test-tenant", Name: "Test Tenant",
		RegionID: "beijing", GroupID: "great-wall",
	})

	handler := &ImageHandler{storage: &MockStorage{Objects: map[string][]byte{}}}

	// Add dummy auth middleware
	r.Use(func(c *gin.Context) {
		c.Set("user_id", "test-user")
		c.Set("tenant_id", "test-tenant")
		c.Set("user_role", "user")
		c.Next()
	})

	return r, handler
}

func TestTrashAndRestoreAPI(t *testing.T) {
	r, h := setupTestRouter()

	// Setup endpoints
	r.GET("/api/images/trash", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		h.ListTrash(c)
	})
	r.POST("/api/images/:id/restore", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		h.RestoreImage(c)
	})
	r.DELETE("/api/images/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		h.DeleteImage(c)
	})

	// 1. Create a test image
	img := models.Image{
		ID:       "trash-test-id",
		UserID:   "test-user",
		TenantID: "test-tenant",
		Title:    func(s string) *string { return &s }("To be soft deleted"),
		URL:      "http://test.com/img.jpg",
	}
	database.DB.Create(&img)

	// 2. Soft delete it
	req, _ := http.NewRequest("DELETE", "/api/images/trash-test-id", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 3. Check it's in Trash
	req, _ = http.NewRequest("GET", "/api/images/trash", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	var trashResp struct {
		Images []models.Image `json:"images"`
	}
	json.Unmarshal(w.Body.Bytes(), &trashResp)
	assert.Equal(t, 1, len(trashResp.Images))
	assert.Equal(t, "trash-test-id", trashResp.Images[0].ID)

	// 4. Restore it
	req, _ = http.NewRequest("POST", "/api/images/trash-test-id/restore", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 5. Check it's NO LONGER in Trash
	req, _ = http.NewRequest("GET", "/api/images/trash", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	json.Unmarshal(w.Body.Bytes(), &trashResp)
	assert.Equal(t, 0, len(trashResp.Images))

	// 6. Verify it's back in main records
	var restoredImg models.Image
	err := database.DB.First(&restoredImg, "id = ?", "trash-test-id").Error
	assert.Nil(t, err)
}

func TestHardDeleteAPI(t *testing.T) {
	r, h := setupTestRouter()
	r.DELETE("/api/images/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		h.DeleteImage(c)
	})

	img := models.Image{
		ID:       "hard-delete-test",
		UserID:   "test-user",
		TenantID: "test-tenant",
		URL:      "http://test.com/hard.jpg",
	}
	database.DB.Create(&img)

	// Perform hard delete
	req, _ := http.NewRequest("DELETE", "/api/images/hard-delete-test?hard=true", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// Verify it's gone even from unscoped
	var unscopedImg models.Image
	err := database.DB.Unscoped().First(&unscopedImg, "id = ?", "hard-delete-test").Error
	assert.Equal(t, gorm.ErrRecordNotFound, err)
}

func TestGalleryListsApplyAuthorizedBackendPagination(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images", h.ListImages)
	r.GET("/api/albums", h.ListAlbums)
	userID := "test-user"
	for index := 1; index <= 23; index++ {
		image := models.Image{ID: fmt.Sprintf("page-image-%02d", index), UserID: userID, TenantID: "test-tenant", URL: fmt.Sprintf("https://example.test/%02d.jpg", index)}
		assert.NoError(t, database.DB.Create(&image).Error)
	}
	for index := 1; index <= 12; index++ {
		album := models.Album{ID: fmt.Sprintf("page-album-%02d", index), Name: fmt.Sprintf("Album %02d", index), UserID: &userID, TenantID: "test-tenant"}
		assert.NoError(t, database.DB.Create(&album).Error)
	}

	imageResponse := httptest.NewRecorder()
	r.ServeHTTP(imageResponse, httptest.NewRequest(http.MethodGet, "/api/images?page=2&page_size=10", nil))
	assert.Equal(t, http.StatusOK, imageResponse.Code)
	var imageBody struct {
		Images   []models.Image `json:"images"`
		Total    int64          `json:"total"`
		Page     int            `json:"page"`
		PageSize int            `json:"page_size"`
		Pages    int            `json:"pages"`
	}
	assert.NoError(t, json.Unmarshal(imageResponse.Body.Bytes(), &imageBody))
	assert.Len(t, imageBody.Images, 10)
	assert.Equal(t, int64(23), imageBody.Total)
	assert.Equal(t, 2, imageBody.Page)
	assert.Equal(t, 10, imageBody.PageSize)
	assert.Equal(t, 3, imageBody.Pages)

	albumResponse := httptest.NewRecorder()
	r.ServeHTTP(albumResponse, httptest.NewRequest(http.MethodGet, "/api/albums?page=2&page_size=10", nil))
	assert.Equal(t, http.StatusOK, albumResponse.Code)
	var albumBody struct {
		Albums   []models.Album `json:"albums"`
		Total    int64          `json:"total"`
		Page     int            `json:"page"`
		PageSize int            `json:"page_size"`
		Pages    int            `json:"pages"`
	}
	assert.NoError(t, json.Unmarshal(albumResponse.Body.Bytes(), &albumBody))
	assert.Len(t, albumBody.Albums, 2)
	assert.Equal(t, int64(12), albumBody.Total)
	assert.Equal(t, 2, albumBody.Page)
	assert.Equal(t, 10, albumBody.PageSize)
	assert.Equal(t, 2, albumBody.Pages)
}

func TestGetAlbumAllowsSharedTenantAlbumsForRegularUsers(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/albums/:id", h.GetAlbum)

	album := models.Album{
		ID:       "shared-album-1",
		Name:     "Shared Album",
		TenantID: "test-tenant",
		UserID:   nil,
	}
	assert.NoError(t, database.DB.Create(&album).Error)

	req, _ := http.NewRequest("GET", "/api/albums/shared-album-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestGetAlbumAllowsTenantReadonlyAlbumForRegularUsers(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/albums/:id", h.GetAlbum)

	album := models.Album{
		ID:              "tenant-readonly-album-1",
		Name:            "Tenant Album",
		TenantID:        "test-tenant",
		UserID:          stringPtr("other-user"),
		VisibilityScope: models.AlbumVisibilityTenantReadonly,
	}
	assert.NoError(t, database.DB.Create(&album).Error)

	req, _ := http.NewRequest("GET", "/api/albums/tenant-readonly-album-1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestListImagesAllowsSharedAlbumImagesForRegularUser(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images", h.ListImages)

	title := "Shared Photo"
	img := models.Image{
		ID:         "shared-image-1",
		UserID:     "other-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/users/other-user/original/shared.jpg",
		StorageKey: "users/other-user/original/shared.jpg",
	}
	album := models.Album{
		ID:       "shared-album-2",
		Name:     "Shared Album",
		TenantID: "test-tenant",
		UserID:   nil,
	}
	assert.NoError(t, database.DB.Create(&img).Error)
	assert.NoError(t, database.DB.Create(&album).Error)
	assert.NoError(t, database.DB.Model(&album).Association("Images").Append(&img))

	req, _ := http.NewRequest("GET", "/api/images?album_id=shared-album-2", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Images []models.Image `json:"images"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Images, 1) {
		assert.Equal(t, "shared-image-1", resp.Images[0].ID)
	}
}

func TestListImagesAllowsTenantReadonlyImagesForRegularUser(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images", h.ListImages)

	title := "Tenant Shared Photo"
	img := models.Image{
		ID:              "tenant-shared-image-1",
		UserID:          "other-user",
		TenantID:        "test-tenant",
		Title:           &title,
		URL:             "/api/media/users/other-user/original/shared.jpg",
		StorageKey:      "users/other-user/original/shared.jpg",
		VisibilityScope: models.ImageVisibilityTenantReadonly,
	}
	assert.NoError(t, database.DB.Create(&img).Error)

	req, _ := http.NewRequest("GET", "/api/images", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Images []models.Image `json:"images"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Images, 1) {
		assert.Equal(t, "tenant-shared-image-1", resp.Images[0].ID)
		assert.Equal(t, models.ImageVisibilityTenantReadonly, resp.Images[0].VisibilityScope)
	}
}

func TestListImagesReturnsBackendMediaURLs(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images", h.ListImages)

	title := "Private Photo"
	img := models.Image{
		ID:           "private-image-1",
		UserID:       "test-user",
		TenantID:     "test-tenant",
		Title:        &title,
		URL:          "http://mock.com/users/test-user/original/private.jpg",
		ThumbnailURL: "http://mock.com/users/test-user/original/private.jpg",
		StorageKey:   "users/test-user/original/private.jpg",
	}
	assert.NoError(t, database.DB.Create(&img).Error)

	req, _ := http.NewRequest("GET", "/api/images", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Images []models.Image `json:"images"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Images, 1) {
		assert.Equal(t, "http://mock.com/presigned-get/users/test-user/original/private.jpg", resp.Images[0].URL)
		assert.Equal(t, "http://mock.com/presigned-get/users/test-user/original/private.jpg", resp.Images[0].ThumbnailURL)
	}
}

func TestGetImageViewURLReturnsPresignedURL(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images/:id/view-url", h.GetImageViewURL)

	title := "Private Photo"
	img := models.Image{
		ID:         "private-image-view-url",
		UserID:     "test-user",
		TenantID:   "test-tenant",
		Title:      &title,
		StorageKey: "users/test-user/original/private.jpg",
	}
	assert.NoError(t, database.DB.Create(&img).Error)

	req, _ := http.NewRequest("GET", "/api/images/private-image-view-url/view-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		URL        string `json:"url"`
		StorageKey string `json:"storage_key"`
		ExpiresIn  int    `json:"expires_in"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "http://mock.com/presigned-get/users/test-user/original/private.jpg", resp.URL)
	assert.Equal(t, "users/test-user/original/private.jpg", resp.StorageKey)
	assert.Equal(t, 1800, resp.ExpiresIn)
}

func TestGetImageDownloadURLSignsRustFSAttachmentWithoutStreaming(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images/:id/download-url", h.GetImageDownloadURL)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID: "private-image-download", UserID: "test-user", TenantID: "test-tenant",
		StorageKey: "users/test-user/original/private.jpg",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/images/private-image-download/download-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))
	var response struct {
		URL string `json:"url"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "http://mock.com/presigned-attachment/users/test-user/original/private.jpg", response.URL)

	assert.NoError(t, database.DB.Create(&models.Image{
		ID: "foreign-image-download", UserID: "other-user", TenantID: "other-tenant",
		StorageKey: "users/other-user/original/foreign.jpg",
	}).Error)
	foreignReq := httptest.NewRequest(http.MethodGet, "/api/images/foreign-image-download/download-url", nil)
	foreignW := httptest.NewRecorder()
	r.ServeHTTP(foreignW, foreignReq)
	assert.Equal(t, http.StatusNotFound, foreignW.Code)

	h.storage.(*MockStorage).PresignedGetErr = fmt.Errorf("signing unavailable")
	failureReq := httptest.NewRequest(http.MethodGet, "/api/images/private-image-download/download-url", nil)
	failureW := httptest.NewRecorder()
	r.ServeHTTP(failureW, failureReq)
	assert.Equal(t, http.StatusBadGateway, failureW.Code)
}

func TestGetImageViewURLSignsThumbnailBeforeOriginalIsReady(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images/:id/view-url", h.GetImageViewURL)
	assert.NoError(t, database.DB.Create(&models.Image{
		ID: "thumbnail-only-image", UserID: "test-user", TenantID: "test-tenant",
		ThumbnailStorageKey: "s3://ord-session/client/photo/thumbnail.jpg",
	}).Error)

	req := httptest.NewRequest(http.MethodGet, "/api/images/thumbnail-only-image/view-url?variant=thumbnail", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	var response struct {
		URL string `json:"url"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "http://mock.com/presigned-get/s3://ord-session/client/photo/thumbnail.jpg", response.URL)

	originalReq := httptest.NewRequest(http.MethodGet, "/api/images/thumbnail-only-image/view-url", nil)
	originalW := httptest.NewRecorder()
	r.ServeHTTP(originalW, originalReq)
	assert.Equal(t, http.StatusNotFound, originalW.Code)

	invalidReq := httptest.NewRequest(http.MethodGet, "/api/images/thumbnail-only-image/view-url?variant=unknown", nil)
	invalidW := httptest.NewRecorder()
	r.ServeHTTP(invalidW, invalidReq)
	assert.Equal(t, http.StatusBadRequest, invalidW.Code)
}

func TestGetImageAllowsSharedAlbumImageRead(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images/:id", h.GetImage)

	title := "Shared Photo"
	img := models.Image{
		ID:         "shared-image-2",
		UserID:     "other-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "/api/media/users/other-user/original/shared-2.jpg",
		StorageKey: "users/other-user/original/shared-2.jpg",
	}
	album := models.Album{
		ID:       "shared-album-3",
		Name:     "Shared Album",
		TenantID: "test-tenant",
		UserID:   nil,
	}
	assert.NoError(t, database.DB.Create(&img).Error)
	assert.NoError(t, database.DB.Create(&album).Error)
	assert.NoError(t, database.DB.Model(&album).Association("Images").Append(&img))

	req, _ := http.NewRequest("GET", "/api/images/shared-image-2", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
}

func TestPrinterStoreCannotListAlbums(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/albums", func(c *gin.Context) {
		c.Set("user_id", "store-1")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "test-tenant")
		h.ListAlbums(c)
	})

	req, _ := http.NewRequest("GET", "/api/albums", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestPrinterStoreCannotAccessImagesOrAlbums(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images", func(c *gin.Context) {
		c.Set("user_id", "store-1")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "test-tenant")
		h.ListImages(c)
	})
	r.GET("/api/albums/:id", func(c *gin.Context) {
		c.Set("user_id", "store-1")
		c.Set("user_role", "printer_store")
		c.Set("tenant_id", "test-tenant")
		h.GetAlbum(c)
	})

	req, _ := http.NewRequest("GET", "/api/images?album_id=printer-order-album", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)

	req, _ = http.NewRequest("GET", "/api/albums/printer-order-album", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestCreateTagPersistsUserScopedTag(t *testing.T) {
	r, h := setupTestRouter()
	r.POST("/api/tags", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		h.CreateTag(c)
	})

	reqBody := bytes.NewBufferString(`{"name":"Favorites","color":"#ff0000"}`)
	req, _ := http.NewRequest("POST", "/api/tags", reqBody)
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var tag models.Tag
	assert.NoError(t, database.DB.First(&tag, "name = ? AND user_id = ?", "Favorites", "admin-user").Error)
	assert.Equal(t, "test-tenant", tag.TenantID)
}

func TestCreateTagRejectsRegularUser(t *testing.T) {
	r, h := setupTestRouter()
	r.POST("/api/tags", h.CreateTag)

	reqBody := bytes.NewBufferString(`{"name":"Favorites","color":"#ff0000"}`)
	req, _ := http.NewRequest("POST", "/api/tags", reqBody)
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestListTrashRejectsRegularUser(t *testing.T) {
	r, h := setupTestRouter()
	r.GET("/api/images/trash", h.ListTrash)

	req, _ := http.NewRequest("GET", "/api/images/trash", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGalleryWriteEndpointsRejectNonAdminRoles(t *testing.T) {
	r, h := setupTestRouter()

	title := "Managed Photo"
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:       "managed-image-1",
		UserID:   "admin-user",
		TenantID: "test-tenant",
		Title:    &title,
		URL:      "http://test.com/managed.jpg",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "managed-album-1",
		Name:     "Managed Album",
		TenantID: "test-tenant",
		UserID:   nil,
	}).Error)

	type scenario struct {
		name   string
		role   string
		method string
		path   string
		body   string
	}

	scenarios := []scenario{
		{name: "user create album", role: "user", method: http.MethodPost, path: "/api/albums", body: `{"name":"Album A"}`},
		{name: "accountant delete image", role: "accountant", method: http.MethodDelete, path: "/api/images/managed-image-1"},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			switch scenario.path {
			case "/api/albums":
				r.POST("/api/albums", func(c *gin.Context) {
					c.Set("user_id", "actor-"+scenario.role)
					c.Set("user_role", scenario.role)
					c.Set("tenant_id", "test-tenant")
					h.CreateAlbum(c)
				})
			case "/api/images/managed-image-1":
				r.DELETE("/api/images/:id", func(c *gin.Context) {
					c.Set("user_id", "actor-"+scenario.role)
					c.Set("user_role", scenario.role)
					c.Set("tenant_id", "test-tenant")
					h.DeleteImage(c)
				})
			}

			req, _ := http.NewRequest(scenario.method, scenario.path, bytes.NewBufferString(scenario.body))
			if scenario.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			assert.Equal(t, http.StatusForbidden, w.Code)
		})
	}
}

func TestAdminCannotMutateForeignTenantGalleryResources(t *testing.T) {
	r, h := setupTestRouter()

	foreignTitle := "Foreign Photo"
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:       "foreign-image-1",
		UserID:   "foreign-admin",
		TenantID: "tenant-b",
		Title:    &foreignTitle,
		URL:      "http://test.com/foreign.jpg",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "foreign-album-1",
		Name:     "Foreign Album",
		TenantID: "tenant-b",
		UserID:   nil,
	}).Error)

	r.PUT("/api/images/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "test-tenant")
		h.UpdateImage(c)
	})
	r.DELETE("/api/albums/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "test-tenant")
		h.DeleteAlbum(c)
	})

	req, _ := http.NewRequest(http.MethodPut, "/api/images/foreign-image-1", bytes.NewBufferString(`{"title":"Mutated"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	var image models.Image
	assert.NoError(t, database.DB.First(&image, "id = ?", "foreign-image-1").Error)
	if assert.NotNil(t, image.Title) {
		assert.Equal(t, "Foreign Photo", *image.Title)
	}

	req, _ = http.NewRequest(http.MethodDelete, "/api/albums/foreign-album-1", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	var count int64
	assert.NoError(t, database.DB.Model(&models.Album{}).Where("id = ?", "foreign-album-1").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestUpdateImageRejectsPlatformReadonlyForAdmin(t *testing.T) {
	r, h := setupTestRouter()
	r.PUT("/api/images/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "test-tenant")
		h.UpdateImage(c)
	})

	title := "Managed Photo"
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:         "managed-image-platform-reject",
		UserID:     "admin-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "http://test.com/managed.jpg",
		StorageKey: "beijing/great-wall/users/admin-user/photos/managed.jpg",
	}).Error)

	req, _ := http.NewRequest(http.MethodPut, "/api/images/managed-image-platform-reject", bytes.NewBufferString(`{"visibility_scope":"platform_readonly"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdateImageAllowsPlatformReadonlyForSuperAdmin(t *testing.T) {
	r, h := setupTestRouter()
	r.PUT("/api/images/:id", func(c *gin.Context) {
		c.Set("user_id", "super-admin")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "test-tenant")
		h.UpdateImage(c)
	})

	title := "Managed Photo"
	assert.NoError(t, database.DB.Create(&models.Image{
		ID:         "managed-image-platform-allow",
		UserID:     "admin-user",
		TenantID:   "test-tenant",
		Title:      &title,
		URL:        "http://test.com/managed.jpg",
		StorageKey: "beijing/great-wall/users/admin-user/photos/managed-allow.jpg",
	}).Error)

	req, _ := http.NewRequest(http.MethodPut, "/api/images/managed-image-platform-allow", bytes.NewBufferString(`{"visibility_scope":"platform_readonly"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var image models.Image
	assert.NoError(t, database.DB.First(&image, "id = ?", "managed-image-platform-allow").Error)
	assert.Equal(t, models.ImageVisibilityPlatformReadonly, image.VisibilityScope)
}

func TestUpdateAlbumRejectsPlatformReadonlyForAdmin(t *testing.T) {
	r, h := setupTestRouter()
	r.PUT("/api/albums/:id", func(c *gin.Context) {
		c.Set("user_id", "admin-user")
		c.Set("user_role", "admin")
		c.Set("tenant_id", "test-tenant")
		h.UpdateAlbum(c)
	})

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "managed-album-platform-reject",
		Name:     "Managed Album",
		TenantID: "test-tenant",
		UserID:   stringPtr("admin-user"),
	}).Error)

	req, _ := http.NewRequest(http.MethodPut, "/api/albums/managed-album-platform-reject", bytes.NewBufferString(`{"visibility_scope":"platform_readonly"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestUpdateAlbumAllowsPlatformReadonlyForSuperAdmin(t *testing.T) {
	r, h := setupTestRouter()
	r.PUT("/api/albums/:id", func(c *gin.Context) {
		c.Set("user_id", "super-admin")
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "test-tenant")
		h.UpdateAlbum(c)
	})

	assert.NoError(t, database.DB.Create(&models.Album{
		ID:       "managed-album-platform-allow",
		Name:     "Managed Album",
		TenantID: "test-tenant",
		UserID:   stringPtr("admin-user"),
	}).Error)

	req, _ := http.NewRequest(http.MethodPut, "/api/albums/managed-album-platform-allow", bytes.NewBufferString(`{"visibility_scope":"platform_readonly"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var album models.Album
	assert.NoError(t, database.DB.First(&album, "id = ?", "managed-album-platform-allow").Error)
	assert.Equal(t, models.AlbumVisibilityPlatformReadonly, album.VisibilityScope)
}
