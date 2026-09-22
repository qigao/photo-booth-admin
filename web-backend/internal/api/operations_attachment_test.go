package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type operationAttachmentTestStorage struct {
	objects  map[string]storage.ObjectInfo
	signFail bool
}

func (s *operationAttachmentTestStorage) GeneratePresignedPutURL(_ context.Context, key, _ string) (string, error) {
	if s.signFail {
		return "", errors.New("sign failed")
	}
	return "https://files.example.test/gallery/" + key + "?put=1", nil
}

func (s *operationAttachmentTestStorage) GeneratePresignedAttachmentGetURL(_ context.Context, key string) (string, error) {
	if s.signFail {
		return "", errors.New("sign failed")
	}
	return "https://files.example.test/gallery/" + key + "?get=1", nil
}

func (s *operationAttachmentTestStorage) Stat(_ context.Context, key string) (storage.ObjectInfo, error) {
	info, ok := s.objects[key]
	if !ok {
		return storage.ObjectInfo{}, errors.New("not found")
	}
	return info, nil
}

func TestOperationAttachmentUsesDirectRustFSURLs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.OperationTicket{}, &models.OperationTicketEvent{}, &models.OperationAttachment{}))
	previousDB, previousStorage := database.DB, operationAttachmentStorage
	database.DB = db
	store := &operationAttachmentTestStorage{objects: map[string]storage.ObjectInfo{}}
	SetOperationAttachmentStorage(store)
	t.Cleanup(func() { database.DB, operationAttachmentStorage = previousDB, previousStorage })
	require.NoError(t, db.Create(&models.OperationTicket{ID: "ticket-a", TenantID: "tenant-a", LocationID: "site-a", Title: "Repair", Status: "open"}).Error)

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("user_role", "admin")
		c.Set("user_id", "admin-a")
		c.Set("tenant_id", "tenant-a")
		c.Next()
	})
	r.POST("/tickets/:id/attachments", AddOperationTicketAttachment)
	r.POST("/tickets/:id/attachments/:attachment_id/complete", CompleteOperationTicketAttachment)
	r.GET("/attachments/:id", GetOperationAttachment)

	post := func(path string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		return response
	}
	startPath := "/tickets/ticket-a/attachments"
	start := post(startPath, []byte(`{"name":"proof.pdf","mime":"application/pdf","size":8,"sha256":"`+strings.Repeat("a", 64)+`"}`))
	require.Equal(t, http.StatusCreated, start.Code)
	var session struct {
		Attachment models.OperationAttachment `json:"attachment"`
		UploadURL  string                     `json:"upload_url"`
	}
	require.NoError(t, json.Unmarshal(start.Body.Bytes(), &session))
	require.Contains(t, session.UploadURL, "files.example.test/gallery/")
	require.Empty(t, session.Attachment.Body)
	require.Empty(t, session.Attachment.StorageKey)

	var saved models.OperationAttachment
	require.NoError(t, db.First(&saved, "id = ?", session.Attachment.ID).Error)
	require.Equal(t, "pending", saved.Status)
	require.NotEmpty(t, saved.StorageKey)
	require.Empty(t, saved.Body)
	completePath := startPath + "/" + saved.ID + "/complete"
	require.Equal(t, http.StatusNotFound, post(completePath, []byte(`{}`)).Code)
	store.objects[saved.StorageKey] = storage.ObjectInfo{Size: 8, ContentType: "application/pdf"}
	require.Equal(t, http.StatusCreated, post(completePath, []byte(`{}`)).Code)
	require.Equal(t, http.StatusOK, post(completePath, []byte(`{}`)).Code)

	request := httptest.NewRequest(http.MethodGet, "/attachments/"+saved.ID, nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	require.Contains(t, response.Body.String(), "files.example.test/gallery/")
	require.NotContains(t, response.Body.String(), "%PDF")

	store.signFail = true
	response = httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadGateway, response.Code)
	var eventCount int64
	require.NoError(t, db.Model(&models.OperationTicketEvent{}).Count(&eventCount).Error)
	require.EqualValues(t, 1, eventCount)
}
