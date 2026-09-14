package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	configurationDefaultScope = "default"
	configurationMaxBytes     = 256 * 1024
)

type configurationDraftInput struct {
	ID         string          `json:"id"`
	TenantID   string          `json:"tenant_id"`
	LocationID string          `json:"location_id"`
	Source     string          `json:"source"`
	Config     json.RawMessage `json:"config"`
	Reason     string          `json:"reason"`
	Revision   int             `json:"revision"`
	Inherit    bool            `json:"inherit"`
}

type configurationPublishInput struct {
	Revision          int    `json:"revision"`
	ExpectedVersionID string `json:"expected_version_id"`
}

type configurationRollbackInput struct {
	TargetVersionID string `json:"target_version_id" binding:"required"`
}

func configurationSource(value string) (string, error) {
	source := strings.TrimSpace(value)
	if source == "" {
		source = models.ConfigurationSourceDevice
	}
	if source != models.ConfigurationSourceDevice && source != models.ConfigurationSourceSimulation {
		return "", errors.New("source must be device or simulation")
	}
	return source, nil
}

func configurationScopeKey(locationID string) string {
	locationID = strings.TrimSpace(locationID)
	if locationID == "" {
		return configurationDefaultScope
	}
	return locationID
}

func normalizeConfigurationJSON(raw json.RawMessage) (datatypes.JSON, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || len(trimmed) > configurationMaxBytes {
		return nil, errors.New("config must be a non-empty JSON object smaller than 256 KiB")
	}
	var value map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil || value == nil {
		return nil, errors.New("config must be a JSON object")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, errors.New("config could not be encoded")
	}
	return datatypes.JSON(encoded), nil
}

func configurationTenantID(c *gin.Context, requested string) string {
	if c.GetString("user_role") == "super_admin" && strings.TrimSpace(requested) != "" {
		return strings.TrimSpace(requested)
	}
	return strings.TrimSpace(GetTenantID(c))
}

func configurationTenantQuery(c *gin.Context, requested string) (*gorm.DB, string, error) {
	tenantID := configurationTenantID(c, requested)
	if tenantID != "" {
		var tenant models.Tenant
		if err := database.DB.Select("id").Where("id = ?", tenantID).First(&tenant).Error; err != nil {
			return nil, "", fmt.Errorf("operator not found: %w", err)
		}
		return database.DB.Where("tenant_id = ?", tenantID), tenantID, nil
	}
	if c.GetString("user_role") != "super_admin" {
		return nil, "", errors.New("operator context is required")
	}
	return database.DB, "", nil
}

func configurationLocationID(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func configurationDraftJSON(draft models.ConfigurationDraft) map[string]interface{} {
	return map[string]interface{}{
		"id": draft.ID, "tenant_id": draft.TenantID, "location_id": draft.LocationID,
		"scope_key": draft.ScopeKey, "source": draft.Source, "config": json.RawMessage(draft.Config),
		"revision": draft.Revision, "reason": draft.Reason, "inherit": draft.Inherit,
		"created_by": draft.CreatedBy, "updated_by": draft.UpdatedBy,
		"created_at": draft.CreatedAt, "updated_at": draft.UpdatedAt,
	}
}

func configurationVersionJSON(version models.ConfigurationVersion) map[string]interface{} {
	return map[string]interface{}{
		"id": version.ID, "tenant_id": version.TenantID, "location_id": version.LocationID,
		"scope_key": version.ScopeKey, "source": version.Source, "config": json.RawMessage(version.Config),
		"reason": version.Reason, "created_by": version.CreatedBy, "created_at": version.CreatedAt,
	}
}

func configurationBindingJSON(binding models.ConfigurationBinding) map[string]interface{} {
	return map[string]interface{}{
		"id": binding.ID, "tenant_id": binding.TenantID, "location_id": binding.LocationID,
		"scope_key": binding.ScopeKey, "source": binding.Source, "version_id": binding.VersionID,
		"created_by": binding.CreatedBy, "created_at": binding.CreatedAt, "updated_at": binding.UpdatedAt,
	}
}

func configurationDeploymentJSON(deployment models.ConfigurationDeployment) models.ConfigurationDeployment {
	return deployment
}

func affectedConfigurationStations(tx *gorm.DB, tenantID, locationID, source string) ([]models.Station, error) {
	query := tx.Where("tenant_id = ? AND deleted_at IS NULL", tenantID)
	if strings.TrimSpace(locationID) != "" {
		query = query.Where("location = ?", strings.TrimSpace(locationID))
	} else {
		var bindings []models.ConfigurationBinding
		if err := tx.Where("tenant_id = ? AND source = ? AND location_id IS NOT NULL", tenantID, source).Find(&bindings).Error; err != nil {
			return nil, err
		}
		// A default update affects only stations that inherit the default.
		for _, binding := range bindings {
			query = query.Where("location <> ? OR location IS NULL OR location = ''", binding.LocationID)
		}
	}
	var stations []models.Station
	if err := query.Order("id ASC").Find(&stations).Error; err != nil {
		return nil, err
	}
	return stations, nil
}

func configurationBinding(tx *gorm.DB, tenantID, source, scopeKey string) (models.ConfigurationBinding, error) {
	var binding models.ConfigurationBinding
	err := tx.Where("tenant_id = ? AND source = ? AND scope_key = ?", tenantID, source, scopeKey).First(&binding).Error
	return binding, err
}

func SaveConfigurationDraft(c *gin.Context) {
	var input configurationDraftInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	source, err := configurationSource(input.Source)
	if err != nil || strings.TrimSpace(input.Reason) == "" || len(strings.TrimSpace(input.Reason)) > 1000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid configuration draft fields"})
		return
	}
	config, err := normalizeConfigurationJSON(input.Config)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	tenantID := configurationTenantID(c, input.TenantID)
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id is required"})
		return
	}
	locationID := strings.TrimSpace(input.LocationID)
	scopeKey := configurationScopeKey(locationID)
	var draft models.ConfigurationDraft
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if input.ID != "" {
			if err := tx.Where("id = ? AND tenant_id = ?", strings.TrimSpace(input.ID), tenantID).First(&draft).Error; err != nil {
				return &configurationHTTPError{status: http.StatusNotFound, message: "Configuration draft not found"}
			}
			if input.Revision != draft.Revision || draft.Source != source || draft.ScopeKey != scopeKey {
				return &configurationHTTPError{status: http.StatusConflict, message: "Configuration draft revision or scope conflict"}
			}
			draft.Config = config
			draft.Reason = strings.TrimSpace(input.Reason)
			draft.Inherit = input.Inherit
			draft.Revision++
			draft.UpdatedBy = c.GetString("user_id")
			return tx.Save(&draft).Error
		}
		draft = models.ConfigurationDraft{
			TenantID: tenantID, LocationID: configurationLocationID(locationID), ScopeKey: scopeKey,
			Source: source, Config: config, Revision: models.ConfigurationDraftRevisionInitial,
			Reason: strings.TrimSpace(input.Reason), Inherit: input.Inherit,
			CreatedBy: c.GetString("user_id"), UpdatedBy: c.GetString("user_id"),
		}
		return tx.Create(&draft).Error
	})
	if err != nil {
		writeConfigurationError(c, err, "Failed to save configuration draft")
		return
	}
	status := http.StatusCreated
	if input.ID != "" {
		status = http.StatusOK
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "configuration_draft_saved", "success", draft.ID)
	c.JSON(status, configurationDraftJSON(draft))
}

func ListConfiguration(c *gin.Context) {
	query, _, err := configurationTenantQuery(c, c.Query("tenant_id"))
	if err != nil {
		writeConfigurationError(c, err, "Failed to resolve operator")
		return
	}
	source, err := configurationSource(c.DefaultQuery("source", models.ConfigurationSourceDevice))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var drafts []models.ConfigurationDraft
	var versions []models.ConfigurationVersion
	var bindings []models.ConfigurationBinding
	var deployments []models.ConfigurationDeployment
	var stations []models.Station
	pagination := gin.H{}
	load := func(name string, scoped *gorm.DB, order string, destination interface{}, defaultSize int) bool {
		page, pageSize := boundedNamedPageQuery(c, name, defaultSize, 100)
		var total int64
		if err := scoped.Count(&total).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count configuration " + name})
			return false
		}
		if err := scoped.Order(order).Offset((page - 1) * pageSize).Limit(pageSize).Find(destination).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load configuration " + name})
			return false
		}
		pagination[name] = gin.H{"total": total, "page": page, "page_size": pageSize, "pages": paginationPages(total, pageSize)}
		return true
	}
	if !load("drafts", query.Session(&gorm.Session{}).Model(&models.ConfigurationDraft{}).Where("source = ?", source), "updated_at DESC, id DESC", &drafts, 20) ||
		!load("versions", query.Session(&gorm.Session{}).Model(&models.ConfigurationVersion{}).Where("source = ?", source), "created_at DESC, id DESC", &versions, 20) ||
		!load("bindings", query.Session(&gorm.Session{}).Model(&models.ConfigurationBinding{}).Where("source = ?", source), "updated_at DESC, id DESC", &bindings, 20) ||
		!load("deployments", query.Session(&gorm.Session{}).Model(&models.ConfigurationDeployment{}).Where("source = ?", source), "created_at DESC, id DESC", &deployments, 20) ||
		!load("devices", query.Session(&gorm.Session{}).Model(&models.Station{}).Where("deleted_at IS NULL"), "name ASC, id ASC", &stations, 100) {
		return
	}
	serializedDrafts := make([]map[string]interface{}, 0, len(drafts))
	for _, draft := range drafts {
		serializedDrafts = append(serializedDrafts, configurationDraftJSON(draft))
	}
	serializedVersions := make([]map[string]interface{}, 0, len(versions))
	for _, version := range versions {
		serializedVersions = append(serializedVersions, configurationVersionJSON(version))
	}
	serializedBindings := make([]map[string]interface{}, 0, len(bindings))
	for _, binding := range bindings {
		serializedBindings = append(serializedBindings, configurationBindingJSON(binding))
	}
	c.JSON(http.StatusOK, gin.H{"source": source, "drafts": serializedDrafts, "versions": serializedVersions, "bindings": serializedBindings, "deployments": deployments, "devices": stations, "pagination": pagination})
}

func PreviewConfigurationDraft(c *gin.Context) {
	query, tenantID, err := configurationTenantQuery(c, c.Query("tenant_id"))
	if err != nil {
		writeConfigurationError(c, err, "Failed to resolve operator")
		return
	}
	var draft models.ConfigurationDraft
	if err := query.Where("id = ?", strings.TrimSpace(c.Param("id"))).First(&draft).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Configuration draft not found"})
		return
	}
	if tenantID == "" {
		tenantID = draft.TenantID
		query = database.DB.Where("tenant_id = ?", tenantID)
	}
	current, err := configurationBinding(query, tenantID, draft.Source, draft.ScopeKey)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load configuration binding"})
		return
	}
	var before interface{}
	if current.ID != "" {
		var version models.ConfigurationVersion
		if err := database.DB.Where("id = ? AND tenant_id = ?", current.VersionID, tenantID).First(&version).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Published configuration version not found"})
			return
		}
		before = json.RawMessage(version.Config)
	}
	stations, err := affectedConfigurationStations(query, tenantID, configurationDraftLocationID(draft), draft.Source)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to calculate configuration impact"})
		return
	}
	devicesPage, devicesPageSize := boundedNamedPageQuery(c, "devices", 20, 100)
	devicesTotal := int64(len(stations))
	start := (devicesPage - 1) * devicesPageSize
	if start > len(stations) {
		start = len(stations)
	}
	end := start + devicesPageSize
	if end > len(stations) {
		end = len(stations)
	}
	c.JSON(http.StatusOK, gin.H{
		"draft": configurationDraftJSON(draft), "expected_version_id": nullIfEmpty(current.VersionID), "before": before, "after": json.RawMessage(draft.Config),
		"devices":            stations[start:end],
		"devices_pagination": gin.H{"total": devicesTotal, "page": devicesPage, "page_size": devicesPageSize, "pages": paginationPages(devicesTotal, devicesPageSize)},
	})
}

func PublishConfigurationDraft(c *gin.Context) {
	var input configurationPublishInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if input.Revision < 1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "revision is required"})
		return
	}
	query, tenantID, err := configurationTenantQuery(c, c.Query("tenant_id"))
	if err != nil {
		writeConfigurationError(c, err, "Failed to resolve operator")
		return
	}
	var draft models.ConfigurationDraft
	if err := query.Where("id = ?", strings.TrimSpace(c.Param("id"))).First(&draft).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Configuration draft not found"})
		return
	}
	if tenantID == "" {
		tenantID = draft.TenantID
		query = database.DB.Where("tenant_id = ?", tenantID)
	}
	if draft.Revision != input.Revision {
		c.JSON(http.StatusConflict, gin.H{"error": "Configuration draft revision conflict"})
		return
	}
	var version models.ConfigurationVersion
	var deployments []models.ConfigurationDeployment
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if draft.Inherit {
			if draft.LocationID == nil {
				return &configurationHTTPError{status: http.StatusBadRequest, message: "Only location overrides can inherit the default"}
			}
			defaultBinding, bindingErr := configurationBinding(tx, tenantID, draft.Source, configurationDefaultScope)
			if bindingErr != nil {
				return &configurationHTTPError{status: http.StatusConflict, message: "A published default configuration is required for inheritance"}
			}
			var defaultVersion models.ConfigurationVersion
			if err := tx.Where("id = ? AND tenant_id = ?", defaultBinding.VersionID, tenantID).First(&defaultVersion).Error; err != nil {
				return &configurationHTTPError{status: http.StatusConflict, message: "Published default configuration is unavailable"}
			}
			if !bytes.Equal([]byte(draft.Config), []byte(defaultVersion.Config)) {
				return &configurationHTTPError{status: http.StatusConflict, message: "The default configuration changed; refresh the inherit draft before publishing"}
			}
			draft.Config = append(datatypes.JSON(nil), defaultVersion.Config...)
		}
		current, bindingErr := configurationBinding(tx, tenantID, draft.Source, draft.ScopeKey)
		if bindingErr != nil && !errors.Is(bindingErr, gorm.ErrRecordNotFound) {
			return bindingErr
		}
		if current.VersionID != strings.TrimSpace(input.ExpectedVersionID) {
			return &configurationHTTPError{status: http.StatusConflict, message: "Configuration binding changed; refresh before publishing"}
		}
		bindingVersionID := ""
		version = models.ConfigurationVersion{TenantID: tenantID, LocationID: draft.LocationID, ScopeKey: draft.ScopeKey, Source: draft.Source, Config: append(datatypes.JSON(nil), draft.Config...), Reason: draft.Reason, CreatedBy: c.GetString("user_id")}
		if err := tx.Create(&version).Error; err != nil {
			return err
		}
		if draft.Inherit {
			if draft.LocationID == nil {
				return &configurationHTTPError{status: http.StatusBadRequest, message: "Only location overrides can inherit the default"}
			}
			defaultBinding, err := configurationBinding(tx, tenantID, draft.Source, configurationDefaultScope)
			if err != nil {
				return &configurationHTTPError{status: http.StatusConflict, message: "A published default configuration is required for inheritance"}
			}
			if err := tx.Where("tenant_id = ? AND source = ? AND scope_key = ?", tenantID, draft.Source, draft.ScopeKey).Delete(&models.ConfigurationBinding{}).Error; err != nil {
				return err
			}
			bindingVersionID = defaultBinding.VersionID
		} else {
			binding := models.ConfigurationBinding{TenantID: tenantID, LocationID: draft.LocationID, ScopeKey: draft.ScopeKey, Source: draft.Source, VersionID: version.ID, CreatedBy: c.GetString("user_id")}
			if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "source"}, {Name: "scope_key"}}, DoUpdates: clause.AssignmentColumns([]string{"location_id", "version_id", "created_by", "updated_at"})}).Create(&binding).Error; err != nil {
				return err
			}
			bindingVersionID = version.ID
		}
		stations, err := affectedConfigurationStations(tx, tenantID, configurationDraftLocationID(draft), draft.Source)
		if err != nil {
			return err
		}
		for _, station := range stations {
			deployment := models.ConfigurationDeployment{TenantID: tenantID, LocationID: strings.TrimSpace(station.Location), DeviceID: station.ID, Source: draft.Source, VersionID: version.ID, BindingVersionID: bindingVersionID, Kind: "publish", Status: models.ConfigurationDeploymentQueued, OperationID: uuid.NewString(), CreatedBy: c.GetString("user_id")}
			if err := tx.Create(&deployment).Error; err != nil {
				return err
			}
			deployments = append(deployments, deployment)
		}
		return tx.Delete(&draft).Error
	})
	if err != nil {
		writeConfigurationError(c, err, "Failed to publish configuration")
		return
	}
	var configValue interface{}
	if err := json.Unmarshal(version.Config, &configValue); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Published configuration is invalid"})
		return
	}
	for index := range deployments {
		deployment := &deployments[index]
		payload := map[string]interface{}{"id": deployment.OperationID, "deployment_id": deployment.ID, "config_version_id": version.ID, "source": version.Source, "config": configValue}
		envelope, dispatchErr := buildStationCommandEnvelope(deployment.DeviceID, "config_update", payload)
		if dispatchErr == nil {
			dispatchErr = publishStationCommand(tenantID, deployment.DeviceID, envelope)
		}
		if dispatchErr == nil {
			deployment.Status = models.ConfigurationDeploymentSent
		} else {
			deployment.Status, deployment.Message = models.ConfigurationDeploymentFailed, dispatchErr.Error()
		}
		_ = database.DB.Model(&models.ConfigurationDeployment{}).Where("id = ?", deployment.ID).Updates(map[string]interface{}{"status": deployment.Status, "message": deployment.Message, "updated_at": gorm.Expr("CURRENT_TIMESTAMP")}).Error
	}
	LogSecurityEvent(c, c.GetString("user_id"), "", tenantID, "configuration_published", "success", version.ID)
	c.JSON(http.StatusOK, gin.H{"version": configurationVersionJSON(version), "deployments": deployments})
}

func RetryConfigurationDeployment(c *gin.Context) {
	configurationDeploymentAction(c, "retry", "")
}

func RollbackConfigurationDeployment(c *gin.Context) {
	var input configurationRollbackInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	configurationDeploymentAction(c, "rollback", strings.TrimSpace(input.TargetVersionID))
}

func configurationDeploymentAction(c *gin.Context, kind, targetVersionID string) {
	query, tenantID, err := configurationTenantQuery(c, c.Query("tenant_id"))
	if err != nil {
		writeConfigurationError(c, err, "Failed to resolve operator")
		return
	}
	var previous models.ConfigurationDeployment
	if err := query.Where("id = ?", strings.TrimSpace(c.Param("id"))).First(&previous).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Configuration deployment not found"})
		return
	}
	if tenantID == "" {
		tenantID = previous.TenantID
	}
	if previous.Status == models.ConfigurationDeploymentApplied && kind == "retry" {
		c.JSON(http.StatusConflict, gin.H{"error": "Applied deployment does not need retry"})
		return
	}
	versionID := previous.VersionID
	if targetVersionID != "" {
		var target models.ConfigurationVersion
		if err := database.DB.Where("id = ? AND tenant_id = ? AND source = ?", targetVersionID, tenantID, previous.Source).First(&target).Error; err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": "Rollback target is not a published configuration version"})
			return
		}
		versionID = target.ID
	}
	var version models.ConfigurationVersion
	if err := database.DB.Where("id = ? AND tenant_id = ?", versionID, tenantID).First(&version).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Configuration version not found"})
		return
	}
	var configValue interface{}
	if err := json.Unmarshal(version.Config, &configValue); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Configuration version is invalid"})
		return
	}
	deployment := models.ConfigurationDeployment{TenantID: tenantID, LocationID: previous.LocationID, DeviceID: previous.DeviceID, Source: previous.Source, VersionID: versionID, BindingVersionID: previous.BindingVersionID, Kind: kind, Status: models.ConfigurationDeploymentQueued, CreatedBy: c.GetString("user_id")}
	if err := database.DB.Create(&deployment).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create configuration deployment"})
		return
	}
	envelope, dispatchErr := buildStationCommandEnvelope(deployment.DeviceID, "config_update", map[string]interface{}{"id": deployment.OperationID, "deployment_id": deployment.ID, "config_version_id": version.ID, "source": version.Source, "config": configValue, "rollback": kind == "rollback"})
	if dispatchErr == nil {
		dispatchErr = publishStationCommand(tenantID, deployment.DeviceID, envelope)
	}
	if dispatchErr == nil {
		deployment.Status = models.ConfigurationDeploymentSent
	} else {
		deployment.Status, deployment.Message = models.ConfigurationDeploymentFailed, dispatchErr.Error()
	}
	database.DB.Model(&models.ConfigurationDeployment{}).Where("id = ?", deployment.ID).Updates(map[string]interface{}{"status": deployment.Status, "message": deployment.Message})
	c.JSON(http.StatusOK, deployment)
}

type configurationHTTPError struct {
	status  int
	message string
}

func (e *configurationHTTPError) Error() string { return e.message }

func writeConfigurationError(c *gin.Context, err error, fallback string) {
	status, message := http.StatusInternalServerError, fallback
	var apiErr *configurationHTTPError
	if errors.As(err, &apiErr) {
		status, message = apiErr.status, apiErr.message
	} else if strings.Contains(err.Error(), "operator context") || strings.Contains(err.Error(), "operator not found") {
		status, message = http.StatusBadRequest, err.Error()
	}
	c.JSON(status, gin.H{"error": message})
}

func nullIfEmpty(value string) interface{} {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

func configurationDraftLocationID(draft models.ConfigurationDraft) string {
	if draft.LocationID == nil {
		return ""
	}
	return *draft.LocationID
}

func configurationDeploymentStatusRank(status string) int {
	switch status {
	case models.ConfigurationDeploymentQueued:
		return 1
	case models.ConfigurationDeploymentSent:
		return 2
	case models.ConfigurationDeploymentAcknowledged:
		return 3
	case models.ConfigurationDeploymentApplied:
		return 4
	default:
		return 5
	}
}

func reconcileConfigurationDeploymentTx(tx *gorm.DB, command models.DeviceCommandOutbox, status, resultMessageID, message string) error {
	if command.Kind != "config_update" {
		return nil
	}
	var deployment models.ConfigurationDeployment
	if err := tx.Where("operation_id = ? AND tenant_id = ? AND device_id = ?", command.OperationID, command.TenantID, command.DeviceID).First(&deployment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if deployment.Status == models.ConfigurationDeploymentApplied {
		return nil
	}
	next := models.ConfigurationDeploymentFailed
	switch status {
	case "syncing":
		next = models.ConfigurationDeploymentAcknowledged
	case "applied":
		next = models.ConfigurationDeploymentApplied
	}
	if configurationDeploymentStatusRank(next) < configurationDeploymentStatusRank(deployment.Status) && deployment.Status != models.ConfigurationDeploymentFailed {
		return nil
	}
	updates := map[string]interface{}{"status": next, "last_event_message_id": resultMessageID}
	if strings.TrimSpace(message) != "" {
		updates["message"] = strings.TrimSpace(message)
	}
	return tx.Model(&deployment).Updates(updates).Error
}
