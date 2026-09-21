package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPhotoCollectionsScopeAndUploadReadiness(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.CameraUploadSession{}, &models.CameraPhoto{}, &models.Image{}, &models.Station{}))
	previous := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = previous; sqlDB, _ := db.DB(); _ = sqlDB.Close() })
	for _, tenant := range []string{"east", "west"} {
		require.NoError(t, db.Create(&models.CameraUploadSession{OrderID: tenant, TenantID: tenant, StationID: tenant + "-station", ClientID: "trident"}).Error)
	}
	require.NoError(t, db.Create(&models.CameraPhoto{ID: "thumb", OrderID: "east", PhotoID: "one"}).Error)
	require.NoError(t, db.Create(&models.CameraPhoto{ID: "deleted", OrderID: "east", PhotoID: "two", Deleted: true}).Error)
	require.NoError(t, db.Create(&models.Image{ID: "thumb", TenantID: "east", ThumbnailStorageKey: "s3://east/thumb.jpg"}).Error)
	storage := &MockStorage{}
	handler := &ImageHandler{storage: storage}
	request := func(role, tenant, path string) (int, map[string]any) {
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set("user_role", role); c.Set("tenant_id", tenant); c.Next() })
		router.GET("/collections", handler.ListPhotoCollections)
		router.GET("/collections/:id/images", handler.GetPhotoCollectionImages)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
		var body map[string]any
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
		return response.Code, body
	}
	t.Run("collections exist without checkout and cannot cross tenants", func(t *testing.T) {
		code, body := request("admin", "east", "/collections?tenant_id=west")
		require.Equal(t, 200, code)
		require.EqualValues(t, 1, body["total"])
		collection := body["collections"].([]any)[0].(map[string]any)
		require.Equal(t, "east", collection["id"])
		require.EqualValues(t, 1, collection["photo_count"])
		require.EqualValues(t, 1, collection["thumbnail_count"])
		require.EqualValues(t, 0, collection["original_count"])
		code, _ = request("admin", "east", "/collections/west/images")
		require.Equal(t, 404, code)
		code, body = request("super_admin", "", "/collections?tenant_id=west")
		require.Equal(t, 200, code)
		require.Equal(t, "west", body["collections"].([]any)[0].(map[string]any)["id"])
		code, _ = request("user", "east", "/collections")
		require.Equal(t, 403, code)
	})
	t.Run("thumbnail is visible before original upload", func(t *testing.T) {
		code, body := request("admin", "east", "/collections/east/images")
		require.Equal(t, 200, code)
		require.EqualValues(t, 1, body["total"])
		photo := body["images"].([]any)[0].(map[string]any)
		require.NotEmpty(t, photo["thumbnail_url"])
		require.Equal(t, "", photo["url"])
		require.Equal(t, false, photo["original_ready"])
		require.NoError(t, db.Model(&models.Image{}).Where("id = ?", "thumb").Update("storage_key", "s3://east/pic.jpg").Error)
		code, body = request("admin", "east", "/collections/east/images")
		require.Equal(t, 200, code)
		photo = body["images"].([]any)[0].(map[string]any)
		require.NotEmpty(t, photo["url"])
		require.Equal(t, true, photo["original_ready"])
	})

	t.Run("filters and latest ten collections", func(t *testing.T) {
		require.NoError(t, db.Create(&models.Station{ID: "east-station", TenantID: "east", Name: "Lobby camera", Location: "First floor"}).Error)
		for i := 0; i < 12; i++ {
			require.NoError(t, db.Create(&models.CameraUploadSession{OrderID: fmt.Sprintf("recent-%02d", i), TenantID: "east", StationID: "east-station", ClientID: "trident", CreatedAt: time.Date(2026, 1, i+1, 12, 0, 0, 0, time.UTC)}).Error)
		}
		code, body := request("admin", "east", "/collections?name=Lobby&location=First&from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z")
		require.Equal(t, 200, code)
		require.EqualValues(t, 12, body["total"])
		require.Len(t, body["collections"], 10)
		first := body["collections"].([]any)[0].(map[string]any)
		require.Equal(t, "recent-11", first["id"])
		require.Equal(t, "Lobby camera", first["device_name"])
		code, body = request("admin", "east", "/collections?location=Other")
		require.Equal(t, 200, code)
		require.EqualValues(t, 0, body["total"])
		for _, path := range []string{"/collections?from=invalid", "/collections?from=2026-02-01T00:00:00Z&to=2026-01-01T00:00:00Z"} {
			code, _ = request("admin", "east", path)
			require.Equal(t, 400, code)
		}
	})
	t.Run("signing failures are explicit", func(t *testing.T) {
		storage.PresignedGetErr = errors.New("storage unavailable")
		code, _ := request("admin", "east", "/collections/east/images")
		require.Equal(t, 502, code)
	})
}
