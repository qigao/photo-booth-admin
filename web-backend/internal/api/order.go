package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

type CreateOrderRequest struct {
	Items []struct {
		ImageID  string `json:"image_id" binding:"required"`
		Quantity int    `json:"quantity" binding:"min=1"`
		Size     string `json:"size" binding:"required"`
	} `json:"items" binding:"required,min=1"`
	ShippingAddress string `json:"shipping_address" binding:"required"`
	StoreID         string `json:"store_id" binding:"required"`
}

type UpdateOrderStatusRequest struct {
	Status string `json:"status" binding:"required,oneof=received processing printed shipped delivered"`
}

func canReadPrintOrders(role string) bool {
	switch role {
	case "super_admin", "admin", "printer_store", "user":
		return true
	default:
		return false
	}
}

func canListPrinterStoreDirectory(role string) bool {
	switch role {
	case "super_admin", "admin", "accountant", "user":
		return true
	default:
		return false
	}
}

func publishPrintOrderStatusUpdate(order *models.PrintOrder, status string) {
	if order == nil {
		return
	}

	payload := map[string]interface{}{
		"type":              "order_status_update",
		"order_id":          order.ID,
		"status":            status,
		"printer_device_id": order.PrinterDeviceID,
	}
	defaultRealtimeHub.sendToUser(order.TenantID, order.UserID, payload)
}

// CreatePrintOrder creates a new print order
func CreatePrintOrder(c *gin.Context) {
	var req CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)
	isSuperAdmin := userRole == "super_admin"

	// Start a transaction
	tx := database.DB.Begin()

	var tenant models.Tenant
	if err := tx.Where("id = ?", tenantID).First(&tenant).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid operator"})
		return
	}

	var store models.User
	storeQuery := tx.Where("id = ? AND role = ?", req.StoreID, "printer_store")
	if !isSuperAdmin {
		storeQuery = storeQuery.Where("tenant_id = ?", tenantID)
	}
	if err := storeQuery.First(&store).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid printer store"})
		return
	}

	// 1. Create Album for this order
	albumName := fmt.Sprintf("Print Order - %s", time.Now().Format("2006-01-02 15:04"))
	album := models.Album{
		Name:     albumName,
		UserID:   &userID,
		TenantID: tenantID,
	}
	if err := tx.Create(&album).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create print album"})
		return
	}

	// 2. Associate images with album
	var imageIDs []string
	for _, item := range req.Items {
		imageIDs = append(imageIDs, item.ImageID)
	}
	imageIDs = uniqueStrings(imageIDs)

	var images []models.Image
	imageQuery := tx.Where("id IN ?", imageIDs)
	if !isSuperAdmin {
		imageQuery = imageQuery.Where("tenant_id = ?", tenantID)
		imageQuery = imageQuery.Where("user_id = ?", userID)
	}
	if err := imageQuery.Find(&images).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch images"})
		return
	}
	if len(images) != len(imageIDs) {
		tx.Rollback()
		c.JSON(http.StatusBadRequest, gin.H{"error": "One or more images are invalid or inaccessible"})
		return
	}

	if err := tx.Model(&album).Association("Images").Append(images); err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to add images to album"})
		return
	}

	imageByID := make(map[string]models.Image, len(images))
	for _, img := range images {
		if img.StorageKey == "" {
			tx.Rollback()
			c.JSON(http.StatusFailedDependency, gin.H{
				"error":    "One or more images are missing storage keys",
				"image_id": img.ID,
			})
			return
		}
		imageByID[img.ID] = img
	}

	totalAmount := float64(0)
	for _, item := range req.Items {
		unitPrice, err := tenantUnitPriceForSize(tenant, item.Size)
		if err != nil {
			tx.Rollback()
			if errors.Is(err, errUnsupportedPrintSize) {
				c.JSON(http.StatusBadRequest, gin.H{
					"error": "Unsupported print size for current tenant pricing",
					"size":  strings.TrimSpace(item.Size),
				})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resolve tenant pricing"})
			return
		}
		discountRate, err := tenantDiscountRateForSizeAndQuantity(tenant, item.Size, item.Quantity)
		if err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resolve tenant discount rules"})
			return
		}
		totalAmount += float64(item.Quantity) * unitPrice * discountRate
	}

	order := models.PrintOrder{
		UserID:          userID,
		TenantID:        tenantID,
		Status:          "created",
		ShippingAddress: req.ShippingAddress,
		AlbumID:         album.ID,
		StoreID:         req.StoreID,
		TotalAmount:     totalAmount,
	}

	var defaultPrinter models.PrinterDevice
	if err := tx.
		Where("tenant_id = ? AND store_id = ? AND is_default = ? AND status <> ?", tenantID, req.StoreID, true, "disabled").
		Order("updated_at DESC").
		First(&defaultPrinter).Error; err == nil {
		order.PrinterDeviceID = &defaultPrinter.ID
		printSettings, settingsErr := loadDevicePrintSetting(tx, defaultPrinter.ID, tenantID)
		if settingsErr != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resolve printer settings"})
			return
		}
		order.PrintMode = printSettings.Mode
		order.PrintCopies = printSettings.Copies
		order.PrintSettingsRevision = printSettings.Revision
	}

	if err := tx.Create(&order).Error; err != nil {
		tx.Rollback()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create order"})
		return
	}

	for _, item := range req.Items {
		orderItem := models.PrintOrderItem{
			PrintOrderID: order.ID,
			ImageID:      item.ImageID,
			Quantity:     item.Quantity,
			Size:         item.Size,
		}
		if err := tx.Create(&orderItem).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create order items"})
			return
		}

		job := models.PrintJob{
			TenantID:         tenantID,
			OrderID:          order.ID,
			PrintOrderItemID: orderItem.ID,
			StoreID:          req.StoreID,
			PrinterDeviceID:  order.PrinterDeviceID,
			ImageID:          item.ImageID,
			Copies:           item.Quantity,
			Size:             item.Size,
			Status:           "queued",
		}
		if err := tx.Create(&job).Error; err != nil {
			tx.Rollback()
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create print jobs"})
			return
		}
	}

	if err := tx.Commit().Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit order"})
		return
	}

	payload := map[string]interface{}{
		"type":              "new_order",
		"order_id":          order.ID,
		"status":            order.Status,
		"store_id":          order.StoreID,
		"printer_device_id": order.PrinterDeviceID,
	}
	defaultRealtimeHub.sendToUser(tenantID, userID, payload)

	LogSecurityEvent(c, userID, "", tenantID, "order_created", "success", "Order ID: "+order.ID)
	fmt.Printf("[CreateOrder] Success. OrderID: %s\n", order.ID)
	c.JSON(http.StatusCreated, order)
}

// ListPrintOrders lists orders based on user role with pagination
func ListPrintOrders(c *gin.Context) {
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)
	if !canReadPrintOrders(userRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to list print orders"})
		return
	}

	var total int64
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	if page > math.MaxInt/pageSize {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Order page is outside supported bounds"})
		return
	}

	var orders []models.PrintOrder
	db := database.DB.Model(&models.PrintOrder{}).Preload("Items").Preload("Items.Image").Preload("User").Preload("Album").Preload("Store").Preload("PrinterDevice").Preload("Payment")

	isSuperAdmin := userRole == "super_admin"
	isAdmin := userRole == "admin" || isSuperAdmin
	isPrinter := userRole == "printer_store"

	// 1. Scoping
	if isSuperAdmin {
		if tID := c.Query("tenant_id"); tID != "" {
			db = db.Where("tenant_id = ?", tID)
		}
	} else if isAdmin {
		db = db.Where("tenant_id = ?", tenantID)
	} else if isPrinter {
		db = db.Where("tenant_id = ? AND store_id = ?", tenantID, userID)
	} else {
		db = db.Where("user_id = ?", userID)
	}
	targetTenant := tenantID
	if isSuperAdmin {
		targetTenant = strings.TrimSpace(c.Query("tenant_id"))
	}

	// 2. Filters
	if status := c.Query("status"); status != "" {
		db = db.Where("status = ?", status)
	}
	if orderID := strings.TrimSpace(c.Query("order_id")); orderID != "" {
		orderID = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(orderID)
		db = db.Where("id LIKE ? ESCAPE '!'", "%"+orderID+"%")
	}
	if startDate := c.Query("start_date"); startDate != "" {
		db = db.Where("created_at >= ?", startDate)
	}
	if endDate := c.Query("end_date"); endDate != "" {
		db = db.Where("created_at <= ?", endDate+" 23:59:59")
	}
	if raw := strings.TrimSpace(c.Query("start_at")); raw != "" {
		startAt, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid start_at"})
			return
		}
		db = db.Where("created_at >= ?", startAt.UTC())
	}
	if raw := strings.TrimSpace(c.Query("end_at")); raw != "" {
		endAt, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid end_at"})
			return
		}
		db = db.Where("created_at < ?", endAt.UTC())
	}
	if locationID := strings.TrimSpace(c.Query("location_id")); locationID != "" {
		stations := database.DB.Model(&models.Station{}).Select("id").Where("location = ?", locationID)
		if targetTenant != "" {
			stations = stations.Where("tenant_id = ?", targetTenant)
		}
		db = db.Where("print_orders.device_id IN (?)", stations)
	}
	currency := strings.ToUpper(strings.TrimSpace(c.Query("currency")))
	source := strings.ToLower(strings.TrimSpace(c.Query("source")))
	if source != "" && source != "channel" && source != "simulation" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid source"})
		return
	}
	if currency != "" && currency != "CNY" && currency != "USD" && currency != "EUR" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid currency"})
		return
	}
	if currency != "" || source != "" {
		payments := database.DB.Model(&models.Payment{}).Select("id")
		if targetTenant != "" {
			payments = payments.Where("tenant_id = ?", targetTenant)
		}
		if currency != "" {
			payments = payments.Where("currency = ?", currency)
		}
		switch source {
		case "simulation":
			payments = payments.Where("LOWER(provider) = ? OR LOWER(COALESCE(payment_environment, '')) <> ?", paymentProviderDummy, paymentEnvironmentProduction)
		case "channel":
			payments = payments.Where("LOWER(provider) <> ? AND LOWER(COALESCE(payment_environment, '')) = ?", paymentProviderDummy, paymentEnvironmentProduction)
		}
		db = db.Where("print_orders.payment_id IN (?)", payments)
	}

	// Count total records
	if err := db.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count orders"})
		return
	}

	// Fetch paginated data
	offset := (page - 1) * pageSize
	if err := db.Order("created_at DESC, id DESC").Limit(pageSize).Offset(offset).Find(&orders).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch orders"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"orders":    orders,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
	})
}

// GetPrintOrder details
func GetPrintOrder(c *gin.Context) {
	orderID := c.Param("id")
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)
	if !canReadPrintOrders(userRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to view this order"})
		return
	}

	var order models.PrintOrder
	orderQuery := database.DB
	if userRole == "super_admin" {
		if selectedTenant := strings.TrimSpace(c.Query("tenant_id")); selectedTenant != "" {
			orderQuery = orderQuery.Where("tenant_id = ?", selectedTenant)
		}
	}
	if err := orderQuery.Preload("User").Preload("Album").Preload("Store").Preload("PrinterDevice").Preload("Payment").First(&order, "id = ?", orderID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}
	switch userRole {
	case "super_admin":
		// Global access.
	case "admin":
		if order.TenantID != tenantID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to view orders from other tenants"})
			return
		}
	case "printer_store":
		if order.TenantID != tenantID || order.StoreID != userID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to view this order"})
			return
		}
	default:
		if order.UserID != userID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to view this order"})
			return
		}
	}

	collectionMeta := gin.H{}
	loadCollection := func(name string, query *gorm.DB, orderBy string, destination interface{}) bool {
		page, pageSize := boundedNamedPageQuery(c, name, 20, 100)
		var total int64
		if err := query.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count " + name})
			return false
		}
		if err := query.Order(orderBy).Offset((page - 1) * pageSize).Limit(pageSize).Find(destination).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch " + name})
			return false
		}
		collectionMeta[name] = gin.H{"total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)}
		return true
	}
	itemsQuery := database.DB.Model(&models.PrintOrderItem{}).Where("print_order_id = ?", order.ID).Preload("Image")
	if !loadCollection("items", itemsQuery, "created_at ASC, id ASC", &order.Items) {
		return
	}
	fulfillmentQuery := database.DB.Model(&models.PrintFulfillment{}).Where("tenant_id = ? AND order_id = ?", order.TenantID, order.ID)
	if !loadCollection("fulfillments", fulfillmentQuery, "created_at DESC, id DESC", &order.PrintFulfillments) {
		return
	}
	if order.PaymentID != "" {
		refundQuery := database.DB.Model(&models.PaymentRefundRequest{}).Where("tenant_id = ? AND payment_id = ?", order.TenantID, order.PaymentID)
		if !loadCollection("refunds", refundQuery, "created_at DESC, id DESC", &order.RefundRequests) {
			return
		}
	} else {
		refundsPage, refundsPageSize := boundedNamedPageQuery(c, "refunds", 20, 100)
		collectionMeta["refunds"] = gin.H{"total": 0, "page": refundsPage, "page_size": refundsPageSize, "pages": 0}
	}
	compensationQuery := database.DB.Model(&models.PrintCompensation{}).Where("tenant_id = ? AND order_id = ?", order.TenantID, order.ID)
	if !loadCollection("compensations", compensationQuery, "created_at DESC, id DESC", &order.PrintCompensations) {
		return
	}
	if reason, err := printRefundSafetyReason(database.DB, order.TenantID, order.ID); err == nil {
		order.RefundSafetyReason = reason
	}
	c.JSON(http.StatusOK, struct {
		models.PrintOrder
		Collections gin.H `json:"collections"`
	}{PrintOrder: order, Collections: collectionMeta})
}

// UpdatePrintOrderStatus updates the status of an order (Printer Store only)
func UpdatePrintOrderStatus(c *gin.Context) {
	orderID := c.Param("id")
	userID := c.GetString("user_id")
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)

	isSuperAdmin := userRole == "super_admin"
	isAdmin := userRole == "admin" || isSuperAdmin
	isPrinter := userRole == "printer_store"

	if !isAdmin && !isPrinter {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only printer stores or admins can update status"})
		return
	}

	var req UpdateOrderStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var order models.PrintOrder
	orderQuery := database.DB
	if isSuperAdmin {
		if selectedTenant := strings.TrimSpace(c.Query("tenant_id")); selectedTenant != "" {
			orderQuery = orderQuery.Where("tenant_id = ?", selectedTenant)
		}
	}
	if err := orderQuery.First(&order, "id = ?", orderID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	if !isSuperAdmin {
		if order.TenantID != tenantID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to update orders from other tenants"})
			return
		}

		if isPrinter && order.StoreID != userID {
			c.JSON(http.StatusForbidden, gin.H{"error": "Printer stores can only update their own assigned orders"})
			return
		}
	}

	// Validate State Transition
	if !isValidTransition(order.Status, req.Status) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid status transition from " + order.Status + " to " + req.Status})
		return
	}

	if err := database.DB.Model(&order).Update("status", req.Status).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update order status"})
		return
	}
	order.Status = req.Status

	publishPrintOrderStatusUpdate(&order, req.Status)

	c.JSON(http.StatusOK, order)
}

func isValidTransition(current, next string) bool {
	// Simple graph
	// created -> paid -> received -> processing -> printed -> shipped -> delivered

	transitions := map[string][]string{
		"created":    {"paid", "received"},
		"paid":       {"received"},
		"received":   {"processing", "created"}, // Maybe send back to created if error?
		"processing": {"printed", "received"},
		"printed":    {"shipped", "processing"},
		"shipped":    {"delivered", "shipped"}, // Idempotent
		"delivered":  {},
	}

	validNexts, ok := transitions[current]
	if !ok {
		return false
	}

	for _, s := range validNexts {
		if s == next {
			return true
		}
	}
	// Allow admin/printer to force any state? No, stick to graph for now.
	// Actually, maybe allow 'cancelled' from anywhere?
	if next == "cancelled" {
		return true
	}

	return false
}

// ListPrinterStores returns all users with the printer_store role across all tenants
func ListPrinterStores(c *gin.Context) {
	userRole := c.GetString("user_role")
	tenantID := GetTenantID(c)
	if !canListPrinterStoreDirectory(userRole) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Not authorized to list printer stores"})
		return
	}

	var stores []models.User
	query := database.DB.Where("role = ?", "printer_store")
	if userRole == "super_admin" {
		if targetTenantID := c.Query("tenant_id"); targetTenantID != "" {
			query = query.Where("tenant_id = ?", targetTenantID)
		}
	} else {
		query = query.Where("tenant_id = ?", tenantID)
	}
	page, pageSize := boundedPageQuery(c, 20, 100)
	var total int64
	if err := query.Model(&models.User{}).Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count stores"})
		return
	}
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&stores).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch stores"})
		return
	}

	// Sanitize - only return necessary info
	type StoreInfo struct {
		ID      string `json:"id"`
		Email   string `json:"email"`
		Name    string `json:"name"`
		Address string `json:"address"`
	}

	res := make([]StoreInfo, len(stores))
	for i, s := range stores {
		name := s.Email
		if s.Email != "" {
			name = s.Email // Placeholder, could use a Name field if added to User
		}
		res[i] = StoreInfo{
			ID:      s.ID,
			Email:   s.Email,
			Name:    name,
			Address: s.Address,
		}
	}

	c.JSON(http.StatusOK, gin.H{"stores": res, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}
