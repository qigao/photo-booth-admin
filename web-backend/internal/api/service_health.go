package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const serviceHealthTimeout = 8 * time.Second

type serviceHealthState struct {
	Status string `json:"status"`
	Code   string `json:"code"`
}

type serviceHealthProbe struct {
	service string
	run     func(context.Context) serviceHealthState
}

type ServiceHealthHandler struct {
	probes []serviceHealthProbe
}

func NewServiceHealthHandler(store *storage.S3Storage) *ServiceHealthHandler {
	return &ServiceHealthHandler{
		probes: []serviceHealthProbe{
			{"database", func(ctx context.Context) serviceHealthState { return checkDatabaseHealth(ctx, database.DB) }},
			{"mqtt", checkMQTTHealth},
			{"s3", func(ctx context.Context) serviceHealthState { return checkS3Health(ctx, store) }},
			{"rustfs", checkRustFSHealth},
		},
	}
}

func (h *ServiceHealthHandler) probe(service string) func(context.Context) serviceHealthState {
	for _, candidate := range h.probes {
		if candidate.service == service {
			return candidate.run
		}
	}
	return nil
}

func (h *ServiceHealthHandler) History(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	service := c.Query("service")
	if service != "" && h.probe(service) == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未知服务"})
		return
	}
	services := make([]string, 0, len(h.probes))
	for _, probe := range h.probes {
		if service == "" || probe.service == service {
			services = append(services, probe.service)
		}
	}
	results := make([]models.ServiceHealthCheck, 0, len(services))
	ctx, cancel := context.WithTimeout(c.Request.Context(), serviceHealthTimeout)
	defer cancel()
	if database.DB == nil || database.DB.WithContext(ctx).Find(&results, "service IN ?", services).Error != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "无法读取服务检查历史"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"services": results})
}

func (h *ServiceHealthHandler) Check(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	service := c.Query("service")
	if service == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择服务"})
		return
	}
	probe := h.probe(service)
	if probe == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未知服务"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), serviceHealthTimeout)
	state := probe(ctx)
	cancel()
	if c.Request.Context().Err() != nil {
		return
	}
	checkedAt := time.Now().UTC()
	sample := models.ServiceHealthCheck{Service: service, Status: state.Status, Code: state.Code, CheckedAt: checkedAt}
	if sample.Status == "ok" {
		sample.LastOKAt = &checkedAt
	}
	recordCtx, cancelRecord := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancelRecord()
	record := sample
	err := saveServiceHealthCheck(recordCtx, database.DB, &record)
	if err != nil {
		log.Printf("failed to store service health result for %s: %v", service, err)
		sample.LastOKAt = nil
		c.JSON(http.StatusMultiStatus, gin.H{"services": []models.ServiceHealthCheck{sample}, "recorded": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"services": []models.ServiceHealthCheck{record}, "recorded": true})
}

func saveServiceHealthCheck(ctx context.Context, db *gorm.DB, sample *models.ServiceHealthCheck) error {
	if db == nil {
		return errors.New("application database unavailable")
	}
	// Older results can still contribute a successful time if a newer check failed.
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "service"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"status":     gorm.Expr("CASE WHEN excluded.checked_at >= service_health_checks.checked_at THEN excluded.status ELSE service_health_checks.status END"),
			"code":       gorm.Expr("CASE WHEN excluded.checked_at >= service_health_checks.checked_at THEN excluded.code ELSE service_health_checks.code END"),
			"checked_at": gorm.Expr("CASE WHEN excluded.checked_at >= service_health_checks.checked_at THEN excluded.checked_at ELSE service_health_checks.checked_at END"),
			"last_ok_at": gorm.Expr("CASE WHEN excluded.last_ok_at IS NOT NULL AND (service_health_checks.last_ok_at IS NULL OR excluded.last_ok_at > service_health_checks.last_ok_at) THEN excluded.last_ok_at ELSE service_health_checks.last_ok_at END"),
		}),
	}, clause.Returning{}).Create(sample).Error
}

func checkDatabaseHealth(ctx context.Context, db *gorm.DB) serviceHealthState {
	if db != nil {
		handle, err := db.DB()
		if err == nil && handle.PingContext(ctx) == nil {
			return serviceHealthState{"ok", "database_connected"}
		}
	}
	return serviceHealthState{"failed", "database_unavailable"}
}

func checkMQTTHealth(context.Context) serviceHealthState {
	switch messaging.GlobalMQTT.ReadinessStatus() {
	case "connected":
		return serviceHealthState{"ok", "mqtt_ready"}
	case "subscribing":
		return serviceHealthState{"degraded", "mqtt_subscribing"}
	case "subscription_failed":
		return serviceHealthState{"failed", "mqtt_subscription_failed"}
	default:
		return serviceHealthState{"failed", "mqtt_disconnected"}
	}
}

func checkS3Health(ctx context.Context, store *storage.S3Storage) serviceHealthState {
	if store == nil {
		return serviceHealthState{"disabled", "s3_not_configured"}
	}
	err := store.CheckAccess(ctx)
	if err == nil {
		return serviceHealthState{"ok", "s3_accessible"}
	}
	switch serviceHTTPStatus(err) {
	case http.StatusUnauthorized, http.StatusForbidden:
		return serviceHealthState{"failed", "s3_access_denied"}
	default:
		return serviceHealthState{"failed", "s3_check_failed"}
	}
}

func checkRustFSHealth(ctx context.Context) serviceHealthState {
	client, err := rustfsadmin.FromEnv(mqttprotocol.DomainID())
	if err != nil {
		return serviceHealthState{"failed", "rustfs_configuration_invalid"}
	}
	if client == nil {
		return serviceHealthState{"disabled", "rustfs_disabled"}
	}
	switch err = client.Check(ctx); {
	case err == nil:
		return serviceHealthState{"ok", "rustfs_management_ready"}
	case serviceHTTPStatus(err) == http.StatusForbidden:
		return serviceHealthState{"failed", "rustfs_management_forbidden"}
	default:
		return serviceHealthState{"failed", "rustfs_management_failed"}
	}
}

func serviceHTTPStatus(err error) int {
	var response interface{ HTTPStatusCode() int }
	if errors.As(err, &response) {
		return response.HTTPStatusCode()
	}
	return 0
}
