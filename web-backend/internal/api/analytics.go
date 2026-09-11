package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Distribution struct {
	Name  string  `json:"name" gorm:"column:name"`
	Value float64 `json:"value" gorm:"column:value"`
}

// GetAnalytics returns aggregate statistics for the dashboard
func GetAnalytics(c *gin.Context) {
	userID, _ := c.Get("user_id")
	tenantID := GetTenantID(c)

	var user models.User
	database.DB.First(&user, "id = ?", userID)

	switch user.Role {
	case "super_admin", "admin", "accountant":
	default:
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}

	var currentTenant models.Tenant
	database.DB.First(&currentTenant, "id = ?", tenantID)

	// Roles & Permissions
	isAdmin := user.Role == "admin" || user.Role == "super_admin" || user.Role == "accountant"
	isGlobalAdmin := user.Role == "super_admin"

	var stats struct {
		TotalImages    int64   `json:"total_images"`
		BillablePhotos int64   `json:"billable_photos"`
		TotalStorage   int64   `json:"total_storage"`
		StorageQuota   int64   `json:"storage_quota"`
		TotalAlbums    int64   `json:"total_albums"`
		TotalTags      int64   `json:"total_tags"`
		TotalUsers     int64   `json:"total_users,omitempty"`
		TotalStations  int64   `json:"total_stations,omitempty"`
		TotalTenants   int64   `json:"total_tenants,omitempty"` // compatibility name; product term is operator
		TotalOperators int64   `json:"total_operators"`
		TotalPrints    int64   `json:"total_prints"`
		TotalSpent     float64 `json:"total_spent"`
		TotalFees      float64 `json:"total_gateway_fees"`
		NetRevenue     float64 `json:"net_revenue"`
		ActiveOrders   int64   `json:"active_orders"`
	}
	var billableSizes []Distribution

	var stations []models.Station

	var operatorDistribution []Distribution

	// Dynamic scoping: Global Admin sees everything, Operator Admin sees operator-wide, User sees only their own
	imgQuery := database.DB.Model(&models.Image{})
	albumQuery := database.DB.Model(&models.Album{})
	tagQuery := database.DB.Model(&models.Tag{})

	// imgQuery etc already handled above

	if !isGlobalAdmin {
		imgQuery = imgQuery.Where("tenant_id = ?", tenantID)
		albumQuery = albumQuery.Where("tenant_id = ?", tenantID)
		tagQuery = tagQuery.Where("tenant_id = ?", tenantID)

		if !isAdmin {
			imgQuery = imgQuery.Where("user_id = ?", userID)
			albumQuery = albumQuery.Where("user_id = ?", userID)
			tagQuery = tagQuery.Where("user_id = ?", userID)
		}
	}

	// 1. Basic Counts
	imgQuery.Count(&stats.TotalImages)
	imgQuery.Select("COALESCE(SUM(size), 0)").Row().Scan(&stats.TotalStorage)
	albumQuery.Count(&stats.TotalAlbums)
	tagQuery.Count(&stats.TotalTags)
	stats.StorageQuota = currentTenant.StorageQuota

	// Print Stats (Financials and Order counts)
	orderQuery := database.DB.Model(&models.PrintOrder{})
	if !isGlobalAdmin {
		orderQuery = orderQuery.Where("tenant_id = ?", tenantID)
		if !isAdmin {
			orderQuery = orderQuery.Where("user_id = ?", userID)
		}
	}
	orderQuery.Select("COALESCE(SUM(total_amount), 0)").Row().Scan(&stats.TotalSpent)
	orderQuery.Where("status NOT IN ('delivered', 'cancelled')").Count(&stats.ActiveOrders)

	// Accurate Physical Print Stats
	jobQuery := database.DB.Model(&models.PrintJob{}).Where("print_jobs.status = ?", "completed")
	if !isGlobalAdmin {
		jobQuery = jobQuery.Where("print_jobs.tenant_id = ?", tenantID)
		if !isAdmin {
			jobQuery = jobQuery.Joins("JOIN print_orders ON print_orders.id = print_jobs.order_id").
				Where("print_orders.user_id = ?", userID)
		}
	}
	jobQuery.Select("COALESCE(SUM(print_jobs.copies), 0)").Row().Scan(&stats.TotalPrints)

	billableQuery := database.DB.Model(&models.PrintOrderItem{}).
		Joins("JOIN print_orders ON print_orders.id = print_order_items.print_order_id").
		Joins("JOIN payments ON payments.order_id = print_orders.id").
		Where("payments.status = ?", "success")
	if !isGlobalAdmin {
		billableQuery = billableQuery.Where("print_orders.tenant_id = ?", tenantID)
	}
	billableQuery.Select("COUNT(DISTINCT print_order_items.image_id)").Row().Scan(&stats.BillablePhotos)
	billableSizeQuery := database.DB.Model(&models.PrintOrderItem{}).
		Select("print_order_items.size as name, COALESCE(SUM(print_order_items.quantity), 0) as value").
		Joins("JOIN print_orders ON print_orders.id = print_order_items.print_order_id").
		Joins("JOIN payments ON payments.order_id = print_orders.id").
		Where("payments.status = ?", "success").
		Group("print_order_items.size").
		Order("value DESC")
	if !isGlobalAdmin {
		billableSizeQuery = billableSizeQuery.Where("print_orders.tenant_id = ?", tenantID)
	}
	billableSizeQuery.Scan(&billableSizes)

	if isAdmin {
		userQuery := tenantUserQuery(database.DB)
		stationQuery := database.DB.Model(&models.Station{})

		if !isGlobalAdmin {
			userQuery = userQuery.Where("tenant_id = ?", tenantID)
			stationQuery = stationQuery.Where("tenant_id = ?", tenantID)
		} else {
			database.DB.Model(&models.Tenant{}).Count(&stats.TotalTenants)
			stats.TotalOperators = stats.TotalTenants

			// Top Operators by Image Count (the SQL table remains tenants for compatibility)
			database.DB.Model(&models.Image{}).
				Select("tenants.name as name, COUNT(images.id) as value").
				Joins("JOIN tenants ON tenants.id = images.tenant_id").
				Group("tenants.name").
				Order("value DESC").
				Limit(5).
				Scan(&operatorDistribution)
		}

		userQuery.Count(&stats.TotalUsers)
		stationQuery.Find(&stations)
		stats.TotalStations = int64(len(stations))

		if !isGlobalAdmin {
			// Top Stores by Image Count within operator
			database.DB.Model(&models.Image{}).
				Select("users.email as name, COUNT(images.id) as value").
				Joins("JOIN users ON users.id = images.user_id").
				Where("images.tenant_id = ?", tenantID).
				Group("users.email").
				Order("value DESC").
				Limit(5).
				Scan(&operatorDistribution)
		}
	}

	// 2. Upload Trends (Last 12 months)
	type MonthlyCount struct {
		Month string `json:"month" gorm:"column:month"`
		Count int64  `json:"count" gorm:"column:count"`
	}
	var monthlyUploads []MonthlyCount

	dateFunc := "strftime('%Y-%m', created_at)"
	if database.DB.Dialector.Name() == "postgres" {
		dateFunc = "to_char(created_at, 'YYYY-MM')"
	}

	imgQuery.Session(&gorm.Session{}).
		Select(fmt.Sprintf("%s as month, COUNT(*) as count", dateFunc)).
		Group("month").
		Order("month ASC").
		Limit(12).
		Scan(&monthlyUploads)

	// 3. Format Distribution
	var formatDistribution = []Distribution{}
	imgQuery.Session(&gorm.Session{}).
		Select("format as name, COUNT(*) as value").
		Group("format").
		Scan(&formatDistribution)

	// 4. Most Used Tags
	var topTags = []Distribution{}
	topTagQuery := database.DB.Model(&models.Tag{}).
		Select("tags.name as name, COUNT(*) as value").
		Joins("JOIN image_tags it ON it.tag_id = tags.id").
		Joins("JOIN images i ON i.id = it.image_id").
		Group("tags.name").
		Order("value DESC").
		Limit(5)

	if !isGlobalAdmin {
		topTagQuery = topTagQuery.Where("i.tenant_id = ?", tenantID)

		if !isAdmin {
			topTagQuery = topTagQuery.Where("i.user_id = ?", userID)
		}
	}

	topTagQuery.Scan(&topTags)

	if monthlyUploads == nil {
		monthlyUploads = []MonthlyCount{}
	}
	if formatDistribution == nil {
		formatDistribution = []Distribution{}
	}
	if topTags == nil {
		topTags = []Distribution{}
	}
	if operatorDistribution == nil {
		operatorDistribution = []Distribution{}
	}
	if billableSizes == nil {
		billableSizes = []Distribution{}
	}

	var securityStats struct {
		FailedLogins24h int64 `json:"failed_logins_24h"`
		BruteForceAlert int64 `json:"brute_force_alerts"`
	}

	var incomeDistribution []Distribution

	if isGlobalAdmin {
		// Failed logins in last 24h
		database.DB.Model(&models.AuditLog{}).
			Where("action = ? AND status = ? AND created_at > ?", "login", "denied", time.Now().Add(-24*time.Hour)).
			Count(&securityStats.FailedLogins24h)

		// Brute force alerts (IPs with > 5 failed logins in 24h)
		database.DB.Model(&models.AuditLog{}).
			Select("ip_address").
			Where("action = ? AND status = ? AND created_at > ?", "login", "denied", time.Now().Add(-24*time.Hour)).
			Group("ip_address").
			Having("COUNT(*) > 5").
			Count(&securityStats.BruteForceAlert)

		// Super User: Compare each operator by income (Financial Truth from Payments)
		database.DB.Model(&models.Payment{}).
			Select("tenants.name as name, SUM(payments.amount) as value").
			Joins("JOIN tenants ON tenants.id = payments.tenant_id").
			Where("payments.status = ?", "success").
			Group("tenants.name").
			Order("value DESC").
			Scan(&incomeDistribution)

		// Calculate Global Fees
		database.DB.Model(&models.Payment{}).
			Where("status = ?", "success").
			Select("COALESCE(SUM(service_fee), 0)").Row().Scan(&stats.TotalFees)
	} else if isAdmin {
		// Operator Admin / Accountant: Compare each node (store) by income
		database.DB.Model(&models.Payment{}).
			Select("users.email as name, SUM(payments.amount) as value").
			Joins("JOIN print_orders ON print_orders.id = payments.order_id").
			Joins("JOIN users ON users.id = print_orders.store_id").
			Where("payments.tenant_id = ? AND payments.status = ?", tenantID, "success").
			Group("users.email").
			Order("value DESC").
			Scan(&incomeDistribution)

		// Calculate Tenant Fees
		database.DB.Model(&models.Payment{}).
			Where("tenant_id = ? AND status = ?", tenantID, "success").
			Select("COALESCE(SUM(service_fee), 0)").Row().Scan(&stats.TotalFees)
	}
	stats.NetRevenue = stats.TotalSpent - stats.TotalFees

	if incomeDistribution == nil {
		incomeDistribution = []Distribution{}
	}

	// 5. Recent Activity (Audit Logs)
	var recentActivity []models.AuditLog
	activityQuery := database.DB.Model(&models.AuditLog{}).Order("created_at DESC").Limit(10)
	if !isGlobalAdmin {
		activityQuery = activityQuery.Where("tenant_id = ?", tenantID)
		if !isAdmin {
			activityQuery = activityQuery.Where("user_id = ?", userID)
		}
	}
	activityQuery.Find(&recentActivity)
	if recentActivity == nil {
		recentActivity = []models.AuditLog{}
	}

	c.JSON(http.StatusOK, gin.H{
		"overview":            stats,
		"billable_sizes":      billableSizes,
		"stations":            stations,
		"trends":              monthlyUploads,
		"formats":             formatDistribution,
		"topTags":             topTags,
		"tenants":             operatorDistribution, // compatibility name
		"operators":           operatorDistribution,
		"security":            securityStats,
		"income_distribution": incomeDistribution,
		"recent_activity":     recentActivity,
	})
}
