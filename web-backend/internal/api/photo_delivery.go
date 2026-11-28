package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var photoDeliveryStorage storage.Storage

func SetPhotoDeliveryStorage(storageSvc storage.Storage) { photoDeliveryStorage = storageSvc }

func photoRetentionTenantID(c *gin.Context) string {
	tenantID := strings.TrimSpace(GetTenantID(c))
	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(c.Query("tenant_id")) != "" {
		tenantID = strings.TrimSpace(c.Query("tenant_id"))
	}
	return tenantID
}

func isMissingPhotoRetentionTable(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "no such table") || strings.Contains(message, "does not exist")
}

func photoDeliveryCollectionBlocked(db *gorm.DB, tenantID, orderID string) (bool, error) {
	var deletion models.PhotoCollectionDeletion
	err := db.Where("tenant_id = ? AND order_id = ?", tenantID, orderID).First(&deletion).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || isMissingPhotoRetentionTable(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return deletion.Status == models.PhotoCollectionDeletionPending || deletion.Status == models.PhotoCollectionDeletionDeleted, nil
}

func recordPhotoRetentionAudit(tx *gorm.DB, c *gin.Context, tenantID, action, resource, metadata string) error {
	return tx.Create(&models.AuditLog{UserID: strings.TrimSpace(c.GetString("user_id")), TenantID: tenantID, Action: action, Resource: resource, Status: "success", IPAddress: c.ClientIP(), UserAgent: c.GetHeader("User-Agent"), Metadata: metadata}).Error
}

func photoDeliveryCollectionState(orderStatus string, claimActive bool) string {
	if strings.EqualFold(strings.TrimSpace(orderStatus), "cancelled") {
		return "unavailable"
	}
	return "available"
}

type photoDeliveryClaim struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

type photoRetentionStateView struct {
	Status          string     `json:"status"`
	DueAt           *time.Time `json:"due_at,omitempty"`
	Held            bool       `json:"held"`
	HoldReason      string     `json:"hold_reason,omitempty"`
	ExclusionReason string     `json:"exclusion_reason,omitempty"`
}

func loadPhotoRetentionPolicy(db *gorm.DB, tenantID string) (models.PhotoRetentionPolicy, error) {
	var policy models.PhotoRetentionPolicy
	err := db.Where("tenant_id = ?", tenantID).First(&policy).Error
	if isMissingPhotoRetentionTable(err) {
		err = gorm.ErrRecordNotFound
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return models.PhotoRetentionPolicy{TenantID: tenantID, Revision: models.PhotoRetentionPolicyRevisionInitial, ClaimTTLSeconds: models.PhotoRetentionDefaultClaimTTLSeconds, SignedTTLSeconds: models.PhotoRetentionDefaultSignedTTLSeconds}, nil
	}
	return policy, err
}

func photoRetentionState(db *gorm.DB, order models.PrintOrder, policy models.PhotoRetentionPolicy, now time.Time) photoRetentionStateView {
	state := photoRetentionStateView{Status: "retained"}
	var deletion models.PhotoCollectionDeletion
	if err := db.Where("tenant_id = ? AND order_id = ?", order.TenantID, order.ID).First(&deletion).Error; err == nil {
		switch deletion.Status {
		case models.PhotoCollectionDeletionDeleted:
			state.Status = "deleted"
			return state
		case models.PhotoCollectionDeletionPending:
			state.Status = "pending"
			return state
		}
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) && !isMissingPhotoRetentionTable(err) {
		return photoRetentionStateView{Status: "retained", ExclusionReason: "retention state unavailable"}
	}
	var hold models.PhotoRetentionHold
	holdErr := db.Where("tenant_id = ? AND order_id = ? AND status = ?", order.TenantID, order.ID, models.PhotoRetentionHoldActive).First(&hold).Error
	if holdErr == nil {
		state.Status, state.Held, state.HoldReason = "held", true, hold.Reason
		return state
	}
	if holdErr != nil && !errors.Is(holdErr, gorm.ErrRecordNotFound) && !isMissingPhotoRetentionTable(holdErr) {
		state.ExclusionReason = "retention hold state unavailable"
		return state
	}
	if policy.RetentionDays == nil {
		return state
	}
	dueAt := order.CreatedAt.Add(time.Duration(*policy.RetentionDays) * 24 * time.Hour)
	state.DueAt = &dueAt
	if dueAt.After(now) {
		return state
	}
	state.Status = "eligible"
	return state
}

func photoDeliverySource(order models.PrintOrder) string {
	if order.Station != nil && strings.EqualFold(strings.TrimSpace(order.Station.Type), "simulation") {
		return "simulation"
	}
	if order.Payment != nil && strings.EqualFold(strings.TrimSpace(order.Payment.Provider), "dummy") {
		return "simulation"
	}
	return "device"
}

func photoDeliveryCollection(db *gorm.DB, order models.PrintOrder, claim *models.CustomerAlbumClaim, now time.Time) (gin.H, error) {
	policy, err := loadPhotoRetentionPolicy(db, order.TenantID)
	if err != nil {
		return nil, err
	}
	retention := photoRetentionState(db, order, policy, now)
	var tombstones []models.PhotoDeletion
	if err := db.Where("tenant_id = ? AND order_id = ? AND status = ?", order.TenantID, order.ID, models.PhotoDeletionDeleted).Find(&tombstones).Error; err != nil && !isMissingPhotoRetentionTable(err) {
		return nil, err
	}
	deletedPhotos := map[int]bool{}
	for _, tombstone := range tombstones {
		deletedPhotos[tombstone.PhotoIndex] = true
	}
	availablePhotos := 0
	for index, item := range order.Items {
		if !deletedPhotos[index] && (strings.TrimSpace(item.Image.StorageKey) != "" || item.Image.ThumbnailStorageKey != "") && retention.Status != "deleted" && retention.Status != "pending" {
			availablePhotos++
		}
	}
	var station gin.H
	if order.Station != nil {
		station = gin.H{"id": order.Station.ID, "name": order.Station.Name, "serial": order.Station.Serial, "location": order.Station.Location}
	}
	var safeClaim *photoDeliveryClaim
	if claim != nil && retention.Status != "deleted" && retention.Status != "pending" {
		safeClaim = &photoDeliveryClaim{ID: claim.ID, ExpiresAt: claim.ExpiresAt, CreatedAt: claim.CreatedAt}
	}
	collectionState := photoDeliveryCollectionState(order.Status, safeClaim != nil)
	if retention.Status == "deleted" || retention.Status == "pending" {
		collectionState = "unavailable"
	}
	return gin.H{
		"order_id": order.ID, "order_status": order.Status, "collection_state": collectionState, "source": photoDeliverySource(order), "device_id": order.DeviceID, "station": station,
		"created_at": order.CreatedAt, "updated_at": order.UpdatedAt, "photo_count": len(order.Items), "available_photos": availablePhotos, "claim": safeClaim,
		"retention_status": retention.Status, "retention_due_at": retention.DueAt, "retention_held": retention.Held, "retention_hold_reason": retention.HoldReason, "retention_exclusion_reason": retention.ExclusionReason,
	}, nil
}

func photoDeliveryOrder(c *gin.Context, id string) (*models.PrintOrder, error) {
	var order models.PrintOrder
	err := operationTenantQuery(c, database.DB.Model(&models.PrintOrder{})).Where("id = ? AND deleted_at IS NULL", strings.TrimSpace(id)).Preload("Station", func(db *gorm.DB) *gorm.DB { return db.Select("id", "name", "serial", "location", "type") }).Preload("Items").Preload("Items.Image").Preload("Payment").First(&order).Error
	return &order, err
}

func ListPhotoDeliveryCollections(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	status := strings.TrimSpace(c.DefaultQuery("status", "all"))
	validStatus := map[string]bool{"all": true, "available": true, "unavailable": true, "eligible": true, "held": true, "pending": true, "retained": true, "deleted": true}
	if !validStatus[status] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Unsupported photo delivery status"})
		return
	}
	query := operationTenantQuery(c, database.DB.Model(&models.PrintOrder{})).Where("deleted_at IS NULL")
	if search := strings.TrimSpace(c.Query("q")); search != "" {
		like := "%" + search + "%"
		query = query.Where("id LIKE ? OR device_id LIKE ?", like, like)
	}
	var orders []models.PrintOrder
	if err := query.Preload("Station", func(db *gorm.DB) *gorm.DB { return db.Select("id", "name", "serial", "location", "type") }).Preload("Items").Preload("Items.Image").Preload("Payment").Order("created_at DESC").Find(&orders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collections"})
		return
	}
	now := time.Now()
	collections := make([]gin.H, 0, len(orders))
	for _, order := range orders {
		if source := strings.TrimSpace(c.Query("source")); source != "" && source != photoDeliverySource(order) {
			continue
		}
		var claim models.CustomerAlbumClaim
		claimErr := database.DB.Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL AND expires_at > ?", order.TenantID, order.ID, now).Order("created_at DESC").First(&claim).Error
		if claimErr != nil && !errors.Is(claimErr, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery access state"})
			return
		}
		var activeClaim *models.CustomerAlbumClaim
		if claimErr == nil {
			activeClaim = &claim
		}
		collection, err := photoDeliveryCollection(database.DB, order, activeClaim, now)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo retention state"})
			return
		}
		if status != "all" && collection["retention_status"] != status && collection["collection_state"] != status {
			continue
		}
		collections = append(collections, collection)
	}
	page, pageSize := pageFromQuery(c), pageSizeFromQuery(c)
	total := len(collections)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	c.JSON(http.StatusOK, gin.H{"collections": collections[start:end], "total": total, "page": page, "page_size": pageSize, "contract_note": "客户访问码、保留策略、挂起保护和清理墓碑均由 Go 后端管理；清理后客户访问立即失效。"})
}

func GetPhotoDeliveryCollection(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	order, err := photoDeliveryOrder(c, c.Param("id"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Photo delivery collection not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collection"})
		return
	}
	var claim models.CustomerAlbumClaim
	claimErr := database.DB.Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL AND expires_at > ?", order.TenantID, order.ID, time.Now()).Order("created_at DESC").First(&claim).Error
	if claimErr != nil && !errors.Is(claimErr, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery access state"})
		return
	}
	var activeClaim *models.CustomerAlbumClaim
	if claimErr == nil {
		activeClaim = &claim
	}
	collection, err := photoDeliveryCollection(database.DB, *order, activeClaim, time.Now())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo retention state"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"collection": collection, "contract_note": "客户访问码、保留策略、挂起保护和清理墓碑均由 Go 后端管理；清理后客户访问立即失效。"})
}

func GetPhotoDeliveryPolicy(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	tenantID := photoRetentionTenantID(c)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Operator context is required"})
		return
	}
	policy, err := loadPhotoRetentionPolicy(database.DB, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo retention policy"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"policy": policy})
}

func UpdatePhotoDeliveryPolicy(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Revision         int  `json:"revision"`
		ClaimTTLSeconds  int  `json:"claim_ttl_seconds"`
		SignedTTLSeconds int  `json:"signed_ttl_seconds"`
		RetentionDays    *int `json:"retention_days"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid photo retention policy"})
		return
	}
	if input.ClaimTTLSeconds < 60 || input.ClaimTTLSeconds > 2592000 || input.SignedTTLSeconds < 15 || input.SignedTTLSeconds > 900 || (input.RetentionDays != nil && (*input.RetentionDays < 1 || *input.RetentionDays > 3650)) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Photo retention policy values are outside allowed bounds"})
		return
	}
	tenantID, actorID := photoRetentionTenantID(c), strings.TrimSpace(c.GetString("user_id"))
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Operator context is required"})
		return
	}
	var saved models.PhotoRetentionPolicy
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		current, err := loadPhotoRetentionPolicy(tx, tenantID)
		if err != nil {
			return err
		}
		if current.Revision != input.Revision {
			return fmt.Errorf("revision conflict: current=%d", current.Revision)
		}
		saved = models.PhotoRetentionPolicy{TenantID: tenantID, Revision: current.Revision + 1, ClaimTTLSeconds: input.ClaimTTLSeconds, SignedTTLSeconds: input.SignedTTLSeconds, RetentionDays: input.RetentionDays, UpdatedBy: actorID}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}}, DoUpdates: clause.AssignmentColumns([]string{"revision", "claim_ttl_seconds", "signed_ttl_seconds", "retention_days", "updated_by", "updated_at"})}).Create(&saved).Error; err != nil {
			return err
		}
		return recordPhotoRetentionAudit(tx, c, tenantID, "photo_retention_policy_update", tenantID, fmt.Sprintf("{\"revision\":%d}", saved.Revision))
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "revision conflict:") {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update photo retention policy"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"policy": saved})
}

func UpdatePhotoDeliveryHold(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Held   bool   `json:"held"`
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid photo retention hold"})
		return
	}
	input.Reason = strings.TrimSpace(input.Reason)
	if input.Held && (len(input.Reason) < 1 || len(input.Reason) > 500) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "A hold reason is required"})
		return
	}
	order, err := photoDeliveryOrder(c, c.Param("id"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Photo delivery collection not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collection"})
		return
	}
	var deletion models.PhotoCollectionDeletion
	if err := database.DB.Where("tenant_id = ? AND order_id = ?", order.TenantID, order.ID).First(&deletion).Error; err == nil && (deletion.Status == models.PhotoCollectionDeletionPending || deletion.Status == models.PhotoCollectionDeletionDeleted) {
		c.JSON(http.StatusConflict, gin.H{"error": "Photo collection cleanup has already begun"})
		return
	}
	status := models.PhotoRetentionHoldReleased
	if input.Held {
		status = models.PhotoRetentionHoldActive
	}
	hold := models.PhotoRetentionHold{TenantID: order.TenantID, OrderID: order.ID, Status: status, Reason: input.Reason, ActorID: strings.TrimSpace(c.GetString("user_id"))}
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "order_id"}}, DoUpdates: clause.AssignmentColumns([]string{"status", "reason", "actor_id", "updated_at"})}).Create(&hold).Error; err != nil {
			return err
		}
		return recordPhotoRetentionAudit(tx, c, order.TenantID, "photo_retention_hold", order.ID, fmt.Sprintf("{\"held\":%t}", input.Held))
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update photo retention hold"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"hold": hold})
}

func CleanupPhotoDeliveryCollection(c *gin.Context) {
	if role := c.GetString("user_role"); role != "admin" && role != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input struct {
		Revision int    `json:"revision"`
		Confirm  string `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.Confirm) != "cleanup" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Type cleanup to confirm photo collection cleanup"})
		return
	}
	order, err := photoDeliveryOrder(c, c.Param("id"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Photo delivery collection not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo delivery collection"})
		return
	}
	policy, err := loadPhotoRetentionPolicy(database.DB, order.TenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch photo retention policy"})
		return
	}
	var deletion models.PhotoCollectionDeletion
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		current, err := loadPhotoRetentionPolicy(tx, order.TenantID)
		if err != nil {
			return err
		}
		if current.Revision != input.Revision {
			return fmt.Errorf("revision conflict: current=%d", current.Revision)
		}
		if err := tx.Where("tenant_id = ? AND order_id = ?", order.TenantID, order.ID).First(&deletion).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if deletion.Status == models.PhotoCollectionDeletionDeleted {
			return nil
		}
		state := photoRetentionState(tx, *order, policy, time.Now())
		if state.ExclusionReason != "" {
			return fmt.Errorf("photo collection is not eligible: %s", state.ExclusionReason)
		}
		if deletion.Status != models.PhotoCollectionDeletionPending && state.Status != "eligible" {
			return fmt.Errorf("photo collection is not eligible: %s", state.Status)
		}
		now, actorID := time.Now(), strings.TrimSpace(c.GetString("user_id"))
		if deletion.ID == "" {
			deletion = models.PhotoCollectionDeletion{TenantID: order.TenantID, OrderID: order.ID, Status: models.PhotoCollectionDeletionPending, ActorID: actorID, RequestedAt: now}
			if err := tx.Create(&deletion).Error; err != nil {
				return err
			}
		} else if deletion.Status != models.PhotoCollectionDeletionPending {
			if err := tx.Model(&deletion).Updates(map[string]any{"status": models.PhotoCollectionDeletionPending, "actor_id": actorID, "updated_at": now}).Error; err != nil {
				return err
			}
		}
		for index, item := range order.Items {
			key := strings.TrimSpace(item.Image.StorageKey)
			if key == "" {
				key = item.Image.ThumbnailStorageKey
			}
			if key == "" {
				continue
			}
			tombstone := models.PhotoDeletion{TenantID: order.TenantID, OrderID: order.ID, PhotoIndex: index, ImageID: item.ImageID, StorageKey: key, Status: models.PhotoDeletionPending, ActorID: actorID, RequestedAt: now}
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "order_id"}, {Name: "photo_index"}}, DoUpdates: clause.AssignmentColumns([]string{"storage_key", "status", "actor_id", "updated_at"})}).Create(&tombstone).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&models.CustomerAlbumClaim{}).Where("tenant_id = ? AND order_id = ? AND consumed_by IS NULL", order.TenantID, order.ID).Updates(map[string]any{"expires_at": now, "updated_at": now}).Error; err != nil {
			return err
		}
		return recordPhotoRetentionAudit(tx, c, order.TenantID, "photo_retention_cleanup_requested", order.ID, fmt.Sprintf("{\"policy_revision\":%d}", input.Revision))
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "revision conflict:") || strings.HasPrefix(err.Error(), "photo collection is not eligible:") {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to queue photo collection cleanup"})
		return
	}
	var tombstones []models.PhotoDeletion
	if err := database.DB.Where("tenant_id = ? AND order_id = ? AND status = ?", order.TenantID, order.ID, models.PhotoDeletionPending).Find(&tombstones).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load photo cleanup queue"})
		return
	}
	failed := 0
	for _, tombstone := range tombstones {
		var image models.Image
		if err := database.DB.Unscoped().First(&image, "id = ?", tombstone.ImageID).Error; err != nil {
			failed++
			continue
		}
		if deleteImageObjects(c.Request.Context(), photoDeliveryStorage, image) != nil {
			failed++
			continue
		}
		now := time.Now()
		if err := database.DB.Model(&models.PhotoDeletion{}).Where("id = ? AND status = ?", tombstone.ID, models.PhotoDeletionPending).Updates(map[string]any{"status": models.PhotoDeletionDeleted, "deleted_at": now, "updated_at": now}).Error; err != nil {
			failed++
		}
	}
	if failed > 0 {
		c.JSON(http.StatusAccepted, gin.H{"status": models.PhotoCollectionDeletionPending, "pending": failed})
		return
	}
	now := time.Now()
	if err := database.DB.Model(&models.PhotoCollectionDeletion{}).Where("tenant_id = ? AND order_id = ? AND status = ?", order.TenantID, order.ID, models.PhotoCollectionDeletionPending).Updates(map[string]any{"status": models.PhotoCollectionDeletionDeleted, "deleted_at": now, "updated_at": now}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to finalize photo collection cleanup"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": models.PhotoCollectionDeletionDeleted})
}
