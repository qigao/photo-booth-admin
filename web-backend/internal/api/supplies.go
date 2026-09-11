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

func canManageSupplies(role string) bool { return role == "admin" || role == "super_admin" }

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
		"device_id": station.ID, "device_name": station.Name, "device_serial": station.Serial, "location_id": strings.TrimSpace(station.Location), "location_name": strings.TrimSpace(station.Location), "model": station.Type, "source": source,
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
	source := strings.TrimSpace(c.DefaultQuery("source", "device"))
	if !supplySource(source) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply source"})
		return
	}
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
	if err := stationQuery.Order("name ASC").Find(&stations).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply devices"})
		return
	}
	locations := map[string]gin.H{}
	devices := make([]gin.H, 0, len(stations))
	for _, station := range stations {
		if deviceFilter != "" && station.ID != deviceFilter {
			continue
		}
		if locationFilter != "" && strings.TrimSpace(station.Location) != locationFilter {
			continue
		}
		if modelFilter != "" && station.Type != modelFilter {
			continue
		}
		locationID := strings.TrimSpace(station.Location)
		if locationID == "" {
			locationID = "unassigned"
		}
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
		devices = append(devices, supplyDeviceResponse(station, source, profile, load, record))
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
	if err := inventoryQuery.Order("location_id ASC, model ASC").Find(&inventory).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply inventory"})
		return
	}
	profileQuery := database.DB.Model(&models.SupplyProfile{}).Where("source = ?", source)
	if tenantID != "" {
		profileQuery = profileQuery.Where("tenant_id = ?", tenantID)
	}
	var profiles []models.SupplyProfile
	if err := profileQuery.Order("model ASC").Find(&profiles).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply profiles"})
		return
	}
	historyQuery := database.DB.Model(&models.SupplyHistory{}).Where("source = ?", source)
	if tenantID != "" {
		historyQuery = historyQuery.Where("tenant_id = ?", tenantID)
	}
	if locationFilter != "" {
		historyQuery = historyQuery.Where("location_id = ?", locationFilter)
	}
	var history []models.SupplyHistory
	if err := historyQuery.Order("created_at DESC").Limit(200).Find(&history).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to fetch supply history"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"source": source, "locations": mapValues(locations), "devices": devices, "inventory": inventory, "profiles": profiles, "history": history, "contract_note": "Device observations are read from canonical Go device records; absent or partial observations remain unknown. Manual stock and load actions use revision checks."})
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
	if !supplySource(input.Source) || input.Paper < 0 || input.Paper > 1000000 || input.Ribbon < 0 || input.Ribbon > 1000000 || input.Paper == 0 && input.Ribbon == 0 || input.Reason == "" || len(input.Reason) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid supply load fields"})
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
