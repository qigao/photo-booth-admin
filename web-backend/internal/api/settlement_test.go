package api

import (
	"encoding/json"
	"math"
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

func withSettlementContext(tenantID, userID, role string, handler gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set("tenant_id", tenantID)
		c.Set("user_id", userID)
		c.Set("user_role", role)
		handler(c)
	}
}

func TestSettlementCalculationUsesMinorUnitsAndHalfUpShares(t *testing.T) {
	rule := settlementRule{FeeBps: 250, FixedFeeMinor: 3, PlatformBps: 1000}
	payment := settlementEntry{Kind: "payment", AmountMinor: 1001, Currency: "CNY", Rule: rule}
	calculated, err := calculateSettlementEntry(payment)
	require.NoError(t, err)
	assert.Equal(t, int64(28), calculated.FeeMinor)      // 25.025 rounds to 25 + fixed 3
	assert.Equal(t, int64(97), calculated.PlatformMinor) // 1001 - 28, 10% => 97
	assert.Equal(t, int64(876), calculated.DueMinor)

	refund := settlementEntry{Kind: "refund", AmountMinor: -501, Currency: "CNY", Rule: rule, CumulativeRefundBeforeMinor: 0}
	refund, err = calculateSettlementEntry(refund)
	require.NoError(t, err)
	assert.Equal(t, int64(-50), refund.PlatformMinor)
	assert.Equal(t, int64(-451), refund.DueMinor)
}

func TestSettlementCalculationRejectsInt64Overflow(t *testing.T) {
	_, err := calculateSettlementEntry(settlementEntry{Kind: "payment", AmountMinor: 100, Rule: settlementRule{FeeBps: 10000, FixedFeeMinor: math.MaxInt64}})
	require.Error(t, err)

	_, err = totalsJSON([]settlementEntry{{Kind: "payment", AmountMinor: math.MaxInt64}, {Kind: "payment", AmountMinor: 1}}, settlementStatusDraft)
	require.Error(t, err)
}

func TestListSettlementsFiltersOverviewTimeWindow(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.SettlementBill{}, &models.SettlementBillEntry{}, &models.SettlementReconciliationCase{}))
	tenantID := "settlement-window-tenant"
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, Name: "Window Dealer", Slug: "window-dealer"}).Error)
	windowStart := time.Date(2026, 9, 12, 16, 0, 0, 0, time.UTC)
	windowEnd := windowStart.Add(24 * time.Hour)
	create := func(id string, from, to time.Time) {
		require.NoError(t, db.Create(&models.SettlementBill{ID: id, TenantID: tenantID, LocationID: "shop-a", Currency: "CNY", Source: "simulation", FromAt: from, ToAt: to, RequestKey: id, Status: "draft", CreatorID: "accountant"}).Error)
	}
	create("bill-window", windowStart.Add(time.Hour), windowStart.Add(2*time.Hour))
	create("bill-before", windowStart.Add(-4*time.Hour), windowStart.Add(-2*time.Hour))
	require.NoError(t, db.Create(&models.SettlementBill{ID: "bill-other-location", TenantID: tenantID, LocationID: "shop-b", Currency: "CNY", Source: "simulation", FromAt: windowStart.Add(time.Hour), ToAt: windowStart.Add(2 * time.Hour), RequestKey: "bill-other-location", Status: "draft", CreatorID: "accountant"}).Error)
	require.NoError(t, db.Create(&models.SettlementBill{ID: "bill-other-source", TenantID: tenantID, LocationID: "shop-a", Currency: "CNY", Source: "channel", FromAt: windowStart.Add(time.Hour), ToAt: windowStart.Add(2 * time.Hour), RequestKey: "bill-other-source", Status: "draft", CreatorID: "accountant"}).Error)
	require.NoError(t, db.Create(&models.SettlementBill{ID: "bill-other-currency", TenantID: tenantID, LocationID: "shop-a", Currency: "USD", Source: "simulation", FromAt: windowStart.Add(time.Hour), ToAt: windowStart.Add(2 * time.Hour), RequestKey: "bill-other-currency", Status: "draft", CreatorID: "accountant"}).Error)
	require.NoError(t, db.Create(&models.SettlementReconciliationCase{ID: "case-window", TenantID: tenantID, LocationID: "shop-a", Source: "simulation", Currency: "CNY", Type: "amount_difference", Description: "inside report window", Status: "open", OpenedBy: "accountant", CreatedAt: windowStart.Add(3 * time.Hour)}).Error)
	require.NoError(t, db.Create(&models.SettlementReconciliationCase{ID: "case-before", TenantID: tenantID, LocationID: "shop-a", Source: "simulation", Currency: "CNY", Type: "amount_difference", Description: "outside report window", Status: "open", OpenedBy: "accountant", CreatedAt: windowStart.Add(-3 * time.Hour)}).Error)
	require.NoError(t, db.Create(&models.SettlementReconciliationCase{ID: "case-other-location", TenantID: tenantID, LocationID: "shop-b", Source: "simulation", Currency: "CNY", Type: "amount_difference", Description: "other location", Status: "open", OpenedBy: "accountant", CreatedAt: windowStart.Add(3 * time.Hour)}).Error)
	require.NoError(t, db.Create(&models.SettlementReconciliationCase{ID: "case-other-source", TenantID: tenantID, LocationID: "shop-a", Source: "channel", Currency: "CNY", Type: "amount_difference", Description: "other source", Status: "open", OpenedBy: "accountant", CreatedAt: windowStart.Add(3 * time.Hour)}).Error)
	require.NoError(t, db.Create(&models.SettlementReconciliationCase{ID: "case-other-currency", TenantID: tenantID, LocationID: "shop-a", Source: "simulation", Currency: "USD", Type: "amount_difference", Description: "other currency", Status: "open", OpenedBy: "accountant", CreatedAt: windowStart.Add(3 * time.Hour)}).Error)

	r := gin.New()
	r.GET("/settlements", withSettlementContext(tenantID, "accountant", "accountant", ListSettlements))
	request := httptest.NewRequest(http.MethodGet, "/settlements?location_id=shop-a&source=simulation&currency=CNY&start_at="+windowStart.Format(time.RFC3339)+"&end_at="+windowEnd.Format(time.RFC3339), nil)
	response := httptest.NewRecorder()
	r.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Total int `json:"total"`
		Bills []struct {
			ID string `json:"id"`
		} `json:"bills"`
		Cases []struct {
			ID string `json:"id"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, 1, body.Total)
	if assert.Len(t, body.Bills, 1) {
		assert.Equal(t, "bill-window", body.Bills[0].ID)
	}
	if assert.Len(t, body.Cases, 1) {
		assert.Equal(t, "case-window", body.Cases[0].ID)
	}
}

func TestListSettlementsSuperAdminDefaultsToAllOperators(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.SettlementBill{}, &models.SettlementBillEntry{}, &models.SettlementReconciliationCase{}))

	for _, tenant := range []models.Tenant{
		{ID: "settlement-south", Name: "华南", Slug: "south"},
		{ID: "settlement-north", Name: "华北", Slug: "north"},
	} {
		require.NoError(t, db.Create(&tenant).Error)
	}
	now := time.Now().UTC()
	for _, bill := range []models.SettlementBill{
		{ID: "bill-south", TenantID: "settlement-south", LocationID: "shop-south", Currency: "CNY", Source: "channel", FromAt: now.Add(-2 * time.Hour), ToAt: now.Add(-time.Hour), RequestKey: "bill-south", Status: "draft", CreatorID: "south-accountant"},
		{ID: "bill-north", TenantID: "settlement-north", LocationID: "shop-north", Currency: "CNY", Source: "channel", FromAt: now.Add(-2 * time.Hour), ToAt: now.Add(-time.Hour), RequestKey: "bill-north", Status: "draft", CreatorID: "north-accountant"},
	} {
		require.NoError(t, db.Create(&bill).Error)
	}
	for _, item := range []models.SettlementReconciliationCase{
		{ID: "case-south", TenantID: "settlement-south", LocationID: "shop-south", Source: "channel", Currency: "CNY", Type: "amount_difference", Description: "south", Status: "open", OpenedBy: "south-accountant", CreatedAt: now},
		{ID: "case-north", TenantID: "settlement-north", LocationID: "shop-north", Source: "channel", Currency: "CNY", Type: "amount_difference", Description: "north", Status: "open", OpenedBy: "north-accountant", CreatedAt: now},
	} {
		require.NoError(t, db.Create(&item).Error)
	}

	r := gin.New()
	r.GET("/settlements", withSettlementContext("", "platform-admin", "super_admin", ListSettlements))
	response := httptest.NewRecorder()
	r.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/settlements", nil))

	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Total int                                   `json:"total"`
		Bills []models.SettlementBill               `json:"bills"`
		Cases []models.SettlementReconciliationCase `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, 2, body.Total)
	assert.Len(t, body.Bills, 2)
	assert.Len(t, body.Cases, 2)
}

func TestCreateSettlementCaseValidatesLocationAndDimensions(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.SettlementReconciliationCase{}))
	tenantID := "settlement-case-tenant"
	require.NoError(t, db.Create(&models.Tenant{ID: tenantID, Name: "Case Dealer", Slug: "case-dealer"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "case-station", Name: "Case Booth", TenantID: tenantID, Location: "shop-a"}).Error)

	r := gin.New()
	r.POST("/settlement-cases", withSettlementContext(tenantID, "accountant", "accountant", CreateSettlementCase))
	request := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/settlement-cases", jsonBody(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(response, req)
		return response
	}
	assert.Equal(t, http.StatusNotFound, request(`{"location_id":"foreign-shop","source":"simulation","currency":"CNY","type":"amount_difference","description":"invalid location"}`).Code)
	assert.Equal(t, http.StatusUnprocessableEntity, request(`{"location_id":"shop-a","source":"invalid","currency":"CNY","type":"amount_difference","description":"invalid source"}`).Code)
	assert.Equal(t, http.StatusUnprocessableEntity, request(`{"location_id":"shop-a","source":"simulation","currency":"US","type":"amount_difference","description":"invalid currency"}`).Code)
	valid := request(`{"location_id":"shop-a","source":"simulation","currency":"CNY","type":"amount_difference","description":"valid case"}`)
	require.Equal(t, http.StatusCreated, valid.Code)
	var created models.SettlementReconciliationCase
	require.NoError(t, json.Unmarshal(valid.Body.Bytes(), &created))
	assert.Equal(t, "shop-a", created.LocationID)
	assert.Equal(t, "simulation", created.Source)
	assert.Equal(t, "CNY", created.Currency)
}

func TestSyncSettlementEvidenceAddsRefundsAfterPaymentWasSynced(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrintOrder{}, &models.Payment{}, &models.PaymentRefundRequest{}, &models.SettlementRule{}, &models.SettlementLedgerEntry{}))
	now := time.Now().UTC().Add(-time.Hour)
	confirmedAt := now.Add(10 * time.Minute)
	updatedAt := now.Add(30 * time.Minute)
	require.NoError(t, db.Create(&models.Tenant{ID: "sync-tenant", Name: "Operator", Slug: "sync-operator"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "sync-station", Name: "Booth", TenantID: "sync-tenant", Location: "location-1"}).Error)
	require.NoError(t, db.Create(&models.PrintOrder{ID: "sync-order", TenantID: "sync-tenant", DeviceID: "sync-station", Status: "paid"}).Error)
	require.NoError(t, db.Create(&models.Payment{ID: "sync-payment", OrderID: "sync-order", TenantID: "sync-tenant", Provider: "wechat", PaymentEnvironment: "sandbox", Amount: 10, Currency: "CNY", Status: "success", ConfirmedAt: &confirmedAt, CreatedAt: now, UpdatedAt: updatedAt}).Error)
	require.NoError(t, db.Create(&models.SettlementRule{ID: "sync-rule", TenantID: "sync-tenant", LocationID: "location-1", Currency: "CNY", EffectiveAt: now.Add(-time.Hour), FeeBps: 0, PlatformBps: 0}).Error)

	r := gin.New()
	r.POST("/settlements/sync", withSettlementContext("sync-tenant", "accountant", "accountant", SyncSettlementEvidence))
	request := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/settlements/sync", jsonBody(`{"location_id":"location-1"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		return w
	}
	w := request()
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, string(w.Body.Bytes()), `"inserted":1`)
	var paymentEntry models.SettlementLedgerEntry
	require.NoError(t, db.Where("evidence_id = ?", "sync-payment").First(&paymentEntry).Error)
	assert.Equal(t, "simulation", paymentEntry.Source)
	assert.Equal(t, confirmedAt, paymentEntry.OccurredAt)
	assert.Equal(t, confirmedAt, paymentEntry.RuleAt)

	processed := now.Add(10 * time.Minute)
	require.NoError(t, db.Create(&models.PaymentRefundRequest{ID: "sync-refund", PaymentID: "sync-payment", TenantID: "sync-tenant", Provider: "dummy", RequestedBy: "accountant", Amount: 4, Status: "processed", ProcessedAt: &processed, CreatedAt: processed, UpdatedAt: processed}).Error)
	w = request()
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, string(w.Body.Bytes()), `"inserted":1`)
	var refund models.SettlementLedgerEntry
	require.NoError(t, db.Where("evidence_id = ?", "sync-refund").First(&refund).Error)
	assert.Equal(t, int64(-400), refund.AmountMinor)
	assert.Equal(t, "sync-rule", refund.RuleID)
}

func TestSettlementBillLifecycleRequiresIndependentReceiptReview(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	originalDB := database.DB
	database.DB = db
	t.Cleanup(func() { database.DB = originalDB })
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.SettlementRule{}, &models.SettlementLedgerEntry{}, &models.SettlementBill{}, &models.SettlementBillEntry{}, &models.SettlementReceipt{}, &models.SettlementReconciliationCase{}))
	now := time.Now().UTC().Add(-time.Hour)
	require.NoError(t, db.Create(&models.Tenant{ID: "settlement-tenant", Name: "Operator", Slug: "settlement-operator"}).Error)
	require.NoError(t, db.Create(&models.SettlementRule{ID: "rule-1", TenantID: "settlement-tenant", LocationID: "station-1", Currency: "CNY", EffectiveAt: now.Add(-time.Hour), FeeBps: 0, PlatformBps: 0}).Error)
	entry := models.SettlementLedgerEntry{ID: "ledger-1", TenantID: "settlement-tenant", LocationID: "station-1", OrderID: "order-1", Source: "channel", EvidenceID: "payment-1", Kind: "payment", AmountMinor: 1000, Currency: "CNY", OccurredAt: now, RuleAt: now, RuleID: "rule-1", DueMinor: 1000}
	require.NoError(t, db.Create(&entry).Error)

	r := gin.New()
	r.GET("/settlements", withSettlementContext("settlement-tenant", "reviewer", "accountant", ListSettlements))
	r.POST("/settlements/bills", withSettlementContext("settlement-tenant", "creator", "accountant", CreateSettlementBill))
	r.POST("/settlements/bills/:id/review", withSettlementContext("settlement-tenant", "creator", "accountant", ReviewSettlementBill))
	r.POST("/settlements/bills/:id/payable", withSettlementContext("settlement-tenant", "reviewer", "accountant", MakeSettlementBillPayable))
	r.POST("/settlements/bills/:id/payment", withSettlementContext("settlement-tenant", "creator", "accountant", RecordSettlementPayment))
	r.POST("/settlements/bills/:id/verify", withSettlementContext("settlement-tenant", "reviewer", "accountant", VerifySettlementPayment))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settlements/bills", jsonBody(`{"location_id":"station-1","currency":"CNY","source":"channel","from":"`+now.Add(-time.Minute).Format(time.RFC3339)+`","to":"`+now.Add(time.Minute).Format(time.RFC3339)+`","request_key":"bill-1"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code)
	billID := jsonStringField(w.Body.Bytes(), "id")

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/settlements/bills/"+billID+"/review", jsonBody(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusConflict, w.Code)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/settlements/bills/"+billID+"/review", jsonBody(`{}`))
	req.Header.Set("Content-Type", "application/json")
	// switch actor to an independent reviewer through the same route helper
	r = gin.New()
	r.POST("/settlements/bills/:id/review", withSettlementContext("settlement-tenant", "reviewer", "accountant", ReviewSettlementBill))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/settlements/bills/"+billID+"/payable", jsonBody(`{}`))
	req.Header.Set("Content-Type", "application/json")
	r = gin.New()
	r.POST("/settlements/bills/:id/payable", withSettlementContext("settlement-tenant", "reviewer", "accountant", MakeSettlementBillPayable))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/settlements/bills/"+billID+"/payment", jsonBody(`{"request_key":"receipt-1","reference":"bank-1","amount_minor":1000,"currency":"CNY","received_at":"`+now.Format(time.RFC3339)+`"}`))
	req.Header.Set("Content-Type", "application/json")
	r = gin.New()
	r.POST("/settlements/bills/:id/payment", withSettlementContext("settlement-tenant", "creator", "accountant", RecordSettlementPayment))
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/settlements/bills/"+billID+"/verify", jsonBody(`{"receipt_request_key":"receipt-1","reason":"checked"}`))
	req.Header.Set("Content-Type", "application/json")
	r = gin.New()
	r.POST("/settlements/bills/:id/verify", withSettlementContext("settlement-tenant", "reviewer", "accountant", VerifySettlementPayment))
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, string(w.Body.Bytes()), `"status":"paid"`)
	assert.Contains(t, string(w.Body.Bytes()), `"pending_minor":0`)
}
