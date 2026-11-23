package api

import (
	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"github.com/gin-gonic/gin"
)

func SyncStorageAccounts(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	client, err := rustfsadmin.FromEnv(mqttprotocol.DomainID())
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if client == nil {
		c.JSON(409, gin.H{"error": "请先启用并保存账号同步设置"})
		return
	}
	result, err := mqttsync.SyncDevicePrincipals(c.Request.Context(), database.DB)
	if err != nil {
		c.JSON(502, gin.H{"error": err.Error(), "result": result})
		return
	}
	c.JSON(200, result)
}
