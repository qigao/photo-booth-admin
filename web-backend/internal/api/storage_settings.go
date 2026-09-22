package api

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
)

func GetStorageSettings(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	s, err := rustfsadmin.LoadSettings(database.ConfigDB)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to load storage settings"})
		return
	}
	c.JSON(200, gin.H{"enabled": s.Enabled, "endpoint": s.Endpoint, "access_key": s.AccessKey, "secret_configured": s.SecretKey != "", "timeout_seconds": s.TimeoutSeconds, "region": mqttprotocol.DomainID()})
}
func SaveStorageSettings(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var s rustfsadmin.Settings
	if err := c.ShouldBindJSON(&s); err != nil {
		c.JSON(400, gin.H{"error": "Invalid storage settings"})
		return
	}
	s, err := rustfsadmin.PrepareSettings(database.ConfigDB, mqttprotocol.DomainID(), s)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if s.Enabled {
		if err := ensureGalleryBucket(c, s); err != nil {
			c.JSON(502, gin.H{"error": err.Error()})
			return
		}
	}
	if err := rustfsadmin.SaveSettings(database.ConfigDB, mqttprotocol.DomainID(), s); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	GetStorageSettings(c)
}
func CheckStorageSettings(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	s, err := rustfsadmin.LoadSettings(database.ConfigDB)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to load storage settings"})
		return
	}
	client, err := s.Client(mqttprotocol.DomainID())
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err = client.Check(c.Request.Context()); err != nil {
		c.JSON(502, gin.H{"error": err.Error()})
		return
	}
	if err := ensureGalleryBucket(c, s); err != nil {
		c.JSON(502, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"message": "RustFS 管理接口连接检查通过，相册桶已就绪"})
}

func ensureGalleryBucket(c *gin.Context, s rustfsadmin.Settings) error {
	bucket := strings.TrimSpace(os.Getenv("S3_BUCKET"))
	if bucket == "" {
		return errors.New("S3_BUCKET is required to prepare the default bucket")
	}
	store, err := storage.NewS3Storage(storage.S3Config{
		Endpoint: s.Endpoint, Region: mqttprotocol.DomainID(),
		AccessKey: s.AccessKey, SecretKey: s.SecretKey, Bucket: bucket,
		Timeout: time.Duration(s.TimeoutSeconds) * time.Second,
		GetTTL:  time.Minute, PutTTL: time.Minute,
	})
	if err != nil {
		return err
	}
	return store.EnsureDefaultBucket(c.Request.Context())
}
func SyncStorageAccounts(c *gin.Context) {
	if !requireProviderConfigManager(c) {
		return
	}
	client, err := rustfsadmin.FromSettings(database.ConfigDB, mqttprotocol.DomainID())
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
