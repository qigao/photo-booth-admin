package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSoftwareZIPUploadHistoryAndScope(t *testing.T) {
	previousDB, previousConfig := database.DB, database.ConfigDB
	setupStationRuntimeTestDB(t)
	t.Cleanup(func() { database.DB, database.ConfigDB = previousDB, previousConfig })
	require.NoError(t, database.DB.AutoMigrate(&models.SoftwareUpload{}))
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	file, err := archive.Create("manifest.json")
	require.NoError(t, err)
	_, err = file.Write([]byte(`{"component":"camera"}`))
	require.NoError(t, err)
	require.NoError(t, archive.Close())

	var objects sync.Map
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			if r.Header.Get("If-None-Match") != "*" || r.ContentLength != int64(data.Len()) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if _, exists := objects.LoadOrStore(r.URL.Path, body); exists {
				w.WriteHeader(http.StatusPreconditionFailed)
			}
		case http.MethodHead, http.MethodGet:
			body, exists := objects.Load(r.URL.Path)
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			payload := body.([]byte)
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			if r.Method == http.MethodGet {
				_, _ = w.Write(payload)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3.Close()
	store, err := storage.NewS3Storage(storage.S3Config{Endpoint: s3.URL, Region: "test", AccessKey: "test-key", SecretKey: "test-secret", Bucket: "gallery",
		Timeout: 3 * time.Second, PutTTL: time.Minute, GetTTL: time.Minute})
	require.NoError(t, err)
	h := NewSoftwareUploadHandler(store)
	router := gin.New()
	for _, actor := range []struct{ route, tenant, role, id string }{
		{"/platform", "", "super_admin", "platform-user"}, {"/own", "tenant-a", "admin", "own-user"},
		{"/peer", "tenant-a", "admin", "peer-user"}, {"/foreign", "tenant-b", "admin", "foreign-user"},
		{"/viewer", "tenant-a", "user", "viewer-user"},
	} {
		group := router.Group(actor.route, func(c *gin.Context) {
			c.Set("tenant_id", actor.tenant)
			c.Set("user_role", actor.role)
			c.Set("user_id", actor.id)
		})
		group.GET("/uploads", h.List)
		group.POST("/uploads", h.Start)
		group.POST("/uploads/:id/complete", h.Complete)
		group.GET("/uploads/:id/download-url", h.DownloadURL)
	}
	call := func(method, path string, input interface{}, status int, decode interface{}) {
		t.Helper()
		body, err := json.Marshal(input)
		require.NoError(t, err)
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, status, response.Code, response.Body.String())
		if decode != nil {
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), decode))
		}
	}
	input := softwareUploadInput{ID: uuid.NewString(), Model: "booth", Component: "camera", Platform: "windows-x64", Version: "1.2.3",
		Filename: "retro-camera.zip", SizeBytes: int64(data.Len())}
	var session struct {
		Upload models.SoftwareUpload `json:"upload"`
		URL    string                `json:"upload_url"`
	}
	call(http.MethodPost, "/viewer/uploads", input, http.StatusForbidden, nil)
	call(http.MethodPost, "/own/uploads", input, http.StatusOK, &session)
	require.Equal(t, softwareUploadPending, session.Upload.Status)
	parsed, err := url.Parse(session.URL)
	require.NoError(t, err)
	require.Equal(t, "/gallery/"+softwareUploadKey(input.ID), parsed.Path)
	signed := strings.Split(parsed.Query().Get("X-Amz-SignedHeaders"), ";")
	require.Contains(t, signed, "if-none-match")
	require.Contains(t, signed, "content-length")
	complete := "/uploads/" + input.ID + "/complete"
	call(http.MethodPost, "/own"+complete, nil, http.StatusBadGateway, nil)
	call(http.MethodPost, "/peer"+complete, nil, http.StatusNotFound, nil)
	call(http.MethodPost, "/foreign"+complete, nil, http.StatusNotFound, nil)
	call(http.MethodPost, "/platform"+complete, nil, http.StatusNotFound, nil)

	for _, code := range []int{http.StatusOK, http.StatusPreconditionFailed} {
		request, err := http.NewRequest(http.MethodPut, session.URL, bytes.NewReader(data.Bytes()))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/zip")
		request.Header.Set("If-None-Match", "*")
		response, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		require.Equal(t, code, response.StatusCode)
	}
	var completeRecord models.SoftwareUpload
	call(http.MethodPost, "/own"+complete, nil, http.StatusOK, &completeRecord)
	require.Equal(t, softwareUploadStored, completeRecord.Status)
	expectedHash := sha256.Sum256(data.Bytes())
	require.Equal(t, hex.EncodeToString(expectedHash[:]), completeRecord.SHA256)
	var replay models.SoftwareUpload
	call(http.MethodPost, "/own"+complete, nil, http.StatusOK, &replay)
	require.Equal(t, completeRecord.UploadedAt, replay.UploadedAt)
	var readySession struct {
		URL string `json:"upload_url"`
	}
	call(http.MethodPost, "/own/uploads", input, http.StatusOK, &readySession)
	require.Empty(t, readySession.URL)
	input.Version = "2.0.0"
	call(http.MethodPost, "/own/uploads", input, http.StatusConflict, nil)
	var history struct {
		Items []models.SoftwareUpload `json:"items"`
		Total int                     `json:"total"`
	}
	call(http.MethodGet, "/peer/uploads", nil, http.StatusOK, &history)
	require.Equal(t, 1, history.Total)
	require.Equal(t, completeRecord.ID, history.Items[0].ID)
	call(http.MethodGet, "/foreign/uploads", nil, http.StatusOK, &history)
	require.Zero(t, history.Total)

	platformPackage := completeRecord
	platformPackage.ID, platformPackage.TenantID, platformPackage.UserID = uuid.NewString(), "", "platform-user"
	platformPackage.UploadedBy = "platform-operator"
	require.NoError(t, database.DB.Create(&platformPackage).Error)
	platformPending := platformPackage
	platformPending.ID, platformPending.Status, platformPending.UploadedAt = uuid.NewString(), softwareUploadPending, nil
	require.NoError(t, database.DB.Create(&platformPending).Error)
	var sharedHistory struct {
		Items []struct {
			models.SoftwareUpload
			Shared       bool   `json:"shared"`
			CanComplete  bool   `json:"can_complete"`
			CanDownload  bool   `json:"can_download"`
			OperatorID   string `json:"operator_id"`
			OperatorName string `json:"operator_name"`
		} `json:"items"`
		Total int `json:"total"`
	}
	call(http.MethodGet, "/foreign/uploads", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 1, sharedHistory.Total)
	require.Len(t, sharedHistory.Items, 1)
	require.Equal(t, platformPackage.ID, sharedHistory.Items[0].ID)
	require.True(t, sharedHistory.Items[0].Shared)
	require.Empty(t, sharedHistory.Items[0].UploadedBy)
	require.False(t, sharedHistory.Items[0].CanComplete)
	require.True(t, sharedHistory.Items[0].CanDownload)
	call(http.MethodPost, "/foreign/uploads/"+platformPackage.ID+"/complete", nil, http.StatusNotFound, nil)
	var download struct {
		URL string `json:"download_url"`
	}
	call(http.MethodGet, "/foreign/uploads/"+platformPackage.ID+"/download-url", nil, http.StatusOK, &download)
	sharedURL, err := url.Parse(download.URL)
	require.NoError(t, err)
	require.Equal(t, "/gallery/"+softwareUploadKey(platformPackage.ID), sharedURL.Path)
	require.Equal(t, "attachment", sharedURL.Query().Get("response-content-disposition"))
	call(http.MethodGet, "/foreign/uploads/"+completeRecord.ID+"/download-url", nil, http.StatusNotFound, nil)
	call(http.MethodGet, "/platform/uploads/"+platformPending.ID+"/download-url", nil, http.StatusNotFound, nil)
	call(http.MethodGet, "/viewer/uploads/"+platformPackage.ID+"/download-url", nil, http.StatusForbidden, nil)
	call(http.MethodGet, "/own/uploads", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 2, sharedHistory.Total)

	foreignScreen := completeRecord
	foreignScreen.ID, foreignScreen.TenantID, foreignScreen.Component = uuid.NewString(), "tenant-b", "screensaver"
	require.NoError(t, database.DB.Create(&models.Tenant{ID: "tenant-b", Slug: "tenant-b", Name: "Tenant B"}).Error)
	require.NoError(t, database.DB.Create(&foreignScreen).Error)
	call(http.MethodGet, "/platform/uploads", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 4, sharedHistory.Total)
	call(http.MethodGet, "/platform/uploads?kind=app&page_size=1", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 3, sharedHistory.Total)
	require.Len(t, sharedHistory.Items, 1)
	call(http.MethodGet, "/platform/uploads?kind=screensaver", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 1, sharedHistory.Total)
	require.Len(t, sharedHistory.Items, 1)
	require.Equal(t, foreignScreen.ID, sharedHistory.Items[0].ID)
	require.Equal(t, "tenant-b", sharedHistory.Items[0].OperatorID)
	require.Equal(t, "Tenant B", sharedHistory.Items[0].OperatorName)
	require.False(t, sharedHistory.Items[0].CanDownload)
	require.False(t, sharedHistory.Items[0].CanComplete)
	call(http.MethodGet, "/platform/uploads/"+foreignScreen.ID+"/download-url", nil, http.StatusNotFound, nil)
	call(http.MethodGet, "/own/uploads?kind=screensaver", nil, http.StatusOK, &sharedHistory)
	require.Zero(t, sharedHistory.Total)

	background := softwareUploadInput{ID: uuid.NewString(), Model: "booth", Component: "background", Platform: "windows-x64", Version: "1.0",
		Filename: "background.zip", SizeBytes: int64(data.Len())}
	call(http.MethodPost, "/own/uploads", background, http.StatusOK, &session)
	backgroundURL, err := url.Parse(session.URL)
	require.NoError(t, err)
	require.Equal(t, "/gallery/software-uploads/background/"+background.ID+".zip", backgroundURL.Path)
	request, err := http.NewRequest(http.MethodPut, session.URL, bytes.NewReader(data.Bytes()))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/zip")
	request.Header.Set("If-None-Match", "*")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusOK, response.StatusCode)
	call(http.MethodPost, "/own/uploads/"+background.ID+"/complete", nil, http.StatusOK, nil)
	call(http.MethodGet, "/own/uploads?kind=background", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 1, sharedHistory.Total)
	require.Equal(t, background.ID, sharedHistory.Items[0].ID)
	call(http.MethodGet, "/platform/uploads?kind=app", nil, http.StatusOK, &sharedHistory)
	require.Equal(t, 3, sharedHistory.Total)
}

func TestSoftwareZIPChecksumRejectsBadHeaderAndMismatchedSize(t *testing.T) {
	_, err := checksumSoftwareZIP(strings.NewReader("not a software archive"), 22)
	require.ErrorIs(t, err, errInvalidSoftwareZIP)
	_, err = checksumSoftwareZIP(strings.NewReader("PK\x03\x04short"), 22)
	require.ErrorIs(t, err, errInvalidSoftwareZIP)
}
