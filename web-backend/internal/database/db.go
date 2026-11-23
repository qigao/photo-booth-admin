package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var (
	DB       *gorm.DB // Main Application DB
	ConfigDB *gorm.DB // Persistent local SQLite for settings
)

const DefaultMainDatabaseDSN = "picimpact.db"

// InitConfigDB initializes the local SQLite database for settings
func InitConfigDB() error {
	dsn := os.Getenv("CONFIG_DATABASE_URL")
	if dsn == "" {
		dsn = "picimpact_config.db"
	}

	var err error
	ConfigDB, err = gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return fmt.Errorf("failed to connect to config database: %w", err)
	}

	// Migrate only the config model here
	return ConfigDB.AutoMigrate(&models.SystemConfig{})
}

// Connect establishes the main application database connection
func Connect(dsn string) error {
	db, err := Open(dsn)
	if err != nil {
		return err
	}
	DB = db
	log.Printf("Application database connected: driver=%s", db.Dialector.Name())
	return nil
}

func Open(dsn string) (*gorm.DB, error) {
	if err := ValidateMainDatabaseDSN(dsn); err != nil {
		return nil, err
	}

	trimmed := strings.TrimSpace(dsn)
	var dialector gorm.Dialector = postgres.Open(trimmed)
	if IsSQLiteDSN(trimmed) {
		sqliteDSN, err := normalizeSQLiteDSN(trimmed)
		if err != nil {
			return nil, err
		}
		dialector = sqlite.Open(sqliteDSN)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.New(log.New(os.Stderr, "", log.LstdFlags), logger.Config{
			LogLevel:                  logger.Warn,
			SlowThreshold:             time.Second,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      true,
			Colorful:                  false,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to application database: %w", err)
	}
	return db, nil
}

func IsSQLiteDSN(dsn string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(dsn))
	if trimmed == ":memory:" || strings.HasPrefix(trimmed, "file:") || strings.HasPrefix(trimmed, "sqlite:") {
		return true
	}

	path := strings.SplitN(trimmed, "?", 2)[0]
	switch filepath.Ext(path) {
	case ".db", ".sqlite", ".sqlite3":
		return true
	default:
		return false
	}
}

func ValidateMainDatabaseDSN(dsn string) error {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return errors.New("DATABASE_URL is required for the main application database")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "sqlite:") {
		_, err := normalizeSQLiteDSN(trimmed)
		return err
	}
	return nil
}

func normalizeSQLiteDSN(dsn string) (string, error) {
	trimmed := strings.TrimSpace(dsn)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "sqlite://"):
		trimmed = trimmed[len("sqlite://"):]
	case strings.HasPrefix(lower, "sqlite:"):
		trimmed = trimmed[len("sqlite:"):]
	}
	if strings.TrimSpace(trimmed) == "" {
		return "", errors.New("SQLite DATABASE_URL must include a database path")
	}
	return trimmed, nil
}

// GetConfigValue helper to fetch a config string from the local config DB
func GetConfigValue(key string) string {
	var cfg models.SystemConfig
	if err := ConfigDB.Where("key = ?", key).First(&cfg).Error; err != nil {
		return ""
	}
	return cfg.Value
}

// Migrate runs main application migrations
func Migrate() error {
	modelList := []any{
		&models.Tenant{},
		&models.User{},
		&models.Passkey{},
		&models.OpenIDAccount{},
		&models.FieldWechatBindingRequest{},
		&models.RolePermission{},
		&models.AlertRule{},
		&models.MQTTPrincipal{},
		&models.StoragePrincipal{},
		&models.Station{},
		&models.DevicePrintSetting{},
		&models.PrinterDevice{},
		&models.StorageAsset{},
		&models.ShareLink{},
		&models.Image{},
		&models.CameraUploadSession{},
		&models.CameraPhoto{},
		&models.Tag{},
		&models.Album{},
		&models.MediaPackage{},
		&models.SoftwareUpload{},
		&models.MediaPackageDispatch{},
		&models.DeviceRecord{},
		&models.DeviceCommandOutbox{},
		&models.DeviceTopicTrace{},
		&models.AuditLog{},
		&models.PaymentConfig{},
		&models.Payment{},
		&models.PaymentLog{},
		&models.PaymentSplit{},
		&models.PaymentPartner{},
		&models.PaymentRefundRequest{},
		&models.PrintCompensation{},
		&models.SettlementRule{},
		&models.SettlementLedgerEntry{},
		&models.SettlementBill{},
		&models.SettlementBillEntry{},
		&models.SettlementReceipt{},
		&models.SettlementReconciliationCase{},
		&models.PrintOrder{},
		&models.PrintOrderItem{},
		&models.PrintJob{},
		&models.PrintFulfillment{},
		&models.OperationAlert{},
		&models.OperationTicket{},
		&models.OperationSetting{},
		&models.OperationCondition{},
		&models.OperationNotification{},
		&models.OperationNotificationRead{},
		&models.OperationTicketEvent{},
		&models.OperationAttachment{},
		&models.ServiceWarranty{},
		&models.ServiceRequest{},
		&models.ServiceRequestEvent{},
		&models.ServiceTicketLink{},
		&models.SupplyProfile{},
		&models.SupplyInventory{},
		&models.SupplyLoad{},
		&models.SupplyHistory{},
		&models.DeviceLifecycle{},
		&models.DeviceLifecycleEvent{},
		&models.DeviceOwnershipHistory{},
		&models.ConfigurationDraft{},
		&models.ConfigurationVersion{},
		&models.ConfigurationBinding{},
		&models.ConfigurationDeployment{},
		&models.PhotoRetentionPolicy{},
		&models.PhotoRetentionHold{},
		&models.PhotoCollectionDeletion{},
		&models.PhotoDeletion{},
		&models.DeviceLifecycle{},
		&models.DeviceLifecycleEvent{},
		&models.DeviceOwnershipHistory{},
		&models.CustomerAccount{},
		&models.CustomerPlatformIdentity{},
		&models.CustomerSession{},
		&models.CustomerAlbumClaim{},
		&models.CustomerAlbum{},
		&models.CustomerAccountLink{},
		&models.CustomerPaymentRequest{},
		&models.CustomerPrinterCode{},
		&models.CustomerPrintRequest{},
	}

	for _, model := range modelList {
		modelName := reflect.Indirect(reflect.ValueOf(model)).Type().Name()
		if DB.Migrator().HasTable(model) {
			log.Printf("Skipping existing table for model: %s", modelName)
			continue
		}

		log.Printf("Creating table for model: %s", modelName)
		if err := DB.Migrator().CreateTable(model); err != nil {
			return fmt.Errorf("failed to create table for %s: %w", modelName, err)
		}
	}

	if DB.Migrator().HasColumn("tenants", "billing_plan") {
		if err := DB.Exec("ALTER TABLE tenants DROP COLUMN billing_plan").Error; err != nil {
			return fmt.Errorf("failed to remove tenants.billing_plan: %w", err)
		}
	}

	// 设备标识只保留 MQTT client_id：移除已废弃的 stations.identifier 列（及唯一索引）
	if DB.Dialector.Name() == "postgres" && DB.Migrator().HasColumn(&models.Station{}, "identifier") {
		log.Printf("Dropping deprecated stations.identifier column")
		if err := DB.Migrator().DropColumn(&models.Station{}, "identifier"); err != nil {
			return fmt.Errorf("failed to drop stations.identifier: %w", err)
		}
	}
	if err := ensureDeviceMessagingSchema(); err != nil {
		return err
	}
	if err := ensureLegacyDevicePrintSchema(); err != nil {
		return err
	}
	if err := ensureLegacyOrderLifecycleSchema(); err != nil {
		return err
	}

	if err := ensureStoragePrincipalSchema(); err != nil {
		return err
	}
	if err := ensureMediaJoinTables(); err != nil {
		return err
	}

	if !DB.Migrator().HasColumn(&models.Image{}, "thumbnail_storage_key") {
		if err := DB.Migrator().AddColumn(&models.Image{}, "ThumbnailStorageKey"); err != nil {
			return fmt.Errorf("failed to add images.thumbnail_storage_key: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Image{}, "visibility_scope") {
		if err := DB.Migrator().AddColumn(&models.Image{}, "VisibilityScope"); err != nil {
			return fmt.Errorf("failed to add images.visibility_scope: %w", err)
		}
		if err := DB.Model(&models.Image{}).
			Where("visibility_scope = '' OR visibility_scope IS NULL").
			Update("visibility_scope", models.ImageVisibilityPrivate).Error; err != nil {
			return fmt.Errorf("failed to backfill images.visibility_scope: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Album{}, "visibility_scope") {
		if err := DB.Migrator().AddColumn(&models.Album{}, "VisibilityScope"); err != nil {
			return fmt.Errorf("failed to add albums.visibility_scope: %w", err)
		}
		if err := DB.Model(&models.Album{}).
			Where("visibility_scope = '' OR visibility_scope IS NULL").
			Update("visibility_scope", models.AlbumVisibilityPrivate).Error; err != nil {
			return fmt.Errorf("failed to backfill albums.visibility_scope: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.StorageAsset{}, "status") {
		if err := DB.Migrator().AddColumn(&models.StorageAsset{}, "Status"); err != nil {
			return fmt.Errorf("failed to add storage_assets.status: %w", err)
		}
		if err := DB.Model(&models.StorageAsset{}).
			Where("status = '' OR status IS NULL OR status = ?", models.StorageAssetStatusPending).
			Update("status", models.StorageAssetStatusReady).Error; err != nil {
			return fmt.Errorf("failed to backfill storage_assets.status: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.MediaPackage{}, "thumbnail_storage_key") {
		if err := DB.Migrator().AddColumn(&models.MediaPackage{}, "ThumbnailStorageKey"); err != nil {
			return fmt.Errorf("failed to add media_packages.thumbnail_storage_key: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.MediaPackage{}, "thumbnail_url") {
		if err := DB.Migrator().AddColumn(&models.MediaPackage{}, "ThumbnailURL"); err != nil {
			return fmt.Errorf("failed to add media_packages.thumbnail_url: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Tenant{}, "size_pricing") {
		if err := DB.Migrator().AddColumn(&models.Tenant{}, "SizePricing"); err != nil {
			return fmt.Errorf("failed to add tenants.size_pricing: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Tenant{}, "size_discount_rules") {
		if err := DB.Migrator().AddColumn(&models.Tenant{}, "SizeDiscountRules"); err != nil {
			return fmt.Errorf("failed to add tenants.size_discount_rules: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Tenant{}, "size_price_books") {
		if err := DB.Migrator().AddColumn(&models.Tenant{}, "SizePriceBooks"); err != nil {
			return fmt.Errorf("failed to add tenants.size_price_books: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Tenant{}, "price_plans") {
		if err := DB.Migrator().AddColumn(&models.Tenant{}, "PricePlans"); err != nil {
			return fmt.Errorf("failed to add tenants.price_plans: %w", err)
		}
	}
	if !DB.Migrator().HasColumn(&models.Tenant{}, "active_payment_environment") {
		if err := DB.Migrator().AddColumn(&models.Tenant{}, "ActivePaymentEnvironment"); err != nil {
			return fmt.Errorf("failed to add tenants.active_payment_environment: %w", err)
		}
	}
	if err := DB.Model(&models.Tenant{}).
		Where("active_payment_environment = '' OR active_payment_environment IS NULL").
		Update("active_payment_environment", "sandbox").Error; err != nil {
		return fmt.Errorf("failed to backfill tenants.active_payment_environment: %w", err)
	}
	if !DB.Migrator().HasColumn(&models.PrintOrder{}, "device_id") {
		if err := DB.Migrator().AddColumn(&models.PrintOrder{}, "DeviceID"); err != nil {
			return fmt.Errorf("failed to add print_orders.device_id: %w", err)
		}
	}
	if err := ensurePrintOrderDeviceOrderSchema(); err != nil {
		return err
	}
	if err := ensurePaymentLoginSessionSchema(); err != nil {
		return err
	}
	if err := ensurePaymentConfirmationSchema(); err != nil {
		return err
	}
	if err := ensurePaymentAccountSchema(); err != nil {
		return err
	}
	if err := ensureOpenIDAccountSchema(); err != nil {
		return err
	}
	if err := ensureUserPasswordChangeSchema(); err != nil {
		return err
	}
	if err := ensureServiceCustodySchema(); err != nil {
		return err
	}
	defaultSizePricing, err := json.Marshal(map[string]float64{
		"4x6":  5,
		"5x7":  5,
		"6in":  5,
		"12in": 5,
	})
	if err != nil {
		return fmt.Errorf("failed to marshal default tenants.size_pricing: %w", err)
	}
	tenantPricingBackfill := DB.Model(&models.Tenant{})
	if DB.Dialector.Name() == "postgres" {
		tenantPricingBackfill = tenantPricingBackfill.Where("size_pricing IS NULL OR size_pricing::text IN ('null', '\"\"', '{}')")
	} else {
		tenantPricingBackfill = tenantPricingBackfill.Where("size_pricing = '' OR size_pricing IS NULL")
	}
	if err := tenantPricingBackfill.Update("size_pricing", defaultSizePricing).Error; err != nil {
		return fmt.Errorf("failed to backfill tenants.size_pricing: %w", err)
	}
	defaultSizeDiscountRules, err := json.Marshal(map[string][]map[string]any{
		"4x6": {
			{"min_quantity": 1, "discount_rate": 1.0},
			{"min_quantity": 3, "discount_rate": 0.95},
			{"min_quantity": 5, "discount_rate": 0.8},
		},
		"5x7": {
			{"min_quantity": 1, "discount_rate": 1.0},
			{"min_quantity": 3, "discount_rate": 0.95},
			{"min_quantity": 5, "discount_rate": 0.8},
		},
		"6in": {
			{"min_quantity": 1, "discount_rate": 1.0},
			{"min_quantity": 3, "discount_rate": 0.95},
			{"min_quantity": 5, "discount_rate": 0.8},
		},
		"12in": {
			{"min_quantity": 1, "discount_rate": 1.0},
			{"min_quantity": 3, "discount_rate": 0.95},
			{"min_quantity": 5, "discount_rate": 0.8},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to marshal default tenants.size_discount_rules: %w", err)
	}
	tenantDiscountBackfill := DB.Model(&models.Tenant{})
	if DB.Dialector.Name() == "postgres" {
		tenantDiscountBackfill = tenantDiscountBackfill.Where("size_discount_rules IS NULL OR size_discount_rules::text IN ('null', '\"\"', '{}')")
	} else {
		tenantDiscountBackfill = tenantDiscountBackfill.Where("size_discount_rules = '' OR size_discount_rules IS NULL")
	}
	if err := tenantDiscountBackfill.Update("size_discount_rules", defaultSizeDiscountRules).Error; err != nil {
		return fmt.Errorf("failed to backfill tenants.size_discount_rules: %w", err)
	}
	log.Println("Application database migrations completed")
	return nil
}

func ensureLegacyDevicePrintSchema() error {
	if DB.Migrator().HasTable(&models.Station{}) && !DB.Migrator().HasColumn(&models.Station{}, "serial") {
		if err := DB.Migrator().AddColumn(&models.Station{}, "Serial"); err != nil {
			return fmt.Errorf("failed to add stations.serial: %w", err)
		}
	}
	if err := DB.AutoMigrate(&models.DevicePrintSetting{}); err != nil {
		return fmt.Errorf("failed to migrate device_print_settings: %w", err)
	}
	return nil
}

// Existing tables are not recreated by Migrate; add fields required by current
// order, fulfillment and refund writes without changing historical records.
func ensureLegacyOrderLifecycleSchema() error {
	columns := []struct {
		model any
		field string
	}{
		{&models.PrintOrder{}, "PrintMode"},
		{&models.PrintOrder{}, "PrintCopies"},
		{&models.PrintOrder{}, "PrintSettingsRevision"},
		{&models.PrintFulfillment{}, "RequestedCopies"},
		{&models.PrintFulfillment{}, "PrintedCopies"},
		{&models.PrintFulfillment{}, "WastedCopies"},
		{&models.PaymentRefundRequest{}, "RequestKey"},
		{&models.PaymentRefundRequest{}, "EarlyRefund"},
		{&models.PaymentRefundRequest{}, "EarlyAcknowledged"},
	}
	for _, column := range columns {
		if DB.Migrator().HasColumn(column.model, column.field) {
			continue
		}
		if err := DB.Migrator().AddColumn(column.model, column.field); err != nil {
			return fmt.Errorf("failed to add order lifecycle field %T.%s: %w", column.model, column.field, err)
		}
	}
	if !DB.Migrator().HasIndex(&models.PaymentRefundRequest{}, "RequestKey") {
		if err := DB.Migrator().CreateIndex(&models.PaymentRefundRequest{}, "RequestKey"); err != nil {
			return fmt.Errorf("failed to index payment refund request key: %w", err)
		}
	}
	return nil
}

func ensureDeviceMessagingSchema() error {
	if err := DB.AutoMigrate(&models.DeviceCommandOutbox{}, &models.DeviceTopicTrace{}); err != nil {
		return fmt.Errorf("failed to migrate canonical device messaging schema: %w", err)
	}
	if DB.Migrator().HasColumn(&models.DeviceTopicTrace{}, "dispatch_id") {
		log.Printf("Dropping removed device_topic_traces.dispatch_id column")
		if err := DB.Migrator().DropColumn(&models.DeviceTopicTrace{}, "dispatch_id"); err != nil {
			return fmt.Errorf("failed to drop device_topic_traces.dispatch_id: %w", err)
		}
	}
	return nil
}

func ensureStoragePrincipalSchema() error {
	if !DB.Migrator().HasTable(&models.StoragePrincipal{}) {
		return nil
	}
	columns := []struct {
		name  string
		field string
	}{
		{name: "previous_access_key", field: "PreviousAccessKey"},
		{name: "previous_policy_name", field: "PreviousPolicyName"},
	}
	for _, column := range columns {
		if DB.Migrator().HasColumn(&models.StoragePrincipal{}, column.name) {
			continue
		}
		if err := DB.Migrator().AddColumn(&models.StoragePrincipal{}, column.field); err != nil {
			return fmt.Errorf("failed to add storage_principals.%s: %w", column.name, err)
		}
	}
	return nil
}

func ensureUserPasswordChangeSchema() error {
	if !DB.Migrator().HasColumn(&models.User{}, "password_change_required") {
		if err := DB.Migrator().AddColumn(&models.User{}, "PasswordChangeRequired"); err != nil {
			return fmt.Errorf("failed to add users.password_change_required: %w", err)
		}
	}
	if err := DB.Model(&models.User{}).
		Where("password_change_required IS NULL").
		Update("password_change_required", false).Error; err != nil {
		return fmt.Errorf("failed to backfill users.password_change_required: %w", err)
	}
	return nil
}

func ensureServiceCustodySchema() error {
	columns := []struct {
		model any
		name  string
		field string
	}{
		{model: &models.ServiceWarranty{}, name: "custody_id", field: "CustodyID"},
		{model: &models.ServiceRequest{}, name: "custody_id", field: "CustodyID"},
		{model: &models.ServiceTicketLink{}, name: "custody_id", field: "CustodyID"},
	}
	for _, column := range columns {
		if !DB.Migrator().HasTable(column.model) || DB.Migrator().HasColumn(column.model, column.name) {
			continue
		}
		if err := DB.Migrator().AddColumn(column.model, column.field); err != nil {
			return fmt.Errorf("failed to add service custody column %s: %w", column.name, err)
		}
	}
	return nil
}

func ensurePaymentLoginSessionSchema() error {
	columns := []struct {
		name  string
		field string
	}{
		{name: "login_session_secret_hash", field: "LoginSessionSecretHash"},
		{name: "login_session_expires_at", field: "LoginSessionExpiresAt"},
		{name: "login_session_consumed_at", field: "LoginSessionConsumedAt"},
		{name: "currency", field: "Currency"},
		{name: "payment_environment", field: "PaymentEnvironment"},
	}
	for _, column := range columns {
		if DB.Migrator().HasColumn(&models.Payment{}, column.name) {
			continue
		}
		if err := DB.Migrator().AddColumn(&models.Payment{}, column.field); err != nil {
			return fmt.Errorf("failed to add payments.%s: %w", column.name, err)
		}
	}
	if err := DB.Model(&models.Payment{}).
		Where("currency = '' OR currency IS NULL").
		Update("currency", "CNY").Error; err != nil {
		return fmt.Errorf("failed to backfill payments.currency: %w", err)
	}
	if err := DB.Model(&models.Payment{}).
		Where("payment_environment = '' OR payment_environment IS NULL").
		Update("payment_environment", "sandbox").Error; err != nil {
		return fmt.Errorf("failed to backfill payments.payment_environment: %w", err)
	}
	return nil
}

func ensurePaymentConfirmationSchema() error {
	if !DB.Migrator().HasColumn(&models.Payment{}, "confirmed_at") {
		if err := DB.Migrator().AddColumn(&models.Payment{}, "ConfirmedAt"); err != nil {
			return fmt.Errorf("failed to add payments.confirmed_at: %w", err)
		}
	}
	// Successful legacy rows have no separate confirmation event. Their last
	// update is the least-surprising historical approximation; refunded rows
	// deliberately remain null because their last update is the refund event.
	if err := DB.Model(&models.Payment{}).
		Where("status = ? AND confirmed_at IS NULL", "success").
		UpdateColumn("confirmed_at", gorm.Expr("updated_at")).Error; err != nil {
		return fmt.Errorf("failed to backfill payments.confirmed_at: %w", err)
	}
	return nil
}

func ensurePaymentAccountSchema() error {
	if !DB.Migrator().HasColumn(&models.PaymentConfig{}, "gateway_url") {
		if err := DB.Migrator().AddColumn(&models.PaymentConfig{}, "GatewayURL"); err != nil {
			return fmt.Errorf("failed to add payment_configs.gateway_url: %w", err)
		}
	}
	shouldBackfillAccountNames := false
	if !DB.Migrator().HasColumn(&models.PaymentConfig{}, "account_name") {
		if err := DB.Migrator().AddColumn(&models.PaymentConfig{}, "AccountName"); err != nil {
			return fmt.Errorf("failed to add payment_configs.account_name: %w", err)
		}
		shouldBackfillAccountNames = true
	}
	if !DB.Migrator().HasColumn(&models.Payment{}, "payment_config_id") {
		if err := DB.Migrator().AddColumn(&models.Payment{}, "PaymentConfigID"); err != nil {
			return fmt.Errorf("failed to add payments.payment_config_id: %w", err)
		}
	}
	if err := DB.Model(&models.PaymentConfig{}).
		Where("gateway_type = ? AND is_production = ?", "dummy", true).
		Update("is_production", false).Error; err != nil {
		return fmt.Errorf("failed to move dummy payment configs to sandbox: %w", err)
	}

	if shouldBackfillAccountNames {
		var configs []models.PaymentConfig
		if err := DB.Order("tenant_id, gateway_type, is_production, updated_at DESC, id").Find(&configs).Error; err != nil {
			return fmt.Errorf("failed to load payment configs for account-name migration: %w", err)
		}
		if err := DB.Transaction(func(tx *gorm.DB) error {
			for _, config := range configs {
				accountName := strings.TrimSpace(config.AccountName)
				if accountName == "" {
					accountName = strings.TrimSpace(config.AppID)
				}
				if accountName == "" {
					accountName = config.GatewayType + " account"
				}
				if err := tx.Model(&models.PaymentConfig{}).Where("id = ?", config.ID).Update("account_name", accountName).Error; err != nil {
					return fmt.Errorf("failed to migrate payment account %s: %w", config.ID, err)
				}
			}
			return nil
		}); err != nil {
			return err
		}
	}

	for _, legacyIndex := range []string{
		"idx_payment_config_default_account",
		"idx_payment_configs_is_default",
	} {
		if DB.Migrator().HasIndex(&models.PaymentConfig{}, legacyIndex) {
			if err := DB.Migrator().DropIndex(&models.PaymentConfig{}, legacyIndex); err != nil {
				return fmt.Errorf("failed to drop legacy payment account default index %s: %w", legacyIndex, err)
			}
		}
	}
	return nil
}

func ensureOpenIDAccountSchema() error {
	const oldSubjectIndex = "idx_open_id_accounts_subject"
	if DB.Migrator().HasIndex(&models.OpenIDAccount{}, oldSubjectIndex) {
		if err := DB.Migrator().DropIndex(&models.OpenIDAccount{}, oldSubjectIndex); err != nil {
			return fmt.Errorf("failed to drop legacy openid subject unique index: %w", err)
		}
	}

	const compositeIndex = "idx_openid_account_subject_issuer_tenant"
	if !DB.Migrator().HasIndex(&models.OpenIDAccount{}, compositeIndex) {
		if err := DB.Migrator().CreateIndex(&models.OpenIDAccount{}, compositeIndex); err != nil {
			return fmt.Errorf("failed to create openid composite unique index: %w", err)
		}
	}
	return nil
}

func ensurePrintOrderDeviceOrderSchema() error {
	if DB.Dialector.Name() != "postgres" {
		return nil
	}
	const dropOptionalFKs = `
DO $$
DECLARE
  constraint_name text;
BEGIN
  FOREACH constraint_name IN ARRAY ARRAY[
    'fk_print_orders_user',
    'fk_print_orders_album',
    'fk_print_orders_store',
    'fk_print_orders_payment'
  ] LOOP
    IF EXISTS (
      SELECT 1
      FROM pg_constraint
      WHERE conrelid = 'print_orders'::regclass
        AND conname = constraint_name
    ) THEN
      EXECUTE format('ALTER TABLE print_orders DROP CONSTRAINT %I', constraint_name);
    END IF;
  END LOOP;
END $$;`
	if err := DB.Exec(dropOptionalFKs).Error; err != nil {
		return fmt.Errorf("failed to allow device print orders without optional owner fields: %w", err)
	}
	return nil
}

func ensureMediaJoinTables() error {
	joinTables := []struct {
		name string
		ddl  string
	}{
		{
			name: "image_tags",
			ddl:  "CREATE TABLE IF NOT EXISTS image_tags (image_id text NOT NULL, tag_id text NOT NULL, PRIMARY KEY (image_id, tag_id))",
		},
		{
			name: "album_images",
			ddl:  "CREATE TABLE IF NOT EXISTS album_images (album_id text NOT NULL, image_id text NOT NULL, PRIMARY KEY (album_id, image_id))",
		},
	}
	for _, table := range joinTables {
		if err := DB.Exec(table.ddl).Error; err != nil {
			return fmt.Errorf("failed to ensure %s join table: %w", table.name, err)
		}
	}
	return nil
}

// NewTestConnection establishes an in-memory SQLite connection for testing
func NewTestConnection() (*gorm.DB, error) {
	fakeDSN := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	dialector := sqlite.Open(fakeDSN)

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open test db: %w", err)
	}
	return db, nil
}
