package integration

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/api"
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	svcImage "github.com/besscroft/picimpact/backend/internal/services/image"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// SetupTestEnv sets up a temporary database and server for testing
func SetupTestEnv(t *testing.T) (*gin.Engine, *gorm.DB, func()) {
	// 1. Setup in-memory DB
	db, err := database.NewTestConnection()
	if err != nil {
		t.Fatalf("Failed to connect to test db: %v", err)
	}
	// Migrate schemas
	err = db.AutoMigrate(
		&models.Tenant{},
		&models.User{},
		&models.Image{},
		&models.Tag{},
		&models.Album{},
		&models.StorageAsset{},
	)
	if err != nil {
		t.Fatalf("Failed to migrate test db: %v", err)
	}
	require.NoError(t, db.Exec("CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))").Error)

	// Override global DB for handlers that use it directly
	originalDB := database.DB
	database.DB = db
	require.NoError(t, db.Create(&models.Tenant{
		ID: "test-tenant", Slug: "test-tenant", Name: "Test Tenant",
		RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.User{
		ID: "test-user-id", Email: "test-user@example.com", Role: "admin", TenantID: "test-tenant",
	}).Error)

	// 2. Setup temporary storage directory
	tmpDir, err := os.MkdirTemp("", "picimpact-test")
	assert.NoError(t, err)

	storageSvc, err := storage.NewLocalStorage(tmpDir, "http://test-server/uploads")
	assert.NoError(t, err)

	imageProcessor := svcImage.NewProcessor()
	imageHandler := api.NewImageHandler(storageSvc, imageProcessor)

	gin.SetMode(gin.TestMode)
	r := gin.New()

	// Mock auth by injecting a user directly
	r.Use(func(c *gin.Context) {
		c.Set("user_id", "test-user-id")
		c.Set("tenant_id", "test-tenant")
		c.Set("user_role", "admin")
		c.Next()
	})

	r.POST("/api/images/upload", imageHandler.UploadImage)
	r.GET("/api/images/:id", imageHandler.GetImage)

	// Clean up function
	cleanup := func() {
		os.RemoveAll(tmpDir)
		database.DB = originalDB
	}

	return r, db, cleanup
}

// createDummyJPEG creates a simple 10x10 white JPEG image in memory
func createDummyJPEG(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 10, 10))
	for x := 0; x < 10; x++ {
		for y := 0; y < 10; y++ {
			img.Set(x, y, color.White)
		}
	}

	buf := new(bytes.Buffer)
	err := jpeg.Encode(buf, img, nil)
	assert.NoError(t, err)
	return buf.Bytes()
}

func TestUploadAndDownloadImage(t *testing.T) {
	r, db, cleanup := SetupTestEnv(t)
	defer cleanup()

	// 1. Create a dummy image
	imgData := createDummyJPEG(t)

	// 2. Prepare multipart upload request
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("image", "test_photo.jpg")
	assert.NoError(t, err)
	_, err = io.Copy(part, bytes.NewReader(imgData))
	assert.NoError(t, err)
	writer.Close()

	// 3. Perform Upload
	req := httptest.NewRequest("POST", "/api/images/upload", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	// Assert Upload Success
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var uploadResp struct {
		Image models.Image `json:"image"`
	}
	err = json.Unmarshal(w.Body.Bytes(), &uploadResp)
	assert.NoError(t, err)
	require.NotEmpty(t, uploadResp.Image.ID)
	require.NotNil(t, uploadResp.Image.Title)
	assert.Equal(t, "test_photo.jpg", *uploadResp.Image.Title)

	// Verify DB record exists
	var dbImg models.Image
	result := db.First(&dbImg, "id = ?", uploadResp.Image.ID)
	assert.NoError(t, result.Error)
	assert.Equal(t, uploadResp.Image.ID, dbImg.ID)
	assert.NotEmpty(t, dbImg.StorageKey)

	// 4. Perform Download (Get Image Metadata)
	reqGet := httptest.NewRequest("GET", "/api/images/"+uploadResp.Image.ID, nil)
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, reqGet)

	require.Equal(t, http.StatusOK, wGet.Code, wGet.Body.String())

	// Verify persisted URLs point at the original object.
	var getResp struct {
		Image models.Image `json:"image"`
	}
	json.Unmarshal(wGet.Body.Bytes(), &getResp)

	assert.Contains(t, getResp.Image.StorageKey, "beijing/great-wall/users/test-user-id/photos/")
	assert.Contains(t, getResp.Image.URL, "/api/media/beijing/great-wall/users/test-user-id/photos/")
	assert.Equal(t, getResp.Image.URL, getResp.Image.ThumbnailURL)
}
