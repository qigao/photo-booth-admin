package flowieconfig

import (
	"encoding/base64"
	"testing"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/secretbox"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newConfigTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	return db
}

func TestLoadUsesEnvironmentUntilRemoteManagementConfigIsSaved(t *testing.T) {
	db := newConfigTestDB(t)
	t.Setenv("FLOWIE_CONTROL_URL", "https://control.environment.example")
	t.Setenv("FLOWIE_MANAGEMENT_RPC_URL", "https://control.environment.example/private/management/rpc")
	t.Setenv("PICIMPACT_DOMAIN", "environment-domain")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "environment-admin")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "environment-password")

	config, err := Load(db)
	require.NoError(t, err)
	require.Equal(t, "https://control.environment.example", config.ControlEndpoint)
	require.Equal(t, "https://control.environment.example/private/management/rpc", config.ManagementRPCEndpoint)
	require.Equal(t, "environment-domain", config.BusinessDomain)
	require.Equal(t, "environment-admin", config.ManagementPrincipal)
	require.Equal(t, "environment-password", config.ManagementPassword)
	require.True(t, config.PasswordConfigured)
}

func TestSavePersistsOneEncryptedRemoteManagementConfig(t *testing.T) {
	db := newConfigTestDB(t)
	t.Setenv("FLOWIE_CONTROL_URL", "https://control.environment.example")
	t.Setenv("PICIMPACT_DOMAIN", "environment-domain")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "environment-admin")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "environment-password")

	saved, err := Save(db, Update{
		ControlEndpoint:       "https://control.saved.example/",
		ManagementRPCEndpoint: "https://control.saved.example/private/management/rpc",
		BusinessDomain:        "warehouse",
		ManagementPrincipal:   "warehouse-control",
		ManagementPassword:    "new-management-password",
	})
	require.NoError(t, err)
	require.Equal(t, "https://control.saved.example", saved.ControlEndpoint)
	require.Equal(t, "https://control.saved.example/private/management/rpc", saved.ManagementRPCEndpoint)
	require.Equal(t, "warehouse", saved.BusinessDomain)
	require.Equal(t, "warehouse-control", saved.ManagementPrincipal)
	require.Equal(t, "new-management-password", saved.ManagementPassword)
	require.True(t, saved.PasswordConfigured)

	var rows []models.SystemConfig
	require.NoError(t, db.Order("key").Find(&rows).Error)
	require.Len(t, rows, 5)
	stored := make(map[string]string, len(rows))
	for _, row := range rows {
		stored[row.Key] = row.Value
	}
	require.Equal(t, "https://control.saved.example", stored[ControlEndpointKey])
	require.Equal(t, "https://control.saved.example/private/management/rpc", stored[ManagementRPCEndpointKey])
	require.Equal(t, "warehouse", stored[BusinessDomainKey])
	require.Equal(t, "warehouse-control", stored[ManagementPrincipalKey])
	require.NotEqual(t, "new-management-password", stored[ManagementPasswordKey])
	require.True(t, secretbox.IsEncrypted(stored[ManagementPasswordKey]))

	loaded, err := Load(db)
	require.NoError(t, err)
	require.Equal(t, saved, loaded)
}

func TestSaveWithBlankPasswordRetainsPersistedSecret(t *testing.T) {
	db := newConfigTestDB(t)
	_, err := Save(db, Update{
		ControlEndpoint:     "https://control.initial.example",
		BusinessDomain:      "warehouse",
		ManagementPrincipal: "warehouse-control",
		ManagementPassword:  "initial-management-password",
	})
	require.NoError(t, err)

	var before models.SystemConfig
	require.NoError(t, db.First(&before, "key = ?", ManagementPasswordKey).Error)

	saved, err := Save(db, Update{
		BusinessDomain:      "warehouse-next",
		ManagementPrincipal: "warehouse-control-next",
	})
	require.NoError(t, err)
	require.Equal(t, "https://control.initial.example", saved.ControlEndpoint)
	require.Equal(t, "initial-management-password", saved.ManagementPassword)

	var after models.SystemConfig
	require.NoError(t, db.First(&after, "key = ?", ManagementPasswordKey).Error)
	require.Equal(t, before.Value, after.Value)
}

func TestSaveRejectsInvalidOrIncompleteRemoteManagementConfig(t *testing.T) {
	tests := []struct {
		name   string
		update Update
	}{
		{
			name: "insecure control endpoint",
			update: Update{
				ControlEndpoint:     "http://control.example.test",
				BusinessDomain:      "warehouse",
				ManagementPrincipal: "warehouse-control",
				ManagementPassword:  "long-enough-password",
			},
		},
		{
			name: "control endpoint contains path",
			update: Update{
				ControlEndpoint:     "https://control.example.test/v2/control",
				BusinessDomain:      "warehouse",
				ManagementPrincipal: "warehouse-control",
				ManagementPassword:  "long-enough-password",
			},
		},
		{
			name: "missing domain",
			update: Update{
				ManagementPrincipal: "warehouse-control",
				ManagementPassword:  "long-enough-password",
			},
		},
		{
			name: "control character in principal",
			update: Update{
				BusinessDomain:      "warehouse",
				ManagementPrincipal: "warehouse\ncontrol",
				ManagementPassword:  "long-enough-password",
			},
		},
		{
			name: "password shorter than sixteen bytes",
			update: Update{
				BusinessDomain:      "warehouse",
				ManagementPrincipal: "warehouse-control",
				ManagementPassword:  "short-password",
			},
		},
		{
			name: "password only contains whitespace",
			update: Update{
				BusinessDomain:      "warehouse",
				ManagementPrincipal: "warehouse-control",
				ManagementPassword:  "                ",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := newConfigTestDB(t)
			_, err := Save(db, test.update)
			require.Error(t, err)

			var count int64
			require.NoError(t, db.Model(&models.SystemConfig{}).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

func TestLoadLegacyStoredManagementConfigUsesEnvironmentControlEndpoint(t *testing.T) {
	db := newConfigTestDB(t)
	t.Setenv("FLOWIE_CONTROL_URL", "https://control.environment.example")
	encryptedPassword, err := secretbox.EncryptString("legacy-management-password")
	require.NoError(t, err)
	require.NoError(t, db.Create([]models.SystemConfig{
		{Key: BusinessDomainKey, Value: "warehouse"},
		{Key: ManagementPrincipalKey, Value: "warehouse-control"},
		{Key: ManagementPasswordKey, Value: encryptedPassword},
	}).Error)

	config, err := Load(db)
	require.NoError(t, err)
	require.Equal(t, "https://control.environment.example", config.ControlEndpoint)
	require.Equal(t, "https://control.environment.example/v2/control/rpc", config.ManagementRPCEndpoint)
	require.Equal(t, "warehouse", config.BusinessDomain)
}

func TestSaveRejectsManagementRPCEndpointOnAnotherOrigin(t *testing.T) {
	db := newConfigTestDB(t)

	_, err := Save(db, Update{
		ControlEndpoint:       "https://control.example.test",
		ManagementRPCEndpoint: "https://attacker.example.test/v2/control/rpc",
		BusinessDomain:        "warehouse",
		ManagementPrincipal:   "warehouse-control",
		ManagementPassword:    "long-enough-password",
	})
	require.ErrorContains(t, err, "management_rpc_endpoint must use the Control endpoint origin")

	var count int64
	require.NoError(t, db.Model(&models.SystemConfig{}).Count(&count).Error)
	require.Zero(t, count)
}

func TestRuntimeSnapshotUsesAppliedConfigAndCanReturnToEnvironmentDefaults(t *testing.T) {
	t.Cleanup(UseEnvironmentDefaults)
	t.Setenv("PICIMPACT_DOMAIN", "environment-domain")
	require.Equal(t, "environment-domain", CurrentBusinessDomain())

	require.NoError(t, ApplyRuntime(Config{
		ControlEndpoint:     "https://control.saved.example",
		BusinessDomain:      "saved-domain",
		ManagementPrincipal: "saved-admin",
		ManagementPassword:  "saved-domain-password",
		PasswordConfigured:  true,
	}))
	require.Equal(t, "saved-domain", CurrentBusinessDomain())

	UseEnvironmentDefaults()
	require.Equal(t, "environment-domain", CurrentBusinessDomain())
}

func TestRefreshRuntimeAllowsMissingEnvironmentManagementConfig(t *testing.T) {
	db := newConfigTestDB(t)
	t.Cleanup(UseEnvironmentDefaults)
	t.Setenv("PICIMPACT_DOMAIN", "")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")

	require.NoError(t, RefreshRuntime(db))
	require.Empty(t, CurrentBusinessDomain())
}
