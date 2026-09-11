package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	stdimage "image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/devicecommand"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupMediaPackageTestRouter(t *testing.T) (*gin.Engine, *MediaPackageHandler, *MockStorage, string) {
	t.Helper()
	t.Setenv("JWT_SECRET", "test-secret")

	gin.SetMode(gin.TestMode)
	r := gin.Default()

	db, err := database.NewTestConnection()
	if err != nil {
		t.Fatalf("failed to create test db: %v", err)
	}
	database.DB = db
	assert.NoError(t, db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.Station{},
		&models.StorageAsset{},
		&models.MediaPackage{},
		&models.MediaPackageDispatch{},
	))

	tenant := models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A",
		RegionID: "beijing", GroupID: "great-wall",
	}
	otherTenant := models.Tenant{
		ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B",
		RegionID: "shanghai", GroupID: "bund",
	}
	assert.NoError(t, db.Create(&tenant).Error)
	assert.NoError(t, db.Create(&otherTenant).Error)
	assert.NoError(t, db.Create(&models.User{ID: "admin-a", Email: "admin-a@example.com", TenantID: tenant.ID, Role: "admin"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "admin-b", Email: "admin-b@example.com", TenantID: otherTenant.ID, Role: "admin"}).Error)
	assert.NoError(t, db.Create(&models.User{ID: "root-user", Email: "root@example.com", TenantID: tenant.ID, Role: "super_admin"}).Error)

	mockStorage := &MockStorage{Objects: map[string][]byte{}}
	handler := NewMediaPackageHandler(mockStorage)
	return r, handler, mockStorage, tenant.ID
}

func withMediaPackageActor(tenantID, userID, role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_id", userID)
		c.Set("user_role", role)
		c.Set("email", userID+"@example.com")
		c.Next()
	}
}

func TestCreateAndListMediaPackages(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.CreateMediaPackage)
	r.GET("/api/media-packages", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.ListMediaPackages)
	storageSvc.Objects["beijing/great-wall/package/spring-campaign.zip"] = buildMediaPackagePreviewZip(t)

	body := bytes.NewBufferString(`{
		"name":"Spring Campaign",
		"description":"Main launch bundle",
		"version":"2026.04",
		"zip_storage_key":"beijing/great-wall/package/spring-campaign.zip",
		"zip_url":"https://cdn.example.com/beijing/great-wall/package/spring-campaign.zip",
		"zip_size":2048,
		"sha256":"abc123",
		"manifest":{"layout":"photo-wall","assets":3},
		"preview_items":[
			{"id":"p1","title":"Preview 1","thumbnail_url":"https://cdn.example.com/thumb-1.jpg"},
			{"id":"p2","title":"Preview 2","thumbnail_url":"https://cdn.example.com/thumb-2.jpg"}
		]
	}`)

	req, _ := http.NewRequest("POST", "/api/media-packages", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var createdResp struct {
		Package models.MediaPackage `json:"package"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdResp))
	assert.Equal(t, tenantID, createdResp.Package.TenantID)
	assert.Equal(t, "admin-a", createdResp.Package.CreatedByUserID)
	assert.Equal(t, 2, createdResp.Package.PreviewCount)
	assert.NotEmpty(t, createdResp.Package.ThumbnailStorageKey)
	assert.Equal(t, "http://mock.com/presigned-get/"+createdResp.Package.ThumbnailStorageKey, createdResp.Package.ThumbnailURL)
	assert.NotEmpty(t, storageSvc.Objects[createdResp.Package.ThumbnailStorageKey])

	var asset models.StorageAsset
	assert.NoError(t, database.DB.First(&asset, "source_resource_type = ? AND source_resource_id = ? AND asset_type = ?", "media_package", createdResp.Package.ID, models.StorageAssetTypePackageZip).Error)
	assert.Equal(t, models.StorageAssetTypePackageZip, asset.AssetType)
	assert.Equal(t, createdResp.Package.ZipStorageKey, asset.StorageKey)
	assert.Equal(t, tenantID, asset.TenantID)

	var thumbnailAsset models.StorageAsset
	assert.NoError(t, database.DB.First(&thumbnailAsset, "source_resource_type = ? AND source_resource_id = ? AND asset_type = ?", "media_package", createdResp.Package.ID, models.StorageAssetTypePackageThumbnail).Error)
	assert.Equal(t, createdResp.Package.ThumbnailStorageKey, thumbnailAsset.StorageKey)
	assert.Equal(t, "image/jpeg", thumbnailAsset.ContentType)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-other",
		Name:            "Other Tenant Package",
		Version:         "1",
		Status:          "ready",
		ZipStorageKey:   "shanghai/bund/package/other.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/other.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ = http.NewRequest("GET", "/api/media-packages", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var listResp struct {
		Packages []models.MediaPackage `json:"packages"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &listResp))
	if assert.Len(t, listResp.Packages, 1) {
		assert.Equal(t, createdResp.Package.ID, listResp.Packages[0].ID)
		assert.Equal(t, "http://mock.com/presigned-get/"+createdResp.Package.ThumbnailStorageKey, listResp.Packages[0].ThumbnailURL)
	}
}

func TestNetworkNodeCanCreateMediaPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages", withMediaPackageActor(tenantID, "station-node-a", "network_node"), handler.CreateMediaPackage)

	body := bytes.NewBufferString(`{
		"name":"Snap Upload Package",
		"zip_storage_key":"beijing/great-wall/station-a/photos/cs-girl/snap-upload.zip",
		"zip_size":123456,
		"manifest":{"source":"snap","kind":"template-package"},
		"preview_items":[]
	}`)

	req, _ := http.NewRequest("POST", "/api/media-packages", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusCreated, w.Code)

	var createdResp struct {
		Package models.MediaPackage `json:"package"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdResp))
	assert.Equal(t, tenantID, createdResp.Package.TenantID)
	assert.Equal(t, "admin-a", createdResp.Package.CreatedByUserID)
	assert.Equal(t, "beijing/great-wall/station-a/photos/cs-girl/snap-upload.zip", createdResp.Package.ZipStorageKey)

	var asset models.StorageAsset
	assert.NoError(t, database.DB.First(&asset, "source_resource_type = ? AND source_resource_id = ?", "media_package", createdResp.Package.ID).Error)
	assert.Equal(t, models.StorageAssetTypePackageZip, asset.AssetType)
	assert.Equal(t, createdResp.Package.ZipStorageKey, asset.StorageKey)
}

func TestUploadMediaPackageAcceptsScreenKind(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Lobby Screensaver"))
	require.NoError(t, writer.WriteField("version", "2026.05"))
	require.NoError(t, writer.WriteField("kind", "screen"))
	require.NoError(t, writer.WriteField("target", "screensaver"))
	part, err := writer.CreateFormFile("file", "screensaver.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var manifest map[string]interface{}
	require.NoError(t, json.Unmarshal(resp.Package.Manifest, &manifest))
	assert.Equal(t, "screen", manifest["kind"])
	assert.Equal(t, "screensaver", manifest["target"])
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/screensaver/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestUploadMediaPackageUsesBackgroundPathForBackgroundKind(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Lobby Background"))
	require.NoError(t, writer.WriteField("version", "2026.05"))
	require.NoError(t, writer.WriteField("kind", "background"))
	require.NoError(t, writer.WriteField("target", "camera"))
	part, err := writer.CreateFormFile("file", "background.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var manifest map[string]interface{}
	require.NoError(t, json.Unmarshal(resp.Package.Manifest, &manifest))
	assert.Equal(t, "background", manifest["kind"])
	assert.Equal(t, "camera", manifest["target"])
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/background/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestUploadMediaPackageUsesPackagePathByDefault(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Camera App"))
	require.NoError(t, writer.WriteField("version", "1.0.0"))
	part, err := writer.CreateFormFile("file", "camera.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/package/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestUploadMediaPackageUsesPhotoTemplatePathForTemplateKind(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Template Pack"))
	require.NoError(t, writer.WriteField("version", "1.0.0"))
	require.NoError(t, writer.WriteField("kind", "photo_templates"))
	part, err := writer.CreateFormFile("file", "template.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/photo/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestUploadMediaPackageUsesConfigPathForConfigKind(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Station Config"))
	require.NoError(t, writer.WriteField("version", "1.0.0"))
	require.NoError(t, writer.WriteField("kind", "config"))
	part, err := writer.CreateFormFile("file", "config.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/config/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestUploadMediaPackageUsesSetupPackagePathForSetupKind(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UploadMediaPackage)

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	require.NoError(t, writer.WriteField("name", "Setup Package"))
	require.NoError(t, writer.WriteField("version", "1.0.0"))
	require.NoError(t, writer.WriteField("kind", "setup-package"))
	require.NoError(t, writer.WriteField("target", "setup"))
	part, err := writer.CreateFormFile("file", "setup.zip")
	require.NoError(t, err)
	_, err = part.Write(buildMediaPackagePreviewZip(t))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req, _ := http.NewRequest("POST", "/api/media-packages/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	var resp struct {
		Package models.MediaPackage `json:"package"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

	var manifest map[string]interface{}
	require.NoError(t, json.Unmarshal(resp.Package.Manifest, &manifest))
	assert.Equal(t, "setup", manifest["kind"])
	assert.Equal(t, "setup", manifest["target"])
	assert.Equal(t, tenantID, resp.Package.TenantID)
	assert.Equal(t, "beijing/great-wall/setup-package/"+resp.Package.ID+".zip", resp.Package.ZipStorageKey)
	assert.NotEmpty(t, storageSvc.Objects[resp.Package.ZipStorageKey])
}

func TestDirectMediaPackageUploadSessionCompletesFromStorageObject(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload-session", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.StartMediaPackageUploadSession)
	r.POST("/api/media-packages/upload-session/:asset_id/complete", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.CompleteMediaPackageUploadSession)

	raw := buildMediaPackagePreviewZip(t)
	startBody := bytes.NewBufferString(`{
		"filename":"background.zip",
		"file_size":` + strconv.Itoa(len(raw)) + `,
		"kind":"background"
	}`)
	startReq, _ := http.NewRequest("POST", "/api/media-packages/upload-session", startBody)
	startReq.Header.Set("Content-Type", "application/json")
	startW := httptest.NewRecorder()
	r.ServeHTTP(startW, startReq)
	require.Equal(t, http.StatusCreated, startW.Code)

	var startResp struct {
		AssetID    string `json:"asset_id"`
		PackageID  string `json:"package_id"`
		StorageKey string `json:"storage_key"`
		UploadURL  string `json:"upload_url"`
	}
	require.NoError(t, json.Unmarshal(startW.Body.Bytes(), &startResp))
	require.NotEmpty(t, startResp.AssetID)
	assert.NotEmpty(t, startResp.UploadURL)
	assert.Equal(t, "beijing/great-wall/background/"+startResp.PackageID+".zip", startResp.StorageKey)

	storageSvc.Objects[startResp.StorageKey] = raw
	completeBody := bytes.NewBufferString(`{
		"name":"Lobby Background",
		"version":"2026.06",
		"kind":"background",
		"target":"camera"
	}`)
	completeReq, _ := http.NewRequest("POST", "/api/media-packages/upload-session/"+startResp.AssetID+"/complete", completeBody)
	completeReq.Header.Set("Content-Type", "application/json")
	completeW := httptest.NewRecorder()
	r.ServeHTTP(completeW, completeReq)
	require.Equal(t, http.StatusCreated, completeW.Code)

	var completeResp struct {
		Package models.MediaPackage `json:"package"`
		AssetID string              `json:"asset_id"`
	}
	require.NoError(t, json.Unmarshal(completeW.Body.Bytes(), &completeResp))
	assert.Equal(t, startResp.PackageID, completeResp.Package.ID)
	assert.Equal(t, startResp.AssetID, completeResp.AssetID)
	assert.Equal(t, startResp.StorageKey, completeResp.Package.ZipStorageKey)
	assert.Equal(t, int64(len(raw)), completeResp.Package.ZipSize)
	assert.NotEmpty(t, completeResp.Package.SHA256)

	var manifest map[string]interface{}
	require.NoError(t, json.Unmarshal(completeResp.Package.Manifest, &manifest))
	assert.Equal(t, "background", manifest["kind"])
	assert.Equal(t, "direct_upload", manifest["source"])
	assert.Equal(t, "camera", manifest["target"])

	var asset models.StorageAsset
	require.NoError(t, database.DB.First(&asset, "id = ?", startResp.AssetID).Error)
	assert.Equal(t, models.StorageAssetStatusReady, asset.Status)
	assert.Equal(t, completeResp.Package.ID, asset.SourceResourceID)
	assert.Equal(t, models.StorageAssetTypePackageZip, asset.AssetType)

	retryReq, _ := http.NewRequest("POST", "/api/media-packages/upload-session/"+startResp.AssetID+"/complete", bytes.NewBufferString(`{
		"name":"Lobby Background",
		"version":"2026.06",
		"kind":"background",
		"target":"camera"
	}`))
	retryReq.Header.Set("Content-Type", "application/json")
	retryW := httptest.NewRecorder()
	r.ServeHTTP(retryW, retryReq)
	require.Equal(t, http.StatusOK, retryW.Code)
}

func TestDirectMediaPackageUploadRejectsKindMismatch(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/upload-session", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.StartMediaPackageUploadSession)
	r.POST("/api/media-packages/upload-session/:asset_id/complete", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.CompleteMediaPackageUploadSession)

	raw := buildMediaPackagePreviewZip(t)
	startBody := bytes.NewBufferString(`{"filename":"package.zip","file_size":` + strconv.Itoa(len(raw)) + `,"kind":"package"}`)
	startReq, _ := http.NewRequest("POST", "/api/media-packages/upload-session", startBody)
	startReq.Header.Set("Content-Type", "application/json")
	startW := httptest.NewRecorder()
	r.ServeHTTP(startW, startReq)
	require.Equal(t, http.StatusCreated, startW.Code)

	var startResp struct {
		AssetID    string `json:"asset_id"`
		StorageKey string `json:"storage_key"`
	}
	require.NoError(t, json.Unmarshal(startW.Body.Bytes(), &startResp))
	storageSvc.Objects[startResp.StorageKey] = raw

	completeReq, _ := http.NewRequest("POST", "/api/media-packages/upload-session/"+startResp.AssetID+"/complete", bytes.NewBufferString(`{
		"name":"Wrong Kind",
		"kind":"background"
	}`))
	completeReq.Header.Set("Content-Type", "application/json")
	completeW := httptest.NewRecorder()
	r.ServeHTTP(completeW, completeReq)
	assert.Equal(t, http.StatusBadRequest, completeW.Code)
}

func TestPreviewMediaPackageReturnsFirstImageFromZip(t *testing.T) {
	r, handler, storageSvc, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/:id/preview", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PreviewMediaPackage)

	storageSvc.Objects["beijing/great-wall/package/preview.zip"] = buildMediaPackagePreviewZip(t)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-preview",
		Name:            "Preview Package",
		Version:         "1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/preview.zip",
		ZipURL:          "http://mock.com/beijing/great-wall/package/preview.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ := http.NewRequest(http.MethodGet, "/api/media-packages/pkg-preview/preview", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "image/jpeg", w.Header().Get("Content-Type"))
	assert.NotEmpty(t, w.Body.Bytes())

	var pkg models.MediaPackage
	assert.NoError(t, database.DB.First(&pkg, "id = ?", "pkg-preview").Error)
	assert.NotEmpty(t, pkg.ThumbnailStorageKey)
	assert.Equal(t, "/api/media-packages/pkg-preview/preview", pkg.ThumbnailURL)
	assert.NotEmpty(t, storageSvc.Objects[pkg.ThumbnailStorageKey])

	delete(storageSvc.Objects, "beijing/great-wall/package/preview.zip")
	req, _ = http.NewRequest(http.MethodGet, "/api/media-packages/pkg-preview/preview", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "image/jpeg", w.Header().Get("Content-Type"))
	assert.NotEmpty(t, w.Body.Bytes())
}

func buildMediaPackagePreviewZip(t *testing.T) []byte {
	t.Helper()

	imageBuffer := bytes.NewBuffer(nil)
	sample := stdimage.NewRGBA(stdimage.Rect(0, 0, 2, 2))
	sample.Set(0, 0, color.RGBA{R: 220, G: 38, B: 38, A: 255})
	sample.Set(1, 0, color.RGBA{R: 14, G: 165, B: 233, A: 255})
	sample.Set(0, 1, color.RGBA{R: 16, G: 185, B: 129, A: 255})
	sample.Set(1, 1, color.RGBA{R: 245, G: 158, B: 11, A: 255})
	require.NoError(t, png.Encode(imageBuffer, sample))

	zipBuffer := bytes.NewBuffer(nil)
	zipWriter := zip.NewWriter(zipBuffer)
	readmeWriter, err := zipWriter.Create("README.txt")
	require.NoError(t, err)
	_, err = readmeWriter.Write([]byte("package metadata"))
	require.NoError(t, err)
	imageWriter, err := zipWriter.Create("preview/photo.png")
	require.NoError(t, err)
	_, err = imageWriter.Write(imageBuffer.Bytes())
	require.NoError(t, err)
	require.NoError(t, zipWriter.Close())

	return zipBuffer.Bytes()
}

func TestPublishMediaPackageCreatesDispatchAndPresignedDownloadURL(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "Bundle A",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/bundle-a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/bundle-a.zip",
		ZipSize:         4096,
		SHA256:          "deadbeef",
		PreviewCount:    1,
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"campaign","dispatch":{"target":"camera","service_name":"retro-camera","windows":{"start_commands":["start \"\" \"C:/Retro/Retro.exe\""]}}}`),
		PreviewItems:    []byte(`[{"thumbnail_url":"https://cdn.example.com/thumb-a.jpg"}]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedTenantID, publishedNodeID string
	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedTenantID = targetTenantID
		publishedNodeID = nodeID
		publishedPayload = envelope
		return nil
	}

	reqBody := bytes.NewBufferString(`{"station_ids":["station-a"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-a/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	req.Host = "ops.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, tenantID, publishedTenantID)
	assert.Equal(t, "station-a", publishedNodeID)
	assert.Equal(t, "package_sync", publishedPayload.Type)
	payloadBody := publishedPayload.Payload
	if assert.NotNil(t, payloadBody) {
		assert.NotEmpty(t, publishedPayload.OperationID)
		assert.Equal(t, "pkg-a", payloadBody["package_id"])
		assert.Equal(t, "station-a", payloadBody["station_id"])
		assert.Equal(t, "bundle-a.zip", payloadBody["file_name"])
		assert.Equal(t, "camera", payloadBody["target"])
		assert.Equal(t, "retro-camera", payloadBody["service_name"])
		_, hasWindows := payloadBody["windows"]
		assert.True(t, hasWindows)
		downloadURL, _ := payloadBody["download_url"].(string)
		assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/package/bundle-a.zip", downloadURL)
	}

	var dispatch models.MediaPackageDispatch
	assert.NoError(t, database.DB.First(&dispatch, "media_package_id = ? AND station_id = ?", "pkg-a", "station-a").Error)
	assert.Equal(t, "sent", dispatch.Status)
	assert.NotContains(t, string(dispatch.CommandPayload), `"id":"`)
	assert.Contains(t, string(dispatch.CommandPayload), `"target":"camera"`)
	assert.Contains(t, string(dispatch.CommandPayload), `"download_url":"http://mock.com/presigned-get/beijing/great-wall/package/bundle-a.zip"`)
}

func TestBuildMediaResourceDispatchPayloadFailsWhenDownloadURLCannotBeSigned(t *testing.T) {
	handler := NewMediaPackageHandler(&MockStorage{PresignedGetErr: errors.New("rustfs unavailable")})
	pkg := &models.MediaPackage{
		ID:            "pkg-a",
		Name:          "Bundle A",
		ZipStorageKey: "beijing/great-wall/package/bundle-a.zip",
		Manifest:      []byte(`{"kind":"campaign"}`),
	}
	station := &models.Station{ID: "station-a", TenantID: "tenant-a"}

	_, _, _, err := handler.buildMediaResourceDispatchPayload(context.Background(), pkg, station)

	require.Error(t, err)
	assert.ErrorContains(t, err, "create package download URL")
}

func TestPublishScreensaverPackageTargetsScreensaverProtocol(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-screen",
		Name:            "Lobby Screen",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/screensaver/pkg-screen.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/screensaver/pkg-screen.zip",
		ZipSize:         1024,
		SHA256:          "feedface",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"screen","target":"screensaver","screensaver_root":"seasonal"}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedPayload = envelope
		return nil
	}

	reqBody := bytes.NewBufferString(`{"station_ids":["station-a"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-screen/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	req.Host = "ops.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "package_sync", publishedPayload.Type)
	payloadBody := publishedPayload.Payload
	if assert.NotNil(t, payloadBody) {
		assert.Equal(t, "screensaver", payloadBody["target"])
		assert.Equal(t, "screensaver", payloadBody["resource_type"])
		assert.Equal(t, "seasonal", payloadBody["screensaver_root"])
		downloadURL, _ := payloadBody["download_url"].(string)
		assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/screensaver/pkg-screen.zip", downloadURL)
	}
}

func TestPublishBackgroundPackageTargetsBackgroundZipProtocol(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-background",
		Name:            "Lobby Background",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/background/lobby-background.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/background/lobby-background.zip",
		ZipSize:         2048,
		SHA256:          "beadface",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"background_image","dispatch":{"background_root":"seasonal"}}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedPayload = envelope
		return nil
	}

	reqBody := bytes.NewBufferString(`{"station_ids":["station-a"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-background/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	req.Host = "ops.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	payloadBody := publishedPayload.Payload
	if assert.NotNil(t, payloadBody) {
		assert.Equal(t, "camera", payloadBody["target"])
		assert.Equal(t, "background", payloadBody["resource_type"])
		assert.Equal(t, "seasonal", payloadBody["background_root"])
		assert.Equal(t, "lobby-background.zip", payloadBody["package_name"])
		assert.Equal(t, "lobby-background.zip", payloadBody["file_name"])
		downloadURL, _ := payloadBody["download_url"].(string)
		assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/background/lobby-background.zip", downloadURL)
	}
}

func TestPublishTemplatePackageCreatesPhotoTemplateCommandAndS3DownloadURL(t *testing.T) {
	t.Setenv("WEBAUTHN_RP_ID", "161.97.65.129")
	t.Setenv("PORT", "8081")

	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-template",
		Name:            "Template Bundle",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/photo/template.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/photo/template.zip",
		ZipSize:         2048,
		SHA256:          "beadfeed",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"template-package","source":"snap"}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedPayload = envelope
		return nil
	}

	reqBody := bytes.NewBufferString(`{"station_ids":["station-a"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-template/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	req.Host = "localhost:8081"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "photo_templates.sync", publishedPayload.Type)
	payloadBody := publishedPayload.Payload
	if assert.NotNil(t, payloadBody) {
		assert.Equal(t, "photo_templates", payloadBody["resource_type"])
		assert.Equal(t, "pkg-template", payloadBody["template_id"])
		downloadURL, _ := payloadBody["download_url"].(string)
		assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/photo/template.zip", downloadURL)
	}

	var dispatch models.MediaPackageDispatch
	assert.NoError(t, database.DB.First(&dispatch, "media_package_id = ? AND station_id = ?", "pkg-template", "station-a").Error)
	assert.Equal(t, "sent", dispatch.Status)
	assert.NotContains(t, string(dispatch.CommandPayload), `"type":"photo_templates.sync"`)
	assert.Contains(t, string(dispatch.CommandPayload), `"resource_type":"photo_templates"`)
	assert.Contains(t, string(dispatch.CommandPayload), `"download_url":"http://mock.com/presigned-get/beijing/great-wall/photo/template.zip"`)
}

func TestPublishMediaPackageToAllStations(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-b",
		Name:     "Station B",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "Bundle A",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/bundle-a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/bundle-a.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"dispatch":{"target":"image_mcp"}}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedStations []string
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedStations = append(publishedStations, nodeID)
		return nil
	}

	reqBody := bytes.NewBufferString(`{"all_stations":true}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-a/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.ElementsMatch(t, []string{"station-a", "station-b"}, publishedStations)

	var dispatches []models.MediaPackageDispatch
	assert.NoError(t, database.DB.Where("media_package_id = ?", "pkg-a").Order("station_id ASC").Find(&dispatches).Error)
	if assert.Len(t, dispatches, 2) {
		assert.Equal(t, "station-a", dispatches[0].StationID)
		assert.Equal(t, "station-b", dispatches[1].StationID)
		assert.Equal(t, "sent", dispatches[0].Status)
		assert.Equal(t, "sent", dispatches[1].Status)
	}
}

func TestPublishMediaPackageRequiresTargets(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "Bundle A",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/bundle-a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/bundle-a.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	reqBody := bytes.NewBufferString(`{}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-a/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "station_ids is required unless all_stations is true")
}

func TestPublishMediaPackageRejectsForeignStation(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-b",
		Name:     "Station B",
		TenantID: "tenant-b",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "Bundle A",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/bundle-a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/bundle-a.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	reqBody := bytes.NewBufferString(`{"station_ids":["station-b"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-a/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestTenantAdminListsOwnAndGlobalPackages(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.ListMediaPackages)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-own",
		Name:            "Own Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "beijing/great-wall/package/own.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/own.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-global",
		Name:            "Global Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "global",
		ZipStorageKey:   "beijing/great-wall/package/global.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/global.zip",
		CreatedByUserID: "root-user",
		TenantID:        "tenant-a",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-other",
		Name:            "Other Tenant Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "shanghai/bund/package/private.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/private.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ := http.NewRequest("GET", "/api/media-packages", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Packages []models.MediaPackage `json:"packages"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Packages, 2) {
		ids := []string{resp.Packages[0].ID, resp.Packages[1].ID}
		assert.Contains(t, ids, "pkg-own")
		assert.Contains(t, ids, "pkg-global")
		assert.NotContains(t, ids, "pkg-other")
	}
}

func TestListMediaPackagesFiltersByResourceType(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.ListMediaPackages)

	records := []models.MediaPackage{
		{
			ID:              "pkg-package",
			Name:            "Package Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/package/package.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/package/package.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"package"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-album",
			Name:            "Album Bundle",
			Version:         "1",
			Status:          "draft",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/package/album.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/package/album.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"album"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-screen",
			Name:            "Screen Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/screensaver/screen.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/screensaver/screen.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"screen"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-campaign",
			Name:            "Campaign Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/package/campaign.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/package/campaign.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-template",
			Name:            "Template Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/photo/template.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/photo/template.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"template-package"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-background",
			Name:            "Background Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/background/background.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/background/background.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"background_image"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-background-wrong-path",
			Name:            "Background Wrong Path",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/station-a/packages/Downloads/background.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/station-a/packages/Downloads/background.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"background"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-snap-template",
			Name:            "Generated Image April 27, 2026 - 12_10PM",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/station-a/packages/Downloads/snap_upload_36367205182400.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/station-a/packages/Downloads/snap_upload_36367205182400.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"template-package","source":"snap"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-config",
			Name:            "Config Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/config/config.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/config/config.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"configuration"}`),
			PreviewItems:    []byte(`[]`),
		},
		{
			ID:              "pkg-setup",
			Name:            "Setup Bundle",
			Version:         "1",
			Status:          "ready",
			VisibilityScope: "tenant",
			ZipStorageKey:   "beijing/great-wall/setup-package/setup.zip",
			ZipURL:          "https://cdn.example.com/beijing/great-wall/setup-package/setup.zip",
			CreatedByUserID: "admin-a",
			TenantID:        tenantID,
			Manifest:        []byte(`{"kind":"setup-package"}`),
			PreviewItems:    []byte(`[]`),
		},
	}
	assert.NoError(t, database.DB.Create(&records).Error)

	assertListedPackageIDs := func(path string, expected []string) {
		t.Helper()
		req, _ := http.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code)
		var resp struct {
			Packages []models.MediaPackage `json:"packages"`
			Total    int64                 `json:"total"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		ids := make([]string, 0, len(resp.Packages))
		for _, pkg := range resp.Packages {
			ids = append(ids, pkg.ID)
		}
		assert.ElementsMatch(t, expected, ids)
		assert.Equal(t, int64(len(expected)), resp.Total)
	}

	assertListedPackageIDs("/api/media-packages?kind=album", []string{"pkg-album"})
	assertListedPackageIDs("/api/media-packages?resource_type=screen", []string{"pkg-screen"})
	assertListedPackageIDs("/api/media-packages?resource_type=photo_templates", []string{"pkg-template"})
	assertListedPackageIDs("/api/media-packages?resource_type=background", []string{"pkg-background"})
	assertListedPackageIDs("/api/media-packages?resource_type=config", []string{"pkg-config"})
	assertListedPackageIDs("/api/media-packages?resource_type=setup-package", []string{"pkg-setup"})
	assertListedPackageIDs("/api/media-packages?kind=package", []string{"pkg-package", "pkg-campaign"})
}

func TestTenantAdminCannotUpdateGlobalPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.PUT("/api/media-packages/:id", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.UpdateMediaPackage)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-global",
		Name:            "Global Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "global",
		ZipStorageKey:   "shanghai/bund/package/global.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/global.zip",
		CreatedByUserID: "root-user",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	reqBody := bytes.NewBufferString(`{
		"name":"Updated Global Package",
		"version":"2",
		"status":"ready",
		"visibility_scope":"global",
		"zip_storage_key":"packages/global/global.zip"
	}`)
	req, _ := http.NewRequest("PUT", "/api/media-packages/pkg-global", reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestTenantAdminPublishesGlobalPackageToOwnTenantStations(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-global",
		Name:            "Global Package",
		Version:         "v2",
		Status:          "ready",
		VisibilityScope: "global",
		ZipStorageKey:   "packages/global/global.zip",
		ZipURL:          "https://cdn.example.com/packages/global/global.zip",
		CreatedByUserID: "root-user",
		TenantID:        "tenant-a",
		Manifest:        []byte(`{"layout":"global-campaign"}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	originalPublish := publishStationCommand
	defer func() { publishStationCommand = originalPublish }()

	var publishedTenantID string
	var publishedPayload devicecommand.Envelope
	publishStationCommand = func(targetTenantID, nodeID string, envelope devicecommand.Envelope) error {
		publishedTenantID = targetTenantID
		publishedPayload = envelope
		return nil
	}

	reqBody := bytes.NewBufferString(`{"station_ids":["station-a"]}`)
	req, _ := http.NewRequest("POST", "/api/media-packages/pkg-global/publish", reqBody)
	req.Header.Set("Content-Type", "application/json")
	req.Host = "ops.example.com"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, tenantID, publishedTenantID)

	payloadBody := publishedPayload.Payload
	if assert.NotNil(t, payloadBody) {
		assert.Equal(t, "global", payloadBody["visibility_scope"])
		assert.Equal(t, tenantID, payloadBody["tenant_id"])
		assert.Equal(t, "tenant-a", payloadBody["package_tenant_id"])
	}
}

func TestTenantAdminListsOnlyOwnDispatches(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/dispatches", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.ListMediaPackageDispatches)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-b",
		Name:     "Station B",
		TenantID: "tenant-b",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-global",
		Name:            "Global Package",
		Version:         "3",
		Status:          "ready",
		VisibilityScope: "global",
		ZipStorageKey:   "packages/global/global.zip",
		ZipURL:          "https://cdn.example.com/packages/global/global.zip",
		CreatedByUserID: "root-user",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-tenant-b",
		Name:            "Tenant B Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "shanghai/bund/package/private.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/private.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackageDispatch{
		ID:                "dispatch-own",
		MediaPackageID:    "pkg-global",
		StationID:         "station-a",
		TenantID:          tenantID,
		RequestedByUserID: "admin-a",
		Status:            "sent",
		CommandPayload:    []byte(`{"package_id":"pkg-global"}`),
	}).Error)
	lastError := "mqtt timeout"
	assert.NoError(t, database.DB.Create(&models.MediaPackageDispatch{
		ID:                "dispatch-other",
		MediaPackageID:    "pkg-tenant-b",
		StationID:         "station-b",
		TenantID:          "tenant-b",
		RequestedByUserID: "admin-b",
		Status:            "failed",
		LastError:         &lastError,
		CommandPayload:    []byte(`{"package_id":"pkg-tenant-b"}`),
	}).Error)

	req, _ := http.NewRequest("GET", "/api/media-packages/dispatches", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Dispatches []struct {
			ID           string `json:"id"`
			TenantID     string `json:"tenant_id"`
			Status       string `json:"status"`
			MediaPackage struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				VisibilityScope string `json:"visibility_scope"`
				TenantID        string `json:"tenant_id"`
			} `json:"media_package"`
			Station struct {
				ID       string `json:"id"`
				TenantID string `json:"tenant_id"`
			} `json:"station"`
		} `json:"dispatches"`
		Total int64 `json:"total"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Dispatches, 1) {
		assert.Equal(t, int64(1), resp.Total)
		assert.Equal(t, "dispatch-own", resp.Dispatches[0].ID)
		assert.Equal(t, tenantID, resp.Dispatches[0].TenantID)
		assert.Equal(t, "pkg-global", resp.Dispatches[0].MediaPackage.ID)
		assert.Equal(t, "global", resp.Dispatches[0].MediaPackage.VisibilityScope)
		assert.Equal(t, "tenant-b", resp.Dispatches[0].MediaPackage.TenantID)
		assert.Equal(t, "station-a", resp.Dispatches[0].Station.ID)
		assert.Equal(t, tenantID, resp.Dispatches[0].Station.TenantID)
	}
}

func TestSuperAdminCanFilterDispatchesByTenantAndPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/dispatches", withMediaPackageActor(tenantID, "root-user", "super_admin"), handler.ListMediaPackageDispatches)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-b",
		Name:     "Station B",
		TenantID: "tenant-b",
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "Tenant A Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "beijing/great-wall/package/a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/a.zip",
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-b",
		Name:            "Tenant B Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "shanghai/bund/package/b.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/b.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackageDispatch{
		ID:                "dispatch-a",
		MediaPackageID:    "pkg-a",
		StationID:         "station-a",
		TenantID:          tenantID,
		RequestedByUserID: "admin-a",
		Status:            "sent",
		CommandPayload:    []byte(`{"package_id":"pkg-a"}`),
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackageDispatch{
		ID:                "dispatch-b",
		MediaPackageID:    "pkg-b",
		StationID:         "station-b",
		TenantID:          "tenant-b",
		RequestedByUserID: "admin-b",
		Status:            "failed",
		CommandPayload:    []byte(`{"package_id":"pkg-b"}`),
	}).Error)

	req, _ := http.NewRequest("GET", "/api/media-packages/dispatches?tenant_id=tenant-b&package_id=pkg-b", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Dispatches []struct {
			ID       string `json:"id"`
			TenantID string `json:"tenant_id"`
			Status   string `json:"status"`
		} `json:"dispatches"`
		Total    int64 `json:"total"`
		Page     int   `json:"page"`
		PageSize int   `json:"page_size"`
	}
	assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	if assert.Len(t, resp.Dispatches, 1) {
		assert.Equal(t, int64(1), resp.Total)
		assert.Equal(t, 1, resp.Page)
		assert.Equal(t, 20, resp.PageSize)
		assert.Equal(t, "dispatch-b", resp.Dispatches[0].ID)
		assert.Equal(t, "tenant-b", resp.Dispatches[0].TenantID)
		assert.Equal(t, "failed", resp.Dispatches[0].Status)
	}
}

func TestDownloadMediaPackageRequiresSignedToken(t *testing.T) {
	r, handler, mockStorage, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/:id/download", handler.DownloadMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-a",
		Name:            "bundle-a",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/package/bundle-a.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/package/bundle-a.zip",
		ZipSize:         int64(len([]byte("zip-bytes"))),
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	mockStorage.Objects["beijing/great-wall/package/bundle-a.zip"] = []byte("zip-bytes")

	token, err := handler.signDownloadToken("pkg-a", "station-a", tenantID)
	assert.NoError(t, err)

	req, _ := http.NewRequest("GET", "/api/media-packages/pkg-a/download?token="+token, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []byte("zip-bytes"), w.Body.Bytes())
	assert.Contains(t, w.Header().Get("Content-Disposition"), "bundle-a.zip")

	req, _ = http.NewRequest("GET", "/api/media-packages/pkg-a/download?token=bad-token", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestDownloadMediaPackageForAdminUsesScopedPackage(t *testing.T) {
	r, handler, mockStorage, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/:id/admin-download", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.DownloadMediaPackageForAdmin)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-admin",
		Name:            "setup bundle",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/setup-package/setup.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/setup-package/setup.zip",
		ZipSize:         int64(len([]byte("setup-zip"))),
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"setup"}`),
		PreviewItems:    []byte(`[]`),
	}).Error)
	mockStorage.Objects["beijing/great-wall/setup-package/setup.zip"] = []byte("setup-zip")

	req, _ := http.NewRequest("GET", "/api/media-packages/pkg-admin/admin-download", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, []byte("setup-zip"), w.Body.Bytes())
	assert.Equal(t, "application/zip", w.Header().Get("Content-Type"))
	assert.Contains(t, w.Header().Get("Content-Disposition"), "setup bundle.zip")
}

func TestGetMediaPackageAdminDownloadURLUsesScopedPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/:id/admin-download-url", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.GetMediaPackageAdminDownloadURL)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-admin-url",
		Name:            "setup bundle",
		Version:         "v1",
		Status:          "ready",
		ZipStorageKey:   "beijing/great-wall/setup-package/setup.zip",
		ZipURL:          "https://cdn.example.com/beijing/great-wall/setup-package/setup.zip",
		ZipSize:         int64(len([]byte("setup-zip"))),
		CreatedByUserID: "admin-a",
		TenantID:        tenantID,
		Manifest:        []byte(`{"kind":"setup"}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ := http.NewRequest("GET", "/api/media-packages/pkg-admin-url/admin-download-url", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		URL        string `json:"url"`
		StorageKey string `json:"storage_key"`
		ExpiresIn  int    `json:"expires_in"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "http://mock.com/presigned-get/beijing/great-wall/setup-package/setup.zip", resp.URL)
	assert.Equal(t, "beijing/great-wall/setup-package/setup.zip", resp.StorageKey)
	assert.Equal(t, 1800, resp.ExpiresIn)
}

func TestMediaPackageHandlersRejectNonManagerRoles(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)

	type scenario struct {
		name    string
		role    string
		method  string
		path    string
		body    string
		handler gin.HandlerFunc
	}

	scenarios := []scenario{
		{name: "user list", role: "user", method: http.MethodGet, path: "/api/media-packages/list", handler: handler.ListMediaPackages},
		{name: "accountant create", role: "accountant", method: http.MethodPost, path: "/api/media-packages/create", body: `{"name":"Pkg","zip_storage_key":"beijing/great-wall/package/pkg.zip"}`, handler: handler.CreateMediaPackage},
		{name: "printer publish", role: "printer_store", method: http.MethodPost, path: "/api/media-packages/pkg-1/publish", body: `{"station_ids":["station-a"]}`, handler: handler.PublishMediaPackage},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			r.Handle(scenario.method, scenario.path, withMediaPackageActor(tenantID, "actor-"+scenario.role, scenario.role), scenario.handler)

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

func TestTenantAdminCannotAccessOrDeleteForeignMediaPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.GET("/api/media-packages/:id", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.GetMediaPackage)
	r.DELETE("/api/media-packages/:id", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.DeleteMediaPackage)

	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-tenant-b",
		Name:            "Tenant B Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "shanghai/bund/package/private.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/private.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ := http.NewRequest(http.MethodGet, "/api/media-packages/pkg-tenant-b", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	req, _ = http.NewRequest(http.MethodDelete, "/api/media-packages/pkg-tenant-b", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusNotFound, w.Code)

	var count int64
	assert.NoError(t, database.DB.Model(&models.MediaPackage{}).Where("id = ?", "pkg-tenant-b").Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestTenantAdminCannotPublishForeignTenantPackage(t *testing.T) {
	r, handler, _, tenantID := setupMediaPackageTestRouter(t)
	r.POST("/api/media-packages/:id/publish", withMediaPackageActor(tenantID, "admin-a", "admin"), handler.PublishMediaPackage)

	assert.NoError(t, database.DB.Create(&models.Station{
		ID:       "station-a",
		Name:     "Station A",
		TenantID: tenantID,
	}).Error)
	assert.NoError(t, database.DB.Create(&models.MediaPackage{
		ID:              "pkg-tenant-b",
		Name:            "Tenant B Package",
		Version:         "1",
		Status:          "ready",
		VisibilityScope: "tenant",
		ZipStorageKey:   "shanghai/bund/package/private.zip",
		ZipURL:          "https://cdn.example.com/shanghai/bund/package/private.zip",
		CreatedByUserID: "admin-b",
		TenantID:        "tenant-b",
		Manifest:        []byte(`{}`),
		PreviewItems:    []byte(`[]`),
	}).Error)

	req, _ := http.NewRequest(http.MethodPost, "/api/media-packages/pkg-tenant-b/publish", bytes.NewBufferString(`{"station_ids":["station-a"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusNotFound, w.Code)
}
