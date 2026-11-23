package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/services/messaging"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"github.com/besscroft/picimpact/backend/internal/services/mqttsync"
	"github.com/besscroft/picimpact/backend/internal/services/rustfsadmin"
	"github.com/besscroft/picimpact/backend/internal/services/storage"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const serviceHealthTimeout = 8 * time.Second

type serviceHealthState struct {
	Status string `json:"status"`
	Code   string `json:"code"`
}

type serviceHealthResult struct {
	Service string `json:"service"`
	serviceHealthState
}

func CheckServiceHealth(store *storage.S3Storage) gin.HandlerFunc {
	probeObject := strings.TrimSpace(os.Getenv("FRAME_HEALTH_S3_KEY"))
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), serviceHealthTimeout)
		defer cancel()

		checks := [...]struct {
			service string
			run     func(context.Context) serviceHealthState
		}{
			{"database", func(ctx context.Context) serviceHealthState { return checkDatabaseHealth(ctx, database.DB) }},
			{"mqtt", checkMQTTHealth},
			{"flowie", checkFlowieHealth},
			{"s3", func(ctx context.Context) serviceHealthState { return checkS3Health(ctx, store, probeObject) }},
			{"rustfs", checkRustFSHealth},
		}
		c.Header("Cache-Control", "no-store")
		if service := c.Query("service"); service != "" {
			for _, check := range checks {
				if check.service == service {
					result := serviceHealthResult{Service: service, serviceHealthState: check.run(ctx)}
					c.JSON(http.StatusOK, gin.H{"checked_at": time.Now().UTC(), "services": []serviceHealthResult{result}})
					return
				}
			}
			c.JSON(http.StatusNotFound, gin.H{"error": "Unknown service"})
			return
		}

		var results [len(checks)]serviceHealthResult
		var pending sync.WaitGroup
		// Each probe owns one result slot. The handler publishes after all probes return.
		for index, check := range checks {
			pending.Go(func() {
				results[index] = serviceHealthResult{Service: check.service, serviceHealthState: check.run(ctx)}
			})
		}
		pending.Wait()

		c.JSON(http.StatusOK, gin.H{"checked_at": time.Now().UTC(), "services": results})
	}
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

func checkFlowieHealth(ctx context.Context) serviceHealthState {
	status := mqttsync.GetBackendServiceAccountStatus(ctx, database.DB, backendMQTTConnected())
	switch {
	case !status.ManagementPasswordConfigured || status.ManagementPrincipal == "" || status.BusinessDomain == "":
		return serviceHealthState{"disabled", "flowie_not_configured"}
	case status.Error != "":
		return serviceHealthState{"failed", "flowie_inspection_failed"}
	case !status.FlowieCredentialValid:
		return serviceHealthState{"degraded", "flowie_credential_unverified"}
	case !status.FlowiePolicyPublished:
		return serviceHealthState{"degraded", "flowie_acl_unconfirmed"}
	default:
		return serviceHealthState{"ok", "flowie_verified"}
	}
}

func checkS3Health(ctx context.Context, store *storage.S3Storage, probeObject string) serviceHealthState {
	if store == nil {
		return serviceHealthState{"disabled", "s3_not_configured"}
	}
	if probeObject == "" {
		return serviceHealthState{"disabled", "s3_probe_not_configured"}
	}
	switch err := store.CheckObjectAccess(ctx, probeObject); {
	case err == nil:
		return serviceHealthState{"ok", "s3_probe_accessible"}
	case serviceHTTPStatus(err) == http.StatusForbidden:
		return serviceHealthState{"failed", "s3_probe_forbidden"}
	case serviceHTTPStatus(err) == http.StatusNotFound:
		return serviceHealthState{"failed", "s3_probe_not_found"}
	default:
		return serviceHealthState{"failed", "s3_probe_check_failed"}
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
