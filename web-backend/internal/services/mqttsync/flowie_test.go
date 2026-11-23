package mqttsync

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/stretchr/testify/require"
)

func TestFlowieHTTPClientConnectsToManagementTLSWithoutALPN(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Proto != "HTTP/1.1" {
			http.Error(w, "expected HTTP/1.1", http.StatusHTTPVersionNotSupported)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if len(hello.SupportedProtos) != 0 {
			return nil, fmt.Errorf("management listener does not negotiate ALPN")
		}
		return nil, nil
	}}
	server.StartTLS()
	t.Cleanup(server.Close)

	caFile := filepath.Join(t.TempDir(), "flowie-ca.pem")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{
		Type: "CERTIFICATE", Bytes: server.Certificate().Raw,
	}), 0600))
	client, err := newFlowieHTTPClient(time.Second*5, caFile)
	require.NoError(t, err)
	t.Cleanup(client.CloseIdleConnections)
	response, err := client.Get(server.URL)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, http.StatusNoContent, response.StatusCode)
}

func TestFlowieCredentialTokenValidRequiresVersionedBase64URLToken(t *testing.T) {
	valid := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(make([]byte, flowieCredentialSecretSize))
	require.True(t, flowieCredentialTokenValid(valid))
	require.False(t, flowieCredentialTokenValid("plain-device-password"))
	require.False(t, flowieCredentialTokenValid(flowieCredentialTokenPrefix+base64.RawURLEncoding.EncodeToString(make([]byte, flowieCredentialSecretSize-1))))
	require.False(t, flowieCredentialTokenValid(flowieCredentialTokenPrefix+base64.StdEncoding.EncodeToString(make([]byte, flowieCredentialSecretSize))))
}

func TestFlowieConfigRequiresExplicitDomain(t *testing.T) {
	t.Setenv("FLOWIE_CONTROL_URL", "")
	t.Setenv("PICIMPACT_DOMAIN", "")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "booth")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "booth-admin-password")
	t.Setenv("FLOWIE_AUTH_SERVICE_ID", "xxxxxx")
	t.Setenv("FLOWIE_AUTH_SERVICE_DOMAIN", "booth")
	t.Setenv("FLOWIE_HTTP_TIMEOUT", "")
	t.Setenv("FLOWIE_ACL_ORDINAL_START", "")
	t.Setenv("FLOWIE_ALLOW_INSECURE_HTTP", "")

	_, err := flowieConfigFromEnv()
	require.EqualError(t, err, "PICIMPACT_DOMAIN is required")
}

func TestFlowieRuntimeConfigUsesSavedManagementCredentials(t *testing.T) {
	db, err := database.NewTestConnection()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	t.Setenv("PAYMENT_CONFIG_ENCRYPTION_KEY", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("FLOWIE_CONTROL_URL", "https://control.environment.example")
	t.Setenv("PICIMPACT_DOMAIN", "environment-domain")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "environment-admin")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "environment-password")
	_, err = flowieconfig.Save(db, flowieconfig.Update{
		ControlEndpoint:       "https://control.saved.example",
		ManagementRPCEndpoint: "https://control.saved.example/private/management/rpc",
		BusinessDomain:        "saved-domain",
		ManagementPrincipal:   "saved-domain-admin",
		ManagementPassword:    "saved-domain-password",
	})
	require.NoError(t, err)

	config, err := flowieConfigFromRuntime(db)
	require.NoError(t, err)
	require.Equal(t, "https://control.saved.example", config.ControlURL)
	require.Equal(t, "https://control.saved.example/private/management/rpc", config.ManagementRPCURL)
	require.Equal(t, "saved-domain", config.RootGroup)
	require.Equal(t, "saved-domain-admin", config.ManagementPrincipal)
	require.Equal(t, "saved-domain-password", config.ManagementPassword)
}

func TestFlowieManagementRPCUsesConfiguredCompleteEndpoint(t *testing.T) {
	const customRPCPath = "/private/management/rpc"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, customRPCPath, r.URL.Path)
		var request struct {
			ID uint64 `json:"id"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"domain":"root-a","policy_version":1,"draft_rules":0,"published_rules":0}}`, request.ID)
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		ManagementRPCURL:    server.URL + customRPCPath,
		RootGroup:           "root-a",
		ManagementPrincipal: "picimpact-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "picimpact-verifier",
		ServiceDomain:       "root-a",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	var result flowieSystemStatus
	require.NoError(t, client.rpcLocked(context.Background(), "control.system.status", map[string]any{}, &result))
	require.Equal(t, "root-a", result.Domain)
}

func TestNewFlowieClientRequiresHTTPS(t *testing.T) {
	_, err := newFlowieClient(flowieClientConfig{
		ControlURL:          "http://flowie.internal",
		RootGroup:           "root-a",
		ManagementPrincipal: "picimpact-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "picimpact-verifier",
		ServiceDomain:       "root-a",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
	}, nil)
	require.EqualError(t, err, "FLOWIE_CONTROL_URL must use HTTPS")
}

func TestFlowieManagementLoginRequiresOpaque64CharacterSession(t *testing.T) {
	tests := []struct {
		name       string
		session    string
		wantErr    string
		wantStored string
	}{
		{name: "rejects short token", session: "short-session", wantErr: "Flowie management login returned an invalid session cookie"},
		{name: "accepts opaque token", session: strings.Repeat("s", 64), wantStored: strings.Repeat("s", 64)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, flowieManagementLoginPath, r.URL.Path)
				http.SetCookie(w, &http.Cookie{Name: flowieSessionCookie, Value: test.session, Path: "/v2/control"})
				w.Header().Set("Location", "/v2/control/dashboard")
				w.WriteHeader(http.StatusSeeOther)
			}))
			t.Cleanup(server.Close)

			client, err := newFlowieClient(flowieClientConfig{
				ControlURL:          server.URL,
				RootGroup:           "root-a",
				ManagementPrincipal: "picimpact-admin",
				ManagementPassword:  "management-password-2026",
				ServiceID:           "picimpact-verifier",
				ServiceDomain:       "platform-services",
				ServiceToken:        "service-token",
				OrdinalStart:        flowieDefaultOrdinalStart,
				AllowInsecureHTTP:   true,
			}, nil)
			require.NoError(t, err)

			err = client.loginLocked(context.Background())
			if test.wantErr != "" {
				require.EqualError(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.wantStored, client.sessionToken)
		})
	}
}

func TestFlowieACLDocumentUsesCanonicalDeviceScope(t *testing.T) {
	principal := &models.MQTTPrincipal{
		ID:         "client-7f4c12",
		TenantID:   "tenant-a",
		RegionID:   "beijing",
		GroupID:    "great-wall",
		DeviceName: "station-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-a",
		Username:   "station-a",
		PolicyKind: principalPolicyStation,
	}

	spec, err := flowieACLDocument(principal, "root-a")
	require.NoError(t, err)
	require.Equal(t, "user station-a allow {\n"+
		"  write topic root-a/service/client-7f4c12/camera/event\n"+
		"  read topic root-a/groups/great-wall/devices/client-7f4c12/camera/command\n"+
		"  write topic root-a/service/client-7f4c12/trident/event\n"+
		"  read topic root-a/groups/great-wall/devices/client-7f4c12/trident/command\n"+
		"}", spec.Document)
	require.Contains(t, spec.Checks, flowieACLCheck{Access: "connect", Topic: "client-7f4c12-camera", ClientID: "client-7f4c12-camera"})
	require.Contains(t, spec.Checks, flowieACLCheck{Access: "connect", Topic: "client-7f4c12-trident", ClientID: "client-7f4c12-trident"})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "write", Topic: "root-a/service/client-7f4c12/camera/event", ClientID: "client-7f4c12-camera",
	})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "read", Topic: "root-a/groups/great-wall/devices/client-7f4c12/trident/command", ClientID: "client-7f4c12-trident",
	})
	require.NotContains(t, spec.Document, "process")
	require.NotContains(t, spec.Document, "payment")
	require.True(t, isFlowieOwnedDraftRule(spec.Document, "station-a"))
}

func TestFlowieACLDocumentPreservesTypedDeviceTopics(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", "")
	principal := &models.MQTTPrincipal{
		ID:         "client-7f4c12",
		TenantID:   "tenant-a",
		RegionID:   "beijing",
		GroupID:    "great-wall",
		DeviceName: "station-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-a",
		Username:   "station-a",
		PolicyKind: principalPolicyStation,
	}

	spec, err := flowieACLDocument(principal, "root-a")
	require.NoError(t, err)
	require.Equal(t, "user station-a allow {\n"+
		"  write topic root-a/service/client-7f4c12/camera/event\n"+
		"  read topic root-a/groups/great-wall/devices/client-7f4c12/camera/command\n"+
		"  write topic root-a/service/client-7f4c12/trident/event\n"+
		"  read topic root-a/groups/great-wall/devices/client-7f4c12/trident/command\n"+
		"}", spec.Document)
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "write", Topic: "root-a/service/client-7f4c12/camera/event",
		ClientID: "client-7f4c12-camera",
	})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "read", Topic: "root-a/groups/great-wall/devices/client-7f4c12/trident/command",
		ClientID: "client-7f4c12-trident",
	})
}

func TestFlowieACLDocumentUsesBaseClientIDForDeviceTopics(t *testing.T) {
	const deviceUUID = "4fc55867-cdb8-4458-9ba7-afca8e4e2867"
	const clientID = "c69ad8e3-4065-4907-ae78-54e4067c36b1"
	spec, err := flowieACLDocument(&models.MQTTPrincipal{
		ID:         clientID,
		RegionID:   "beijing",
		GroupID:    "mutianyu",
		DeviceName: deviceUUID,
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    deviceUUID,
		Username:   deviceUUID,
		PolicyKind: principalPolicyStation,
	}, "booth")
	require.NoError(t, err)
	require.Equal(t, "user "+deviceUUID+" allow {\n"+
		"  write topic booth/service/"+clientID+"/camera/event\n"+
		"  read topic booth/groups/mutianyu/devices/"+clientID+"/camera/command\n"+
		"  write topic booth/service/"+clientID+"/trident/event\n"+
		"  read topic booth/groups/mutianyu/devices/"+clientID+"/trident/command\n"+
		"}", spec.Document)
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "write", Topic: "booth/service/" + clientID + "/camera/event", ClientID: clientID + "-camera",
	})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "read", Topic: "booth/groups/mutianyu/devices/" + clientID + "/trident/command", ClientID: clientID + "-trident",
	})
	require.NotContains(t, spec.Document, "devices/%")
}

func TestFlowieACLDocumentUsesDeviceTemplateForPrinter(t *testing.T) {
	spec, err := flowieACLDocument(&models.MQTTPrincipal{
		ID:         "printer-client-7",
		RegionID:   "beijing",
		GroupID:    "mutianyu",
		OwnerType:  models.MQTTPrincipalOwnerPrinter,
		OwnerID:    "printer-7",
		Username:   "tenant-booth-printer-printer-7",
		PolicyKind: principalPolicyPrinter,
	}, "booth")
	require.NoError(t, err)
	require.Equal(t, "user tenant-booth-printer-printer-7 allow {\n"+
		"  write topic booth/service/printer-client-7/trident/event\n"+
		"  read topic booth/groups/mutianyu/devices/printer-client-7/trident/command\n"+
		"}", spec.Document)
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "write", Topic: "booth/service/printer-client-7/trident/event", ClientID: "printer-client-7-trident",
	})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "read", Topic: "booth/groups/mutianyu/devices/printer-client-7/trident/command", ClientID: "printer-client-7-trident",
	})
	require.NotContains(t, spec.Document, "/camera/")
}

func TestFlowieDeviceACLTemplateOverridableByEnv(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/camera/event
  read topic {{.Domain}}/groups/{{.Group}}/devices/{{.ClientID}}/camera/command
  deny read topic {{.Domain}}/groups/{{.Group}}/devices/{{.ClientID}}/trident/command
}`)
	spec, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.NoError(t, err)
	require.Equal(t, []flowiePolicyEntry{
		{Effect: "allow", Access: "write", Topic: "root-a/service/client-7f4c12/camera/event"},
		{Effect: "allow", Access: "read", Topic: "root-a/groups/great-wall/devices/client-7f4c12/camera/command"},
		{Effect: "deny", Access: "read", Topic: "root-a/groups/great-wall/devices/client-7f4c12/trident/command"},
	}, spec.Entries)
	require.Contains(t, spec.Document, "read topic root-a/groups/great-wall/devices/client-7f4c12/camera/command")
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "write", Topic: "root-a/service/client-7f4c12/camera/event", ClientID: "client-7f4c12-camera",
	})
	require.Contains(t, spec.Checks, flowieACLCheck{
		Access: "read", Topic: "root-a/groups/great-wall/devices/client-7f4c12/camera/command", ClientID: "client-7f4c12-camera",
	})
}

func TestFlowieDeviceACLTemplateRejectsMQTTPlaceholdersInDeviceSegment(t *testing.T) {
	for _, placeholder := range []string{"%u", "%c", "%camera", "%trident"} {
		t.Run(placeholder, func(t *testing.T) {
			t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", "user {{.Username}} allow {\n"+
				"  read topic {{.Domain}}/groups/{{.Group}}/devices/"+placeholder+"/camera/command\n}")
			_, err := flowieACLDocument(&models.MQTTPrincipal{
				ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
				OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
				PolicyKind: principalPolicyStation,
			}, "root-a")
			require.EqualError(t, err, `device ACL topic "root-a/groups/great-wall/devices/`+placeholder+`/camera/command" must use its exact base client ID`)
		})
	}
}

func TestFlowieDeviceACLTemplateRuntimeOverrideWinsOverEnvironment(t *testing.T) {
	t.Cleanup(func() {
		require.NoError(t, SetDeviceACLTemplateOverride(""))
	})
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/camera/event
}`)

	runtimeTemplate := `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`
	require.NoError(t, SetDeviceACLTemplateOverride(runtimeTemplate))

	spec, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.NoError(t, err)
	require.Contains(t, spec.Document, "/trident/event")
	require.NotContains(t, spec.Document, "/camera/event")
	require.Equal(t, runtimeTemplate, DeviceACLTemplateOverride())
	require.Equal(t, DeviceACLTemplateSourceRuntime, DeviceACLTemplateSource())
}

func TestFlowieDeviceACLTemplateRejectsInvalidRuntimeOverrideWithoutReplacingCurrent(t *testing.T) {
	t.Cleanup(func() {
		require.NoError(t, SetDeviceACLTemplateOverride(""))
	})
	validTemplate := `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`
	require.NoError(t, SetDeviceACLTemplateOverride(validTemplate))

	err := SetDeviceACLTemplateOverride("user {{.Username}} allow {\r\n  publish topic invalid\r\n}")
	require.Error(t, err)
	require.Equal(t, validTemplate, DeviceACLTemplateOverride())
}

func TestFlowieDeviceACLTemplateRejectsNonCanonicalLineEndings(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", "user {{.Username}} allow {\r\n  write topic {{.Domain}}/service/{{.ClientID}}/camera/event\r\n}")
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.EqualError(t, err, "device ACL document must use canonical LF line endings and whitespace")
}

func TestFlowieDeviceACLTemplateRejectsNonCanonicalTopicSpacing(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", `user {{.Username}} allow {
  write topic  {{.Domain}}/service/{{.ClientID}}/camera/event
}`)
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.EqualError(t, err, "device ACL document must use canonical LF line endings and whitespace")
}

func TestFlowieDeviceACLTemplateRejectsReadWriteEventEntry(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", `user {{.Username}} allow {
  readwrite topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`)
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.ErrorContains(t, err, "must write events")
}

func TestFlowieDeviceACLTemplateRejectsReadAccessToServiceEvent(t *testing.T) {
	principal := &models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}
	_, err := flowieDeviceACLDocumentWithTemplate(principal, "root-a", `user {{.Username}} allow {
  readwrite topic {{.Domain}}/service/{{.ClientID}}/camera/event
}`)
	require.ErrorContains(t, err, "must write events")
}

func TestFlowieDeviceACLTemplateRejectsUnsupportedStatement(t *testing.T) {
	t.Setenv("FLOWIE_DEVICE_ACL_TEMPLATE", `user {{.Username}} allow {
  publish topic {{.Domain}}/service/{{.ClientID}}/camera/event
}`)
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		ID: "client-7f4c12", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a",
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported statement")
}

func TestFlowieACLDocumentRejectsManagementBoundaryOverflow(t *testing.T) {
	principal := &models.MQTTPrincipal{
		ID:         "backend-client",
		OwnerType:  models.MQTTPrincipalOwnerService,
		OwnerID:    "backend",
		Username:   "picimpact-backend",
		PolicyKind: principalPolicyBackendService,
	}
	for index := 0; index < 40; index++ {
		principal.SubscribeTopicFilters = append(principal.SubscribeTopicFilters,
			fmt.Sprintf("booth/groups/region-%02d/group-%02d/devices/+/camera/event", index, index))
	}
	_, err := flowieACLDocument(principal, "booth")
	require.ErrorContains(t, err, "maximum is 2047")
}

func TestFlowieOwnedDraftRulesOnlyRecognizeCanonicalDocuments(t *testing.T) {
	require.True(t, isFlowieOwnedDraftRule(
		"user station-a allow {\n  write topic root-a/groups/great-wall/devices/%u/event\n}",
		"station-a",
	))
	require.False(t, isFlowieOwnedDraftRule(
		"allow|principal|station-a|root-a|connect|generic|prefix|client-7f4c12",
		"station-a",
	))
	require.False(t, isFlowieOwnedDraftRule(
		"user other-station allow",
		"station-a",
	))
	require.False(t, isFlowieOwnedDraftRule(
		"user station-a allow\nwrite topic root-a/groups/great-wall/devices/%u/event",
		"station-a",
	))
}

func TestFlowieACLDocumentRejectsInvalidIdentifier(t *testing.T) {
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		ID:         "client-7f4c12",
		Username:   `station\\escape`,
		PolicyKind: principalPolicyStation,
	}, "root-a")
	require.EqualError(t, err, "flowie ACL principal or Domain is not a valid identifier")
}

func TestFlowieACLDocumentRejectsUnresolvedPolicy(t *testing.T) {
	_, err := flowieACLDocument(&models.MQTTPrincipal{
		OwnerType: models.MQTTPrincipalOwnerUser,
		OwnerID:   "user-a",
		Username:  "user-a",
	}, "root-a")
	require.EqualError(t, err, "mqtt principal policy is unresolved for user/user-a")
}

func TestFlowiePrincipalTypeRecognizesServiceOwner(t *testing.T) {
	require.Equal(t, "service", flowiePrincipalType(&models.MQTTPrincipal{
		OwnerType: models.MQTTPrincipalOwnerService,
		OwnerID:   "backend",
	}))
}

func TestFlowieAuthPreflightsManagementIdentityOnAmbiguousForbidden(t *testing.T) {
	identities := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieAuthPath, r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "Bearer service-token", r.Header.Get("Authorization"))
		require.Equal(t, "xxxxxx", r.Header.Get("X-Flowie-Service-Id"))
		require.Equal(t, "booth", r.Header.Get("X-Flowie-Service-Domain"))
		var request struct {
			Identity string `json:"identity"`
			Protocol string `json:"protocol"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, "mqtt5", request.Protocol)
		identities = append(identities, request.Identity)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"version":3,"authenticated":false}`))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		RootGroup:           "booth",
		ManagementPrincipal: "booth-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "xxxxxx",
		ServiceDomain:       "booth",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)

	_, valid, err := client.authenticatePrincipalLocked(context.Background(), &models.MQTTPrincipal{
		Username: "station-a",
		Password: "station-password-2026",
	})
	require.False(t, valid)
	require.EqualError(t, err, "Flowie Auth rejected the configured service caller or management credential")
	require.Equal(t, []string{"station-a", "booth-admin"}, identities)
}

func TestFlowieACLCheckUsesVersionFourServiceCredentialContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieACLCheckPath, r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "Bearer service-token", r.Header.Get("Authorization"))
		require.Equal(t, "xxxxxx", r.Header.Get("X-Flowie-Service-Id"))
		require.Equal(t, "booth", r.Header.Get("X-Flowie-Service-Domain"))
		var request flowieACLCheckRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, 4, request.Version)
		require.Equal(t, "write", request.Access)
		require.Equal(t, "booth/service/station-a/camera/event", request.Topic)
		require.Equal(t, "station-a", request.Username)
		require.Equal(t, "client-a-camera", request.ClientID)
		require.Equal(t, uint64(17), request.Principal.PolicyVersion)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":4,"allowed":true,"reason":"allow_rule","policy_version":17}`))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		RootGroup:           "booth",
		ManagementPrincipal: "booth-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "xxxxxx",
		ServiceDomain:       "booth",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)

	decision, err := client.aclCheckLocked(context.Background(), &models.MQTTPrincipal{
		ID:       "client-a",
		Username: "station-a",
	}, flowieAuthenticatedPrincipal{
		ID: "station-a", Type: "device", Domain: "booth", ExpiresAt: 4_000_000_000, PolicyVersion: 17,
	}, flowieACLCheck{Access: "write", Topic: "booth/service/station-a/camera/event", ClientID: "client-a-camera"})
	require.NoError(t, err)
	require.True(t, decision.Allowed)
}

func TestDesiredFlowieGroupMapsTenantBelowRoot(t *testing.T) {
	groupID, err := desiredFlowieGroupID(&models.MQTTPrincipal{
		RegionID:  "beijing",
		GroupID:   "great-wall",
		OwnerType: models.MQTTPrincipalOwnerStation,
		Username:  "station-a",
	}, "root-a")
	require.NoError(t, err)
	require.Equal(t, "great-wall", groupID)
}

func TestDesiredFlowieGroupLeavesBackendServiceWithoutGroup(t *testing.T) {
	groupID, err := desiredFlowieGroupID(&models.MQTTPrincipal{
		OwnerType: models.MQTTPrincipalOwnerService,
		Username:  "picimpact-backend",
	}, "root-a")
	require.NoError(t, err)
	require.Empty(t, groupID)
}

func TestDesiredFlowieGroupRequiresRegionForMachinePrincipal(t *testing.T) {
	_, err := desiredFlowieGroupID(&models.MQTTPrincipal{
		OwnerType: models.MQTTPrincipalOwnerStation,
		Username:  "station-a",
	}, "root-a")
	require.EqualError(t, err, `Flowie Region ID "" is invalid`)
}

func TestDesiredFlowieGroupRejectsProtocolOversizeID(t *testing.T) {
	_, err := desiredFlowieGroupID(&models.MQTTPrincipal{
		RegionID:  "beijing",
		GroupID:   strings.Repeat("a", 256),
		OwnerType: models.MQTTPrincipalOwnerStation,
		Username:  "station-a",
	}, "root-a")
	require.Error(t, err)
	require.Contains(t, err.Error(), "Flowie Group ID")
}

func TestDeletePrincipalUsesSubjectIdentityForPolicyRule(t *testing.T) {
	type observedDelete struct {
		DomainID    string `json:"domain_id"`
		SubjectKind string `json:"subject_kind"`
		SubjectID   string `json:"subject_id"`
		RequestID   string `json:"request_id"`
	}
	deletes := make([]observedDelete, 0, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieManagementRPCPath, r.URL.Path)
		var request struct {
			ID     uint64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		var result any
		switch request.Method {
		case "control.system.status":
			result = map[string]any{"domain": "booth", "policy_version": 0, "draft_rules": 1, "published_rules": 0}
		case "control.user.get":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": flowieRPCNotFound, "message": "not found"},
			})
			return
		case "control.policy.subject_rule.list":
			result = map[string]any{"items": []map[string]any{{
				"subject_kind": "user", "subject_id": "station-a", "ordinal": flowieDefaultOrdinalStart,
				"connection": "allow", "entries": []map[string]any{{"effect": "allow", "access": "read", "topic": "booth/#"}},
				"revision": 7, "updated_at": 1_787_960_266,
			}}, "has_more": false}
		case "control.policy.subject_rule.delete":
			var params observedDelete
			require.NoError(t, json.Unmarshal(request.Params, &params))
			deletes = append(deletes, params)
			result = map[string]any{"replayed": false}
		case "control.policy.validate":
			result = map[string]any{"rule_count": 0, "deny_rule_count": 0}
		case "control.policy.publish":
			result = map[string]any{"policy_version": 1, "replayed": false}
		default:
			t.Fatalf("unexpected Flowie method %s", request.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL: server.URL, RootGroup: "booth", ManagementPrincipal: "booth-admin",
		ManagementPassword: "management-password-2026", ServiceID: "xxxxxx", ServiceDomain: "booth",
		ServiceToken: "service-token", OrdinalStart: flowieDefaultOrdinalStart, AllowInsecureHTTP: true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	require.NoError(t, client.DeletePrincipal(context.Background(), &models.MQTTPrincipal{
		OwnerType: models.MQTTPrincipalOwnerService,
		Username:  "station-a",
	}))
	require.Len(t, deletes, 1)
	require.Equal(t, "booth", deletes[0].DomainID)
	require.Equal(t, "user", deletes[0].SubjectKind)
	require.Equal(t, "station-a", deletes[0].SubjectID)
	require.NotEmpty(t, deletes[0].RequestID)
}

func TestFlowiePolicyDryRunPreservesExistingOrdinalsWithoutWritingDraft(t *testing.T) {
	type observedRequest struct {
		Method string
		Params map[string]any
	}
	requests := make([]observedRequest, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieManagementRPCPath, r.URL.Path)
		var request struct {
			ID     uint64         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		requests = append(requests, observedRequest{Method: request.Method, Params: request.Params})
		var result any
		switch request.Method {
		case "control.policy.subject_rule.list":
			result = map[string]any{"items": []map[string]any{{
				"subject_kind": "user", "subject_id": "station-a", "ordinal": 1030,
				"connection": "allow", "entries": []map[string]any{}, "revision": 7, "updated_at": 1,
			}}, "has_more": false}
		case "control.policy.dry_run":
			result = map[string]any{
				"valid": true, "store_revision": 7, "rule_count": 4, "deny_rule_count": 0,
				"diagnostics": []any{},
			}
		default:
			t.Fatalf("unexpected mutating Flowie method %s", request.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": request.ID, "result": result,
		}))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL: server.URL, RootGroup: "booth", ManagementPrincipal: "booth-admin",
		ManagementPassword: "management-password-2026", ServiceID: "picimpact-verifier",
		ServiceDomain: "booth", ServiceToken: "service-token", OrdinalStart: flowieDefaultOrdinalStart,
		AllowInsecureHTTP: true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	result, err := client.dryRunPolicy(context.Background(), []flowieACLDocumentSpec{
		{SubjectKind: "user", SubjectID: "station-a", Connection: "allow", Entries: []flowiePolicyEntry{{Effect: "allow", Access: "write", Topic: "booth/service/%u/camera/event"}}},
		{SubjectKind: "user", SubjectID: "station-b", Connection: "allow", Entries: []flowiePolicyEntry{{Effect: "allow", Access: "read", Topic: "booth/groups/b/devices/%u/camera/command"}}},
	})
	require.NoError(t, err)
	require.True(t, result.Valid)
	require.Equal(t, uint64(7), result.StoreRevision)
	require.Equal(t, uint64(4), result.RuleCount)
	require.Equal(t, []string{"control.policy.subject_rule.list", "control.policy.dry_run"}, []string{requests[0].Method, requests[1].Method})
	require.Equal(t, "booth", requests[1].Params["domain_id"])
	changes, ok := requests[1].Params["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changes, 2)
	first := changes[0].(map[string]any)
	second := changes[1].(map[string]any)
	require.Equal(t, float64(1030), first["ordinal"])
	require.Equal(t, float64(flowieDefaultOrdinalStart), second["ordinal"])
	require.NotContains(t, first, "request_id")
}

func TestFlowieClientRejectsMismatchedRPCID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case flowieManagementLoginPath:
			http.SetCookie(w, &http.Cookie{Name: "flowie_session", Value: strings.Repeat("s", 64), Path: "/v2/control"})
			w.Header().Set("Location", "/dashboard")
			w.WriteHeader(http.StatusSeeOther)
		case flowieManagementRPCPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":999,"result":{"domain":"root-a","policy_version":1,"draft_rules":0,"published_rules":0}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		RootGroup:           "root-a",
		ManagementPrincipal: "picimpact-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "picimpact-verifier",
		ServiceDomain:       "root-a",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)

	_, err = client.InspectPrincipal(context.Background(), &models.MQTTPrincipal{
		ID:         "client-7f4c12",
		TenantID:   "tenant-a",
		RegionID:   "beijing",
		GroupID:    "great-wall",
		DeviceName: "camera-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-a",
		Username:   "station-a",
		Password:   "station-password-2026",
		PolicyKind: principalPolicyStation,
	})
	require.EqualError(t, err, "Flowie RPC response id or version did not match the request")
}

func TestFlowieOrdinaryWriteRetriesUncertainTransportWithSameRequestID(t *testing.T) {
	type observedRequest struct {
		JSONRPCID uint64
		RequestID string
	}
	requests := make([]observedRequest, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieManagementRPCPath, r.URL.Path)
		var request struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
			Params struct {
				RequestID string `json:"request_id"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		require.Equal(t, "control.user.create", request.Method)
		requests = append(requests, observedRequest{JSONRPCID: request.ID, RequestID: request.Params.RequestID})
		if len(requests) == 1 {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"replayed":true}}`, request.ID)
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		RootGroup:           "root-a",
		ManagementPrincipal: "picimpact-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "picimpact-verifier",
		ServiceDomain:       "platform-services",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	_, err = client.commandLocked(context.Background(), "control.user.create", map[string]any{
		"principal_id":   "device-202",
		"principal_type": "device",
		"request_id":     "warehouse-device-202-create",
	})
	require.NoError(t, err)
	require.Equal(t, []observedRequest{
		{JSONRPCID: 1, RequestID: "warehouse-device-202-create"},
		{JSONRPCID: 2, RequestID: "warehouse-device-202-create"},
	}, requests)
}

func TestFlowieCredentialWriteDoesNotReplayUncertainSecretResponse(t *testing.T) {
	requestCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount++
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL:          server.URL,
		RootGroup:           "root-a",
		ManagementPrincipal: "picimpact-admin",
		ManagementPassword:  "management-password-2026",
		ServiceID:           "picimpact-verifier",
		ServiceDomain:       "platform-services",
		ServiceToken:        "service-token",
		OrdinalStart:        flowieDefaultOrdinalStart,
		AllowInsecureHTTP:   true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	_, err = client.credentialCommandLocked(context.Background(), "control.credential.rotate", "device-202", "device-202-rotate-v2")
	require.Error(t, err)
	require.Equal(t, 1, requestCount)
}

func TestFlowieFreshPrincipalGeneratesCredentialBeforeFirstPolicyPublish(t *testing.T) {
	oldToken := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, flowieCredentialSecretSize))
	generatedToken := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, flowieCredentialSecretSize))
	credentialGenerations := 0
	persistedToken := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieManagementRPCPath, r.URL.Path)
		var request struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		var result any
		switch request.Method {
		case "control.system.status":
			result = map[string]any{"domain": "booth", "policy_version": 0, "draft_rules": 0, "published_rules": 0}
		case "control.group.list":
			result = map[string]any{"items": []map[string]any{
				{"id": "beijing", "parent_id": "", "depth": 0, "enabled": true},
				{"id": "great-wall", "parent_id": "beijing", "depth": 1, "enabled": true},
			}, "has_more": false}
		case "control.user.get":
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": flowieRPCNotFound, "message": "Not found"},
			}))
			return
		case "control.user.create":
			result = map[string]any{"replayed": false}
		case "control.group.effective":
			result = []string{"great-wall"}
		case "control.credential.generate":
			credentialGenerations++
			result = map[string]any{"token": generatedToken}
		case "control.policy.subject_rule.list":
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": -32603, "message": "stop after credential"},
			}))
			return
		default:
			t.Fatalf("unexpected Flowie method %s", request.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result}))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL: server.URL, RootGroup: "booth", ManagementPrincipal: "booth-admin",
		ManagementPassword: "management-password-2026", ServiceID: "picimpact-verifier",
		ServiceDomain: "booth", ServiceToken: "service-token", OrdinalStart: flowieDefaultOrdinalStart,
		AllowInsecureHTTP: true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)
	principal := &models.MQTTPrincipal{
		ID: "client-a", TenantID: "tenant-a", RegionID: "beijing", GroupID: "great-wall",
		DeviceName: "station-a", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a",
		Username: "station-a", Password: oldToken, PolicyKind: principalPolicyStation,
	}

	err = client.upsertPrincipalLocked(context.Background(), principal, func(token string) error {
		persistedToken = token
		return nil
	})
	require.EqualError(t, err, "flowie RPC error -32603: stop after credential")
	require.Equal(t, 1, credentialGenerations)
	require.Equal(t, generatedToken, principal.Password)
	require.Equal(t, generatedToken, persistedToken)
}

func TestFlowieCredentialRotateFallsBackToGenerateWhenCredentialIsMissing(t *testing.T) {
	generatedToken := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{3}, flowieCredentialSecretSize))
	methods := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, flowieManagementRPCPath, r.URL.Path)
		var request struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		methods = append(methods, request.Method)
		w.Header().Set("Content-Type", "application/json")
		if request.Method == "control.credential.rotate" {
			require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": request.ID,
				"error": map[string]any{"code": flowieRPCNotFound, "message": "Not found"},
			}))
			return
		}
		require.Equal(t, "control.credential.generate", request.Method)
		require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": request.ID, "result": map[string]any{"token": generatedToken},
		}))
	}))
	t.Cleanup(server.Close)

	client, err := newFlowieClient(flowieClientConfig{
		ControlURL: server.URL, RootGroup: "booth", ManagementPrincipal: "booth-admin",
		ManagementPassword: "management-password-2026", ServiceID: "picimpact-verifier",
		ServiceDomain: "booth", ServiceToken: "service-token", OrdinalStart: flowieDefaultOrdinalStart,
		AllowInsecureHTTP: true,
	}, nil)
	require.NoError(t, err)
	client.sessionToken = strings.Repeat("s", 64)

	credential, err := client.issueCredentialLocked(context.Background(), "station-a", false)
	require.NoError(t, err)
	require.Equal(t, generatedToken, credential.Token)
	require.Equal(t, []string{"control.credential.rotate", "control.credential.generate"}, methods)
}

func TestFlowieManagementRPCRenewsOnlyAuthenticationFailures(t *testing.T) {
	t.Run("renews auth required once with the same business request", func(t *testing.T) {
		loginCount := 0
		rpcCount := 0
		requestIDs := make([]string, 0, 2)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case flowieManagementLoginPath:
				loginCount++
				http.SetCookie(w, &http.Cookie{Name: flowieSessionCookie, Value: strings.Repeat("n", 64), Path: "/v2/control"})
				w.WriteHeader(http.StatusSeeOther)
			case flowieManagementRPCPath:
				rpcCount++
				var request struct {
					ID     uint64 `json:"id"`
					Params struct {
						RequestID string `json:"request_id"`
					} `json:"params"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
				requestIDs = append(requestIDs, request.Params.RequestID)
				w.Header().Set("Content-Type", "application/json")
				if rpcCount == 1 {
					_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32001,"message":"Authentication required"}}`, request.ID)
					return
				}
				_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"replayed":true}}`, request.ID)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(server.Close)

		client, err := newFlowieClient(flowieClientConfig{
			ControlURL: server.URL, RootGroup: "root-a", ManagementPrincipal: "picimpact-admin",
			ManagementPassword: "management-password-2026", ServiceID: "picimpact-verifier",
			ServiceDomain: "platform-services", ServiceToken: "service-token",
			OrdinalStart: flowieDefaultOrdinalStart, AllowInsecureHTTP: true,
		}, nil)
		require.NoError(t, err)
		client.sessionToken = strings.Repeat("o", 64)

		_, err = client.commandLocked(context.Background(), "control.user.create", map[string]any{
			"principal_id": "device-202", "principal_type": "device", "request_id": "device-202-create",
		})
		require.NoError(t, err)
		require.Equal(t, 1, loginCount)
		require.Equal(t, 2, rpcCount)
		require.Equal(t, []string{"device-202-create", "device-202-create"}, requestIDs)
	})

	t.Run("returns forbidden without relogin", func(t *testing.T) {
		loginCount := 0
		rpcCount := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == flowieManagementLoginPath {
				loginCount++
				w.WriteHeader(http.StatusSeeOther)
				return
			}
			rpcCount++
			var request struct {
				ID uint64 `json:"id"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"error":{"code":-32003,"message":"Forbidden"}}`, request.ID)
		}))
		t.Cleanup(server.Close)

		client, err := newFlowieClient(flowieClientConfig{
			ControlURL: server.URL, RootGroup: "root-a", ManagementPrincipal: "picimpact-admin",
			ManagementPassword: "management-password-2026", ServiceID: "picimpact-verifier",
			ServiceDomain: "platform-services", ServiceToken: "service-token",
			OrdinalStart: flowieDefaultOrdinalStart, AllowInsecureHTTP: true,
		}, nil)
		require.NoError(t, err)
		client.sessionToken = strings.Repeat("o", 64)

		_, err = client.commandLocked(context.Background(), "control.user.create", map[string]any{
			"principal_id": "device-202", "principal_type": "device", "request_id": "device-202-create",
		})
		var rpcErr *flowieRPCError
		require.ErrorAs(t, err, &rpcErr)
		require.Equal(t, -32003, rpcErr.Code)
		require.Equal(t, 0, loginCount)
		require.Equal(t, 1, rpcCount)
	})
}
