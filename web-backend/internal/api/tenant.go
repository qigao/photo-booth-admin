package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/resourcescope"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

var (
	errPublicGalleryAlbumRequired = errors.New("album is required")
	errPublicGalleryAccessDenied  = errors.New("public gallery access denied")
	errOperatorMQTTScopeConflict  = errors.New("MQTT 组 ID 在整个域内唯一，且不能与区域 ID 重名")
)

func validateNewOperatorMQTTScope(tx *gorm.DB, scope resourcescope.Scope) error {
	if scope.GroupID == scope.RegionID {
		return errOperatorMQTTScopeConflict
	}
	// Keep the check and assignment atomic in PostgreSQL, including when
	// either new ID is not yet present in the tenant table.
	if tx.Dialector.Name() == "postgres" {
		if err := tx.Exec("LOCK TABLE tenants IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
			return err
		}
	}
	var count int64
	if err := tx.Unscoped().Model(&models.Tenant{}).
		Where("group_id IN ? OR region_id = ?", []string{scope.GroupID, scope.RegionID}, scope.GroupID).
		Count(&count).Error; err != nil {
		return err
	}
	if count != 0 {
		return errOperatorMQTTScopeConflict
	}
	return nil
}

func canManageTenantSettings(role string) bool {
	switch role {
	case "admin", "super_admin":
		return true
	default:
		return false
	}
}

func requireTenantSettingsManager(c *gin.Context) bool {
	if !canManageTenantSettings(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only operator admins can access operator settings"})
		return false
	}
	return true
}

func requireDistributorManager(c *gin.Context) bool {
	if c.GetString("user_role") != "super_admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only super admins can manage distributors"})
		return false
	}
	return true
}

type publicGalleryContext struct {
	Tenant models.Tenant
	Album  models.Album
	Order  *models.PrintOrder
}

func resolvePublicGalleryContext(slug, albumID, paymentID string) (*publicGalleryContext, error) {
	albumID = strings.TrimSpace(albumID)
	paymentID = strings.TrimSpace(paymentID)
	if albumID == "" {
		return nil, errPublicGalleryAlbumRequired
	}

	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", slug).First(&tenant).Error; err != nil {
		return nil, err
	}

	var album models.Album
	if err := database.DB.Where("id = ? AND tenant_id = ?", albumID, tenant.ID).First(&album).Error; err != nil {
		return nil, err
	}

	ctx := &publicGalleryContext{
		Tenant: tenant,
		Album:  album,
	}

	orderQuery := database.DB.Preload("Store").Where("tenant_id = ? AND album_id = ?", tenant.ID, album.ID)
	if paymentID != "" {
		var order models.PrintOrder
		if err := orderQuery.Where("payment_id = ?", paymentID).First(&order).Error; err == nil {
			var paymentRec models.Payment
			if err := database.DB.Where("id = ? AND order_id = ? AND tenant_id = ?", paymentID, order.ID, tenant.ID).First(&paymentRec).Error; err == nil {
				if paymentRec.Status == "success" {
					ctx.Order = &order
					return ctx, nil
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	if !album.IsPublic {
		return nil, errPublicGalleryAccessDenied
	}

	return ctx, nil
}

// GetPublicTenantInfo returns public branding info for a tenant by slug
func GetPublicTenantInfo(c *gin.Context) {
	slug := c.Param("slug")
	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", slug).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}

	// Only return public fields
	c.JSON(http.StatusOK, gin.H{
		"id":            tenant.ID,
		"slug":          tenant.Slug,
		"name":          tenant.Name,
		"site_title":    tenant.SiteTitle,
		"brand_color":   tenant.BrandColor,
		"logo_url":      tenant.LogoURL,
		"favicon_url":   tenant.FaviconURL,
		"support_email": tenant.SupportEmail,
		"website_url":   tenant.WebsiteURL,
	})
}

// GetTenantSettings returns the current tenant's branding and settings
func GetTenantSettings(c *gin.Context) {
	if !requireTenantSettingsManager(c) {
		return
	}

	tenantID, ok := resolveScopedTenantID(c, c.Query("tenant_id"))
	if !ok {
		return
	}

	var tenant models.Tenant
	if err := database.DB.First(&tenant, "id = ?", tenantID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}
	c.JSON(http.StatusOK, tenant)
}

// UpdateTenantSettings updates the current tenant's branding and settings
func UpdateTenantSettings(c *gin.Context) {
	if !requireTenantSettingsManager(c) {
		return
	}

	tenantID, ok := resolveScopedTenantID(c, c.Query("tenant_id"))
	if !ok {
		return
	}

	var input struct {
		Name         string                     `json:"name"`
		Description  string                     `json:"description"`
		SiteTitle    string                     `json:"site_title"`
		BrandColor   string                     `json:"brand_color"`
		LogoURL      string                     `json:"logo_url"`
		FaviconURL   string                     `json:"favicon_url"`
		SupportEmail string                     `json:"support_email"`
		WebsiteURL   string                     `json:"website_url"`
		PricePlans   map[string]TenantPricePlan `json:"price_plans"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var savedPricePlans map[string]TenantPricePlan
	if input.PricePlans != nil {
		var err error
		savedPricePlans, err = sanitizeTenantPricePlans(input.PricePlans)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if savedPricePlans != nil {
			pricePlansJSON, err := marshalTenantPricePlans(savedPricePlans)
			if err != nil {
				return fmt.Errorf("encode price plans: %w", err)
			}
			if err := tx.Model(&models.Tenant{}).Where("id = ?", tenantID).Update("price_plans", pricePlansJSON).Error; err != nil {
				return err
			}
		}

		updates := struct {
			Name         string `json:"name"`
			Description  string `json:"description"`
			SiteTitle    string `json:"site_title"`
			BrandColor   string `json:"brand_color"`
			LogoURL      string `json:"logo_url"`
			FaviconURL   string `json:"favicon_url"`
			SupportEmail string `json:"support_email"`
			WebsiteURL   string `json:"website_url"`
		}{
			Name:         input.Name,
			Description:  input.Description,
			SiteTitle:    input.SiteTitle,
			BrandColor:   input.BrandColor,
			LogoURL:      input.LogoURL,
			FaviconURL:   input.FaviconURL,
			SupportEmail: input.SupportEmail,
			WebsiteURL:   input.WebsiteURL,
		}
		return tx.Model(&models.Tenant{}).Where("id = ?", tenantID).Updates(updates).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update operator settings"})
		return
	}

	response := gin.H{"message": "Tenant settings updated successfully"}
	if savedPricePlans != nil {
		response["price_plans"] = savedPricePlans
	}
	c.JSON(http.StatusOK, response)
}

// CreateTenant allows super admins to create new distributor organizations
func CreateTenant(c *gin.Context) {
	if !requireDistributorManager(c) {
		return
	}

	var input struct {
		Name               string `json:"name" binding:"required"`
		Slug               string `json:"slug" binding:"required"`
		RegionID           string `json:"region_id" binding:"required"`
		GroupID            string `json:"group_id" binding:"required"`
		Description        string `json:"description"`
		SubscriptionStatus string `json:"subscription_status"`
		OwnerUsername      string `json:"owner_username"`
		OwnerPassword      string `json:"owner_password"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ownerUsername := strings.TrimSpace(input.OwnerUsername)
	ownerPassword := input.OwnerPassword
	if ownerUsername != "" {
		if strings.Contains(ownerUsername, "@") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "owner username must not include a domain"})
			return
		}
		if len(strings.TrimSpace(ownerPassword)) < 8 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "owner password must be at least 8 characters"})
			return
		}
	}
	var ownerPasswordHash *string
	if ownerUsername != "" {
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(ownerPassword), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hash owner password"})
			return
		}
		hashedPasswordString := string(hashedPassword)
		ownerPasswordHash = &hashedPasswordString
	}
	slug, err := normalizeTenantSlug(input.Slug)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	scope, err := resourcescope.New(input.RegionID, input.GroupID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	tenant := models.Tenant{
		Name:               strings.TrimSpace(input.Name),
		Slug:               slug,
		RegionID:           scope.RegionID,
		GroupID:            scope.GroupID,
		Description:        strings.TrimSpace(input.Description),
		SubscriptionStatus: strings.TrimSpace(input.SubscriptionStatus),
	}
	if tenant.SubscriptionStatus == "" {
		tenant.SubscriptionStatus = "active"
	}
	if sizePricing, err := marshalTenantSizePricing(cloneDefaultTenantSizePricing()); err == nil {
		tenant.SizePricing = sizePricing
	}
	if sizeDiscountRules, err := marshalTenantSizeDiscountRules(cloneDefaultTenantSizeDiscountRules()); err == nil {
		tenant.SizeDiscountRules = sizeDiscountRules
	}

	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := validateNewOperatorMQTTScope(tx, scope); err != nil {
			return err
		}
		if err := tx.Create(&tenant).Error; err != nil {
			return err
		}
		if ownerUsername != "" {
			owner := models.User{
				Email: managedLoginEmail(ownerUsername), PasswordHash: ownerPasswordHash, TenantID: tenant.ID,
				Role: "admin", ContactName: ownerUsername,
			}
			if err := tx.Create(&owner).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		if errors.Is(err, errOperatorMQTTScopeConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create tenant"})
		}
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"tenant":   tenant,
		"operator": tenant,
	})
}

// UpdateTenantFeatures allows super admins to toggle features for a tenant
func UpdateTenantFeatures(c *gin.Context) {
	if !requireDistributorManager(c) {
		return
	}

	id := c.Param("id")
	var input struct {
		Features map[string]bool `json:"features" binding:"required"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	featuresJSON, _ := json.Marshal(input.Features)
	if err := database.DB.Model(&models.Tenant{}).Where("id = ?", id).Update("features", datatypes.JSON(featuresJSON)).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update tenant features"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Features updated successfully"})
}

// ListTenants allows super admins to see all distributors
func ListTenants(c *gin.Context) {
	if !requireDistributorManager(c) {
		return
	}

	type TenantWithCount struct {
		models.Tenant
		UserCount    int64 `json:"user_count"`
		StationCount int64 `json:"station_count"`
	}

	page, pageSize := boundedPageQuery(c, 20, 100)
	baseQuery := database.DB.Model(&models.Tenant{})
	var total int64
	if err := baseQuery.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count tenants"})
		return
	}

	var results []TenantWithCount
	err := baseQuery.
		Select("tenants.*, (SELECT COUNT(*) FROM users WHERE users.tenant_id = tenants.id AND users.deleted_at IS NULL AND users.role <> ?) as user_count, (SELECT COUNT(*) FROM stations WHERE stations.tenant_id = tenants.id AND stations.deleted_at IS NULL) as station_count", "super_admin").
		Order("tenants.created_at ASC").Order("tenants.id ASC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&results).Error

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch tenants"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"tenants": results, "operators": results, "total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)})
}

// DeleteTenant soft-deletes an empty tenant. Existing business data must be
// handled explicitly before tenant removal to avoid orphaned operational state.
func DeleteTenant(c *gin.Context) {
	if !requireDistributorManager(c) {
		return
	}

	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant id is required"})
		return
	}

	var tenant models.Tenant
	if err := database.DB.First(&tenant, "id = ?", id).Error; err != nil {
		status := http.StatusInternalServerError
		message := "Failed to load tenant"
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
			message = "Tenant not found"
		}
		c.JSON(status, gin.H{"error": message})
		return
	}

	blockers := map[string]int64{}
	countTenantRows := func(label string, model any) error {
		var count int64
		if err := database.DB.Model(model).Where("tenant_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			blockers[label] = count
		}
		return nil
	}
	for label, model := range map[string]any{
		"users":    &models.User{},
		"stations": &models.Station{},
		"images":   &models.Image{},
		"albums":   &models.Album{},
		"payments": &models.Payment{},
		"orders":   &models.PrintOrder{},
	} {
		if err := countTenantRows(label, model); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check tenant dependencies"})
			return
		}
	}
	if len(blockers) > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"error":    "Tenant has existing business data and cannot be deleted",
			"blockers": blockers,
		})
		return
	}

	if err := database.DB.Delete(&tenant).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete tenant"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Tenant deleted successfully"})
}

// GetPublicGallery returns a list of public images for a tenant
func GetPublicGallery(c *gin.Context) {
	slug := c.Param("slug")
	albumID := c.Query("album")
	paymentID := strings.TrimSpace(c.Query("payment_id"))

	publicCtx, err := resolvePublicGalleryContext(slug, albumID, paymentID)
	if err != nil {
		switch {
		case errors.Is(err, errPublicGalleryAlbumRequired):
			c.JSON(http.StatusBadRequest, gin.H{"error": "album is required"})
		case errors.Is(err, errPublicGalleryAccessDenied):
			c.JSON(http.StatusForbidden, gin.H{"error": "Gallery access denied"})
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "Gallery not found"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resolve gallery"})
		}
		return
	}

	var images []models.Image
	if err := database.DB.
		Where("tenant_id = ?", publicCtx.Tenant.ID).
		Where("id IN (SELECT image_id FROM album_images WHERE album_id = ?)", publicCtx.Album.ID).
		Order("created_at DESC").
		Find(&images).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch images"})
		return
	}
	for i := range images {
		images[i].SyncDisplayURL()
	}

	// If viewing a specific album, check if it's a print order
	var orderStatus string
	var orderInfo gin.H
	if publicCtx.Order != nil {
		orderStatus = publicCtx.Order.Status
		orderInfo = gin.H{
			"id":               publicCtx.Order.ID,
			"status":           publicCtx.Order.Status,
			"shipping_address": publicCtx.Order.ShippingAddress,
		}
		if publicCtx.Order.StoreID != "" {
			orderInfo["store"] = gin.H{
				"id":      publicCtx.Order.Store.ID,
				"name":    publicCtx.Order.Store.Email,
				"email":   publicCtx.Order.Store.Email,
				"address": publicCtx.Order.Store.Address,
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"branding": gin.H{
			"name":          publicCtx.Tenant.Name,
			"site_title":    publicCtx.Tenant.SiteTitle,
			"brand_color":   publicCtx.Tenant.BrandColor,
			"logo_url":      publicCtx.Tenant.LogoURL,
			"support_email": publicCtx.Tenant.SupportEmail,
			"website_url":   publicCtx.Tenant.WebsiteURL,
		},
		"images":       images,
		"order_status": orderStatus,
		"order":        orderInfo,
	})

}

func SubmitPublicDeliveryAddress(c *gin.Context) {
	slug := c.Param("slug")

	var input struct {
		AlbumID         string `json:"album_id" binding:"required"`
		PaymentID       string `json:"payment_id" binding:"required"`
		ShippingAddress string `json:"shipping_address" binding:"required"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var tenant models.Tenant
	if err := database.DB.Where("slug = ?", slug).First(&tenant).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Tenant not found"})
		return
	}

	var order models.PrintOrder
	if err := database.DB.Where("tenant_id = ? AND album_id = ? AND payment_id = ?", tenant.ID, input.AlbumID, input.PaymentID).First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Order not found"})
		return
	}

	var paymentRec models.Payment
	if err := database.DB.Where("id = ? AND order_id = ? AND tenant_id = ?", input.PaymentID, order.ID, tenant.ID).First(&paymentRec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}
	if paymentRec.Status != "success" {
		c.JSON(http.StatusForbidden, gin.H{"error": "Payment is not completed"})
		return
	}

	address := strings.TrimSpace(input.ShippingAddress)
	if address == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "shipping_address is required"})
		return
	}
	if err := database.DB.Model(&order).Update("shipping_address", address).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update delivery address"})
		return
	}
	if order.UserID != "" {
		database.DB.Model(&models.User{}).Where("id = ?", order.UserID).Update("address", address)
	}
	order.ShippingAddress = address

	payload := map[string]interface{}{
		"type":             "delivery_address_update",
		"order_id":         order.ID,
		"payment_id":       order.PaymentID,
		"status":           order.Status,
		"store_id":         order.StoreID,
		"user_id":          order.UserID,
		"shipping_address": address,
		"timestamp":        time.Now().Unix(),
	}
	defaultRealtimeHub.sendToUser(tenant.ID, order.UserID, payload)

	c.JSON(http.StatusOK, gin.H{
		"message":          "Delivery address updated",
		"order_id":         order.ID,
		"store_id":         order.StoreID,
		"shipping_address": address,
	})
}

// UpdateDistributor allows super admins to update a specific tenant's settings
func UpdateDistributor(c *gin.Context) {
	if !requireDistributorManager(c) {
		return
	}

	id := c.Param("id")

	var input struct {
		Name               string `json:"name"`
		Description        string `json:"description"`
		SiteTitle          string `json:"site_title"`
		Slug               string `json:"slug"`
		RegionID           string `json:"region_id"`
		GroupID            string `json:"group_id"`
		BrandColor         string `json:"brand_color"`
		LogoURL            string `json:"logo_url"`
		FaviconURL         string `json:"favicon_url"`
		SupportEmail       string `json:"support_email"`
		WebsiteURL         string `json:"website_url"`
		SubscriptionStatus string `json:"subscription_status"`
	}

	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var existing models.Tenant
	if err := database.DB.Select("id", "region_id", "group_id").First(&existing, "id = ?", id).Error; err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, gorm.ErrRecordNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": "Distributor not found"})
		return
	}

	updates := map[string]any{}
	if strings.TrimSpace(input.Name) != "" {
		updates["name"] = strings.TrimSpace(input.Name)
	}
	if strings.TrimSpace(input.Slug) != "" {
		slug, err := normalizeTenantSlug(input.Slug)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		updates["slug"] = slug
	}
	var newScope *resourcescope.Scope
	if strings.TrimSpace(input.RegionID) != "" || strings.TrimSpace(input.GroupID) != "" {
		scope, err := resourcescope.New(input.RegionID, input.GroupID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if existing.RegionID != "" || existing.GroupID != "" {
			if existing.RegionID != scope.RegionID || existing.GroupID != scope.GroupID {
				c.JSON(http.StatusConflict, gin.H{"error": "Region/group scope is immutable after assignment"})
				return
			}
		} else {
			newScope = &scope
			updates["region_id"] = scope.RegionID
			updates["group_id"] = scope.GroupID
		}
	}
	if strings.TrimSpace(input.Description) != "" {
		updates["description"] = strings.TrimSpace(input.Description)
	}
	if strings.TrimSpace(input.SiteTitle) != "" {
		updates["site_title"] = strings.TrimSpace(input.SiteTitle)
	}
	if strings.TrimSpace(input.BrandColor) != "" {
		updates["brand_color"] = strings.TrimSpace(input.BrandColor)
	}
	if strings.TrimSpace(input.LogoURL) != "" {
		updates["logo_url"] = strings.TrimSpace(input.LogoURL)
	}
	if strings.TrimSpace(input.FaviconURL) != "" {
		updates["favicon_url"] = strings.TrimSpace(input.FaviconURL)
	}
	if strings.TrimSpace(input.SupportEmail) != "" {
		updates["support_email"] = strings.TrimSpace(input.SupportEmail)
	}
	if strings.TrimSpace(input.WebsiteURL) != "" {
		updates["website_url"] = strings.TrimSpace(input.WebsiteURL)
	}
	if strings.TrimSpace(input.SubscriptionStatus) != "" {
		updates["subscription_status"] = strings.TrimSpace(input.SubscriptionStatus)
	}
	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No updates provided"})
		return
	}

	save := func(tx *gorm.DB) error {
		query := tx.Model(&models.Tenant{}).Where("id = ?", id)
		if newScope == nil {
			return query.Updates(updates).Error
		}
		if err := validateNewOperatorMQTTScope(tx, *newScope); err != nil {
			return err
		}
		result := query.Where("COALESCE(region_id, '') = '' AND COALESCE(group_id, '') = ''").Updates(updates)
		if result.Error == nil && result.RowsAffected == 0 {
			return errOperatorMQTTScopeConflict
		}
		return result.Error
	}
	if err := database.DB.Transaction(save); err != nil {
		if errors.Is(err, errOperatorMQTTScopeConflict) {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update distributor details"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Distributor updated successfully"})
}
