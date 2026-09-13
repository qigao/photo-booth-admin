package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetDealerOverviewUsesBackendSourceAndScopesPeriod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))

	tenantID := "overview-tenant"
	adminID := "overview-admin"
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	lastSeen := now.Add(-5 * time.Second)
	offlineSeen := now.Add(-5 * time.Second)
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, Name: "Overview Dealer", ActivePaymentEnvironment: "sandbox"}).Error)
	require.NoError(t, db.Create(&models.User{ID: adminID, TenantID: tenantID, Role: "admin"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "overview-device-a", TenantID: tenantID, Name: "Booth A", Location: "shop-a", Status: "online", LastSeen: &lastSeen}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "overview-device-b", TenantID: tenantID, Name: "Booth B", Location: "shop-b", Status: "offline", LastSeen: &offlineSeen}).Error)

	firstPaymentAt := time.Date(2026, 9, 12, 17, 0, 0, 0, time.UTC) // 01:00 Asia/Shanghai on the selected day.
	secondPaymentAt := time.Date(2026, 9, 13, 3, 0, 0, 0, time.UTC)
	foreignPaymentAt := time.Date(2026, 9, 13, 4, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "overview-order-a", TenantID: tenantID, DeviceID: "overview-device-a", PaymentID: "overview-payment-a", Status: "paid", CreatedAt: firstPaymentAt, UpdatedAt: firstPaymentAt}).Error)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "overview-order-b", TenantID: tenantID, DeviceID: "overview-device-a", PaymentID: "overview-payment-b", Status: "paid", CreatedAt: secondPaymentAt, UpdatedAt: secondPaymentAt}).Error)
	// A processed refund changes the payment row to refunded; the original
	// confirmed receipt must still remain in gross income for the period.
	require.NoError(t, db.Create(&models.Payment{ID: "overview-payment-a", OrderID: "overview-order-a", TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "sandbox", Amount: 12.5, Currency: "CNY", Status: "refunded", CreatedAt: firstPaymentAt, UpdatedAt: firstPaymentAt}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "overview-payment-b", OrderID: "overview-order-b", TenantID: tenantID, Provider: "alipay", PaymentEnvironment: "sandbox", Amount: 7.5, Currency: "CNY", Status: "success", CreatedAt: secondPaymentAt, UpdatedAt: secondPaymentAt}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "overview-payment-foreign-source", OrderID: "overview-order-a", TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "production", Amount: 99, Currency: "CNY", Status: "success", CreatedAt: foreignPaymentAt, UpdatedAt: foreignPaymentAt}).Error)
	refundAt := time.Date(2026, 9, 13, 4, 30, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.PaymentRefundRequest{ID: "overview-refund-a", PaymentID: "overview-payment-a", TenantID: tenantID, Provider: "wechat", RequestedBy: adminID, Amount: 2, Status: "processed", ProcessedAt: &refundAt, CreatedAt: refundAt, UpdatedAt: refundAt}).Error)

	r := gin.New()
	r.GET("/api/v1/auth/dealer-overview", func(c *gin.Context) {
		c.Set("user_id", adminID)
		c.Set("user_role", "admin")
		c.Set("tenant_id", tenantID)
		getDealerOverview(c, now)
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/dealer-overview?period=day&currency=CNY", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)

	var body struct {
		Source  string `json:"source"`
		Period  string `json:"period"`
		Finance struct {
			GrossMinor        int64  `json:"gross_minor"`
			RefundMinor       int64  `json:"refund_minor"`
			NetMinor          int64  `json:"net_minor"`
			PaidOrders        int    `json:"paid_orders"`
			RefundedOrders    int    `json:"refunded_orders"`
			AverageOrderMinor *int64 `json:"average_order_minor"`
		} `json:"finance"`
		Devices struct {
			Online  int `json:"online"`
			Offline int `json:"offline"`
			Unknown int `json:"unknown"`
			Total   int `json:"total"`
		} `json:"devices"`
		Trend []struct {
			GrossMinor int64 `json:"gross_minor"`
		} `json:"trend"`
		Locations []struct {
			LocationID string `json:"location_id"`
			GrossMinor int64  `json:"gross_minor"`
			PaidOrders int    `json:"paid_orders"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "simulation", body.Source, "the backend selects the tenant's sandbox source")
	require.Equal(t, "day", body.Period)
	require.Equal(t, int64(2000), body.Finance.GrossMinor)
	require.Equal(t, int64(200), body.Finance.RefundMinor)
	require.Equal(t, int64(1800), body.Finance.NetMinor)
	require.Equal(t, 2, body.Finance.PaidOrders)
	require.Equal(t, 1, body.Finance.RefundedOrders)
	require.NotNil(t, body.Finance.AverageOrderMinor)
	require.Equal(t, int64(1000), *body.Finance.AverageOrderMinor)
	require.Equal(t, 1, body.Devices.Online)
	require.Equal(t, 1, body.Devices.Offline)
	require.Equal(t, 0, body.Devices.Unknown)
	require.Equal(t, 2, body.Devices.Total)
	require.Len(t, body.Trend, 24)
	var trendGross int64
	for _, point := range body.Trend {
		trendGross += point.GrossMinor
	}
	require.Equal(t, int64(2000), trendGross)
	require.Len(t, body.Locations, 2, "zero-income locations remain visible when the dealer has other revenue")
	require.Equal(t, "shop-a", body.Locations[0].LocationID)
	require.Equal(t, int64(2000), body.Locations[0].GrossMinor)
	require.Equal(t, 2, body.Locations[0].PaidOrders)
	require.Equal(t, "shop-b", body.Locations[1].LocationID)
	require.Equal(t, int64(0), body.Locations[1].GrossMinor)
	require.Equal(t, 0, body.Locations[1].PaidOrders)

	filteredRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/dealer-overview?period=day&currency=CNY&location_id=shop-b", nil)
	filteredResponse := httptest.NewRecorder()
	r.ServeHTTP(filteredResponse, filteredRequest)
	require.Equal(t, http.StatusOK, filteredResponse.Code)
	var filteredBody struct {
		Locations []struct {
			LocationID string `json:"location_id"`
			GrossMinor int64  `json:"gross_minor"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(filteredResponse.Body.Bytes(), &filteredBody))
	require.Len(t, filteredBody.Locations, 1)
	require.Equal(t, "shop-b", filteredBody.Locations[0].LocationID)
	require.Equal(t, int64(0), filteredBody.Locations[0].GrossMinor)
}

func TestGetDealerOverviewRejectsInvalidPeriod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "overview-invalid", ActivePaymentEnvironment: "sandbox"}).Error)
	r := gin.New()
	r.GET("/overview", func(c *gin.Context) {
		c.Set("tenant_id", "overview-invalid")
		c.Set("user_role", "admin")
		getDealerOverview(c, time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC))
	})
	request := httptest.NewRequest(http.MethodGet, "/overview?period=quarter", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
}

func TestGetDealerOverviewKeepsLocationComparisonEmptyWithoutEvidence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "overview-empty", ActivePaymentEnvironment: "sandbox"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "overview-empty-device", TenantID: "overview-empty", Location: "shop-empty", Status: "active"}).Error)

	r := gin.New()
	r.GET("/overview", func(c *gin.Context) {
		c.Set("tenant_id", "overview-empty")
		c.Set("user_role", "admin")
		getDealerOverview(c, time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC))
	})
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/overview?period=day&currency=CNY", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Locations []struct {
			LocationID string `json:"location_id"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Empty(t, body.Locations, "the UI should retain its no-evidence empty state")
}

func TestGetDealerOverviewCountsRefundsByProcessedTimeAcrossPaymentPeriods(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))
	tenantID := "overview-cross-period"
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	paymentAt := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	refundAt := time.Date(2026, 9, 13, 1, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, ActivePaymentEnvironment: "sandbox"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "overview-cross-period-device", TenantID: tenantID, Location: "shop-cross", Status: "online"}).Error)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "overview-cross-period-order", TenantID: tenantID, DeviceID: "overview-cross-period-device", CreatedAt: paymentAt, UpdatedAt: paymentAt}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "overview-cross-period-payment", OrderID: "overview-cross-period-order", TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "sandbox", Amount: 10, Currency: "CNY", Status: "refunded", CreatedAt: paymentAt, UpdatedAt: refundAt}).Error)
	require.NoError(t, db.Create(&models.PaymentRefundRequest{ID: "overview-cross-period-refund", PaymentID: "overview-cross-period-payment", TenantID: tenantID, Provider: "wechat", Amount: 3, Status: "processed", ProcessedAt: &refundAt, CreatedAt: refundAt, UpdatedAt: refundAt}).Error)

	r := gin.New()
	r.GET("/overview", func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_role", "admin")
		getDealerOverview(c, now)
	})
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/overview?period=day&currency=CNY", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Finance struct {
			GrossMinor     int64 `json:"gross_minor"`
			RefundMinor    int64 `json:"refund_minor"`
			NetMinor       int64 `json:"net_minor"`
			PaidOrders     int   `json:"paid_orders"`
			RefundedOrders int   `json:"refunded_orders"`
		} `json:"finance"`
		Locations []struct {
			LocationID  string `json:"location_id"`
			RefundMinor int64  `json:"refund_minor"`
		} `json:"locations"`
		Trend []struct {
			GrossMinor  int64 `json:"gross_minor"`
			RefundMinor int64 `json:"refund_minor"`
		} `json:"trend"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, int64(0), body.Finance.GrossMinor)
	require.Equal(t, int64(300), body.Finance.RefundMinor)
	require.Equal(t, int64(-300), body.Finance.NetMinor)
	require.Equal(t, 0, body.Finance.PaidOrders)
	require.Equal(t, 1, body.Finance.RefundedOrders)
	require.Len(t, body.Locations, 1)
	require.Equal(t, "shop-cross", body.Locations[0].LocationID)
	require.Equal(t, int64(300), body.Locations[0].RefundMinor)
	var trendGross, trendRefund int64
	for _, point := range body.Trend {
		trendGross += point.GrossMinor
		trendRefund += point.RefundMinor
	}
	require.Equal(t, int64(0), trendGross)
	require.Equal(t, int64(300), trendRefund)
}

func TestGetDealerOverviewUsesConfirmedPaymentTimeForGross(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))
	require.True(t, db.Migrator().HasColumn(&models.Payment{}, "confirmed_at"))
	tenantID := "overview-confirmed-time"
	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	createdAt := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	confirmedAt := time.Date(2026, 9, 13, 1, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, ActivePaymentEnvironment: "sandbox"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "overview-confirmed-device", TenantID: tenantID, Location: "shop-confirmed", Status: "online"}).Error)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "overview-confirmed-order", TenantID: tenantID, DeviceID: "overview-confirmed-device", CreatedAt: createdAt, UpdatedAt: confirmedAt}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "overview-confirmed-payment", OrderID: "overview-confirmed-order", TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "sandbox", Amount: 4.25, Currency: "CNY", Status: "success", ConfirmedAt: &confirmedAt, CreatedAt: createdAt, UpdatedAt: confirmedAt}).Error)

	r := gin.New()
	r.GET("/overview", func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_role", "admin")
		getDealerOverview(c, now)
	})
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/overview?period=day&currency=CNY", nil))
	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Finance struct {
			GrossMinor int64 `json:"gross_minor"`
		} `json:"finance"`
		Trend []struct {
			GrossMinor int64 `json:"gross_minor"`
		} `json:"trend"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, int64(425), body.Finance.GrossMinor)
	var trendGross int64
	for _, point := range body.Trend {
		trendGross += point.GrossMinor
	}
	require.Equal(t, int64(425), trendGross)
}

func TestGetDealerOverviewSuperAdminCanSelectDealerWithoutCrossTenantData(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))

	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.Tenant{ID: "overview-tenant-a", Name: "Dealer A", Slug: "dealer-a", ActivePaymentEnvironment: "sandbox"}).Error)
	require.NoError(t, db.Create(&models.Tenant{ID: "overview-tenant-b", Name: "Dealer B", Slug: "dealer-b", ActivePaymentEnvironment: "production"}).Error)
	lastSeen := now.Add(-5 * time.Second)
	require.NoError(t, db.Create(&models.Station{ID: "overview-device-b", TenantID: "overview-tenant-b", Name: "Booth B", Location: "shop-b", Status: "online", LastSeen: &lastSeen}).Error)
	paymentAt := time.Date(2026, 9, 13, 3, 0, 0, 0, time.UTC)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "overview-order-b", TenantID: "overview-tenant-b", DeviceID: "overview-device-b", PaymentID: "overview-payment-b", Status: "paid", CreatedAt: paymentAt, UpdatedAt: paymentAt}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "overview-payment-b", OrderID: "overview-order-b", TenantID: "overview-tenant-b", Provider: "paypal", PaymentEnvironment: "production", Amount: 9.25, Currency: "USD", Status: "success", CreatedAt: paymentAt, UpdatedAt: paymentAt}).Error)

	r := gin.New()
	r.GET("/api/v1/auth/dealer-overview", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "overview-tenant-a")
		getDealerOverview(c, now)
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/dealer-overview?operator_id=overview-tenant-b&period=day&currency=USD", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)

	var body struct {
		Source   string `json:"source"`
		Currency string `json:"currency"`
		Finance  struct {
			GrossMinor int64 `json:"gross_minor"`
		} `json:"finance"`
		Locations []struct {
			LocationID string `json:"location_id"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "channel", body.Source)
	require.Equal(t, "USD", body.Currency)
	require.Equal(t, int64(925), body.Finance.GrossMinor)
	require.Len(t, body.Locations, 1)
	require.Equal(t, "shop-b", body.Locations[0].LocationID)
}
