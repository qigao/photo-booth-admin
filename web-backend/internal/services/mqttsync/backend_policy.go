package mqttsync

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	BackendServicePolicyConfigKey        = "FLOWIE_BACKEND_SERVICE_POLICY"
	BackendServicePolicySourceSuperAdmin = "super_admin"
	BackendServicePolicySourceBuiltIn    = "built_in"
)

type BackendServicePolicy struct {
	SubscribeTopicFilters []string `json:"subscribe_topic_filters"`
	PublishTopicFilters   []string `json:"publish_topic_filters"`
}

type BackendServicePolicySettings struct {
	Policy                BackendServicePolicy `json:"policy"`
	Source                string               `json:"source"`
	SubscribeTopicFilters []string             `json:"subscribe_topic_filters"`
	PublishTopicFilters   []string             `json:"publish_topic_filters"`
}

func DefaultBackendServicePolicy() BackendServicePolicy {
	return BackendServicePolicy{
		SubscribeTopicFilters: []string{
			"{{.Domain}}/service/+/camera/event",
			"{{.Domain}}/service/+/trident/event",
		},
		PublishTopicFilters: []string{
			"{{.Domain}}/groups/+/devices/+/camera/command",
			"{{.Domain}}/groups/+/devices/+/trident/command",
		},
	}
}

func LoadBackendServicePolicy(db *gorm.DB, domainID string) (BackendServicePolicySettings, error) {
	if db == nil {
		return BackendServicePolicySettings{}, errors.New("configuration database is required")
	}
	policy := DefaultBackendServicePolicy()
	source := BackendServicePolicySourceBuiltIn
	var row models.SystemConfig
	err := db.First(&row, "key = ?", BackendServicePolicyConfigKey).Error
	if err == nil {
		if unmarshalErr := json.Unmarshal([]byte(row.Value), &policy); unmarshalErr != nil {
			return BackendServicePolicySettings{}, fmt.Errorf("decode backend service policy: %w", unmarshalErr)
		}
		source = BackendServicePolicySourceSuperAdmin
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return BackendServicePolicySettings{}, fmt.Errorf("load backend service policy: %w", err)
	}
	subscribe, publish, err := renderAndValidateBackendServicePolicy(domainID, policy)
	if err != nil {
		return BackendServicePolicySettings{}, err
	}
	return BackendServicePolicySettings{
		Policy: policy, Source: source,
		SubscribeTopicFilters: subscribe, PublishTopicFilters: publish,
	}, nil
}

func SaveBackendServicePolicy(db *gorm.DB, domainID string, policy BackendServicePolicy) error {
	if db == nil {
		return errors.New("configuration database is required")
	}
	if _, _, err := renderAndValidateBackendServicePolicy(domainID, policy); err != nil {
		return err
	}
	encoded, err := json.Marshal(policy)
	if err != nil {
		return fmt.Errorf("encode backend service policy: %w", err)
	}
	row := models.SystemConfig{Key: BackendServicePolicyConfigKey, Value: string(encoded)}
	if err := db.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&row).Error; err != nil {
		return fmt.Errorf("save backend service policy: %w", err)
	}
	return nil
}

func ValidateBackendServicePolicy(domainID string, policy BackendServicePolicy) error {
	_, _, err := renderAndValidateBackendServicePolicy(domainID, policy)
	return err
}

func PreviewBackendServicePolicy(domainID string, policy BackendServicePolicy) (BackendServicePolicySettings, error) {
	subscribe, publish, err := renderAndValidateBackendServicePolicy(domainID, policy)
	if err != nil {
		return BackendServicePolicySettings{}, err
	}
	return BackendServicePolicySettings{
		Policy: policy, Source: BackendServicePolicySourceSuperAdmin,
		SubscribeTopicFilters: subscribe, PublishTopicFilters: publish,
	}, nil
}

func renderAndValidateBackendServicePolicy(domainID string, policy BackendServicePolicy) ([]string, []string, error) {
	domainID = strings.TrimSpace(domainID)
	if domainID == "" || strings.ContainsAny(domainID, "/+#") {
		return nil, nil, errors.New("Flowie Domain is invalid")
	}
	if len(policy.SubscribeTopicFilters) == 0 || len(policy.PublishTopicFilters) == 0 {
		return nil, nil, errors.New("backend service policy requires subscribe and publish topic filters")
	}
	if len(policy.SubscribeTopicFilters)+len(policy.PublishTopicFilters) > flowieACLDocumentMaxRules {
		return nil, nil, fmt.Errorf("backend service policy exceeds %d topic filters", flowieACLDocumentMaxRules)
	}
	render := func(kind string, values []string) ([]string, error) {
		resolved := make([]string, 0, len(values))
		seen := make(map[string]struct{}, len(values))
		for _, value := range values {
			topic := strings.ReplaceAll(strings.TrimSpace(value), "{{.Domain}}", domainID)
			if strings.Contains(topic, "{{") || strings.Contains(topic, "}}") {
				return nil, fmt.Errorf("unsupported template placeholder in %s topic filter %q", kind, value)
			}
			if err := mqttprotocol.ValidateTopicFilter(topic); err != nil {
				return nil, fmt.Errorf("invalid %s topic filter %q: %w", kind, value, err)
			}
			if !strings.HasPrefix(topic, domainID+"/") {
				return nil, fmt.Errorf("%s topic filter %q is outside Flowie Domain %q", kind, value, domainID)
			}
			if _, exists := seen[topic]; exists {
				continue
			}
			seen[topic] = struct{}{}
			resolved = append(resolved, topic)
		}
		return resolved, nil
	}
	subscribe, err := render("subscribe", policy.SubscribeTopicFilters)
	if err != nil {
		return nil, nil, err
	}
	publish, err := render("publish", policy.PublishTopicFilters)
	if err != nil {
		return nil, nil, err
	}
	for _, filter := range subscribe {
		parts := strings.Split(filter, "/")
		if len(parts) != 5 || parts[0] != domainID || parts[1] != "service" || parts[4] != "event" ||
			(parts[3] != "+" && parts[3] != "camera" && parts[3] != "trident") || parts[2] == "" || parts[2] == "#" {
			return nil, nil, fmt.Errorf("subscribe topic filter %q is outside the supported service event contract", filter)
		}
	}
	for _, filter := range publish {
		parts := strings.Split(filter, "/")
		if len(parts) != 7 || parts[0] != domainID || parts[1] != "groups" || parts[3] != "devices" || parts[6] != "command" ||
			(parts[5] != "+" && parts[5] != "camera" && parts[5] != "trident") ||
			parts[2] == "" || parts[4] == "" || parts[2] == "#" || parts[4] == "#" {
			return nil, nil, fmt.Errorf("publish topic filter %q is outside the supported device command contract", filter)
		}
	}
	return subscribe, publish, nil
}
