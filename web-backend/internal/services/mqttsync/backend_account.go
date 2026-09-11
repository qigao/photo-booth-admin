package mqttsync

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"gorm.io/gorm"
)

type BackendServiceAccountStatus struct {
	Username                     string    `json:"username"`
	ClientID                     string    `json:"client_id"`
	PasswordConfigured           bool      `json:"password_configured"`
	ControlEndpoint              string    `json:"control_endpoint"`
	ManagementRPCEndpoint        string    `json:"management_rpc_endpoint"`
	BusinessDomain               string    `json:"business_domain"`
	ManagementPrincipal          string    `json:"management_principal"`
	ManagementPasswordConfigured bool      `json:"management_password_configured"`
	ServiceID                    string    `json:"service_id"`
	ServiceDomain                string    `json:"service_domain"`
	ServiceTokenConfigured       bool      `json:"service_token_configured"`
	FlowieConfigured             bool      `json:"flowie_configured"`
	FlowieUserExists             bool      `json:"flowie_user_exists"`
	FlowieUserEnabled            bool      `json:"flowie_user_enabled"`
	FlowieCredentialValid        bool      `json:"flowie_credential_valid"`
	FlowieDraftRulesSynced       bool      `json:"flowie_draft_rules_synced"`
	FlowiePolicyPublished        bool      `json:"flowie_policy_published"`
	FlowieDomain                 string    `json:"flowie_domain"`
	FlowiePolicyVersion          uint64    `json:"flowie_policy_version"`
	Synced                       bool      `json:"synced"`
	BackendMQTTConnected         bool      `json:"backend_mqtt_connected"`
	SubscribeTopicFilters        []string  `json:"subscribe_topic_filters"`
	PublishTopicFilters          []string  `json:"publish_topic_filters"`
	LastCheckedAt                time.Time `json:"last_checked_at"`
	Error                        string    `json:"error,omitempty"`
}

func BackendServiceAccountFromEnv() (*models.MQTTPrincipal, error) {
	username := strings.TrimSpace(os.Getenv("MQTT_USER"))
	clientID := strings.TrimSpace(os.Getenv("MQTT_CLIENT_ID"))
	password := os.Getenv("MQTT_PASSWORD")
	if username == "" {
		return nil, errors.New("MQTT_USER is not configured")
	}
	if strings.TrimSpace(password) == "" {
		return nil, errors.New("MQTT_PASSWORD is not configured")
	}
	if clientID == "" {
		return nil, errors.New("MQTT_CLIENT_ID is not configured")
	}
	return &models.MQTTPrincipal{
		ID:         clientID,
		OwnerType:  models.MQTTPrincipalOwnerService,
		OwnerID:    "backend",
		Username:   username,
		Password:   password,
		PolicyKind: principalPolicyBackendService,
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncSynced,
	}, nil
}

func GetBackendServiceAccountStatus(ctx context.Context, db *gorm.DB, backendConnected bool) BackendServiceAccountStatus {
	configDB := database.ConfigDB
	if configDB == nil {
		configDB = db
	}
	status, err := backendServiceAccountBaseStatus(configDB, backendConnected)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	client := NewFlowieClientFromRuntime(database.ConfigDB)
	status.FlowieConfigured = client.Enabled()
	if !client.Enabled() {
		status.Error = flowieUnavailableError(client, "backend mqtt account inspection").Error()
		return status
	}

	principal, err := backendServiceAccount(configDB)
	if err != nil {
		status.Error = err.Error()
		return status
	}

	flowieStatus, err := client.InspectPrincipal(ctx, principal)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	applyBackendServiceAccountFlowieStatus(&status, flowieStatus)
	return status
}

func SyncBackendServiceAccount(ctx context.Context, db *gorm.DB) (BackendServiceAccountStatus, error) {
	configDB := database.ConfigDB
	if configDB == nil {
		configDB = db
	}
	status, err := backendServiceAccountBaseStatus(configDB, false)
	if err != nil {
		status.Error = err.Error()
		return status, err
	}
	client := NewFlowieClientFromRuntime(database.ConfigDB)
	status.FlowieConfigured = client.Enabled()
	if !client.Enabled() {
		err := flowieUnavailableError(client, "backend mqtt account sync")
		status.Error = err.Error()
		return status, err
	}

	principal, err := backendServiceAccount(configDB)
	if err != nil {
		status.Error = err.Error()
		return status, err
	}
	if err := client.UpsertPrincipal(ctx, principal); err != nil {
		status.Error = err.Error()
		return status, err
	}

	flowieStatus, err := client.InspectPrincipal(ctx, principal)
	if err != nil {
		status.Error = err.Error()
		return status, err
	}
	applyBackendServiceAccountFlowieStatus(&status, flowieStatus)
	return status, nil
}

func backendServiceAccountBaseStatus(db *gorm.DB, backendConnected bool) (BackendServiceAccountStatus, error) {
	subscribeFilters, publishFilters, err := BackendServiceAccountTopicFilters(db)
	managementConfig, configErr := flowieconfig.Load(database.ConfigDB)
	status := BackendServiceAccountStatus{
		Username:                     strings.TrimSpace(os.Getenv("MQTT_USER")),
		ClientID:                     strings.TrimSpace(os.Getenv("MQTT_CLIENT_ID")),
		PasswordConfigured:           strings.TrimSpace(os.Getenv("MQTT_PASSWORD")) != "",
		ControlEndpoint:              managementConfig.ControlEndpoint,
		ManagementRPCEndpoint:        managementConfig.ManagementRPCEndpoint,
		BusinessDomain:               managementConfig.BusinessDomain,
		ManagementPrincipal:          managementConfig.ManagementPrincipal,
		ManagementPasswordConfigured: managementConfig.PasswordConfigured,
		ServiceID:                    strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_ID")),
		ServiceDomain:                strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_DOMAIN")),
		ServiceTokenConfigured:       strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_TOKEN")) != "",
		BackendMQTTConnected:         backendConnected,
		SubscribeTopicFilters:        subscribeFilters,
		PublishTopicFilters:          publishFilters,
		LastCheckedAt:                time.Now(),
	}
	if configErr != nil {
		return status, configErr
	}
	return status, err
}

func applyBackendServiceAccountFlowieStatus(status *BackendServiceAccountStatus, flowieStatus FlowiePrincipalStatus) {
	if status == nil {
		return
	}
	status.FlowieConfigured = flowieStatus.Configured
	status.FlowieUserExists = flowieStatus.UserExists
	status.FlowieUserEnabled = flowieStatus.UserEnabled
	status.FlowieCredentialValid = flowieStatus.CredentialValid
	status.FlowieDraftRulesSynced = flowieStatus.DraftRulesSynced
	status.FlowiePolicyPublished = flowieStatus.PolicyPublished
	status.FlowieDomain = flowieStatus.Domain
	status.FlowiePolicyVersion = flowieStatus.PolicyVersion
	status.Synced = flowieStatus.UserExists && flowieStatus.UserEnabled && flowieStatus.GroupSynced && flowieStatus.CredentialValid &&
		flowieStatus.DraftRulesSynced && flowieStatus.PolicyPublished
}

func backendServiceAccount(db *gorm.DB) (*models.MQTTPrincipal, error) {
	principal, err := BackendServiceAccountFromEnv()
	if err != nil {
		return nil, err
	}
	principal.SubscribeTopicFilters, principal.PublishTopicFilters, err = BackendServiceAccountTopicFilters(db)
	if err != nil {
		return nil, err
	}
	return principal, nil
}

func BackendServiceAccountTopicFilters(configDB *gorm.DB) ([]string, []string, error) {
	settings, err := LoadBackendServicePolicy(configDB, flowieconfig.CurrentBusinessDomain())
	if err != nil {
		return nil, nil, err
	}
	return settings.SubscribeTopicFilters, settings.PublishTopicFilters, nil
}
