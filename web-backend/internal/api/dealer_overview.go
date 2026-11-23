package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var dealerOverviewTZ = time.FixedZone("Asia/Shanghai", 8*60*60)

type dealerOverviewFilter struct {
	Period     string
	Currency   string
	Source     string
	TenantID   string
	LocationID string
	DeviceID   string
	Start      time.Time
	End        time.Time
	Labels     []string
}

type dealerOverviewTrend struct {
	Label       string `json:"label"`
	GrossMinor  int64  `json:"gross_minor"`
	RefundMinor int64  `json:"refund_minor"`
}

type dealerOverviewFinancial struct {
	GrossMinor                   int64    `json:"gross_minor"`
	RefundMinor                  int64    `json:"refund_minor"`
	NetMinor                     int64    `json:"net_minor"`
	PaidOrders                   int      `json:"paid_orders"`
	RefundedOrders               int      `json:"refunded_orders"`
	AverageOrderMinor            *int64   `json:"average_order_minor"`
	RefundRate                   *float64 `json:"refund_rate"`
	EarningDevices               int      `json:"earning_devices"`
	RevenuePerEarningDeviceMinor *int64   `json:"revenue_per_earning_device_minor"`
}

type dealerOverviewLocation struct {
	LocationID string `json:"location_id"`
	Name       string `json:"name"`
	dealerOverviewFinancial
	dealerOverviewDevices
}

type dealerOverviewComparison struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	dealerOverviewFinancial
	dealerOverviewDevices
}

type dealerOverviewDevices struct {
	Online          int      `json:"online"`
	Offline         int      `json:"offline"`
	Blocked         int      `json:"blocked"`
	Unknown         int      `json:"unknown"`
	Total           int      `json:"total"`
	Serviceable     int      `json:"serviceable"`
	Known           int      `json:"known"`
	ServiceableRate *float64 `json:"serviceable_rate"`
}

type dealerOverviewResponse struct {
	UpdatedAt       time.Time                  `json:"updated_at"`
	Period          string                     `json:"period"`
	Currency        string                     `json:"currency"`
	Source          string                     `json:"source"`
	From            time.Time                  `json:"from"`
	To              time.Time                  `json:"to"`
	Finance         dealerOverviewFinancial    `json:"finance"`
	Devices         dealerOverviewDevices      `json:"devices"`
	Trend           []dealerOverviewTrend      `json:"trend"`
	ComparisonLevel string                     `json:"comparison_level"`
	Comparisons     []dealerOverviewComparison `json:"comparisons"`
	Locations       []dealerOverviewLocation   `json:"locations,omitempty"`
}

type dealerOverviewLocationTotals struct {
	locationID string
	name       string
	payments   []models.Payment
	refunds    []models.PaymentRefundRequest
}

func GetDealerOverview(c *gin.Context) {
	getDealerOverview(c, time.Now())
}

func getDealerOverview(c *gin.Context, now time.Time) {
	response, err := buildDealerOverview(c, now)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Operator or device not found in the requested scope"})
			return
		}
		if strings.HasPrefix(err.Error(), "invalid dealer overview") {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load dealer overview"})
		return
	}
	c.JSON(http.StatusOK, response)
}

func buildDealerOverview(c *gin.Context, now time.Time) (dealerOverviewResponse, error) {
	tenantID := GetTenantID(c)
	allOperators := false
	platform := c.GetString("user_role") == "super_admin"
	if platform {
		if requested := strings.TrimSpace(c.Query("operator_id")); requested != "" {
			tenantID = requested
		} else {
			tenantID = ""
			allOperators = true
		}
	}
	if tenantID == "" && !allOperators {
		return dealerOverviewResponse{}, fmt.Errorf("invalid dealer overview tenant")
	}

	tenant := models.Tenant{ActivePaymentEnvironment: paymentEnvironmentProduction}
	if !allOperators {
		if err := database.DB.First(&tenant, "id = ?", tenantID).Error; err != nil {
			return dealerOverviewResponse{}, err
		}
	}
	filter, err := parseDealerOverviewFilter(c, tenant, tenantID, now)
	if err != nil {
		return dealerOverviewResponse{}, err
	}
	if filter.DeviceID != "" && allOperators {
		return dealerOverviewResponse{}, fmt.Errorf("invalid dealer overview device: operator_id is required with device_id")
	}

	var stations []models.Station
	stationQuery := database.DB
	if !allOperators {
		stationQuery = stationQuery.Where("tenant_id = ?", tenantID)
	}
	if filter.DeviceID != "" {
		stationQuery = stationQuery.Where("id = ?", filter.DeviceID)
	}
	if err := stationQuery.Find(&stations).Error; err != nil {
		return dealerOverviewResponse{}, err
	}
	if filter.DeviceID != "" && len(stations) == 0 {
		return dealerOverviewResponse{}, gorm.ErrRecordNotFound
	}
	stationByID := make(map[string]models.Station, len(stations))
	for _, station := range stations {
		stationByID[station.ID] = station
	}
	var orders []models.PrintOrder
	orderQuery := database.DB
	if !allOperators {
		orderQuery = orderQuery.Where("tenant_id = ?", tenantID)
	}
	if filter.DeviceID != "" {
		orderQuery = orderQuery.Where("device_id = ?", filter.DeviceID)
	}
	if err := orderQuery.Find(&orders).Error; err != nil {
		return dealerOverviewResponse{}, err
	}
	orderByID := make(map[string]models.PrintOrder, len(orders))
	for _, order := range orders {
		orderByID[order.ID] = order
	}

	var payments []models.Payment
	paymentQuery := database.DB.Where("status IN ? AND currency = ?", []string{"success", "refunded"}, filter.Currency)
	if !allOperators {
		paymentQuery = paymentQuery.Where("tenant_id = ?", tenantID)
	}
	if filter.DeviceID != "" {
		deviceOrders := database.DB.Model(&models.PrintOrder{}).Select("id").
			Where("tenant_id = ? AND device_id = ?", tenantID, filter.DeviceID)
		paymentQuery = paymentQuery.Where("order_id IN (?)", deviceOrders)
	}
	if err := paymentQuery.Find(&payments).Error; err != nil {
		return dealerOverviewResponse{}, err
	}
	filteredPayments := make([]models.Payment, 0, len(payments))
	hasSourceEvidence := false
	for _, payment := range payments {
		paymentAt := dealerOverviewPaymentTime(payment)
		if paymentAt.Before(filter.Start.UTC()) || !paymentAt.Before(filter.End.UTC()) {
			continue
		}
		if dealerOverviewPaymentSource(payment) != filter.Source {
			continue
		}
		hasSourceEvidence = true
		if !dealerOverviewLocationAllowed(payment, orderByID, stationByID, filter.LocationID) {
			continue
		}
		filteredPayments = append(filteredPayments, payment)
	}

	var refunds []models.PaymentRefundRequest
	refundQuery := database.DB.Where("status = ?", "processed")
	if !allOperators {
		refundQuery = refundQuery.Where("tenant_id = ?", tenantID)
	}
	if filter.DeviceID != "" {
		paymentIDs := paymentQuery.Session(&gorm.Session{}).Model(&models.Payment{}).Select("id")
		refundQuery = refundQuery.Where("payment_id IN (?)", paymentIDs)
	}
	if err := refundQuery.Find(&refunds).Error; err != nil {
		return dealerOverviewResponse{}, err
	}
	// Refund flow is grouped by its processed timestamp, so the original
	// payment may have been created before the selected report window. Keep a
	// separate attribution map for all confirmed payments in this currency,
	// while the gross payment slice remains bounded to the selected window.
	paymentByID := make(map[string]models.Payment)
	if len(refunds) > 0 {
		paymentByID = make(map[string]models.Payment, len(payments))
		for _, payment := range payments {
			if dealerOverviewPaymentSource(payment) != filter.Source || !dealerOverviewLocationAllowed(payment, orderByID, stationByID, filter.LocationID) {
				continue
			}
			paymentByID[payment.ID] = payment
		}
	}
	filteredRefunds := make([]models.PaymentRefundRequest, 0, len(refunds))
	for _, refund := range refunds {
		if _, ok := paymentByID[refund.PaymentID]; !ok {
			continue
		}
		at := refund.UpdatedAt
		if refund.ProcessedAt != nil {
			at = *refund.ProcessedAt
		}
		if at.Before(filter.Start.UTC()) || !at.Before(filter.End.UTC()) {
			continue
		}
		filteredRefunds = append(filteredRefunds, refund)
	}
	if len(filteredRefunds) > 0 {
		hasSourceEvidence = true
	}

	response := dealerOverviewResponse{
		UpdatedAt: now,
		Period:    filter.Period,
		Currency:  filter.Currency,
		Source:    filter.Source,
		From:      filter.Start.UTC(),
		To:        filter.End.UTC(),
		Trend:     dealerOverviewEmptyTrend(filter),
		Devices:   dealerOverviewDeviceTotals(stations, filter.LocationID, now),
	}
	response.Finance = dealerOverviewFinancialTotals(filteredPayments, filteredRefunds, paymentByID, orderByID)
	comparisonLevel := "device"
	operatorNames := make(map[string]string)
	if allOperators {
		comparisonLevel = "operator"
		var tenants []models.Tenant
		if err := database.DB.Select("id", "name").Find(&tenants).Error; err != nil {
			return dealerOverviewResponse{}, err
		}
		for _, tenant := range tenants {
			operatorNames[tenant.ID] = tenant.Name
		}
	}
	response.ComparisonLevel = comparisonLevel
	response.Comparisons = dealerOverviewComparisonsFor(comparisonLevel, filteredPayments, filteredRefunds, paymentByID, orderByID, stations, hasSourceEvidence || platform, operatorNames, now)
	response.Locations = dealerOverviewLocationTotalsFor(filteredPayments, filteredRefunds, orderByID, stationByID, stations, filter.LocationID, hasSourceEvidence, paymentByID, now)
	for _, payment := range filteredPayments {
		index := dealerOverviewBucketIndex(dealerOverviewPaymentTime(payment), filter)
		if index >= 0 && index < len(response.Trend) {
			response.Trend[index].GrossMinor += dealerOverviewMinor(payment.Amount)
		}
	}
	for _, refund := range filteredRefunds {
		index := dealerOverviewBucketIndex(dealerOverviewRefundTime(refund), filter)
		if index >= 0 && index < len(response.Trend) {
			response.Trend[index].RefundMinor += dealerOverviewMinor(refund.Amount)
		}
	}
	return response, nil
}

type dealerOverviewComparisonTotals struct {
	id       string
	name     string
	stations []models.Station
	payments []models.Payment
	refunds  []models.PaymentRefundRequest
}

func dealerOverviewComparisonsFor(level string, payments []models.Payment, refunds []models.PaymentRefundRequest, paymentByID map[string]models.Payment, orderByID map[string]models.PrintOrder, stations []models.Station, includeIdleDevices bool, operatorNames map[string]string, now time.Time) []dealerOverviewComparison {
	totals := make(map[string]*dealerOverviewComparisonTotals)
	stationByID := make(map[string]models.Station, len(stations))
	for id, name := range operatorNames {
		totals[id] = &dealerOverviewComparisonTotals{id: id, name: name}
	}
	for _, station := range stations {
		stationByID[station.ID] = station
		id, name := station.ID, station.Name
		if level == "operator" {
			id, name = station.TenantID, operatorNames[station.TenantID]
		}
		if name == "" {
			name = id
		}
		if includeIdleDevices && id != "" {
			if totals[id] == nil {
				totals[id] = &dealerOverviewComparisonTotals{id: id, name: name}
			}
			totals[id].stations = append(totals[id].stations, station)
		}
	}
	group := func(payment models.Payment) (string, string) {
		if level == "operator" {
			name := operatorNames[payment.TenantID]
			if name == "" {
				name = payment.TenantID
			}
			return payment.TenantID, name
		}
		order := orderByID[payment.OrderID]
		station := stationByID[order.DeviceID]
		name := station.Name
		if name == "" {
			name = station.ID
		}
		return station.ID, name
	}
	ensure := func(id, name string) *dealerOverviewComparisonTotals {
		if id == "" {
			return nil
		}
		if totals[id] == nil {
			totals[id] = &dealerOverviewComparisonTotals{id: id, name: name}
			if level == "device" {
				if station, ok := stationByID[id]; ok {
					totals[id].stations = []models.Station{station}
				}
			} else {
				for _, station := range stations {
					if station.TenantID == id {
						totals[id].stations = append(totals[id].stations, station)
					}
				}
			}
		}
		return totals[id]
	}
	for _, payment := range payments {
		id, name := group(payment)
		if total := ensure(id, name); total != nil {
			total.payments = append(total.payments, payment)
		}
	}
	for _, refund := range refunds {
		payment, ok := paymentByID[refund.PaymentID]
		if !ok {
			continue
		}
		id, name := group(payment)
		if total := ensure(id, name); total != nil {
			total.refunds = append(total.refunds, refund)
		}
	}
	result := make([]dealerOverviewComparison, 0, len(totals))
	for _, total := range totals {
		result = append(result, dealerOverviewComparison{ID: total.id, Name: total.name, dealerOverviewFinancial: dealerOverviewFinancialTotals(total.payments, total.refunds, paymentByID, orderByID), dealerOverviewDevices: dealerOverviewDeviceTotals(total.stations, "", now)})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].GrossMinor == result[j].GrossMinor {
			return result[i].ID < result[j].ID
		}
		return result[i].GrossMinor > result[j].GrossMinor
	})
	return result
}

func parseDealerOverviewFilter(c *gin.Context, tenant models.Tenant, tenantID string, now time.Time) (dealerOverviewFilter, error) {
	period := strings.ToLower(strings.TrimSpace(c.Query("period")))
	if period == "" {
		period = "day"
	}
	if period != "day" && period != "week" && period != "month" {
		return dealerOverviewFilter{}, fmt.Errorf("invalid dealer overview period %q", period)
	}
	currency := strings.ToUpper(strings.TrimSpace(c.Query("currency")))
	if currency == "" {
		currency = "CNY"
	}
	if currency != "CNY" && currency != "USD" && currency != "EUR" {
		return dealerOverviewFilter{}, fmt.Errorf("invalid dealer overview currency %q", currency)
	}
	source := strings.ToLower(strings.TrimSpace(c.Query("source")))
	if source == "" {
		if strings.EqualFold(strings.TrimSpace(tenant.ActivePaymentEnvironment), paymentEnvironmentProduction) {
			source = "channel"
		} else {
			source = "simulation"
		}
	}
	if source != "channel" && source != "simulation" {
		return dealerOverviewFilter{}, fmt.Errorf("invalid dealer overview source %q", source)
	}
	locationID := strings.TrimSpace(c.Query("location_id"))
	deviceID := strings.TrimSpace(c.Query("device_id"))
	start, end, labels := dealerOverviewWindow(period, now)
	return dealerOverviewFilter{Period: period, Currency: currency, Source: source, TenantID: tenantID, LocationID: locationID, DeviceID: deviceID, Start: start, End: end, Labels: labels}, nil
}

func dealerOverviewWindow(period string, now time.Time) (time.Time, time.Time, []string) {
	local := now.In(dealerOverviewTZ)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, dealerOverviewTZ)
	switch period {
	case "week":
		daysSinceMonday := (int(start.Weekday()) + 6) % 7
		start = start.AddDate(0, 0, -daysSinceMonday)
	case "month":
		start = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, dealerOverviewTZ)
	}
	var end time.Time
	switch period {
	case "day":
		end = start.AddDate(0, 0, 1)
	case "week":
		end = start.AddDate(0, 0, 7)
	default:
		end = start.AddDate(0, 1, 0)
	}
	labels := make([]string, 0)
	switch period {
	case "day":
		for hour := 0; hour < 24; hour += 4 {
			labels = append(labels, fmt.Sprintf("%02d:00–%02d:00", hour, hour+4))
		}
	case "week":
		for cursor := start; cursor.Before(end); cursor = cursor.AddDate(0, 0, 1) {
			labels = append(labels, cursor.Format("01/02"))
		}
	case "month":
		for cursor := start; cursor.Before(end); cursor = cursor.AddDate(0, 0, 7) {
			bucketEnd := cursor.AddDate(0, 0, 6)
			if !bucketEnd.Before(end) {
				bucketEnd = end.AddDate(0, 0, -1)
			}
			labels = append(labels, fmt.Sprintf("%s–%s", cursor.Format("01/02"), bucketEnd.Format("01/02")))
		}
	}
	return start, end, labels
}

func dealerOverviewEmptyTrend(filter dealerOverviewFilter) []dealerOverviewTrend {
	trend := make([]dealerOverviewTrend, len(filter.Labels))
	for index, label := range filter.Labels {
		trend[index] = dealerOverviewTrend{Label: label}
	}
	return trend
}

func dealerOverviewBucketIndex(at time.Time, filter dealerOverviewFilter) int {
	localAt := at.In(dealerOverviewTZ)
	localStart := filter.Start.In(dealerOverviewTZ)
	switch filter.Period {
	case "day":
		return int(localAt.Sub(localStart) / (4 * time.Hour))
	case "month":
		return int(localAt.Sub(localStart)/(24*time.Hour)) / 7
	default:
		return int(localAt.Sub(localStart) / (24 * time.Hour))
	}
}

func dealerOverviewPaymentSource(payment models.Payment) string {
	if isDummyPaymentProvider(payment.Provider) || !strings.EqualFold(strings.TrimSpace(payment.PaymentEnvironment), paymentEnvironmentProduction) {
		return "simulation"
	}
	return "channel"
}

func dealerOverviewPaymentTime(payment models.Payment) time.Time {
	return paymentConfirmationTime(payment)
}

func paymentConfirmationTime(payment models.Payment) time.Time {
	if payment.ConfirmedAt != nil {
		return payment.ConfirmedAt.UTC()
	}
	// Legacy rows predate confirmed_at. CreatedAt is the only durable request
	// timestamp available when migration has not yet backfilled the row.
	return payment.CreatedAt.UTC()
}

func dealerOverviewLocationAllowed(payment models.Payment, orderByID map[string]models.PrintOrder, stationByID map[string]models.Station, locationID string) bool {
	if locationID == "" {
		return true
	}
	order, orderOK := orderByID[payment.OrderID]
	if !orderOK {
		return false
	}
	station, ok := stationByID[order.DeviceID]
	return ok && strings.TrimSpace(station.Location) == locationID
}

func dealerOverviewMinor(amount float64) int64 {
	if !math.IsNaN(amount) && !math.IsInf(amount, 0) && amount <= float64(math.MaxInt64)/100 && amount >= float64(math.MinInt64)/100 {
		return int64(math.Round(amount * 100))
	}
	return 0
}

func dealerOverviewRefundTime(refund models.PaymentRefundRequest) time.Time {
	if refund.ProcessedAt != nil {
		return *refund.ProcessedAt
	}
	return refund.UpdatedAt
}

func dealerOverviewFinancialTotals(payments []models.Payment, refunds []models.PaymentRefundRequest, paymentByID map[string]models.Payment, orderByID map[string]models.PrintOrder) dealerOverviewFinancial {
	var result dealerOverviewFinancial
	orders := make(map[string]struct{})
	devices := make(map[string]struct{})
	refundedOrders := make(map[string]struct{})
	for _, payment := range payments {
		result.GrossMinor += dealerOverviewMinor(payment.Amount)
		if payment.OrderID != "" {
			orders[payment.OrderID] = struct{}{}
		}
		if order, ok := orderByID[payment.OrderID]; ok && order.DeviceID != "" {
			devices[order.DeviceID] = struct{}{}
		}
	}
	for _, refund := range refunds {
		result.RefundMinor += dealerOverviewMinor(refund.Amount)
		if payment, ok := paymentByID[refund.PaymentID]; ok && payment.OrderID != "" {
			refundedOrders[payment.OrderID] = struct{}{}
		}
	}
	result.NetMinor = result.GrossMinor - result.RefundMinor
	result.PaidOrders = len(orders)
	result.RefundedOrders = len(refundedOrders)
	result.EarningDevices = len(devices)
	if result.PaidOrders > 0 {
		average := result.GrossMinor / int64(result.PaidOrders)
		result.AverageOrderMinor = &average
		rate := float64(result.RefundedOrders) / float64(result.PaidOrders)
		result.RefundRate = &rate
	}
	if result.EarningDevices > 0 {
		revenue := result.GrossMinor / int64(result.EarningDevices)
		result.RevenuePerEarningDeviceMinor = &revenue
	}
	return result
}

func dealerOverviewLocationTotalsFor(payments []models.Payment, refunds []models.PaymentRefundRequest, orderByID map[string]models.PrintOrder, stationByID map[string]models.Station, stations []models.Station, locationFilter string, hasSourceEvidence bool, paymentByID map[string]models.Payment, now time.Time) []dealerOverviewLocation {
	totals := make(map[string]*dealerOverviewLocationTotals)
	// Once the dealer has evidence in the selected range, seed every configured
	// location so the comparison can show zero-income locations alongside
	// revenue-producing ones. Keep a true empty state when there is no evidence
	// at all, rather than fabricating a financial row for every station.
	if hasSourceEvidence {
		for _, station := range stations {
			locationID := strings.TrimSpace(station.Location)
			if locationID == "" || (locationFilter != "" && locationID != locationFilter) {
				continue
			}
			if totals[locationID] == nil {
				totals[locationID] = &dealerOverviewLocationTotals{locationID: locationID, name: locationID}
			}
		}
	}
	for _, payment := range payments {
		order := orderByID[payment.OrderID]
		station := stationByID[order.DeviceID]
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" {
			locationID = "unassigned"
		}
		if totals[locationID] == nil {
			totals[locationID] = &dealerOverviewLocationTotals{locationID: locationID, name: locationID}
		}
		totals[locationID].payments = append(totals[locationID].payments, payment)
	}
	for _, refund := range refunds {
		payment, ok := paymentByID[refund.PaymentID]
		if !ok {
			continue
		}
		order := orderByID[payment.OrderID]
		station := stationByID[order.DeviceID]
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" {
			locationID = "unassigned"
		}
		if totals[locationID] == nil {
			totals[locationID] = &dealerOverviewLocationTotals{locationID: locationID, name: locationID}
		}
		totals[locationID].refunds = append(totals[locationID].refunds, refund)
	}
	result := make([]dealerOverviewLocation, 0, len(totals))
	for _, total := range totals {
		result = append(result, dealerOverviewLocation{LocationID: total.locationID, Name: total.name, dealerOverviewFinancial: dealerOverviewFinancialTotals(total.payments, total.refunds, paymentByID, orderByID), dealerOverviewDevices: dealerOverviewDeviceTotals(stations, total.locationID, now)})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].GrossMinor == result[j].GrossMinor {
			return result[i].LocationID < result[j].LocationID
		}
		return result[i].GrossMinor > result[j].GrossMinor
	})
	return result
}

func dealerOverviewDeviceTotals(stations []models.Station, locationID string, now time.Time) dealerOverviewDevices {
	result := dealerOverviewDevices{}
	for _, station := range stations {
		if locationID != "" && strings.TrimSpace(station.Location) != locationID {
			continue
		}
		result.Total++
		if station.LastSeen == nil || now.Sub(*station.LastSeen) > 45*time.Second || now.Before(*station.LastSeen) {
			result.Unknown++
			continue
		}
		switch strings.ToLower(strings.TrimSpace(station.Status)) {
		case "online", "active", "ready", "available", "busy", "printing":
			result.Online++
			result.Serviceable++
		case "offline", "disconnected":
			result.Offline++
		case "fault", "error", "maintenance":
			result.Blocked++
		default:
			result.Unknown++
		}
	}
	result.Known = result.Total - result.Unknown
	if result.Known > 0 {
		rate := float64(result.Serviceable) / float64(result.Known)
		result.ServiceableRate = &rate
	}
	return result
}
