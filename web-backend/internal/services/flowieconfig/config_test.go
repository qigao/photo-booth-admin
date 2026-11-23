package flowieconfig

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadReadsDeploymentConfiguration(t *testing.T) {
	t.Setenv("FLOWIE_CONTROL_URL", " https://flowie.example.test:8443/ ")
	t.Setenv("FLOWIE_MANAGEMENT_RPC_URL", "")
	t.Setenv("PICIMPACT_DOMAIN", " booth ")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", " control-user ")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "configured-test-password")

	config := Load()
	require.Equal(t, "https://flowie.example.test:8443", config.ControlEndpoint)
	require.Equal(t, "https://flowie.example.test:8443/v2/control/rpc", config.ManagementRPCEndpoint)
	require.Equal(t, "booth", config.BusinessDomain)
	require.Equal(t, "control-user", config.ManagementPrincipal)
	require.True(t, config.PasswordConfigured)

	t.Setenv("FLOWIE_MANAGEMENT_RPC_URL", "https://flowie.example.test:8443/custom/rpc")
	require.Equal(t, "https://flowie.example.test:8443/custom/rpc", Load().ManagementRPCEndpoint)
}
