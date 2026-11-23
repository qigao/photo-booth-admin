package messaging

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const mqttBrokerConfigKey = "mqtt_broker_endpoint"

var ErrInvalidMQTTBroker = errors.New("use mqtts://host:port or mqtt:// or tcp:// with a loopback IP and port")

// LoadMQTTBroker resolves the broker for the next backend process.
func LoadMQTTBroker(db *gorm.DB) (string, error) {
	if db == nil {
		return configuredMQTTBroker(), nil
	}
	var stored models.SystemConfig
	err := db.First(&stored, "key = ?", mqttBrokerConfigKey).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return configuredMQTTBroker(), nil
	}
	if err != nil {
		return "", fmt.Errorf("load MQTT broker endpoint: %w", err)
	}
	if err := validateMQTTBroker(stored.Value); err != nil {
		return "", fmt.Errorf("stored MQTT broker endpoint: %w", err)
	}
	return stored.Value, nil
}

func SavedMQTTBrokerEndpoint(db *gorm.DB) (string, error) {
	broker, err := LoadMQTTBroker(db)
	return publicMQTTBrokerEndpoint(broker), err
}

func SaveMQTTBrokerEndpoint(db *gorm.DB, broker string) error {
	if db == nil {
		return errors.New("config database is required")
	}
	broker = strings.TrimSpace(broker)
	if broker == "" {
		return db.Where("key = ?", mqttBrokerConfigKey).Delete(&models.SystemConfig{}).Error
	}
	if err := validateMQTTBroker(broker); err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&models.SystemConfig{Key: mqttBrokerConfigKey, Value: broker}).Error
}

func validateMQTTBroker(broker string) error {
	parsed, err := url.Parse(broker)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(broker, "#") {
		return ErrInvalidMQTTBroker
	}
	port, err := strconv.ParseUint(parsed.Port(), 10, 16)
	if err != nil || port == 0 {
		return ErrInvalidMQTTBroker
	}
	switch parsed.Scheme {
	case "mqtts", "ssl", "tls":
		return nil
	case "mqtt", "tcp":
		if net.ParseIP(parsed.Hostname()).IsLoopback() {
			return nil
		}
	}
	return ErrInvalidMQTTBroker
}
