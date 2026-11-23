package flowieconfig

import (
	"os"
	"strings"
)

const defaultControlEndpoint = "https://mqtt.dev.my-photo.xyz"
const managementRPCPath = "/v2/control/rpc"

type Config struct {
	ControlEndpoint       string
	ManagementRPCEndpoint string
	BusinessDomain        string
	ManagementPrincipal   string
	ManagementPassword    string
	PasswordConfigured    bool
}

func CurrentBusinessDomain() string {
	return strings.TrimSpace(os.Getenv("PICIMPACT_DOMAIN"))
}

// Load reads the deployment environment populated by the backend's configuration file.
func Load() Config {
	control := strings.TrimRight(strings.TrimSpace(os.Getenv("FLOWIE_CONTROL_URL")), "/")
	if control == "" {
		control = defaultControlEndpoint
	}
	rpc := strings.TrimSpace(os.Getenv("FLOWIE_MANAGEMENT_RPC_URL"))
	if rpc == "" {
		rpc = control + managementRPCPath
	}
	password := os.Getenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD")
	return Config{
		ControlEndpoint:       control,
		ManagementRPCEndpoint: rpc,
		BusinessDomain:        CurrentBusinessDomain(),
		ManagementPrincipal:   strings.TrimSpace(os.Getenv("FLOWIE_MANAGEMENT_PRINCIPAL")),
		ManagementPassword:    password,
		PasswordConfigured:    strings.TrimSpace(password) != "",
	}
}
