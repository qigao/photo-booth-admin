package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/gin-gonic/gin"
)

func GetMQTTServiceAccountStatus(c *gin.Context) {
	status := mqttsync.GetBackendServiceAccountStatus(c.Request.Context(), database.DB, backendMQTTConnected())
	c.JSON(http.StatusOK, gin.H{"service_account": status})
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

func SyncMQTTDeviceACLTemplate(c *gin.Context) {
	result, err := mqttsync.SyncDevicePrincipals(c.Request.Context(), database.DB)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "Some device MQTT principals failed to sync", "details": err.Error(), "result": result})
		return
	}
	c.JSON(http.StatusOK, gin.H{"result": result})
}

func backendMQTTConnected() bool {
	return messaging.GlobalMQTT != nil && messaging.GlobalMQTT.IsConnected()
}
