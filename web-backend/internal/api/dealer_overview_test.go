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
	"github.com/stretchr/testify/assert"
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
	require.Len(t, body.Trend, 6)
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

func TestDealerOverviewWindowUsesReadableBuckets(t *testing.T) {
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)

	dayStart, dayEnd, dayLabels := dealerOverviewWindow("day", now)
	require.Equal(t, []string{"00:00–04:00", "04:00–08:00", "08:00–12:00", "12:00–16:00", "16:00–20:00", "20:00–24:00"}, dayLabels)
	require.Equal(t, 24*time.Hour, dayEnd.Sub(dayStart))
	dayFilter := dealerOverviewFilter{Period: "day", Start: dayStart, End: dayEnd, Labels: dayLabels}
	require.Equal(t, 0, dealerOverviewBucketIndex(dayStart.Add(3*time.Hour+59*time.Minute), dayFilter))
	require.Equal(t, 1, dealerOverviewBucketIndex(dayStart.Add(4*time.Hour), dayFilter))
	require.Equal(t, 5, dealerOverviewBucketIndex(dayStart.Add(23*time.Hour), dayFilter))

	weekStart, weekEnd, weekLabels := dealerOverviewWindow("week", now)
	require.Equal(t, []string{"09/14", "09/15", "09/16", "09/17", "09/18", "09/19", "09/20"}, weekLabels)
	require.Equal(t, 7, int(weekEnd.Sub(weekStart)/(24*time.Hour)))

	monthCases := []struct {
		name       string
		now        time.Time
		wantLabels []string
	}{
		{name: "28 day February", now: time.Date(2025, 2, 15, 12, 0, 0, 0, time.UTC), wantLabels: []string{"02/01–02/07", "02/08–02/14", "02/15–02/21", "02/22–02/28"}},
		{name: "leap year February", now: time.Date(2024, 2, 15, 12, 0, 0, 0, time.UTC), wantLabels: []string{"02/01–02/07", "02/08–02/14", "02/15–02/21", "02/22–02/28", "02/29–02/29"}},
		{name: "30 day month", now: now, wantLabels: []string{"09/01–09/07", "09/08–09/14", "09/15–09/21", "09/22–09/28", "09/29–09/30"}},
		{name: "31 day month", now: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC), wantLabels: []string{"01/01–01/07", "01/08–01/14", "01/15–01/21", "01/22–01/28", "01/29–01/31"}},
	}
	for _, testCase := range monthCases {
		t.Run(testCase.name, func(t *testing.T) {
			monthStart, monthEnd, monthLabels := dealerOverviewWindow("month", testCase.now)
			require.Equal(t, testCase.wantLabels, monthLabels)
			require.LessOrEqual(t, len(monthLabels), 5)
			require.Equal(t, 0, monthStart.Hour())
			require.Equal(t, dealerOverviewTZ, monthStart.Location())
			monthFilter := dealerOverviewFilter{Period: "month", Start: monthStart, End: monthEnd, Labels: monthLabels}
			require.Equal(t, 0, dealerOverviewBucketIndex(monthStart, monthFilter))
			require.Equal(t, len(monthLabels)-1, dealerOverviewBucketIndex(monthEnd.Add(-time.Nanosecond), monthFilter))
		})
	}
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
		Source          string `json:"source"`
		Currency        string `json:"currency"`
		ComparisonLevel string `json:"comparison_level"`
		Finance         struct {
			GrossMinor int64 `json:"gross_minor"`
		} `json:"finance"`
		Comparisons []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			GrossMinor int64  `json:"gross_minor"`
		} `json:"comparisons"`
		Locations []struct {
			LocationID string `json:"location_id"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "channel", body.Source)
	require.Equal(t, "USD", body.Currency)
	require.Equal(t, int64(925), body.Finance.GrossMinor)
	require.Equal(t, "device", body.ComparisonLevel)
	require.Len(t, body.Comparisons, 1)
	require.Equal(t, "overview-device-b", body.Comparisons[0].ID)
	require.Equal(t, "Booth B", body.Comparisons[0].Name)
	require.Equal(t, int64(925), body.Comparisons[0].GrossMinor)
	require.Len(t, body.Locations, 1)
	require.Equal(t, "shop-b", body.Locations[0].LocationID)
}

func TestGetDealerOverviewSuperAdminDefaultsToAllOperators(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))

	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	confirmedAt := time.Date(2026, 9, 13, 3, 0, 0, 0, time.UTC)
	for _, tenantID := range []string{"overview-all-a", "overview-all-b"} {
		require.NoError(t, db.Create(&models.Tenant{ID: tenantID, Name: tenantID, Slug: tenantID, ActivePaymentEnvironment: "production"}).Error)
		deviceID := tenantID + "-device"
		orderID := tenantID + "-order"
		paymentID := tenantID + "-payment"
		require.NoError(t, db.Create(&models.Station{ID: deviceID, TenantID: tenantID, Name: deviceID, Location: tenantID, Status: "online", LastSeen: &confirmedAt}).Error)
		require.NoError(t, db.Create(&models.PrintOrder{ID: orderID, TenantID: tenantID, DeviceID: deviceID, PaymentID: paymentID, Status: "paid", CreatedAt: confirmedAt}).Error)
		require.NoError(t, db.Create(&models.Payment{ID: paymentID, OrderID: orderID, TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "production", Amount: 5, Currency: "CNY", Status: "success", ConfirmedAt: &confirmedAt, CreatedAt: confirmedAt}).Error)
	}
	require.NoError(t, db.Create(&models.Tenant{ID: "overview-empty", Name: "No devices yet", Slug: "empty"}).Error)

	r := gin.New()
	r.GET("/api/v1/auth/dealer-overview", func(c *gin.Context) {
		c.Set("user_role", "super_admin")
		c.Set("tenant_id", "")
		getDealerOverview(c, now)
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/dealer-overview?period=day&currency=CNY", nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)

	var body struct {
		Source          string `json:"source"`
		ComparisonLevel string `json:"comparison_level"`
		Finance         struct {
			GrossMinor int64 `json:"gross_minor"`
			PaidOrders int   `json:"paid_orders"`
		} `json:"finance"`
		Devices struct {
			Total int `json:"total"`
		} `json:"devices"`
		Comparisons []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			GrossMinor int64  `json:"gross_minor"`
		} `json:"comparisons"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "channel", body.Source)
	require.Equal(t, int64(1000), body.Finance.GrossMinor)
	require.Equal(t, 2, body.Finance.PaidOrders)
	require.Equal(t, 2, body.Devices.Total)
	require.Equal(t, "operator", body.ComparisonLevel)
	require.Len(t, body.Comparisons, 3)
	require.Equal(t, "overview-all-a", body.Comparisons[0].ID)
	require.Equal(t, int64(500), body.Comparisons[0].GrossMinor)
	require.Equal(t, "overview-all-b", body.Comparisons[1].ID)
	require.Equal(t, int64(500), body.Comparisons[1].GrossMinor)
	require.Equal(t, "overview-empty", body.Comparisons[2].ID)
	require.Zero(t, body.Comparisons[2].GrossMinor)
}

func TestGetDealerOverviewDeviceFilterScopesRevenueAndRefunds(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))

	now := time.Date(2026, 9, 13, 12, 0, 0, 0, time.UTC)
	for _, tenantID := range []string{"operator-a", "operator-b"} {
		require.NoError(t, db.Create(&models.Tenant{ID: tenantID, Name: tenantID, Slug: tenantID, ActivePaymentEnvironment: "production"}).Error)
	}
	for _, device := range []struct{ id, operatorID string }{
		{"terminal-one", "operator-a"}, {"terminal-two", "operator-a"}, {"terminal-foreign", "operator-b"},
	} {
		require.NoError(t, db.Create(&models.Station{ID: device.id, Name: device.id, TenantID: device.operatorID}).Error)
		require.NoError(t, db.Create(&models.PrintOrder{ID: device.id + "-order", TenantID: device.operatorID, DeviceID: device.id}).Error)
		require.NoError(t, db.Create(&models.Payment{
			ID: device.id + "-payment", OrderID: device.id + "-order", TenantID: device.operatorID,
			Provider: "wechat", PaymentEnvironment: "production", Amount: 10, Currency: "CNY", Status: "refunded", ConfirmedAt: &now,
		}).Error)
		require.NoError(t, db.Create(&models.PaymentRefundRequest{
			ID: device.id + "-refund", PaymentID: device.id + "-payment", TenantID: device.operatorID,
			Amount: 2, Status: "processed", ProcessedAt: &now,
		}).Error)
	}
	r := gin.New()
	r.GET("/overview", func(c *gin.Context) {
		c.Set("user_role", c.GetHeader("Test-Role"))
		c.Set("tenant_id", "operator-a")
		getDealerOverview(c, now)
	})
	request := func(query, role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/overview?"+query, nil)
		req.Header.Set("Test-Role", role)
		response := httptest.NewRecorder()
		r.ServeHTTP(response, req)
		return response
	}
	valid := request("operator_id=operator-a&device_id=terminal-one", "super_admin")
	require.Equal(t, http.StatusOK, valid.Code, valid.Body.String())
	var response dealerOverviewResponse
	require.NoError(t, json.Unmarshal(valid.Body.Bytes(), &response))
	assert.Equal(t, int64(1000), response.Finance.GrossMinor)
	assert.Equal(t, int64(200), response.Finance.RefundMinor)
	assert.Equal(t, 1, response.Finance.PaidOrders)
	assert.Equal(t, 1, response.Devices.Total)
	require.Len(t, response.Comparisons, 1)
	assert.Equal(t, "terminal-one", response.Comparisons[0].ID)
	assert.Equal(t, http.StatusNotFound, request("operator_id=operator-a&device_id=terminal-foreign", "super_admin").Code)
	assert.Equal(t, http.StatusBadRequest, request("device_id=terminal-one", "super_admin").Code)
	assert.Equal(t, http.StatusNotFound, request("operator_id=operator-b&device_id=terminal-foreign", "admin").Code)
}

func TestGetDealerOverviewSeparatesServiceabilityFromUnknownDeviceState(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}))
	tenantID := "overview-serviceability"
	now := time.Date(2026, 9, 14, 12, 0, 0, 0, time.UTC)
	fresh := now.Add(-5 * time.Second)
	stale := now.Add(-time.Minute)
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, ActivePaymentEnvironment: "sandbox"}).Error)
	stations := []models.Station{
		{ID: "serviceable-active", TenantID: tenantID, Location: "shop-a", Status: "active", LastSeen: &fresh},
		{ID: "serviceable-busy", TenantID: tenantID, Location: "shop-a", Status: "busy", LastSeen: &fresh},
		{ID: "serviceable-offline", TenantID: tenantID, Location: "shop-a", Status: "offline", LastSeen: &fresh},
		{ID: "serviceable-fault", TenantID: tenantID, Location: "shop-a", Status: "fault", LastSeen: &fresh},
		{ID: "serviceable-unknown", TenantID: tenantID, Location: "shop-a", Status: "unreported", LastSeen: &fresh},
		{ID: "serviceable-stale", TenantID: tenantID, Location: "shop-a", Status: "active", LastSeen: &stale},
	}
	for _, station := range stations {
		require.NoError(t, db.Create(&station).Error)
	}
	require.NoError(t, db.Create(&models.PrintOrder{ID: "serviceability-order", TenantID: tenantID, DeviceID: "serviceable-active", CreatedAt: now, UpdatedAt: now}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "serviceability-payment", OrderID: "serviceability-order", TenantID: tenantID, Provider: "wechat", PaymentEnvironment: "sandbox", Currency: "CNY", Amount: 1, Status: "success", ConfirmedAt: &now, CreatedAt: now, UpdatedAt: now}).Error)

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
		Devices struct {
			Online          int      `json:"online"`
			Offline         int      `json:"offline"`
			Blocked         int      `json:"blocked"`
			Unknown         int      `json:"unknown"`
			Total           int      `json:"total"`
			Serviceable     int      `json:"serviceable"`
			Known           int      `json:"known"`
			ServiceableRate *float64 `json:"serviceable_rate"`
		} `json:"devices"`
		Locations []struct {
			Serviceable     int      `json:"serviceable"`
			Known           int      `json:"known"`
			ServiceableRate *float64 `json:"serviceable_rate"`
		} `json:"locations"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, 2, body.Devices.Online)
	assert.Equal(t, 1, body.Devices.Offline)
	assert.Equal(t, 1, body.Devices.Blocked)
	assert.Equal(t, 2, body.Devices.Unknown)
	assert.Equal(t, 6, body.Devices.Total)
	assert.Equal(t, 2, body.Devices.Serviceable)
	assert.Equal(t, 4, body.Devices.Known)
	require.NotNil(t, body.Devices.ServiceableRate)
	assert.InDelta(t, 0.5, *body.Devices.ServiceableRate, 0.0001)
	require.Len(t, body.Locations, 1)
	assert.Equal(t, 2, body.Locations[0].Serviceable)
	assert.Equal(t, 4, body.Locations[0].Known)
}
