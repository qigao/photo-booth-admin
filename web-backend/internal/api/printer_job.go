package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
)

type printJobStatusInput struct {
	Status    string  `json:"status" binding:"required"`
	LastError *string `json:"last_error"`
}

type printJobDeviceInput struct {
	PrinterDeviceID *string `json:"printer_device_id"`
}

type printJobClaimInput struct {
	PrinterDeviceID string `json:"printer_device_id" binding:"required"`
}

type printJobReleaseInput struct {
	LastError *string `json:"last_error"`
}

type printJobDownloadClaims struct {
	JobID           string `json:"job_id"`
	PrinterDeviceID string `json:"printer_device_id"`
	TenantID        string `json:"tenant_id"`
	StoreID         string `json:"store_id"`
	jwt.RegisteredClaims
}

var printJobDownloadStorage storage.Storage

func SetPrintJobDownloadStorage(storageSvc storage.Storage) {
	printJobDownloadStorage = storageSvc
}

func canManagePrintJobs(role string) bool {
	switch role {
	case "super_admin", "admin", "printer_store":
		return true
	default:
		return false
	}
}

func requirePrintJobManager(c *gin.Context) bool {
	if canManagePrintJobs(c.GetString("user_role")) {
		return true
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
	return false
}

func isValidPrintJobStatus(status string) bool {
	switch strings.TrimSpace(status) {
	case "queued", "claimed", "downloading", "printing", "completed", "failed", "cancelled":
		return true
	default:
		return false
	}
}

func scopedPrintJobs(c *gin.Context) *gorm.DB {
	query := database.DB.Model(&models.PrintJob{}).
		Preload("Tenant").
		Preload("Order").
		Preload("Order.User").
		Preload("Order.Station").
		Preload("PrintOrderItem").
		Preload("Image").
		Preload("Store").
		Preload("PrinterDevice")

	switch c.GetString("user_role") {
	case "super_admin":
		if tenantID := strings.TrimSpace(c.Query("tenant_id")); tenantID != "" {
			query = query.Where("tenant_id = ?", tenantID)
		}
		if storeID := strings.TrimSpace(c.Query("store_id")); storeID != "" {
			query = query.Where("store_id = ?", storeID)
		}
	case "admin":
		query = query.Where("tenant_id = ?", GetTenantID(c))
		if storeID := strings.TrimSpace(c.Query("store_id")); storeID != "" {
			query = query.Where("store_id = ?", storeID)
		}
	default:
		query = query.Where("tenant_id = ? AND store_id = ?", GetTenantID(c), c.GetString("user_id"))
	}

	return query
}

func findScopedPrintJob(c *gin.Context, id string) (*models.PrintJob, error) {
	var job models.PrintJob
	if err := scopedPrintJobs(c).Where("id = ?", id).First(&job).Error; err != nil {
		return nil, err
	}
	return &job, nil
}

func findScopedPrinterDeviceForJob(c *gin.Context, id string) (*models.PrinterDevice, error) {
	var device models.PrinterDevice
	if err := scopedPrinterDevices(c).Where("id = ?", id).First(&device).Error; err != nil {
		return nil, err
	}
	return &device, nil
}

func syncPrinterDeviceStatusForJob(job *models.PrintJob, nextStatus string) error {
	if job == nil || job.PrinterDeviceID == nil || strings.TrimSpace(*job.PrinterDeviceID) == "" {
		return nil
	}

	deviceStatus := "active"
	switch strings.TrimSpace(nextStatus) {
	case "claimed", "downloading":
		deviceStatus = "busy"
	case "printing":
		deviceStatus = "printing"
	case "queued", "completed", "failed", "cancelled":
		deviceStatus = "active"
	}

	return database.DB.Model(&models.PrinterDevice{}).
		Where("id = ? AND tenant_id = ? AND store_id = ?", *job.PrinterDeviceID, job.TenantID, job.StoreID).
		Updates(map[string]interface{}{
			"status":    deviceStatus,
			"last_seen": time.Now(),
		}).Error
}

func shouldAutoAdvancePrintOrderStatus(current, next string) bool {
	if current == next {
		return false
	}
	if current == "shipped" || current == "delivered" || current == "cancelled" {
		return false
	}

	orderRanks := map[string]int{
		"created":    0,
		"paid":       1,
		"received":   2,
		"processing": 3,
		"printed":    4,
	}

	currentRank, currentOK := orderRanks[current]
	nextRank, nextOK := orderRanks[next]
	if !currentOK || !nextOK {
		return false
	}
	return nextRank > currentRank
}

func syncPrintOrderStatusForJob(job *models.PrintJob) error {
	if job == nil || strings.TrimSpace(job.OrderID) == "" {
		return nil
	}

	var order models.PrintOrder
	if err := database.DB.First(&order, "id = ?", job.OrderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	var rows []struct {
		Status string
		Count  int64
	}
	if err := database.DB.Model(&models.PrintJob{}).
		Select("status, COUNT(*) AS count").
		Where("order_id = ?", job.OrderID).
		Group("status").
		Scan(&rows).Error; err != nil {
		return err
	}

	var (
		totalJobs      int64
		completedJobs  int64
		hasJobProgress bool
	)
	for _, row := range rows {
		totalJobs += row.Count
		if strings.TrimSpace(row.Status) == "completed" {
			completedJobs += row.Count
		}
		if strings.TrimSpace(row.Status) != "queued" {
			hasJobProgress = true
		}
	}
	if totalJobs == 0 {
		return nil
	}

	nextStatus := ""
	switch {
	case completedJobs == totalJobs:
		nextStatus = "printed"
	case hasJobProgress:
		nextStatus = "processing"
	default:
		return nil
	}

	if !shouldAutoAdvancePrintOrderStatus(order.Status, nextStatus) {
		return nil
	}
	if err := database.DB.Model(&order).Update("status", nextStatus).Error; err != nil {
		return err
	}
	order.Status = nextStatus
	publishPrintOrderStatusUpdate(&order, nextStatus)
	return nil
}

func claimQueuedPrintJob(c *gin.Context, device *models.PrinterDevice) (*models.PrintJob, error) {
	now := time.Now()
	candidates := []*models.PrintJob{}

	for _, printerDeviceID := range []*string{&device.ID, nil} {
		var candidate models.PrintJob
		query := scopedPrintJobs(c).
			Where("tenant_id = ? AND store_id = ? AND status = ?", device.TenantID, device.StoreID, "queued")
		if printerDeviceID == nil {
			query = query.Where("printer_device_id IS NULL")
		} else {
			query = query.Where("printer_device_id = ?", *printerDeviceID)
		}

		if err := query.Order("created_at ASC").First(&candidate).Error; err == nil {
			candidates = append(candidates, &candidate)
		}
	}

	for _, candidate := range candidates {
		updates := map[string]interface{}{
			"status":             "claimed",
			"printer_device_id":  device.ID,
			"claimed_by_user_id": c.GetString("user_id"),
			"claimed_at":         now,
			"last_error":         nil,
			"started_at":         nil,
			"completed_at":       nil,
		}
		result := database.DB.Model(&models.PrintJob{}).
			Where("id = ? AND status = ?", candidate.ID, "queued").
			Updates(updates)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		return findScopedPrintJob(c, candidate.ID)
	}

	return nil, nil
}

func buildPrintJobDownloadPayload(c *gin.Context, job *models.PrintJob) (gin.H, error) {
	if job == nil || job.PrinterDeviceID == nil || strings.TrimSpace(*job.PrinterDeviceID) == "" {
		return nil, nil
	}
	token, err := signPrintJobDownloadToken(job.ID, *job.PrinterDeviceID, job.TenantID, job.StoreID)
	if err != nil {
		return nil, err
	}

	var sha256 string
	var asset models.StorageAsset
	if err := database.DB.Where(
		"tenant_id = ? AND source_resource_type = ? AND source_resource_id = ?",
		job.TenantID,
		"image",
		job.ImageID,
	).First(&asset).Error; err == nil {
		sha256 = strings.TrimSpace(asset.SHA256)
	}

	return gin.H{
		"mode":       "backend_token",
		"url":        fmt.Sprintf("%s/api/printer/jobs/%s/download?token=%s", requestBaseURL(c), url.PathEscape(job.ID), url.QueryEscape(token)),
		"expires_at": time.Now().Add(storage.PresignedGetTTL()).UTC().Format(time.RFC3339),
		"sha256":     sha256,
	}, nil
}

func signPrintJobDownloadToken(jobID, printerDeviceID, tenantID, storeID string) (string, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return "", errors.New("JWT_SECRET is required")
	}

	claims := printJobDownloadClaims{
		JobID:           strings.TrimSpace(jobID),
		PrinterDeviceID: strings.TrimSpace(printerDeviceID),
		TenantID:        strings.TrimSpace(tenantID),
		StoreID:         strings.TrimSpace(storeID),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(storage.PresignedGetTTL())),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func parsePrintJobDownloadToken(tokenString, expectedJobID string) (*printJobDownloadClaims, error) {
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return nil, errors.New("JWT_SECRET is required")
	}
	token, err := jwt.ParseWithClaims(tokenString, &printJobDownloadClaims{}, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}
	claims, ok := token.Claims.(*printJobDownloadClaims)
	if !ok {
		return nil, errors.New("invalid claims")
	}
	if claims.JobID != strings.TrimSpace(expectedJobID) {
		return nil, errors.New("job mismatch")
	}
	return claims, nil
}

func ListPrintJobs(c *gin.Context) {
	if !requirePrintJobManager(c) {
		return
	}

	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	query := scopedPrintJobs(c)
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		query = query.Where("status = ?", status)
	}
	if orderID := strings.TrimSpace(c.Query("order_id")); orderID != "" {
		query = query.Where("order_id = ?", orderID)
	}
	if printerDeviceID := strings.TrimSpace(c.Query("printer_device_id")); printerDeviceID != "" {
		query = query.Where("printer_device_id = ?", printerDeviceID)
	}
	if startDate := strings.TrimSpace(c.Query("start_date")); startDate != "" {
		query = query.Where("created_at >= ?", startDate)
	}
	if endDate := strings.TrimSpace(c.Query("end_date")); endDate != "" {
		query = query.Where("created_at <= ?", endDate+" 23:59:59")
	}

	var total int64
	query.Count(&total)

	var jobs []models.PrintJob
	offset := (page - 1) * pageSize
	if err := query.Order("created_at desc").Limit(pageSize).Offset(offset).Find(&jobs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch print jobs"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"jobs":      jobs,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

func ClaimPrintJob(c *gin.Context) {
	if !requirePrintJobManager(c) {
		return
	}

	var input printJobClaimInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	device, err := findScopedPrinterDeviceForJob(c, strings.TrimSpace(input.PrinterDeviceID))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Printer device not found"})
		return
	}

	now := time.Now()
	if err := database.DB.Model(device).Updates(map[string]interface{}{
		"last_seen": now,
		"status":    "active",
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device heartbeat"})
		return
	}

	job, err := claimQueuedPrintJob(c, device)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to claim print job"})
		return
	}
	if job == nil {
		c.JSON(http.StatusOK, gin.H{"job": nil})
		return
	}

	if err := database.DB.Model(device).Updates(map[string]interface{}{
		"last_seen": now,
		"status":    "busy",
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device state"})
		return
	}

	if err := syncPrintOrderStatusForJob(job); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sync print order status"})
		return
	}

	download, err := buildPrintJobDownloadPayload(c, job)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sign print job download"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job, "download": download})
}

func DownloadPrintJob(c *gin.Context) {
	jobID := strings.TrimSpace(c.Param("id"))
	token := strings.TrimSpace(c.Query("token"))
	if jobID == "" || token == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Download token is required"})
		return
	}
	if printJobDownloadStorage == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Print job download storage is unavailable"})
		return
	}

	claims, err := parsePrintJobDownloadToken(token, jobID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid download token"})
		return
	}

	var job models.PrintJob
	if err := database.DB.Preload("Image").Where("id = ? AND tenant_id = ? AND store_id = ?", claims.JobID, claims.TenantID, claims.StoreID).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Print job not found"})
		return
	}
	if job.PrinterDeviceID == nil || strings.TrimSpace(*job.PrinterDeviceID) != claims.PrinterDeviceID {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid printer device binding"})
		return
	}
	if job.Status != "claimed" && job.Status != "downloading" && job.Status != "printing" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Print job is not available for download"})
		return
	}

	storageKey := strings.TrimSpace(job.Image.StorageKey)
	if storageKey != "" {
		if presignedURL, err := printJobDownloadStorage.GeneratePresignedGetURL(c.Request.Context(), storageKey); err == nil && strings.TrimSpace(presignedURL) != "" {
			_ = database.DB.Model(&job).Update("status", "downloading").Error
			c.Redirect(http.StatusFound, presignedURL)
			return
		}

		reader, err := printJobDownloadStorage.Get(c.Request.Context(), storageKey)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "Print source object not found"})
			return
		}
		defer reader.Close()

		payload, err := io.ReadAll(reader)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read print source object"})
			return
		}

		filename := sanitizeDownloadFilename(job.ImageID)
		if ext := strings.TrimSpace(strings.TrimPrefix(urlPathExt(storageKey), ".")); ext != "" && !strings.HasSuffix(strings.ToLower(filename), "."+strings.ToLower(ext)) {
			filename += "." + ext
		}
		_ = database.DB.Model(&job).Update("status", "downloading").Error
		c.Header("Cache-Control", "private, no-store")
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		c.Data(http.StatusOK, http.DetectContentType(payload), payload)
		return
	}

	c.JSON(http.StatusFailedDependency, gin.H{"error": "Print job is missing a storage key"})
}

func urlPathExt(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	if parsed, err := url.Parse(trimmed); err == nil {
		return pathExt(parsed.Path)
	}
	return pathExt(trimmed)
}

func pathExt(value string) string {
	lastSlash := strings.LastIndex(value, "/")
	lastDot := strings.LastIndex(value, ".")
	if lastDot == -1 || (lastSlash != -1 && lastDot < lastSlash) {
		return ""
	}
	return value[lastDot:]
}

func UpdatePrintJobStatus(c *gin.Context) {
	if !requirePrintJobManager(c) {
		return
	}

	job, err := findScopedPrintJob(c, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Print job not found"})
		return
	}

	var input printJobStatusInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !isValidPrintJobStatus(input.Status) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid print job status"})
		return
	}

	now := time.Now()
	updates := map[string]interface{}{
		"status":     strings.TrimSpace(input.Status),
		"last_error": input.LastError,
	}

	if input.Status == "claimed" || input.Status == "downloading" || input.Status == "printing" {
		updates["claimed_by_user_id"] = c.GetString("user_id")
		if job.ClaimedAt == nil {
			updates["claimed_at"] = now
		}
	}
	if input.Status == "printing" && job.StartedAt == nil {
		updates["started_at"] = now
	}
	if input.Status == "completed" || input.Status == "failed" || input.Status == "cancelled" {
		updates["completed_at"] = now
	}

	if err := database.DB.Model(job).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update print job"})
		return
	}
	job.Status = strings.TrimSpace(input.Status)
	job.LastError = input.LastError
	if printerDeviceID, ok := updates["printer_device_id"].(*string); ok {
		job.PrinterDeviceID = printerDeviceID
	}
	if err := syncPrinterDeviceStatusForJob(job, job.Status); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device state"})
		return
	}
	if err := syncPrintOrderStatusForJob(job); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sync print order status"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Print job updated"})
}

func ReleasePrintJob(c *gin.Context) {
	if !requirePrintJobManager(c) {
		return
	}

	job, err := findScopedPrintJob(c, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Print job not found"})
		return
	}
	if job.Status != "claimed" && job.Status != "downloading" && job.Status != "printing" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Only claimed or active print jobs can be released"})
		return
	}

	if c.GetString("user_role") == "printer_store" && job.ClaimedByUserID != nil && *job.ClaimedByUserID != c.GetString("user_id") {
		c.JSON(http.StatusForbidden, gin.H{"error": "Print job is claimed by another actor"})
		return
	}

	var input printJobReleaseInput
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&input); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	updates := map[string]interface{}{
		"status":             "queued",
		"last_error":         input.LastError,
		"claimed_by_user_id": nil,
		"claimed_at":         nil,
		"started_at":         nil,
		"completed_at":       nil,
	}
	if err := database.DB.Model(job).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to release print job"})
		return
	}

	job.Status = "queued"
	job.LastError = input.LastError
	job.ClaimedByUserID = nil
	job.ClaimedAt = nil
	job.StartedAt = nil
	job.CompletedAt = nil
	if err := syncPrinterDeviceStatusForJob(job, job.Status); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update printer device state"})
		return
	}
	if err := syncPrintOrderStatusForJob(job); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sync print order status"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Print job released"})
}

func AssignPrintJobPrinterDevice(c *gin.Context) {
	if !requirePrintJobManager(c) {
		return
	}

	job, err := findScopedPrintJob(c, c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Print job not found"})
		return
	}

	var input printJobDeviceInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var nextPrinterID *string
	if input.PrinterDeviceID != nil && strings.TrimSpace(*input.PrinterDeviceID) != "" {
		printerID := strings.TrimSpace(*input.PrinterDeviceID)
		var device models.PrinterDevice
		query := database.DB.Where("id = ? AND tenant_id = ? AND store_id = ?", printerID, job.TenantID, job.StoreID)
		if err := query.First(&device).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Printer device not found for this store"})
			return
		}
		nextPrinterID = &device.ID
	}

	if err := database.DB.Model(job).Update("printer_device_id", nextPrinterID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to reassign print job"})
		return
	}
	job.PrinterDeviceID = nextPrinterID
	c.JSON(http.StatusOK, gin.H{"message": "Print job reassigned"})
}
