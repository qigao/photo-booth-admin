package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type retentionTestStorage struct {
	objects map[string]bool
	deleted []string
}

func (s *retentionTestStorage) Upload(context.Context, string, io.Reader, int64, string) (string, error) {
	return "", errors.New("not implemented")
}
func (s *retentionTestStorage) Delete(_ context.Context, key string) error {
	if !s.objects[key] {
		return errors.New("object missing")
	}
	s.deleted = append(s.deleted, key)
	delete(s.objects, key)
	return nil
}
func (s *retentionTestStorage) GetURL(context.Context, string) (string, error) {
	return "", errors.New("not implemented")
}
func (s *retentionTestStorage) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not implemented")
}
func (s *retentionTestStorage) GeneratePresignedPutURL(context.Context, string, string) (string, error) {
	return "", errors.New("not implemented")
}
func (s *retentionTestStorage) GeneratePresignedGetURL(context.Context, string) (string, error) {
	return "", errors.New("not implemented")
}

func setupPhotoRetentionTest(t *testing.T) (*gin.Engine, *models.PrintOrder, *retentionTestStorage) {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	database.DB = db
	database.ConfigDB = db
	require.NoError(t, db.AutoMigrate(
		&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.PrintOrderItem{}, &models.Image{},
		&models.CustomerAlbumClaim{}, &models.AuditLog{}, &models.PhotoRetentionPolicy{}, &models.PhotoRetentionHold{},
		&models.PhotoCollectionDeletion{}, &models.PhotoDeletion{},
	))
	require.NoError(t, db.Create(&models.Tenant{ID: "operator-retention", Slug: "operator-retention", Name: "Retention Operator", GroupID: "group-retention"}).Error)
	image := &models.Image{ID: "retention-image", UserID: "user-a", TenantID: "operator-retention", URL: "https://example.invalid/photo.jpg", StorageKey: "photos/retention.jpg", Format: "jpg"}
	require.NoError(t, db.Create(image).Error)
	createdAt := time.Now().UTC().Add(-72 * time.Hour)
	order := &models.PrintOrder{ID: "retention-order", TenantID: "operator-retention", DeviceID: "device-retention", Status: "paid", CreatedAt: createdAt}
	require.NoError(t, db.Create(order).Error)
	require.NoError(t, db.Create(&models.PrintOrderItem{ID: "retention-item", PrintOrderID: order.ID, ImageID: image.ID, Quantity: 1}).Error)
	storageMock := &retentionTestStorage{objects: map[string]bool{image.StorageKey: true}}
	previous := photoDeliveryStorage
	photoDeliveryStorage = storageMock
	t.Cleanup(func() { photoDeliveryStorage = previous })
	r := gin.Default()
	withActor := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("user_id", "admin-retention")
			c.Set("user_role", "admin")
			c.Set("tenant_id", "operator-retention")
			handler(c)
		}
	}
	r.GET("/api/v1/operator/photo-delivery/policy", withActor(GetPhotoDeliveryPolicy))
	r.PUT("/api/v1/operator/photo-delivery/policy", withActor(UpdatePhotoDeliveryPolicy))
	r.POST("/api/v1/operator/photo-delivery/:id/hold", withActor(UpdatePhotoDeliveryHold))
	r.POST("/api/v1/operator/photo-delivery/:id/cleanup", withActor(CleanupPhotoDeliveryCollection))
	return r, order, storageMock
}

func TestPhotoRetentionPolicyAndHoldUseRevisionedOperatorContract(t *testing.T) {
	r, _, _ := setupPhotoRetentionTest(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/operator/photo-delivery/policy", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"revision":0`)

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/operator/photo-delivery/policy", bytes.NewBufferString(`{"revision":0,"claim_ttl_seconds":86400,"signed_ttl_seconds":60,"retention_days":1}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"revision":1`)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/operator/photo-delivery/missing-retention-order/hold", bytes.NewBufferString(`{"held":true,"reason":"legal review"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestPhotoRetentionCleanupCreatesTombstonesAndDeletesStorage(t *testing.T) {
	r, order, storageMock := setupPhotoRetentionTest(t)
	require.NoError(t, database.DB.Create(&models.PhotoRetentionPolicy{TenantID: order.TenantID, Revision: 1, ClaimTTLSeconds: 86400, SignedTTLSeconds: 60, RetentionDays: intPointer(1)}).Error)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/operator/photo-delivery/"+order.ID+"/cleanup", bytes.NewBufferString(`{"revision":0,"confirm":"cleanup"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusConflict, w.Code)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/operator/photo-delivery/"+order.ID+"/cleanup", bytes.NewBufferString(`{"revision":1,"confirm":"cleanup"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, []string{"photos/retention.jpg"}, storageMock.deleted)
	var collection models.PhotoCollectionDeletion
	require.NoError(t, database.DB.First(&collection, "order_id = ?", order.ID).Error)
	require.Equal(t, models.PhotoCollectionDeletionDeleted, collection.Status)
	var deletion models.PhotoDeletion
	require.NoError(t, database.DB.First(&deletion, "order_id = ?", order.ID).Error)
	require.Equal(t, models.PhotoDeletionDeleted, deletion.Status)
}

func TestPhotoRetentionStateSeparatesDueHeldPendingAndDeleted(t *testing.T) {
	_, order, _ := setupPhotoRetentionTest(t)
	policy := models.PhotoRetentionPolicy{TenantID: order.TenantID, Revision: 1, RetentionDays: intPointer(1)}
	now := time.Now().UTC()
	state := photoRetentionState(database.DB, *order, policy, now)
	require.Equal(t, "eligible", state.Status)
	require.NoError(t, database.DB.Create(&models.PhotoRetentionHold{TenantID: order.TenantID, OrderID: order.ID, Status: models.PhotoRetentionHoldActive, Reason: "review", ActorID: "admin-retention"}).Error)
	state = photoRetentionState(database.DB, *order, policy, now)
	require.Equal(t, "held", state.Status)
	require.NoError(t, database.DB.Create(&models.PhotoCollectionDeletion{TenantID: order.TenantID, OrderID: order.ID, Status: models.PhotoCollectionDeletionPending, ActorID: "admin-retention", RequestedAt: now}).Error)
	state = photoRetentionState(database.DB, *order, policy, now)
	require.Equal(t, "pending", state.Status)
}

func intPointer(value int) *int { return &value }

var _ storage.Storage = (*retentionTestStorage)(nil)
