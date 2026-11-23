package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

type mqttDeviceACLTemplateSettings struct {
	StationTemplate   string `json:"station_template"`
	PrinterTemplate   string `json:"printer_template"`
	InheritedStation  string `json:"inherited_station_template"`
	InheritedPrinter  string `json:"inherited_printer_template"`
	Template          string `json:"template"`
	Source            string `json:"source"`
	PendingPrincipals int64  `json:"pending_principals"`
}

type flowieManagementConfigResponse struct {
	ControlEndpoint              string `json:"control_endpoint"`
	ManagementRPCEndpoint        string `json:"management_rpc_endpoint"`
	BusinessDomain               string `json:"business_domain"`
	ManagementPrincipal          string `json:"management_principal"`
	ManagementPasswordConfigured bool   `json:"management_password_configured"`
}

func UpdateFlowieManagementConfig(c *gin.Context) {
	var request struct {
		ControlEndpoint       string `json:"control_endpoint"`
		ManagementRPCEndpoint string `json:"management_rpc_endpoint"`
		BusinessDomain        string `json:"business_domain"`
		ManagementPrincipal   string `json:"management_principal"`
		ManagementPassword    string `json:"management_password"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	config, err := flowieconfig.Save(database.ConfigDB, flowieconfig.Update{
		ControlEndpoint:       request.ControlEndpoint,
		ManagementRPCEndpoint: request.ManagementRPCEndpoint,
		BusinessDomain:        request.BusinessDomain,
		ManagementPrincipal:   request.ManagementPrincipal,
		ManagementPassword:    request.ManagementPassword,
	})
	if err != nil {
		if errors.Is(err, flowieconfig.ErrInvalidConfig) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save Flowie management config"})
		return
	}
	if err := flowieconfig.ApplyRuntime(config); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to activate Flowie management config"})
		return
	}

	if database.DB != nil {
		metadata, _ := json.Marshal(map[string]any{
			"control_endpoint":        config.ControlEndpoint,
			"management_rpc_endpoint": config.ManagementRPCEndpoint,
			"business_domain":         config.BusinessDomain,
			"management_principal":    config.ManagementPrincipal,
			"password_changed":        strings.TrimSpace(request.ManagementPassword) != "",
		})
		LogSecurityEvent(c, "", "", "", "flowie_management_config_updated", "success", string(metadata))
	}
	c.JSON(http.StatusOK, gin.H{"management_config": flowieManagementConfigResponse{
		ControlEndpoint:              config.ControlEndpoint,
		ManagementRPCEndpoint:        config.ManagementRPCEndpoint,
		BusinessDomain:               config.BusinessDomain,
		ManagementPrincipal:          config.ManagementPrincipal,
		ManagementPasswordConfigured: config.PasswordConfigured,
	}})
}

func GetMQTTServiceAccountStatus(c *gin.Context) {
	broker, err := messaging.SavedMQTTBrokerEndpoint(database.ConfigDB)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT broker config"})
		return
	}
	status := mqttsync.GetBackendServiceAccountStatus(c.Request.Context(), database.DB, backendMQTTConnected())
	c.JSON(http.StatusOK, gin.H{
		"service_account":            status,
		"broker_endpoint":            messaging.GlobalMQTT.BrokerEndpoint(),
		"configured_broker_endpoint": broker,
		"mqtt_status":                messaging.GlobalMQTT.ReadinessStatus(),
	})
}

func UpdateMQTTBroker(c *gin.Context) {
	var request struct {
		Endpoint *string `json:"endpoint"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.Endpoint == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if err := messaging.SaveMQTTBrokerEndpoint(database.ConfigDB, *request.Endpoint); err != nil {
		if errors.Is(err, messaging.ErrInvalidMQTTBroker) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save MQTT broker config"})
		return
	}
	LogSecurityEvent(c, "", "", "", "mqtt_broker_config_updated", "success", "")
	c.Status(http.StatusNoContent)
}

func SyncMQTTServiceAccount(c *gin.Context) {
	status, err := mqttsync.SyncBackendServiceAccount(c.Request.Context(), database.DB)
	status.BackendMQTTConnected = backendMQTTConnected()
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":           "Failed to sync backend MQTT service account",
			"details":         err.Error(),
			"service_account": status,
		})
		return
	}
	if err := StartStationStatusConsumer(); err != nil {
		status.Error = err.Error()
		c.JSON(http.StatusBadGateway, gin.H{
			"error":           "Backend MQTT account synced, but subscriptions failed to refresh",
			"details":         err.Error(),
			"service_account": status,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"service_account": status})
}

func ReconnectMQTTService(c *gin.Context) {
	if messaging.GlobalMQTT == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MQTT service unavailable"})
		return
	}
	if err := messaging.GlobalMQTT.Reconnect(); err != nil {
		status := mqttsync.GetBackendServiceAccountStatus(c.Request.Context(), database.DB, backendMQTTConnected())
		c.JSON(http.StatusBadGateway, gin.H{
			"error":           "Failed to reconnect backend MQTT",
			"details":         err.Error(),
			"service_account": status,
		})
		return
	}
	status := mqttsync.GetBackendServiceAccountStatus(c.Request.Context(), database.DB, backendMQTTConnected())
	c.JSON(http.StatusOK, gin.H{"service_account": status})
}

func GetMQTTServiceAccountPolicy(c *gin.Context) {
	settings, err := mqttsync.LoadBackendServicePolicy(database.ConfigDB, flowieconfig.CurrentBusinessDomain())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load MQTT service account policy", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"service_account_policy": settings})
}

func UpdateMQTTServiceAccountPolicy(c *gin.Context) {
	policy, ok := decodeMQTTServiceAccountPolicy(c)
	if !ok {
		return
	}
	domainID := flowieconfig.CurrentBusinessDomain()
	if err := mqttsync.SaveBackendServicePolicy(database.ConfigDB, domainID, policy); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid MQTT service account policy", "details": err.Error()})
		return
	}
	settings, err := mqttsync.LoadBackendServicePolicy(database.ConfigDB, domainID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "MQTT service account policy was saved but could not be loaded", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"service_account_policy": settings})
}

func DryRunMQTTServiceAccountPolicy(c *gin.Context) {
	policy, ok := decodeMQTTServiceAccountPolicy(c)
	if !ok {
		return
	}
	settings, err := mqttsync.PreviewBackendServicePolicy(flowieconfig.CurrentBusinessDomain(), policy)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid MQTT service account policy", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"service_account_policy": settings})
}

func decodeMQTTServiceAccountPolicy(c *gin.Context) (mqttsync.BackendServicePolicy, bool) {
	var policy mqttsync.BackendServicePolicy
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return mqttsync.BackendServicePolicy{}, false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return mqttsync.BackendServicePolicy{}, false
	}
	return policy, true
}

func GetMQTTDeviceACLTemplate(c *gin.Context) {
	settings, err := currentMQTTDeviceACLTemplateSettings()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load device ACL template", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"acl_template": settings})
}

func UpdateMQTTDeviceACLTemplate(c *gin.Context) {
	var input struct {
		Template *string `json:"template"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Template == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	templateText := *input.Template
	if err := mqttsync.ValidateDeviceACLTemplate(templateText); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid device ACL template", "details": err.Error()})
		return
	}
	previous := database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey)
	if templateText == "" {
		if err := database.ConfigDB.Where("key = ?", mqttsync.DeviceACLTemplateConfigKey).Delete(&models.SystemConfig{}).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear device ACL template"})
			return
		}
	} else {
		cfg := models.SystemConfig{Key: mqttsync.DeviceACLTemplateConfigKey, Value: templateText}
		if err := database.ConfigDB.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).Create(&cfg).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save device ACL template"})
			return
		}
	}
	if err := mqttsync.SetDeviceACLTemplateOverride(templateText); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Device ACL template was saved but runtime activation failed", "details": err.Error()})
		return
	}
	if previous != templateText {
		if _, err := mqttsync.MarkDevicePrincipalsPending(database.DB); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Device ACL template was saved but principals could not be marked pending", "details": err.Error()})
			return
		}
	}
	settings, err := currentMQTTDeviceACLTemplateSettings()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Device ACL template was saved but status could not be loaded", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"acl_template": settings})
}

func DryRunMQTTDeviceACLTemplate(c *gin.Context) {
	var input struct {
		Template *string `json:"template"`
	}
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Template == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}
	result, err := mqttsync.DryRunDeviceACLTemplate(c.Request.Context(), database.DB, *input.Template)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, mqttsync.ErrFlowieUnavailable) {
			status = http.StatusServiceUnavailable
		}
		c.JSON(status, gin.H{"error": "Device ACL template dry-run failed", "details": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dry_run": result})
}

func SyncMQTTDeviceACLTemplate(c *gin.Context) {
	result, err := mqttsync.SyncDevicePrincipals(c.Request.Context(), database.DB)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Some device MQTT principals failed to sync", "details": err.Error(), "result": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"result": result})
}

func currentMQTTDeviceACLTemplateSettings() (mqttDeviceACLTemplateSettings, error) {
	pending, err := mqttsync.PendingDevicePrincipalCount(database.DB)
	if err != nil {
		return mqttDeviceACLTemplateSettings{}, err
	}
	station, printer := mqttsync.EffectiveDeviceACLTemplates()
	inheritedStation, inheritedPrinter := mqttsync.InheritedDeviceACLTemplates()
	return mqttDeviceACLTemplateSettings{
		StationTemplate: station, PrinterTemplate: printer,
		InheritedStation: inheritedStation, InheritedPrinter: inheritedPrinter,
		Template:          database.GetConfigValue(mqttsync.DeviceACLTemplateConfigKey),
		Source:            mqttsync.DeviceACLTemplateSource(),
		PendingPrincipals: pending,
	}, nil
}

func backendMQTTConnected() bool {
	return messaging.GlobalMQTT != nil && messaging.GlobalMQTT.IsConnected()
}
