package flowieconfig

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/secretbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	DefaultControlEndpoint   = "https://mqtt.dev.my-photo.xyz"
	DefaultManagementRPCPath = "/v2/control/rpc"

	ControlEndpointKey       = "flowie_control_endpoint"
	ManagementRPCEndpointKey = "flowie_management_rpc_endpoint"
	BusinessDomainKey        = "flowie_management_business_domain"
	ManagementPrincipalKey   = "flowie_management_principal"
	ManagementPasswordKey    = "flowie_management_password"
)

var managementConfigKeys = []string{
	ControlEndpointKey,
	ManagementRPCEndpointKey,
	BusinessDomainKey,
	ManagementPrincipalKey,
	ManagementPasswordKey,
}

var storedCredentialKeys = []string{
	BusinessDomainKey,
	ManagementPrincipalKey,
	ManagementPasswordKey,
}

var ErrInvalidConfig = errors.New("invalid Flowie management config")

var runtimeSnapshot struct {
	sync.RWMutex
	configured     bool
	businessDomain string
}

type Config struct {
	ControlEndpoint       string
	ManagementRPCEndpoint string
	BusinessDomain        string
	ManagementPrincipal   string
	ManagementPassword    string
	PasswordConfigured    bool
}

type Update struct {
	ControlEndpoint       string
	ManagementRPCEndpoint string
	BusinessDomain        string
	ManagementPrincipal   string
	ManagementPassword    string
}

func CurrentBusinessDomain() string {
	runtimeSnapshot.RLock()
	if runtimeSnapshot.configured {
		businessDomain := runtimeSnapshot.businessDomain
		runtimeSnapshot.RUnlock()
		return businessDomain
	}
	runtimeSnapshot.RUnlock()
	config, _ := Load(nil)
	return config.BusinessDomain
}

func ApplyRuntime(config Config) error {
	if err := validate(config); err != nil {
		return err
	}
	setRuntimeBusinessDomain(config.BusinessDomain)
	return nil
}

func setRuntimeBusinessDomain(businessDomain string) {
	runtimeSnapshot.Lock()
	runtimeSnapshot.businessDomain = businessDomain
	runtimeSnapshot.configured = true
	runtimeSnapshot.Unlock()
}

func RefreshRuntime(db *gorm.DB) error {
	config, err := Load(db)
	if err != nil {
		return err
	}
	// Environment defaults may be intentionally incomplete before the first
	// superadmin setup. Persisted configuration is validated by Load.
	setRuntimeBusinessDomain(config.BusinessDomain)
	return nil
}

func UseEnvironmentDefaults() {
	runtimeSnapshot.Lock()
	runtimeSnapshot.businessDomain = ""
	runtimeSnapshot.configured = false
	runtimeSnapshot.Unlock()
}

func Load(db *gorm.DB) (Config, error) {
	controlEndpoint := strings.TrimSpace(os.Getenv("FLOWIE_CONTROL_URL"))
	if controlEndpoint == "" {
		controlEndpoint = DefaultControlEndpoint
	}
	if normalized, err := normalizeControlEndpoint(controlEndpoint); err == nil {
		controlEndpoint = normalized
	}
	managementRPCEndpoint := strings.TrimSpace(os.Getenv("FLOWIE_MANAGEMENT_RPC_URL"))
	if managementRPCEndpoint == "" {
		managementRPCEndpoint = defaultManagementRPCEndpoint(controlEndpoint)
	}
	if normalized, err := normalizeManagementRPCEndpoint(managementRPCEndpoint, controlEndpoint); err == nil {
		managementRPCEndpoint = normalized
	}
	environment := Config{
		ControlEndpoint:       controlEndpoint,
		ManagementRPCEndpoint: managementRPCEndpoint,
		BusinessDomain:        strings.TrimSpace(os.Getenv("PICIMPACT_DOMAIN")),
		ManagementPrincipal:   strings.TrimSpace(os.Getenv("FLOWIE_MANAGEMENT_PRINCIPAL")),
		ManagementPassword:    os.Getenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD"),
	}
	environment.PasswordConfigured = strings.TrimSpace(environment.ManagementPassword) != ""
	if db == nil {
		return environment, nil
	}

	var rows []models.SystemConfig
	if err := db.Where("key IN ?", managementConfigKeys).Find(&rows).Error; err != nil {
		return Config{}, fmt.Errorf("load Flowie management config: %w", err)
	}
	if len(rows) == 0 {
		return environment, nil
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	for _, key := range storedCredentialKeys {
		if _, ok := values[key]; !ok {
			return Config{}, errors.New("stored Flowie management config is incomplete")
		}
	}
	password, err := secretbox.DecryptString(values[ManagementPasswordKey])
	if err != nil {
		return Config{}, fmt.Errorf("decrypt Flowie management password: %w", err)
	}
	storedControlEndpoint, hasStoredControlEndpoint := values[ControlEndpointKey]
	if !hasStoredControlEndpoint {
		storedControlEndpoint = environment.ControlEndpoint
	}
	normalizedControlEndpoint, err := normalizeControlEndpoint(storedControlEndpoint)
	if err != nil {
		return Config{}, fmt.Errorf("stored Flowie management config is invalid: %w", err)
	}
	storedManagementRPCEndpoint, hasStoredManagementRPCEndpoint := values[ManagementRPCEndpointKey]
	if !hasStoredManagementRPCEndpoint {
		storedManagementRPCEndpoint = defaultManagementRPCEndpoint(normalizedControlEndpoint)
	}
	normalizedManagementRPCEndpoint, err := normalizeManagementRPCEndpoint(storedManagementRPCEndpoint, normalizedControlEndpoint)
	if err != nil {
		return Config{}, fmt.Errorf("stored Flowie management config is invalid: %w", err)
	}
	config := Config{
		ControlEndpoint:       normalizedControlEndpoint,
		ManagementRPCEndpoint: normalizedManagementRPCEndpoint,
		BusinessDomain:        strings.TrimSpace(values[BusinessDomainKey]),
		ManagementPrincipal:   strings.TrimSpace(values[ManagementPrincipalKey]),
		ManagementPassword:    password,
		PasswordConfigured:    strings.TrimSpace(password) != "",
	}
	if err := validate(config); err != nil {
		return Config{}, fmt.Errorf("stored Flowie management config is invalid: %w", err)
	}
	return config, nil
}

func Save(db *gorm.DB, update Update) (Config, error) {
	if db == nil {
		return Config{}, errors.New("config database is required")
	}

	current, err := Load(db)
	if err != nil {
		return Config{}, err
	}
	password := update.ManagementPassword
	if password == "" {
		password = current.ManagementPassword
	}
	controlEndpoint := strings.TrimSpace(update.ControlEndpoint)
	if controlEndpoint == "" {
		controlEndpoint = current.ControlEndpoint
	}
	controlEndpoint, err = normalizeControlEndpoint(controlEndpoint)
	if err != nil {
		return Config{}, err
	}
	managementRPCEndpoint := strings.TrimSpace(update.ManagementRPCEndpoint)
	if managementRPCEndpoint == "" {
		managementRPCEndpoint = current.ManagementRPCEndpoint
		if _, rpcErr := normalizeManagementRPCEndpoint(managementRPCEndpoint, controlEndpoint); rpcErr != nil {
			managementRPCEndpoint = defaultManagementRPCEndpoint(controlEndpoint)
		}
	}
	managementRPCEndpoint, err = normalizeManagementRPCEndpoint(managementRPCEndpoint, controlEndpoint)
	if err != nil {
		return Config{}, err
	}
	config := Config{
		ControlEndpoint:       controlEndpoint,
		ManagementRPCEndpoint: managementRPCEndpoint,
		BusinessDomain:        strings.TrimSpace(update.BusinessDomain),
		ManagementPrincipal:   strings.TrimSpace(update.ManagementPrincipal),
		ManagementPassword:    password,
		PasswordConfigured:    strings.TrimSpace(password) != "",
	}
	if err := validate(config); err != nil {
		return Config{}, err
	}

	encryptedPassword := ""
	if update.ManagementPassword == "" {
		var stored models.SystemConfig
		if err := db.First(&stored, "key = ?", ManagementPasswordKey).Error; err == nil {
			encryptedPassword = stored.Value
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return Config{}, fmt.Errorf("load stored Flowie management password: %w", err)
		}
	}
	if encryptedPassword == "" {
		encryptedPassword, err = secretbox.EncryptString(password)
		if err != nil {
			return Config{}, fmt.Errorf("encrypt Flowie management password: %w", err)
		}
	}

	values := map[string]string{
		ControlEndpointKey:       config.ControlEndpoint,
		ManagementRPCEndpointKey: config.ManagementRPCEndpoint,
		BusinessDomainKey:        config.BusinessDomain,
		ManagementPrincipalKey:   config.ManagementPrincipal,
		ManagementPasswordKey:    encryptedPassword,
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		for _, key := range managementConfigKeys {
			row := models.SystemConfig{Key: key, Value: values[key]}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "key"}},
				DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return Config{}, fmt.Errorf("save Flowie management config: %w", err)
	}
	return config, nil
}

func BusinessDomain(db *gorm.DB) (string, error) {
	config, err := Load(db)
	if err != nil {
		return "", err
	}
	return config.BusinessDomain, nil
}

func validate(config Config) error {
	if _, err := normalizeControlEndpoint(config.ControlEndpoint); err != nil {
		return err
	}
	managementRPCEndpoint := config.ManagementRPCEndpoint
	if strings.TrimSpace(managementRPCEndpoint) == "" {
		managementRPCEndpoint = defaultManagementRPCEndpoint(config.ControlEndpoint)
	}
	if _, err := normalizeManagementRPCEndpoint(managementRPCEndpoint, config.ControlEndpoint); err != nil {
		return err
	}
	if !validTopicSegment(config.BusinessDomain) {
		return fmt.Errorf("%w: business_domain must be a valid MQTT topic segment", ErrInvalidConfig)
	}
	if !validFlowieID(config.ManagementPrincipal) {
		return fmt.Errorf("%w: management_principal must be a valid Flowie ID", ErrInvalidConfig)
	}
	if strings.TrimSpace(config.ManagementPassword) == "" || len([]byte(config.ManagementPassword)) < 16 {
		return fmt.Errorf("%w: management_password must be non-blank and at least 16 bytes", ErrInvalidConfig)
	}
	return nil
}

func normalizeControlEndpoint(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.Opaque != "" {
		return "", fmt.Errorf("%w: control_endpoint must be an absolute HTTPS URL", ErrInvalidConfig)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", fmt.Errorf("%w: control_endpoint must use HTTPS", ErrInvalidConfig)
	}
	if parsed.User != nil || strings.ContainsAny(value, "?#") ||
		(parsed.EscapedPath() != "" && parsed.EscapedPath() != "/") {
		return "", fmt.Errorf("%w: control_endpoint must not contain userinfo, path, query, or fragment", ErrInvalidConfig)
	}
	return "https://" + parsed.Host, nil
}

func defaultManagementRPCEndpoint(controlEndpoint string) string {
	return strings.TrimRight(controlEndpoint, "/") + DefaultManagementRPCPath
}

func normalizeManagementRPCEndpoint(value, controlEndpoint string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.Opaque != "" {
		return "", fmt.Errorf("%w: management_rpc_endpoint must be an absolute HTTPS URL", ErrInvalidConfig)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return "", fmt.Errorf("%w: management_rpc_endpoint must use HTTPS", ErrInvalidConfig)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.EscapedPath() == "" || parsed.EscapedPath() == "/" {
		return "", fmt.Errorf("%w: management_rpc_endpoint must contain a path and must not contain userinfo, query, or fragment", ErrInvalidConfig)
	}
	control, err := url.Parse(controlEndpoint)
	if err != nil || !sameOrigin(parsed, control) {
		return "", fmt.Errorf("%w: management_rpc_endpoint must use the Control endpoint origin", ErrInvalidConfig)
	}
	return "https://" + parsed.Host + parsed.EscapedPath(), nil
}

func sameOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		strings.EqualFold(left.Hostname(), right.Hostname()) &&
		effectivePort(left) == effectivePort(right)
}

func effectivePort(value *url.URL) string {
	if port := value.Port(); port != "" {
		return port
	}
	if strings.EqualFold(value.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(value.Scheme, "http") {
		return "80"
	}
	return ""
}

func validFlowieID(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 255 {
		return false
	}
	for index := 0; index < len(value); index++ {
		if value[index] < 0x20 || value[index] == 0x7f {
			return false
		}
	}
	return true
}

func validTopicSegment(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 255 || value == "groups" || value == "devices" {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || strings.ContainsRune("_.:@~-", rune(character)) {
			continue
		}
		return false
	}
	return true
}
