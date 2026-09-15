package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type supplyProfileView struct {
	paperPerCopy  int
	ribbonPerCopy int
}

type supplyObservation struct {
	paper      *int
	ribbon     *int
	loadID     string
	provenance string
	confidence string
	observedAt time.Time
}

func supplyAvailableCopies(observation *supplyObservation, profile supplyProfileView) *int {
	if observation == nil || observation.paper == nil || observation.ribbon == nil || profile.paperPerCopy <= 0 || profile.ribbonPerCopy <= 0 {
		return nil
	}
	paperCopies := *observation.paper / profile.paperPerCopy
	ribbonCopies := *observation.ribbon / profile.ribbonPerCopy
	if ribbonCopies < paperCopies {
		paperCopies = ribbonCopies
	}
	return &paperCopies
}

func supplySource(value string) bool { return value == "device" || value == "simulation" }

func canManageSupplies(role string) bool {
	return role == "admin" || role == "super_admin"
}

func supplyTenantID(c *gin.Context, requested string) (string, bool) {
	if c.GetString("user_role") == "super_admin" {
		return strings.TrimSpace(requested), strings.TrimSpace(requested) != ""
	}
	tenantID := strings.TrimSpace(GetTenantID(c))
	return tenantID, tenantID != ""
}

func supplyStationQuery(c *gin.Context, tenantID string) *gorm.DB {
	return database.DB.Model(&models.Station{}).Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
}

func parseSupplyObservation(payload datatypes.JSON) *supplyObservation {
	var value interface{}
	if json.Unmarshal(payload, &value) != nil {
		return nil
	}
	observation := &supplyObservation{}
	var walk func(interface{}, bool)
	walk = func(current interface{}, eligible bool) {
		switch typed := current.(type) {
		case map[string]interface{}:
			for key, child := range typed {
				name := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", ""))
				childEligible := eligible || strings.Contains(name, "suppl") || name == "load" || name == "observation"
				switch name {
				case "paperremaining", "paperleft", "paperquantity":
					if number, ok := integerValue(child); ok {
						observation.paper = &number
					}
				case "ribbonremaining", "ribbonleft", "ribbonquantity":
					if number, ok := integerValue(child); ok {
						observation.ribbon = &number
					}
				case "loadid", "supplyloadid":
					if text, ok := child.(string); ok {
						observation.loadID = strings.TrimSpace(text)
					}
				case "provenance", "confidence":
					if text, ok := child.(string); ok {
						if name == "provenance" {
							observation.provenance = strings.TrimSpace(text)
						} else {
							observation.confidence = strings.TrimSpace(text)
						}
					}
				}
				walk(child, childEligible)
			}
		case []interface{}:
			for _, child := range typed {
				walk(child, eligible)
			}
		}
	}
	walk(value, false)
	if observation.paper == nil && observation.ribbon == nil {
		return nil
	}
	return observation
}

func integerValue(value interface{}) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed < 0 || typed != float64(int(typed)) {
			return 0, false
		}
		return int(typed), true
	case json.Number:
		var result int
		if _, err := fmt.Sscan(typed.String(), &result); err == nil && result >= 0 {
			return result, true
		}
	case int:
		if typed >= 0 {
			return typed, true
		}
	}
	return 0, false
}

func latestSupplyDeviceRecord(tenantID, deviceID, source string) (*models.DeviceRecord, error) {
	var records []models.DeviceRecord
	query := database.DB.Where("tenant_id = ? AND device_id = ?", tenantID, deviceID)
	if source == "device" {
		query = query.Where("source = ? OR source = ''", source)
	} else {
		query = query.Where("source = ?", source)
	}
	if err := query.Order("created_at DESC").Limit(100).Find(&records).Error; err != nil {
		return nil, err
	}
	for _, record := range records {
		if strings.Contains(strings.ToLower(record.EventType), "suppl") || strings.Contains(strings.ToLower(record.Category), "suppl") {
			return &record, nil
		}
	}
	return nil, nil
}

func supplyProfileFor(tenantID, model, source string) (*models.SupplyProfile, error) {
	var profile models.SupplyProfile
	if err := database.DB.Where("tenant_id = ? AND model = ? AND source = ?", tenantID, model, source).First(&profile).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &profile, nil
}

func supplyLoadFor(tenantID, deviceID, source string) (*models.SupplyLoad, error) {
	var load models.SupplyLoad
	if err := database.DB.Where("tenant_id = ? AND device_id = ? AND source = ?", tenantID, deviceID, source).Order("revision DESC").First(&load).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &load, nil
}

func supplyDeviceResponse(station models.Station, source string, profile *models.SupplyProfile, load *models.SupplyLoad, record *models.DeviceRecord) gin.H {
	var observation *supplyObservation
	if load != nil {
		paper, ribbon := load.Paper, load.Ribbon
		observation = &supplyObservation{paper: &paper, ribbon: &ribbon, loadID: load.ID, provenance: load.Provenance, confidence: load.Confidence, observedAt: load.ObservedAt}
	} else if record != nil {
		observation = parseSupplyObservation(record.Payload)
		if observation != nil {
			observation.observedAt = record.CreatedAt
			if observation.provenance == "" {
				observation.provenance = "device"
			}
			if observation.confidence == "" {
				if observation.paper != nil && observation.ribbon != nil {
					observation.confidence = "counted"
				} else {
					observation.confidence = "uncertain"
				}
			}
		}
	}
	var paper, ribbon interface{}
	var observedAt interface{}
	var loadID, provenance, confidence string
	loadRevision := 0
	var availableCopies *int
	if observation != nil {
		if observation.paper != nil {
			paper = *observation.paper
		}
		if observation.ribbon != nil {
			ribbon = *observation.ribbon
		}
		if !observation.observedAt.IsZero() {
			observedAt = observation.observedAt
		}
		loadID, provenance, confidence = observation.loadID, observation.provenance, observation.confidence
		if load != nil {
			loadRevision = load.Revision
		}
		if profile != nil {
			availableCopies = supplyAvailableCopies(observation, supplyProfileView{paperPerCopy: profile.PaperPerCopy, ribbonPerCopy: profile.RibbonPerCopy})
		}
	}
	low := false
	if availableCopies != nil && profile != nil {
		capacity := profile.PaperCapacity / profile.PaperPerCopy
		ribbonCapacity := profile.RibbonCapacity / profile.RibbonPerCopy
		if ribbonCapacity < capacity {
			capacity = ribbonCapacity
		}
		low = *availableCopies <= capacity*profile.LowThresholdPercent/100
	}
	return gin.H{
		"operator_id": station.TenantID, "device_id": station.ID, "device_name": station.Name, "device_serial": station.Serial, "location_id": strings.TrimSpace(station.Location), "location_name": strings.TrimSpace(station.Location), "model": station.Type, "source": source,
		"profile": profile, "load_id": loadID, "load_revision": loadRevision, "paper_remaining": paper, "ribbon_remaining": ribbon, "available_copies": availableCopies, "observed_at": observedAt, "provenance": provenanceOrUnknown(provenance), "confidence": confidenceOrUnknown(confidence), "low": low,
	}
}

func provenanceOrUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func confidenceOrUnknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func ListSupplyRecords(c *gin.Context) {
	if !canManageSupplies(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	params, err := parseSupplyPageParams(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	source := params.source
	locationFilter := strings.TrimSpace(c.Query("location_id"))
	modelFilter := strings.TrimSpace(c.Query("model"))
	deviceFilter := strings.TrimSpace(c.Query("device_id"))
	tenantID := strings.TrimSpace(c.Query("tenant_id"))
	if c.GetString("user_role") != "super_admin" {
		tenantID = GetTenantID(c)
	}
	var stations []models.Station
	stationQuery := database.DB.Model(&models.Station{}).Where("deleted_at IS NULL")
	if tenantID != "" {
		stationQuery = stationQuery.Where("tenant_id = ?", tenantID)
	}
	if err := stationQuery.Order("name ASC, id ASC").Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply devices"})
		return
	}
	locations := map[string]gin.H{}
	allDevices := make([]gin.H, 0, len(stations))
	devices := make([]gin.H, 0, len(stations))
	modelsSet := map[string]struct{}{}
	for _, station := range stations {
		if supplyStationSource(station) != source {
			continue
		}
		if deviceFilter != "" && station.ID != deviceFilter {
			continue
		}
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" {
			locationID = "unassigned"
		}
		if locationFilter != "" && locationID != locationFilter {
			continue
		}
		if modelFilter != "" && !strings.EqualFold(station.Type, modelFilter) {
			continue
		}
		modelsSet[station.Type] = struct{}{}
		locations[locationID] = gin.H{"id": locationID, "name": locationNameOrUnassigned(station.Location)}
		profile, err := supplyProfileFor(station.TenantID, station.Type, source)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply profiles"})
			return
		}
		load, err := supplyLoadFor(station.TenantID, station.ID, source)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply loads"})
			return
		}
		record, err := latestSupplyDeviceRecord(station.TenantID, station.ID, source)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply observations"})
			return
		}
		device := supplyDeviceResponse(station, source, profile, load, record)
		allDevices = append(allDevices, device)
		if !supplyDeviceMatches(device, params.q, params.status) {
			continue
		}
		devices = append(devices, device)
	}
	inventoryQuery := database.DB.Model(&models.SupplyInventory{}).Where("source = ?", source)
	if tenantID != "" {
		inventoryQuery = inventoryQuery.Where("tenant_id = ?", tenantID)
	}
	if locationFilter != "" {
		if locationFilter == "unassigned" {
			inventoryQuery = inventoryQuery.Where("location_id = ?", "unassigned")
		} else {
			inventoryQuery = inventoryQuery.Where("location_id = ?", locationFilter)
		}
	}
	var inventory []models.SupplyInventory
	if modelFilter != "" {
		inventoryQuery = inventoryQuery.Where("model = ?", modelFilter)
	}
	if err := inventoryQuery.Order("location_id ASC, model ASC, id ASC").Find(&inventory).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply inventory"})
		return
	}
	inventory = filterSupplyInventory(inventory, params.q)
	for _, item := range inventory {
		modelsSet[item.Model] = struct{}{}
	}
	profileQuery := database.DB.Model(&models.SupplyProfile{}).Where("source = ?", source)
	if tenantID != "" {
		profileQuery = profileQuery.Where("tenant_id = ?", tenantID)
	}
	var profiles []models.SupplyProfile
	if modelFilter != "" {
		profileQuery = profileQuery.Where("model = ?", modelFilter)
	}
	if err := profileQuery.Order("model ASC, id ASC").Find(&profiles).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply profiles"})
		return
	}
	profiles = filterSupplyProfiles(profiles, params.q)
	for _, item := range profiles {
		modelsSet[item.Model] = struct{}{}
	}
	historyQuery := database.DB.Model(&models.SupplyHistory{}).Where("source = ?", source)
	if tenantID != "" {
		historyQuery = historyQuery.Where("tenant_id = ?", tenantID)
	}
	if locationFilter != "" {
		historyQuery = historyQuery.Where("location_id = ?", locationFilter)
	}
	if modelFilter != "" {
		historyQuery = historyQuery.Where("model = ?", modelFilter)
	}
	if params.historyAction != "" {
		historyQuery = historyQuery.Where("action = ?", params.historyAction)
	}
	if params.q != "" {
		like := "%" + params.q + "%"
		historyQuery = historyQuery.Where("model LIKE ? OR location_id LIKE ? OR action LIKE ? OR reason LIKE ?", like, like, like, like)
	}
	var historyTotal int64
	if err := historyQuery.Count(&historyTotal).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count supply history"})
		return
	}
	var history []models.SupplyHistory
	if err := historyQuery.Order("created_at DESC, id DESC").Offset(params.offset).Limit(params.pageSize).Find(&history).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply history"})
		return
	}
	for _, item := range history {
		modelsSet[item.Model] = struct{}{}
	}
	modelsList := make([]string, 0, len(modelsSet))
	for model := range modelsSet {
		if params.q == "" || strings.Contains(strings.ToLower(model), params.q) {
			modelsList = append(modelsList, model)
		}
	}
	sort.Strings(modelsList)
	deviceSummary := supplyDeviceSummary(allDevices)
	viewTotals := map[string]int{"devices": len(devices), "stock": len(inventory), "history": int(historyTotal), "models": len(profiles)}
	viewRows := map[string]interface{}{
		"devices": pageSlice(devices, params.page, params.pageSize),
		"stock":   pageSlice(inventory, params.page, params.pageSize),
		"history": history,
		"models":  pageSlice(profiles, params.page, params.pageSize),
	}
	workspace := map[string]gin.H{}
	for name, total := range viewTotals {
		workspace[name] = supplyPageMeta(total, params.page, params.pageSize)
	}
	c.JSON(http.StatusOK, gin.H{
		"source": source, "view": params.view, "locations": mapValues(locations), "models": modelsList,
		"devices": viewRows["devices"], "inventory": viewRows["stock"], "profiles": viewRows["models"], "history": viewRows["history"],
		"summary": deviceSummary, "workspace": workspace, "page": params.page, "page_size": params.pageSize,
		"contract_note": "Device observations are read from canonical Go device records; absent or partial observations remain unknown. Manual stock and load actions use revision checks.",
	})
}

type supplyPageParams struct {
	source        string
	view          string
	page          int
	pageSize      int
	offset        int
	q             string
	status        string
	historyAction string
}

func parseSupplyPageParams(c *gin.Context) (supplyPageParams, error) {
	result := supplyPageParams{source: strings.TrimSpace(c.DefaultQuery("source", "device")), view: strings.TrimSpace(c.DefaultQuery("view", "devices")), page: 1, pageSize: 25, q: strings.ToLower(strings.TrimSpace(c.Query("q"))), status: strings.TrimSpace(c.DefaultQuery("status", "all")), historyAction: strings.TrimSpace(c.Query("history_action"))}
	if !supplySource(result.source) {
		return supplyPageParams{}, fmt.Errorf("Invalid supply source")
	}
	if result.view != "devices" && result.view != "stock" && result.view != "history" && result.view != "models" {
		return supplyPageParams{}, fmt.Errorf("Invalid supply view")
	}
	if result.status != "all" && result.status != "low" && result.status != "uncertain" && result.status != "unknown" && result.status != "healthy" {
		return supplyPageParams{}, fmt.Errorf("Invalid supply status")
	}
	if result.historyAction != "" && result.historyAction != "configure" && result.historyAction != "stock" && result.historyAction != "inspect" && result.historyAction != "replace" {
		return supplyPageParams{}, fmt.Errorf("Invalid supply history action")
	}
	if len(result.q) > 100 {
		return supplyPageParams{}, fmt.Errorf("Supply search is too long")
	}
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 {
			return supplyPageParams{}, fmt.Errorf("Invalid supply page")
		}
		result.page = value
	}
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || (value != 10 && value != 25 && value != 50) {
			return supplyPageParams{}, fmt.Errorf("Invalid supply page size")
		}
		result.pageSize = value
	}
	result.offset = (result.page - 1) * result.pageSize
	return result, nil
}

func supplyStationSource(station models.Station) string {
	if strings.EqualFold(strings.TrimSpace(station.Type), "simulation") {
		return "simulation"
	}
	return "device"
}

func supplyDeviceMatches(device gin.H, query, status string) bool {
	if query != "" {
		values := []string{fmt.Sprint(device["device_id"]), fmt.Sprint(device["device_name"]), fmt.Sprint(device["model"]), fmt.Sprint(device["location_name"])}
		matched := false
		for _, value := range values {
			if strings.Contains(strings.ToLower(value), query) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	low, _ := device["low"].(bool)
	confidence, _ := device["confidence"].(string)
	available := device["available_copies"]
	unknown := supplyValueUnknown(available) || confidence == "unknown"
	switch status {
	case "low":
		return low
	case "uncertain":
		return confidence == "uncertain"
	case "unknown":
		return unknown
	case "healthy":
		return !low && !unknown && confidence != "uncertain"
	default:
		return true
	}
}

func filterSupplyInventory(values []models.SupplyInventory, query string) []models.SupplyInventory {
	if query == "" {
		return values
	}
	result := make([]models.SupplyInventory, 0, len(values))
	for _, value := range values {
		if strings.Contains(strings.ToLower(value.LocationID), query) || strings.Contains(strings.ToLower(value.Model), query) {
			result = append(result, value)
		}
	}
	return result
}

func filterSupplyProfiles(values []models.SupplyProfile, query string) []models.SupplyProfile {
	if query == "" {
		return values
	}
	result := make([]models.SupplyProfile, 0, len(values))
	for _, value := range values {
		if strings.Contains(strings.ToLower(value.Model), query) {
			result = append(result, value)
		}
	}
	return result
}

func supplyDeviceSummary(values []gin.H) gin.H {
	result := gin.H{"total": len(values), "low": 0, "uncertain": 0, "unknown": 0}
	for _, value := range values {
		if low, _ := value["low"].(bool); low {
			result["low"] = result["low"].(int) + 1
		}
		if confidence, _ := value["confidence"].(string); confidence == "uncertain" {
			result["uncertain"] = result["uncertain"].(int) + 1
		}
		if supplyValueUnknown(value["available_copies"]) {
			result["unknown"] = result["unknown"].(int) + 1
		}
	}
	return result
}

func supplyValueUnknown(value interface{}) bool {
	if value == nil {
		return true
	}
	if pointer, ok := value.(*int); ok {
		return pointer == nil
	}
	return false
}

func pageSlice[T any](values []T, page, pageSize int) []T {
	start := (page - 1) * pageSize
	if start >= len(values) {
		return []T{}
	}
	end := start + pageSize
	if end > len(values) {
		end = len(values)
	}
	return values[start:end]
}

func supplyPageMeta(total, page, pageSize int) gin.H {
	pages := 0
	if total > 0 {
		pages = (total + pageSize - 1) / pageSize
	}
	return gin.H{"total": total, "page": page, "page_size": pageSize, "pages": pages}
}

func mapValues(values map[string]gin.H) []gin.H {
	result := make([]gin.H, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}
	return result
}

func locationNameOrUnassigned(value string) string {
	if strings.TrimSpace(value) == "" {
		return "未设置位置"
	}
	return strings.TrimSpace(value)
}

type supplyProfileInput struct {
	TenantID            string `json:"tenant_id"`
	Model               string `json:"model" binding:"required"`
	Source              string `json:"source" binding:"required"`
	PaperCapacity       int    `json:"paper_capacity"`
	RibbonCapacity      int    `json:"ribbon_capacity"`
	PaperPerCopy        int    `json:"paper_per_copy"`
	RibbonPerCopy       int    `json:"ribbon_per_copy"`
	LowThresholdPercent int    `json:"low_threshold_percent"`
	Reason              string `json:"reason" binding:"required"`
	ExpectedRevision    int    `json:"expected_revision"`
}

func SaveSupplyProfile(c *gin.Context) {
	if !canManageSupplies(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input supplyProfileInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Model, input.Source, input.Reason = strings.TrimSpace(input.Model), strings.TrimSpace(input.Source), strings.TrimSpace(input.Reason)
	tenantID, ok := supplyTenantID(c, input.TenantID)
	if !ok || !supplySource(input.Source) || input.Model == "" || len(input.Model) > 100 || input.PaperCapacity <= 0 || input.RibbonCapacity <= 0 || input.PaperPerCopy <= 0 || input.RibbonPerCopy <= 0 || input.PaperPerCopy > input.PaperCapacity || input.RibbonPerCopy > input.RibbonCapacity || input.LowThresholdPercent < 0 || input.LowThresholdPercent > 100 || input.Reason == "" || len(input.Reason) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply profile fields"})
		return
	}
	var profile models.SupplyProfile
	if err := database.DB.Where("tenant_id = ? AND model = ? AND source = ?", tenantID, input.Model, input.Source).First(&profile).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read supply profile"})
		return
	}
	currentRevision := profile.Revision
	if profile.ID != "" && input.ExpectedRevision != currentRevision {
		c.JSON(http.StatusConflict, gin.H{"error": "Stale supply profile revision"})
		return
	}
	before := datatypes.JSON([]byte("null"))
	if profile.ID != "" {
		before, _ = json.Marshal(profile)
	}
	profile.TenantID, profile.Model, profile.Source = tenantID, input.Model, input.Source
	profile.PaperCapacity, profile.RibbonCapacity = input.PaperCapacity, input.RibbonCapacity
	profile.PaperPerCopy, profile.RibbonPerCopy = input.PaperPerCopy, input.RibbonPerCopy
	profile.LowThresholdPercent, profile.Revision = input.LowThresholdPercent, currentRevision+1
	profile.ActorID, profile.Reason = c.GetString("user_id"), input.Reason
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		if profile.ID == "" {
			if err := tx.Create(&profile).Error; err != nil {
				return err
			}
		} else if err := tx.Save(&profile).Error; err != nil {
			return err
		}
		after, _ := json.Marshal(profile)
		return tx.Create(&models.SupplyHistory{TenantID: tenantID, Model: profile.Model, Source: profile.Source, Action: "configure", ActorID: c.GetString("user_id"), Reason: input.Reason, Before: before, After: datatypes.JSON(after)}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save supply profile"})
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "supply_profile_saved", "success", profile.ID)
	c.JSON(http.StatusOK, profile)
}

type supplyStockInput struct {
	TenantID         string `json:"tenant_id"`
	LocationID       string `json:"location_id" binding:"required"`
	Model            string `json:"model" binding:"required"`
	Source           string `json:"source" binding:"required"`
	PaperDelta       int    `json:"paper_delta"`
	RibbonDelta      int    `json:"ribbon_delta"`
	Reason           string `json:"reason" binding:"required"`
	ExpectedRevision int    `json:"expected_revision"`
}

func AdjustSupplyStock(c *gin.Context) {
	if !canManageSupplies(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	var input supplyStockInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.TenantID, input.LocationID, input.Model, input.Source, input.Reason = strings.TrimSpace(input.TenantID), strings.TrimSpace(input.LocationID), strings.TrimSpace(input.Model), strings.TrimSpace(input.Source), strings.TrimSpace(input.Reason)
	tenantID, ok := supplyTenantID(c, input.TenantID)
	if !ok || input.LocationID == "" || input.Model == "" || len(input.Model) > 100 || !supplySource(input.Source) || input.Reason == "" || len(input.Reason) > 1000 || input.PaperDelta < -1000000 || input.PaperDelta > 1000000 || input.RibbonDelta < -1000000 || input.RibbonDelta > 1000000 || input.PaperDelta == 0 && input.RibbonDelta == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply stock fields"})
		return
	}
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		var station models.Station
		locationQuery := tx.Model(&models.Station{}).Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
		if input.LocationID == "unassigned" {
			locationQuery = locationQuery.Where("location IS NULL OR TRIM(location) = ''")
		} else {
			locationQuery = locationQuery.Where("location = ?", input.LocationID)
		}
		if err := locationQuery.First(&station).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return &supplyHTTPError{status: http.StatusNotFound, message: "Location not found"}
			}
			return err
		}
		var inventory models.SupplyInventory
		findErr := tx.Where("tenant_id = ? AND location_id = ? AND model = ? AND source = ?", tenantID, input.LocationID, input.Model, input.Source).First(&inventory).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		currentRevision := inventory.Revision
		if inventory.ID != "" && input.ExpectedRevision != currentRevision {
			return &supplyHTTPError{status: http.StatusConflict, message: "Stale supply inventory revision"}
		}
		before, _ := json.Marshal(inventory)
		paper, ribbon := inventory.Paper+input.PaperDelta, inventory.Ribbon+input.RibbonDelta
		if paper < 0 || ribbon < 0 {
			return &supplyHTTPError{status: http.StatusConflict, message: "Supply inventory cannot become negative"}
		}
		inventory.TenantID, inventory.LocationID, inventory.Model, inventory.Source = tenantID, input.LocationID, input.Model, input.Source
		inventory.Paper, inventory.Ribbon, inventory.Revision = paper, ribbon, currentRevision+1
		inventory.ActorID, inventory.Reason = c.GetString("user_id"), input.Reason
		if err := tx.Save(&inventory).Error; err != nil {
			return err
		}
		after, _ := json.Marshal(inventory)
		return tx.Create(&models.SupplyHistory{TenantID: tenantID, LocationID: input.LocationID, Model: input.Model, Source: input.Source, Action: "stock", ActorID: c.GetString("user_id"), Reason: input.Reason, Before: datatypes.JSON(before), After: datatypes.JSON(after)}).Error
	}); err != nil {
		writeSupplyError(c, err, "Failed to adjust supply inventory")
		return
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "supply_stock_adjusted", "success", input.LocationID+":"+input.Model)
	c.JSON(http.StatusOK, gin.H{"message": "Supply inventory adjusted"})
}

type supplyHTTPError struct {
	status  int
	message string
}

func (e *supplyHTTPError) Error() string { return e.message }

func writeSupplyError(c *gin.Context, err error, fallback string) {
	if typed, ok := err.(*supplyHTTPError); ok {
		c.JSON(typed.status, gin.H{"error": typed.message})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": fallback})
}

type supplyLoadInput struct {
	Source           string `json:"source" binding:"required"`
	Paper            int    `json:"paper"`
	Ribbon           int    `json:"ribbon"`
	Reason           string `json:"reason" binding:"required"`
	ExpectedRevision int    `json:"expected_revision"`
	QR               string `json:"qr"`
}

func SaveSupplyLoad(c *gin.Context) {
	if !canManageSupplies(c.GetString("user_role")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Access denied"})
		return
	}
	action := strings.TrimSpace(c.Param("action"))
	if action != "inspect" && action != "replace" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply action"})
		return
	}
	var input supplyLoadInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	input.Source, input.Reason = strings.TrimSpace(input.Source), strings.TrimSpace(input.Reason)
	input.QR = strings.TrimSpace(input.QR)
	if !supplySource(input.Source) || input.Paper < 0 || input.Paper > 1000000 || input.Ribbon < 0 || input.Ribbon > 1000000 || input.Paper == 0 && input.Ribbon == 0 || input.Reason == "" || len(input.Reason) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply load fields"})
		return
	}
	if err := ValidateFieldDeviceQR(c, c.Param("id"), input.QR); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		return
	}
	var saved models.SupplyLoad
	if err := database.DB.Transaction(func(tx *gorm.DB) error {
		var station models.Station
		query := stationScopeDB(c, "all")
		if err := query.Where("id = ? AND deleted_at IS NULL", strings.TrimSpace(c.Param("id"))).First(&station).Error; err != nil {
			return &supplyHTTPError{status: http.StatusNotFound, message: "Device not found"}
		}
		profile, err := supplyProfileFor(station.TenantID, station.Type, input.Source)
		if err != nil {
			return err
		}
		if profile == nil {
			return &supplyHTTPError{status: http.StatusBadRequest, message: "Configure a supply profile first"}
		}
		var previous models.SupplyLoad
		findErr := tx.Where("tenant_id = ? AND device_id = ? AND source = ?", station.TenantID, station.ID, input.Source).Order("revision DESC").First(&previous).Error
		if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
			return findErr
		}
		currentRevision := previous.Revision
		if previous.ID != "" && input.ExpectedRevision != currentRevision {
			return &supplyHTTPError{status: http.StatusConflict, message: "Stale supply load revision"}
		}
		if input.Paper > profile.PaperCapacity || input.Ribbon > profile.RibbonCapacity {
			return &supplyHTTPError{status: http.StatusBadRequest, message: "Supply load exceeds configured capacity"}
		}
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" {
			locationID = "unassigned"
		}
		if action == "replace" {
			var inventory models.SupplyInventory
			findInventory := tx.Where("tenant_id = ? AND location_id = ? AND model = ? AND source = ?", station.TenantID, locationID, station.Type, input.Source).First(&inventory).Error
			if findInventory != nil && !errors.Is(findInventory, gorm.ErrRecordNotFound) {
				return findInventory
			}
			if findInventory != nil || inventory.Paper < input.Paper || inventory.Ribbon < input.Ribbon {
				return &supplyHTTPError{status: http.StatusConflict, message: "Insufficient location inventory for replacement"}
			}
			beforeInventory, _ := json.Marshal(inventory)
			inventory.Paper -= input.Paper
			inventory.Ribbon -= input.Ribbon
			inventory.Revision++
			inventory.ActorID, inventory.Reason = c.GetString("user_id"), input.Reason
			if err := tx.Save(&inventory).Error; err != nil {
				return err
			}
			afterInventory, _ := json.Marshal(inventory)
			if err := tx.Create(&models.SupplyHistory{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, Model: station.Type, Source: input.Source, Action: "replace", ActorID: c.GetString("user_id"), Reason: input.Reason, Before: datatypes.JSON(beforeInventory), After: datatypes.JSON(afterInventory)}).Error; err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		saved = models.SupplyLoad{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, Model: station.Type, Source: input.Source, Paper: input.Paper, Ribbon: input.Ribbon, Revision: currentRevision + 1, Provenance: "manual", Confidence: "counted", ObservedAt: now, ActorID: c.GetString("user_id"), Reason: input.Reason}
		if err := tx.Create(&saved).Error; err != nil {
			return err
		}
		before, _ := json.Marshal(previous)
		after, _ := json.Marshal(saved)
		return tx.Create(&models.SupplyHistory{TenantID: station.TenantID, LocationID: locationID, DeviceID: station.ID, Model: station.Type, Source: input.Source, Action: action, ActorID: c.GetString("user_id"), Reason: input.Reason, Before: datatypes.JSON(before), After: datatypes.JSON(after)}).Error
	}); err != nil {
		writeSupplyError(c, err, "Failed to save supply load")
		return
	}
	c.JSON(http.StatusOK, saved)
}
