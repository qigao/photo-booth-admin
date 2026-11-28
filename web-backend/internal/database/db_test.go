package database

import (
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestSeedDevUserDoesNothingWithoutExplicitCredentials(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, DB.AutoMigrate(&models.Tenant{}, &models.User{}))
	t.Setenv("FRAME_DEV_SEED_USERNAME", "")
	t.Setenv("FRAME_DEV_SEED_PASSWORD", "")

	require.NoError(t, SeedDevUser())
	var users int64
	require.NoError(t, DB.Model(&models.User{}).Count(&users).Error)
	assert.Zero(t, users)
}

func TestMigrateRemovesUnusedTenantBillingPlan(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, Migrate())
	require.NoError(t, db.Exec("ALTER TABLE tenants ADD COLUMN billing_plan text").Error)
	require.NoError(t, db.Exec(`INSERT INTO tenants (id, slug, name, subscription_status, billing_plan) VALUES ('legacy-tenant', 'legacy', 'Legacy', 'active', 'pro')`).Error)

	require.NoError(t, Migrate())
	require.NoError(t, Migrate())
	require.False(t, db.Migrator().HasColumn("tenants", "billing_plan"))
	var tenant models.Tenant
	require.NoError(t, db.First(&tenant, "id = ?", "legacy-tenant").Error)
	assert.Equal(t, "active", tenant.SubscriptionStatus)
	assert.Equal(t, "Legacy", tenant.Name)
}

func TestMigrateAddsDisplayNameToExistingFieldBindingRequests(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.FieldWechatBindingRequest{}))
	require.NoError(t, db.Migrator().DropColumn(&models.FieldWechatBindingRequest{}, "DisplayName"))
	require.NoError(t, db.Exec(`INSERT INTO field_wechat_binding_requests
		(id, issuer, subject, status, tenant_id) VALUES ('legacy-binding', 'wechat', 'legacy-subject', 'pending', 'operator-a')`).Error)
	require.False(t, db.Migrator().HasColumn(&models.FieldWechatBindingRequest{}, "display_name"))

	require.NoError(t, Migrate())
	require.NoError(t, Migrate())
	var binding models.FieldWechatBindingRequest
	require.NoError(t, db.First(&binding, "id = ?", "legacy-binding").Error)
	require.Equal(t, "legacy-subject", binding.Subject)
	require.Empty(t, binding.DisplayName)
	require.NoError(t, db.Model(&binding).Update("display_name", "现场运维").Error)
	require.NoError(t, db.First(&binding, "id = ?", "legacy-binding").Error)
	require.Equal(t, "现场运维", binding.DisplayName)
}

func TestMigrateAddsSignatureToExistingSoftwareUploads(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, db.AutoMigrate(&models.SoftwareUpload{}))
	require.NoError(t, db.Exec("ALTER TABLE software_uploads DROP COLUMN signature").Error)
	require.NoError(t, db.Exec(`INSERT INTO software_uploads
		(id, tenant_id, user_id, uploaded_by, model, component, platform, version, filename, size_bytes, status)
		VALUES ('legacy-zip', 'operator-a', 'user-a', 'Admin', 'booth', 'retro', 'windows-msvc-x64', '1.0.0', 'retro.zip', 22, 'uploaded')`).Error)

	require.NoError(t, Migrate())
	require.NoError(t, Migrate())
	var upload models.SoftwareUpload
	require.NoError(t, db.First(&upload, "id = ?", "legacy-zip").Error)
	require.Equal(t, "retro.zip", upload.Filename)
	require.Empty(t, upload.Signature)
	require.NoError(t, db.Model(&upload).Update("signature", "c2ln").Error)
	require.NoError(t, db.First(&upload, "id = ?", "legacy-zip").Error)
	require.Equal(t, "c2ln", upload.Signature)
}

func TestSeedDevUserUsesExplicitUsernameAndPassword(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, DB.AutoMigrate(&models.Tenant{}, &models.User{}))
	t.Setenv("FRAME_DEV_SEED_USERNAME", "local-admin")
	t.Setenv("FRAME_DEV_SEED_PASSWORD", "local-development-password")
	t.Setenv("FRAME_DEV_SEED_ACCOUNT_DOMAIN", "local.example.test")

	require.NoError(t, SeedDevUser())
	var user models.User
	require.NoError(t, DB.Where("email = ?", "local-admin@local.example.test").First(&user).Error)
	require.NotNil(t, user.PasswordHash)
	assert.NoError(t, bcrypt.CompareHashAndPassword([]byte(*user.PasswordHash), []byte("local-development-password")))
	assert.Equal(t, "admin", user.Role)
}

type deviceTopicTraceBeforeCanonicalOperation struct {
	ID         string `gorm:"primaryKey"`
	DispatchID string
}

func (deviceTopicTraceBeforeCanonicalOperation) TableName() string {
	return "device_topic_traces"
}

type deviceCommandOutboxBeforeCanonicalResult struct {
	ID string `gorm:"primaryKey"`
}

func (deviceCommandOutboxBeforeCanonicalResult) TableName() string {
	return "device_command_outboxes"
}

func TestMigrateUpgradesLegacyOrderLifecycleWithoutLosingRows(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() { DB = previousDB })
	db, err := NewTestConnection()
	require.NoError(t, err)
	DB = db
	require.NoError(t, Migrate())
	require.NoError(t, db.Exec(`INSERT INTO print_orders (id, tenant_id, status, total_amount) VALUES ('legacy-order', 'tenant-a', 'paid', 8)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO payment_refund_requests (id, payment_id, tenant_id, provider, requested_by) VALUES ('legacy-refund', 'payment-a', 'tenant-a', 'dummy', 'user-a')`).Error)
	require.NoError(t, db.Migrator().DropIndex(&models.PaymentRefundRequest{}, "RequestKey"))
	for table, fields := range map[string][]string{
		"print_orders":            {"print_mode", "print_copies", "print_settings_revision"},
		"print_fulfillments":      {"requested_copies", "printed_copies", "wasted_copies"},
		"payment_refund_requests": {"request_key", "early_refund", "early_acknowledged"},
	} {
		for _, field := range fields {
			require.NoError(t, db.Exec("ALTER TABLE "+table+" DROP COLUMN "+field).Error)
		}
	}
	require.NoError(t, Migrate())
	require.NoError(t, Migrate(), "upgrade must be idempotent")
	var order models.PrintOrder
	require.NoError(t, db.First(&order, "id = ?", "legacy-order").Error)
	assert.Equal(t, "paid", order.Status)
	assert.Equal(t, 8.0, order.TotalAmount)
	assert.Equal(t, "immediate", order.PrintMode)
	assert.Zero(t, order.PrintCopies)
	order.PrintCopies = 2
	order.PrintSettingsRevision = 1
	require.NoError(t, db.Save(&order).Error)
	var refund models.PaymentRefundRequest
	require.NoError(t, db.First(&refund, "id = ?", "legacy-refund").Error)
	assert.False(t, refund.EarlyRefund)
	assert.False(t, refund.EarlyAcknowledged)
	refund.RequestKey = "retry-key"
	require.NoError(t, db.Save(&refund).Error)
	fulfillment := models.PrintFulfillment{ID: "new-fulfillment", TenantID: "tenant-a", OrderID: order.ID, SourceDeviceID: "device-a", TargetDeviceID: "device-a", TargetOwnerType: "station", SourceEventID: "event-a", CommandMessageID: "command-a", OperationID: "operation-a", Generation: "1", Status: "pending", RequestedCopies: 2, Manifest: []byte(`{}`)}
	require.NoError(t, db.Create(&fulfillment).Error)
	var loaded models.PrintFulfillment
	require.NoError(t, db.First(&loaded, "id = ?", fulfillment.ID).Error)
	assert.Equal(t, 2, loaded.RequestedCopies)
	assert.Nil(t, loaded.PrintedCopies)
	assert.Nil(t, loaded.WastedCopies)
	assert.True(t, db.Migrator().HasIndex(&models.PaymentRefundRequest{}, "RequestKey"))
}

func TestMigrateAddsStorageAssetStatusToExistingTable(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() {
		DB = previousDB
	})

	db, err := NewTestConnection()
	assert.NoError(t, err)
	DB = db

	assert.NoError(t, db.Exec(`
		CREATE TABLE storage_assets (
			id text PRIMARY KEY,
			tenant_id text NOT NULL,
			owner_type text NOT NULL,
			owner_id text NOT NULL,
			asset_type text NOT NULL,
			bucket text NOT NULL,
			storage_key text NOT NULL,
			content_type text,
			size_bytes integer NOT NULL DEFAULT 0,
			sha256 text,
			visibility text NOT NULL DEFAULT 'private',
			source_resource_type text,
			source_resource_id text,
			created_by_user_id text,
			created_at datetime,
			updated_at datetime,
			deleted_at datetime
		);
	`).Error)
	assert.NoError(t, db.Exec(`
		INSERT INTO storage_assets (
			id, tenant_id, owner_type, owner_id, asset_type, bucket, storage_key, size_bytes, visibility
		) VALUES (
			'asset-existing', 'tenant-a', 'station', 'station-a', 'photo', 'picimpact', 'beijing/great-wall/station-a/photos/a.jpg', 10, 'private'
		);
	`).Error)

	assert.NoError(t, Migrate())
	assert.True(t, DB.Migrator().HasColumn(&models.StorageAsset{}, "status"))
	assert.True(t, DB.Migrator().HasColumn(&models.PrintOrder{}, "device_id"))
	assert.True(t, DB.Migrator().HasColumn(&models.PrintOrder{}, "business_currency"))
	assert.True(t, DB.Migrator().HasColumn(&models.PrintOrder{}, "business_location"))
	assert.True(t, DB.Migrator().HasTable(&models.BSIBusinessReceipt{}))
	assert.True(t, DB.Migrator().HasTable("image_tags"))
	assert.True(t, DB.Migrator().HasTable("album_images"))

	var asset models.StorageAsset
	assert.NoError(t, DB.First(&asset, "id = ?", "asset-existing").Error)
	assert.Equal(t, models.StorageAssetStatusReady, asset.Status)
}

func TestMigrateAddsPaymentConfirmationTimeWithoutUsingRefundUpdateTime(t *testing.T) {
	db, err := NewTestConnection()
	require.NoError(t, err)
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	createdAt := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	updatedAt := time.Date(2026, 9, 13, 1, 0, 0, 0, time.UTC)
	refundedUpdatedAt := time.Date(2026, 9, 13, 2, 0, 0, 0, time.UTC)
	require.NoError(t, db.AutoMigrate(&models.Payment{}))
	require.NoError(t, db.Create(&models.Payment{
		ID:        "legacy-success-payment",
		TenantID:  "legacy-payment-tenant",
		Status:    "success",
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
	}).Error)
	require.NoError(t, db.Create(&models.Payment{
		ID:        "legacy-refunded-payment",
		TenantID:  "legacy-payment-tenant",
		Status:    "refunded",
		CreatedAt: createdAt,
		UpdatedAt: refundedUpdatedAt,
	}).Error)
	require.NoError(t, db.Migrator().DropColumn(&models.Payment{}, "ConfirmedAt"))
	require.False(t, db.Migrator().HasColumn(&models.Payment{}, "confirmed_at"))

	require.NoError(t, Migrate())
	require.True(t, db.Migrator().HasColumn(&models.Payment{}, "confirmed_at"))

	var success, refunded models.Payment
	require.NoError(t, db.First(&success, "id = ?", "legacy-success-payment").Error)
	require.NotNil(t, success.ConfirmedAt)
	require.Equal(t, updatedAt, success.ConfirmedAt.UTC())
	require.NoError(t, db.First(&refunded, "id = ?", "legacy-refunded-payment").Error)
	require.Nil(t, refunded.ConfirmedAt)
}

func TestMigrateAddsStoragePrincipalMigrationFieldsToExistingTable(t *testing.T) {
	previousDB := DB
	t.Cleanup(func() {
		DB = previousDB
	})

	db, err := NewTestConnection()
	assert.NoError(t, err)
	DB = db

	assert.NoError(t, db.Exec(`
		CREATE TABLE storage_principals (
			id text PRIMARY KEY,
			tenant_id text NOT NULL,
			owner_type text NOT NULL,
			owner_id text NOT NULL,
			access_key text NOT NULL,
			secret_key_ciphertext text NOT NULL,
			policy_name text NOT NULL,
			allowed_prefixes text,
			allowed_actions text,
			enabled numeric NOT NULL DEFAULT 1,
			sync_status text NOT NULL DEFAULT 'pending',
			last_sync_error text,
			last_synced_at datetime,
			created_at datetime,
			updated_at datetime,
			deleted_at datetime
		);
	`).Error)

	assert.NoError(t, Migrate())
	assert.True(t, DB.Migrator().HasColumn(&models.StoragePrincipal{}, "previous_access_key"))
	assert.True(t, DB.Migrator().HasColumn(&models.StoragePrincipal{}, "previous_policy_name"))
}

func TestMigrateReplacesTraceDispatchColumnAndAddsCommandResult(t *testing.T) {
	db, err := NewTestConnection()
	assert.NoError(t, err)
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	assert.NoError(t, DB.Migrator().CreateTable(&deviceTopicTraceBeforeCanonicalOperation{}))
	assert.NoError(t, DB.Migrator().CreateTable(&deviceCommandOutboxBeforeCanonicalResult{}))
	assert.True(t, DB.Migrator().HasColumn(&deviceTopicTraceBeforeCanonicalOperation{}, "dispatch_id"))

	assert.NoError(t, Migrate())
	assert.True(t, DB.Migrator().HasColumn(&models.DeviceTopicTrace{}, "operation_id"))
	assert.False(t, DB.Migrator().HasColumn(&deviceTopicTraceBeforeCanonicalOperation{}, "dispatch_id"))
	assert.True(t, DB.Migrator().HasColumn(&models.DeviceCommandOutbox{}, "result_json"))
}

func TestMigrateMovesDummyPaymentConfigsToSandbox(t *testing.T) {
	db, err := NewTestConnection()
	assert.NoError(t, err)
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	assert.NoError(t, DB.AutoMigrate(&models.Tenant{}, &models.PaymentConfig{}))
	assert.NoError(t, DB.Create(&models.Tenant{
		ID:                       "tenant-payment-migration",
		Name:                     "Payment Migration",
		Slug:                     "payment-migration",
		ActivePaymentEnvironment: "sandbox",
	}).Error)
	assert.NoError(t, DB.Create(&models.PaymentConfig{
		ID:           "legacy-production-dummy",
		TenantID:     "tenant-payment-migration",
		GatewayType:  "dummy",
		AccountName:  "Legacy production dummy",
		IsEnabled:    true,
		IsProduction: true,
	}).Error)

	assert.NoError(t, Migrate())

	var config models.PaymentConfig
	assert.NoError(t, DB.First(&config, "id = ?", "legacy-production-dummy").Error)
	assert.False(t, config.IsProduction)
	assert.True(t, config.IsEnabled)
}

func TestMigrateAddsPaymentGatewayURLToExistingTable(t *testing.T) {
	db, err := NewTestConnection()
	assert.NoError(t, err)
	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })

	assert.NoError(t, DB.AutoMigrate(&models.Tenant{}, &models.PaymentConfig{}))
	assert.NoError(t, DB.Create(&models.Tenant{
		ID:   "tenant-gateway-url-migration",
		Name: "Gateway URL Migration",
		Slug: "gateway-url-migration",
	}).Error)
	assert.NoError(t, DB.Create(&models.PaymentConfig{
		ID:          "legacy-payment-config",
		TenantID:    "tenant-gateway-url-migration",
		GatewayType: "alipay",
		AccountName: "legacy",
		IsEnabled:   true,
	}).Error)
	assert.NoError(t, DB.Migrator().DropColumn(&models.PaymentConfig{}, "GatewayURL"))
	assert.False(t, DB.Migrator().HasColumn(&models.PaymentConfig{}, "gateway_url"))

	assert.NoError(t, Migrate())
	assert.True(t, DB.Migrator().HasColumn(&models.PaymentConfig{}, "gateway_url"))

	var config models.PaymentConfig
	assert.NoError(t, DB.First(&config, "id = ?", "legacy-payment-config").Error)
	assert.Equal(t, "legacy", config.AccountName)
	assert.Empty(t, config.GatewayURL)
}
