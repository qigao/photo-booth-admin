package mqttsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestCredentialWritesDoNotLogPassword(t *testing.T) {
	var output bytes.Buffer
	dbLogger := logger.New(log.New(&output, "", 0), logger.Config{LogLevel: logger.Info})
	db, err := gorm.Open(sqlite.Open("file:mqtt-credential-log-redaction?mode=memory&cache=shared"), &gorm.Config{Logger: dbLogger})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	principal := models.MQTTPrincipal{
		ID:         "client-log-test",
		TenantID:   "tenant-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-log-test",
		Username:   "station-log-test",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncPending,
	}
	require.NoError(t, db.Create(&principal).Error)
	output.Reset()

	password := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(make([]byte, flowieCredentialSecretSize))
	require.NoError(t, persistPrincipalPassword(db, principal.ID, password))
	require.NoError(t, markPrincipalSynced(db, principal.ID, password))
	require.NotContains(t, output.String(), password)

	var stored models.MQTTPrincipal
	require.NoError(t, db.First(&stored, "id = ?", principal.ID).Error)
	require.Equal(t, password, stored.Password)
}

func TestValidateDeviceACLTemplateChecksBothDeviceTypes(t *testing.T) {
	const stationBranch = `{{else}}` + defaultStationACLTemplate + `{{end}}`
	const printerBranch = `{{if eq .DeviceType "printer"}}`
	require.NoError(t, ValidateDeviceACLTemplate(printerBranch+defaultPrinterACLTemplate+stationBranch))
	badPrinter := strings.Replace(defaultPrinterACLTemplate, "trident/event", "other/event", 1)
	require.ErrorContains(t, ValidateDeviceACLTemplate(printerBranch+badPrinter+stationBranch), "exact base client ID")
}

func TestDryRunDeviceACLTemplateExpandsEnabledDevicesWithoutPersisting(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	methods := make([]string, 0, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		methods = append(methods, request.Method)
		var result any
		switch request.Method {
		case "control.policy.subject_rule.list":
			result = map[string]any{"items": []any{}, "has_more": false}
		case "control.policy.dry_run":
			result = map[string]any{
				"valid": true, "store_revision": 9, "rule_count": 6, "deny_rule_count": 0,
				"diagnostics": []any{},
			}
		default:
			t.Fatalf("unexpected Flowie method %s", request.Method)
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

	db, err := gorm.Open(sqlite.Open("file:mqtt-acl-dry-run?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.PrinterDevice{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Station A"}).Error)
	require.NoError(t, db.Create(&models.PrinterDevice{ID: "printer-a", TenantID: "tenant-a", StoreID: "store-a", Name: "Printer A", Identifier: "printer-a"}).Error)
	require.NoError(t, db.Create(&[]models.MQTTPrincipal{
		{ID: "station-client", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "station-a", Username: "station-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
		{ID: "printer-client", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "printer-a", Username: "printer-a", Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced},
	}).Error)
	templateText := `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
}`

	result, err := dryRunDeviceACLTemplate(context.Background(), db, templateText, client)
	require.NoError(t, err)
	require.True(t, result.Valid)
	require.Equal(t, "flowie", result.ValidationLevel)
	require.Equal(t, 2, result.Summary.PrincipalCount)
	require.Equal(t, 2, result.Summary.ChangeCount)
	require.Equal(t, uint64(6), result.Summary.RuleCount)
	require.Equal(t, uint64(9), result.Remote.StoreRevision)
	require.Len(t, result.Previews, 2)
	require.Equal(t, []string{"control.policy.subject_rule.list", "control.policy.dry_run"}, methods)
	var synced int64
	require.NoError(t, db.Model(&models.MQTTPrincipal{}).Where("sync_status = ?", models.MQTTPrincipalSyncSynced).Count(&synced).Error)
	require.EqualValues(t, 2, synced)
}

func TestDryRunDeviceACLTemplateWithNoDevicesNeedsOnlyLocalValidation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-acl-dry-run-empty?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	result, err := dryRunDeviceACLTemplate(context.Background(), db, "", nil)
	require.NoError(t, err)
	require.True(t, result.Valid)
	require.Equal(t, "local", result.ValidationLevel)
	require.False(t, result.Remote.Checked)
	require.Zero(t, result.Summary.PrincipalCount)
	require.Empty(t, result.Diagnostics)
}

func TestHydrateDevicePrincipalUsesBaseClientIDAsTopicIdentity(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	db, err := gorm.Open(sqlite.Open("file:mqtt-hydrate-client-id?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{
		ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall",
	}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Station A"}).Error)

	principals := []models.MQTTPrincipal{{
		ID: "station-client-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "station-a", Username: "station-login-a", Enabled: true,
	}}
	require.NoError(t, hydratePrincipalPolicies(db, principals))
	require.Equal(t, "station-client-a", principals[0].DeviceName)
}

func TestSyncPrincipalPersistsGeneratedCredentialBeforeACLFailure(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-credential-before-acl?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Camera A"}).Error)

	principal := models.MQTTPrincipal{
		ID:         "client-7f4c12",
		TenantID:   "tenant-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-a",
		Username:   "station-a",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncPending,
	}
	require.NoError(t, db.Create(&principal).Error)

	generatedToken := flowieCredentialTokenPrefix + base64.RawURLEncoding.EncodeToString(make([]byte, flowieCredentialSecretSize))
	expectedPrincipal := principal
	expectedPrincipal.PolicyKind = principalPolicyStation
	expectedPrincipal.RegionID = "beijing"
	expectedPrincipal.GroupID = "great-wall"
	expectedPrincipal.DeviceName = "client-7f4c12"
	expectedACL, err := flowieACLDocument(&expectedPrincipal, "booth")
	require.NoError(t, err)
	type observedSubjectRuleEntry struct {
		Effect string `json:"effect"`
		Access string `json:"access"`
		Topic  string `json:"topic"`
	}
	type observedSubjectRulePut struct {
		SubjectKind string                     `json:"subject_kind"`
		SubjectID   string                     `json:"subject_id"`
		Ordinal     uint32                     `json:"ordinal"`
		Connection  string                     `json:"connection"`
		Entries     []observedSubjectRuleEntry `json:"entries"`
		RequestID   string                     `json:"request_id"`
	}
	expectedEntries := []observedSubjectRuleEntry{
		{Effect: "allow", Access: "write", Topic: "booth/service/client-7f4c12/camera/event"},
		{Effect: "allow", Access: "read", Topic: "booth/groups/great-wall/devices/client-7f4c12/camera/command"},
		{Effect: "allow", Access: "write", Topic: "booth/service/client-7f4c12/trident/event"},
		{Effect: "allow", Access: "read", Topic: "booth/groups/great-wall/devices/client-7f4c12/trident/command"},
	}
	var observationMu sync.Mutex
	credentialPersistedBeforeRules := false
	rulesPublished := false
	aclRequests := 0
	credentialGenerations := 0
	observedPuts := make([]observedSubjectRulePut, 0, 1)
	writeJSON := func(w http.ResponseWriter, status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if encodeErr := json.NewEncoder(w).Encode(value); encodeErr != nil {
			panic(encodeErr)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case flowieManagementLoginPath:
			http.SetCookie(w, &http.Cookie{Name: flowieSessionCookie, Value: strings.Repeat("s", 64), Path: "/v2/control"})
			w.Header().Set("Location", "/dashboard")
			w.WriteHeader(http.StatusSeeOther)
		case flowieManagementRPCPath:
			var request struct {
				ID     uint64          `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			if decodeErr := json.NewDecoder(r.Body).Decode(&request); decodeErr != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}

			var result any
			switch request.Method {
			case "control.system.status":
				result = map[string]any{"domain": "booth", "policy_version": 1, "draft_rules": 0, "published_rules": 0}
			case "control.group.list":
				result = map[string]any{"items": []map[string]any{
					{"id": "beijing", "parent_id": "", "depth": 0, "enabled": true},
					{"id": "great-wall", "parent_id": "beijing", "depth": 1, "enabled": true},
				}, "has_more": false}
			case "control.user.get":
				result = map[string]any{"id": "station-a", "type": "device", "enabled": true}
			case "control.group.effective":
				result = []string{"great-wall"}
			case "control.credential.generate":
				observationMu.Lock()
				credentialGenerations++
				observationMu.Unlock()
				result = map[string]any{"token": generatedToken}
			case "control.policy.subject_rule.list":
				var stored models.MQTTPrincipal
				persisted := db.Select("password").First(&stored, "id = ?", principal.ID).Error == nil && stored.Password == generatedToken
				observationMu.Lock()
				credentialPersistedBeforeRules = credentialPersistedBeforeRules || persisted
				published := rulesPublished
				observationMu.Unlock()
				items := make([]map[string]any, 0, 1)
				if published {
					items = append(items, map[string]any{
						"subject_kind": "user", "subject_id": "station-a",
						"ordinal": flowieDefaultOrdinalStart, "connection": "allow",
						"entries": expectedEntries, "revision": 14, "updated_at": 1_787_960_266,
					})
				}
				result = map[string]any{"items": items, "has_more": false}
			case "control.policy.subject_rule.put":
				var params observedSubjectRulePut
				if decodeErr := json.Unmarshal(request.Params, &params); decodeErr != nil {
					http.Error(w, "bad subject rule params", http.StatusBadRequest)
					return
				}
				observationMu.Lock()
				observedPuts = append(observedPuts, params)
				observationMu.Unlock()
				result = map[string]any{"replayed": false}
			case "control.policy.publish":
				observationMu.Lock()
				rulesPublished = true
				observationMu.Unlock()
				result = map[string]any{"policy_version": 1, "replayed": false}
			case "control.policy.validate":
				result = map[string]any{"rule_count": len(expectedACL.Checks), "deny_rule_count": 0}
			default:
				http.Error(w, fmt.Sprintf("unexpected method %s", request.Method), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
		case flowieACLCheckPath:
			observationMu.Lock()
			aclRequests++
			requestNumber := aclRequests
			observationMu.Unlock()
			if requestNumber == 1 {
				http.Error(w, "forced ACL failure", http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"version": 4, "allowed": true, "reason": "allow_rule", "policy_version": 1,
			})
		case flowieAuthPath:
			writeJSON(w, http.StatusOK, map[string]any{
				"version": 3, "authenticated": true,
				"principal": map[string]any{
					"id": "station-a", "type": "device", "domain": "booth", "auth_method": "password",
					"scope": "domain", "roles": []string{}, "groups": []string{"great-wall"},
					"expires_at": uint64(time.Now().Add(time.Hour).Unix()), "policy_version": 1,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	t.Setenv("FLOWIE_CONTROL_URL", server.URL)
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "booth")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "management-password-2026")
	t.Setenv("FLOWIE_AUTH_SERVICE_ID", "xxxxxx")
	t.Setenv("FLOWIE_AUTH_SERVICE_DOMAIN", "booth")
	t.Setenv("FLOWIE_AUTH_SERVICE_TOKEN", "test-service-token")
	t.Setenv("FLOWIE_ALLOW_INSECURE_HTTP", "true")

	err = SyncPrincipal(context.Background(), db, &principal)
	require.EqualError(t, err, "Flowie ACL check returned HTTP status 400")

	var stored models.MQTTPrincipal
	require.NoError(t, db.First(&stored, "id = ?", principal.ID).Error)
	require.Equal(t, generatedToken, stored.Password)
	require.Equal(t, models.MQTTPrincipalSyncError, stored.SyncStatus)
	require.NotNil(t, stored.LastSyncError)
	require.Equal(t, "Flowie ACL check returned HTTP status 400", *stored.LastSyncError)
	observationMu.Lock()
	require.True(t, credentialPersistedBeforeRules)
	require.Equal(t, 1, credentialGenerations)
	observationMu.Unlock()

	rustfsStatus := http.StatusServiceUnavailable
	rustfsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(rustfsStatus)
	}))
	t.Cleanup(rustfsServer.Close)
	t.Setenv("RUSTFS_ADMIN_SYNC_ENABLED", "true")
	t.Setenv("RUSTFS_ADMIN_ENDPOINT", rustfsServer.URL)
	t.Setenv("RUSTFS_ADMIN_ACCESS_KEY", "backend-admin")
	t.Setenv("RUSTFS_ADMIN_SECRET_KEY", "backend-secret")
	require.EqualError(t, SyncPrincipal(context.Background(), db, &stored), "RustFS add-canned-policy: HTTP 503")
	require.Equal(t, models.MQTTPrincipalSyncError, stored.SyncStatus)
	require.Equal(t, generatedToken, stored.Password)
	rustfsStatus = http.StatusOK
	require.NoError(t, SyncPrincipal(context.Background(), db, &stored))
	require.Equal(t, generatedToken, stored.Password)
	require.Equal(t, models.MQTTPrincipalSyncSynced, stored.SyncStatus)
	require.Nil(t, stored.LastSyncError)
	require.NotNil(t, stored.LastSyncedAt)
	observationMu.Lock()
	require.Equal(t, 1, credentialGenerations)
	require.GreaterOrEqual(t, aclRequests, 3)
	require.Len(t, observedPuts, 1)
	require.NotEmpty(t, observedPuts[0].RequestID)
	require.Equal(t, observedSubjectRulePut{
		SubjectKind: "user",
		SubjectID:   "station-a",
		Ordinal:     flowieDefaultOrdinalStart,
		Connection:  "allow",
		Entries:     expectedEntries,
		RequestID:   observedPuts[0].RequestID,
	}, observedPuts[0])
	observationMu.Unlock()
}

func TestSyncPrincipalRecordsErrorWhenManagementCredentialsAreMissing(t *testing.T) {
	t.Setenv("FLOWIE_CONTROL_URL", "")
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "")
	t.Setenv("FLOWIE_AUTH_SERVICE_ID", "")
	t.Setenv("FLOWIE_AUTH_SERVICE_DOMAIN", "")
	t.Setenv("FLOWIE_AUTH_SERVICE_TOKEN", "")

	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.Station{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.Station{ID: "station-a", TenantID: "tenant-a", Name: "Camera A"}).Error)

	principal := models.MQTTPrincipal{
		ID:         "principal-1",
		TenantID:   "tenant-a",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "station-a",
		Username:   "station-a",
		Password:   "secret-at-least-sixteen-bytes",
		Enabled:    true,
		SyncStatus: models.MQTTPrincipalSyncPending,
	}
	require.NoError(t, db.Create(&principal).Error)

	require.Error(t, SyncPrincipal(context.Background(), db, &principal))
	require.Equal(t, models.MQTTPrincipalSyncError, principal.SyncStatus)
	require.Nil(t, principal.LastSyncedAt)
	require.NotNil(t, principal.LastSyncError)
	require.Equal(t,
		"flowie is required for mqtt principal sync: FLOWIE_MANAGEMENT_PRINCIPAL is required",
		*principal.LastSyncError)
}

func TestBackendServiceAccountPreservesPasswordBytes(t *testing.T) {
	t.Setenv("MQTT_USER", " picimpact-backend ")
	t.Setenv("MQTT_CLIENT_ID", " backend-client-7f4c12 ")
	t.Setenv("MQTT_PASSWORD", " password-with-significant-spaces ")

	principal, err := BackendServiceAccountFromEnv()
	require.NoError(t, err)
	require.Equal(t, "picimpact-backend", principal.Username)
	require.Equal(t, "backend-client-7f4c12", principal.ID)
	require.Equal(t, " password-with-significant-spaces ", principal.Password)
}

func TestBackendServiceAccountRequiresExplicitClientID(t *testing.T) {
	t.Setenv("MQTT_USER", "picimpact-backend")
	t.Setenv("MQTT_CLIENT_ID", "")
	t.Setenv("MQTT_PASSWORD", "password")

	_, err := BackendServiceAccountFromEnv()
	require.EqualError(t, err, "MQTT_CLIENT_ID is not configured")
}

func TestBackendServiceAccountStatusSeparatesCredentialNamespaces(t *testing.T) {
	t.Setenv("MQTT_USER", "picimpact-backend")
	t.Setenv("MQTT_CLIENT_ID", "picimpact-backend-runtime")
	t.Setenv("MQTT_PASSWORD", "mqtt-connect-secret-2026")
	t.Setenv("PICIMPACT_DOMAIN", "warehouse")
	t.Setenv("FLOWIE_MANAGEMENT_PRINCIPAL", "warehouse-control")
	t.Setenv("FLOWIE_DEFAULT_DOMAIN_PASSWORD", "management-secret-2026")
	t.Setenv("FLOWIE_AUTH_SERVICE_ID", "broker-main")
	t.Setenv("FLOWIE_AUTH_SERVICE_DOMAIN", "platform-services")
	t.Setenv("FLOWIE_AUTH_SERVICE_TOKEN", "service-verifier-secret-2026")

	db, err := gorm.Open(sqlite.Open("file:backend-service-boundaries?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.SystemConfig{}))

	status, err := backendServiceAccountBaseStatus(db, false)
	require.NoError(t, err)
	body, err := json.Marshal(status)
	require.NoError(t, err)
	var response map[string]any
	require.NoError(t, json.Unmarshal(body, &response))

	require.Equal(t, "warehouse", response["business_domain"])
	require.Equal(t, "warehouse-control", response["management_principal"])
	require.Equal(t, true, response["management_password_configured"])
	require.Equal(t, "broker-main", response["service_id"])
	require.Equal(t, "platform-services", response["service_domain"])
	require.Equal(t, true, response["service_token_configured"])
	require.NotContains(t, string(body), "mqtt-connect-secret-2026")
	require.NotContains(t, string(body), "management-secret-2026")
	require.NotContains(t, string(body), "service-verifier-secret-2026")
}

func TestBackendServiceAccountPolicyUsesPersistedDomainTemplates(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "booth")
	db, err := gorm.Open(sqlite.Open("file:backend-service-policy?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))

	settings, err := LoadBackendServicePolicy(db, "booth")
	require.NoError(t, err)
	require.Equal(t, []string{
		"booth/service/+/camera/event",
		"booth/service/+/trident/event",
	}, settings.SubscribeTopicFilters)
	require.Equal(t, []string{
		"booth/groups/+/devices/+/camera/command",
		"booth/groups/+/devices/+/trident/command",
	}, settings.PublishTopicFilters)
	require.Equal(t, BackendServicePolicySourceBuiltIn, settings.Source)

	candidate := BackendServicePolicy{
		SubscribeTopicFilters: []string{"{{.Domain}}/service/+/trident/event"},
		PublishTopicFilters:   []string{"{{.Domain}}/groups/+/devices/+/trident/command"},
	}
	require.NoError(t, SaveBackendServicePolicy(db, "booth", candidate))
	settings, err = LoadBackendServicePolicy(db, "booth")
	require.NoError(t, err)
	require.Equal(t, candidate, settings.Policy)
	require.Equal(t, []string{"booth/service/+/trident/event"}, settings.SubscribeTopicFilters)
	require.Equal(t, BackendServicePolicySourceSuperAdmin, settings.Source)
}

func TestBackendServiceAccountPolicyRejectsInvalidMQTTFilterWithoutSaving(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:backend-service-policy-invalid?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.SystemConfig{}))
	err = SaveBackendServicePolicy(db, "booth", BackendServicePolicy{
		SubscribeTopicFilters: []string{"{{.Domain}}/groups/#/devices"},
		PublishTopicFilters:   []string{"{{.Domain}}/groups/+/devices/+/camera/command"},
	})
	require.ErrorContains(t, err, "invalid subscribe topic filter")
	var count int64
	require.NoError(t, db.Model(&models.SystemConfig{}).Where("key = ?", BackendServicePolicyConfigKey).Count(&count).Error)
	require.Zero(t, count)
}

func TestBackendServiceAccountACLRulesUseCentralServiceAndGroupCommandScopes(t *testing.T) {
	principal := &models.MQTTPrincipal{
		ID:                    "backend-client-7f4c12",
		OwnerType:             models.MQTTPrincipalOwnerService,
		OwnerID:               "backend",
		Username:              "picimpact-backend",
		PolicyKind:            principalPolicyBackendService,
		SubscribeTopicFilters: []string{"booth/service/+/camera/event", "booth/service/+/trident/event"},
		PublishTopicFilters:   []string{"booth/groups/great-wall/devices/+/camera/command"},
	}

	acl, err := flowieACLDocument(principal, "booth")
	require.NoError(t, err)
	require.Contains(t, acl.Document, "write topic booth/groups/great-wall/devices/+/camera/command")
	require.Contains(t, acl.Document, "read topic booth/service/+/trident/event")
	require.NotContains(t, acl.Document, "+/+/+/")
}

func TestEnsurePrincipalForAdminUserPublishesGroupCommands(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "principal-admin-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerUser,
		OwnerID: "admin-a", Username: "tenant-tenant-a-tenant-admin-admin-a", Password: "existing-token",
		PolicyVersion: 3, Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	principal, err := EnsurePrincipalForUser(db, models.User{
		ID:       "admin-a",
		Role:     "admin",
		TenantID: "tenant-a",
	})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.Equal(t, "tenant-tenant-a-tenant-admin-admin-a", principal.Username)
	require.Equal(t, "existing-token", principal.Password)
	require.Equal(t, principalPolicyTenantAdmin, principal.PolicyKind)
	require.Equal(t, 4, principal.PolicyVersion)
	require.Equal(t, models.MQTTPrincipalSyncPending, principal.SyncStatus)
	require.Equal(t, models.MQTTPrincipalOwnerUser, principal.OwnerType)

	principal.RegionID = "beijing"
	principal.GroupID = "great-wall"
	acl, err := flowieACLDocument(principal, "root-a")
	require.NoError(t, err)
	require.Contains(t, acl.Document, "write topic root-a/groups/great-wall/devices/+/trident/command")
	require.NotContains(t, acl.Document, " service/")
	require.Contains(t, acl.Checks, flowieACLCheck{
		Access: "write", Topic: "root-a/groups/great-wall/devices/tenant-tenant-a-tenant-admin-admin-a/trident/command",
	})
	require.Contains(t, acl.Checks, flowieACLCheck{
		Access: "connect", Topic: principal.ID,
	})
}

func TestEnsurePrincipalForSuperAdminUserReturnsNil(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	principal, err := EnsurePrincipalForUser(db, models.User{
		ID:       "root-user",
		Role:     "super_admin",
		TenantID: "tenant-a",
	})
	require.NoError(t, err)
	require.Nil(t, principal)
	require.False(t, UserRoleNeedsPrincipal("super_admin"))
}

func TestEnsurePrincipalForTenantUserUsesTenantScopedCredentials(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	principal, err := EnsurePrincipalForUser(db, models.User{
		ID:       "user-a",
		Role:     "user",
		TenantID: "tenant-a",
	})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.Equal(t, "tenant-tenant-a-tenant-user-user-a", principal.Username)
	require.Equal(t, principalPolicyTenantUser, principal.PolicyKind)
	require.Equal(t, models.MQTTPrincipalOwnerUser, principal.OwnerType)
	require.True(t, UserRoleNeedsPrincipal("user"))
}

func TestEnsurePrincipalForPrinterStoreUsesScopedRoleAndUsername(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	principal, err := EnsurePrincipalForUser(db, models.User{
		ID:       "store-a",
		Role:     "printer_store",
		TenantID: "tenant-a",
	})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.Equal(t, "tenant-tenant-a-store-store-a", principal.Username)
	require.Equal(t, principalPolicyPrinterStore, principal.PolicyKind)

	principal.RegionID = "beijing"
	principal.GroupID = "great-wall"
	acl, err := flowieACLDocument(principal, "root-a")
	require.NoError(t, err)
	require.Equal(t, "user tenant-tenant-a-store-store-a allow {\n"+
		"  write topic root-a/groups/great-wall/devices/+/trident/command\n"+
		"}", acl.Document)
}

func TestEnsurePrincipalForOperationsUsesTenantUserPolicy(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-operations-policy?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	principal, err := EnsurePrincipalForUser(db, models.User{ID: "operations-a", Role: "operations", TenantID: "tenant-a"})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.Equal(t, "tenant-tenant-a-tenant-user-operations-a", principal.Username)
	require.Equal(t, principalPolicyTenantUser, principal.PolicyKind)
}

func TestEnsurePrincipalForStationAndPrinterUseDifferentUsernames(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	stationPrincipal, err := EnsurePrincipalForStation(db, models.Station{
		ID:       "device-a",
		TenantID: "tenant-a",
		Name:     "camera-a",
	})
	require.NoError(t, err)
	require.NotNil(t, stationPrincipal)
	require.Equal(t, "camera-a", stationPrincipal.Username)
	require.Empty(t, stationPrincipal.Password)
	require.Equal(t, mqttDeviceACLPolicyVersion, stationPrincipal.PolicyVersion)
	require.Equal(t, principalPolicyStation, stationPrincipal.PolicyKind)

	printerPrincipal, err := EnsurePrincipalForPrinterDevice(db, models.PrinterDevice{
		ID:       "device-a",
		TenantID: "tenant-a",
		StoreID:  "store-a",
	})
	require.NoError(t, err)
	require.NotNil(t, printerPrincipal)
	require.Equal(t, "tenant-tenant-a-printer-device-a", printerPrincipal.Username)
	require.Equal(t, mqttDeviceACLPolicyVersion, printerPrincipal.PolicyVersion)
	require.Equal(t, principalPolicyPrinter, printerPrincipal.PolicyKind)
	require.NotEqual(t, stationPrincipal.Username, printerPrincipal.Username)
}

func TestEnsurePrincipalForStationKeepsExistingUsernameAfterRename(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-station-stable-username?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "principal-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "device-a", Username: "camera-a", Enabled: true,
	}).Error)

	principal, err := EnsurePrincipalForStation(db, models.Station{
		ID: "device-a", TenantID: "tenant-a", Name: "renamed-camera",
	})
	require.NoError(t, err)
	require.Equal(t, "camera-a", principal.Username)
}

func TestEnsurePrincipalMarksPreviousACLPolicyForSync(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-device-policy-migration?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "principal-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "device-a", Username: "device-a", Password: "existing-token",
		PolicyVersion: 5, Enabled: true, SyncStatus: models.MQTTPrincipalSyncSynced,
	}).Error)

	principal, err := EnsurePrincipalForStation(db, models.Station{ID: "device-a", TenantID: "tenant-a"})
	require.NoError(t, err)
	require.Equal(t, 6, principal.PolicyVersion)
	require.Equal(t, models.MQTTPrincipalSyncPending, principal.SyncStatus)
	require.Equal(t, "existing-token", principal.Password)
}

func TestEnsurePrincipalPurgesSoftDeletedTombstoneAndRecreates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-tombstone-purge?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.MQTTPrincipal{
		ID: "principal-a", TenantID: "tenant-a", OwnerType: models.MQTTPrincipalOwnerStation,
		OwnerID: "device-a", Username: "camera-a", Enabled: true,
	}).Error)
	require.NoError(t, db.Delete(&models.MQTTPrincipal{}, "id = ?", "principal-a").Error)

	principal, err := EnsurePrincipalForStation(db, models.Station{
		ID: "device-a", TenantID: "tenant-a", Name: "camera-a",
	})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.Equal(t, "camera-a", principal.Username)
	require.Equal(t, models.MQTTPrincipalOwnerStation, principal.OwnerType)
	require.Equal(t, "device-a", principal.OwnerID)
	require.False(t, principal.DeletedAt.Valid)

	// 墓碑应被物理清除，同一 owner 只剩一条可见记录。
	var remaining int64
	require.NoError(t, db.Unscoped().Model(&models.MQTTPrincipal{}).
		Where("owner_type = ? AND owner_id = ?", models.MQTTPrincipalOwnerStation, "device-a").
		Count(&remaining).Error)
	require.Equal(t, int64(1), remaining)
}

func TestEnsurePrincipalForStationGeneratesConnectionClientID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:mqtt-station-client-id?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.MQTTPrincipal{}))

	principal, err := EnsurePrincipalForStation(db, models.Station{
		ID: "device-a", TenantID: "tenant-a", Name: "camera-a",
	})
	require.NoError(t, err)
	require.NotNil(t, principal)
	require.NotEmpty(t, principal.ID)
	require.NotEqual(t, "camera-a", principal.ID)
	require.Equal(t, "camera-a", principal.Username)
	require.Equal(t, models.MQTTPrincipalOwnerStation, principal.OwnerType)
	require.Equal(t, "device-a", principal.OwnerID)

	// 每个设备 principal 都生成独立 connection client ID seed。
	principal2, err := EnsurePrincipalForStation(db, models.Station{
		ID: "device-b", TenantID: "tenant-a", Name: "camera-b",
	})
	require.NoError(t, err)
	require.NotEmpty(t, principal2.ID)
	require.NotEqual(t, "device-b", principal2.ID)

	require.NotEqual(t, principal.ID, principal2.ID)
}

func TestHydratePrincipalPolicyTracksUserRole(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "root-a")
	db, err := gorm.Open(sqlite.Open("file:mqtt-policy-role?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.User{ID: "user-a", Email: "user-a@test", Role: "admin", TenantID: "tenant-a"}).Error)

	principal := models.MQTTPrincipal{
		ID:        "client-7f4c12",
		TenantID:  "tenant-a",
		OwnerType: models.MQTTPrincipalOwnerUser,
		OwnerID:   "user-a",
		Username:  "tenant-tenant-a-tenant-admin-user-a",
	}
	require.NoError(t, hydratePrincipalPolicy(db, &principal))
	require.Equal(t, principalPolicyTenantAdmin, principal.PolicyKind)

	adminACL, err := flowieACLDocument(&principal, "root-a")
	require.NoError(t, err)
	require.Contains(t, adminACL.Document,
		"write topic root-a/groups/great-wall/devices/+/camera/command")

	require.NoError(t, db.Exec("UPDATE users SET role = ? WHERE id = ?", "user", "user-a").Error)
	require.NoError(t, hydratePrincipalPolicy(db, &principal))
	require.Equal(t, principalPolicyTenantUser, principal.PolicyKind)

	userACL, err := flowieACLDocument(&principal, "root-a")
	require.NoError(t, err)
	require.NotContains(t, userACL.Document, "write topic")
}

func TestHydratePrincipalPolicyRejectsUnsupportedUserRole(t *testing.T) {
	t.Setenv("PICIMPACT_DOMAIN", "root-a")
	db, err := gorm.Open(sqlite.Open("file:mqtt-policy-unsupported?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.MQTTPrincipal{}))
	require.NoError(t, db.Create(&models.Tenant{ID: "tenant-a", Slug: "tenant-a", Name: "Tenant A", RegionID: "beijing", GroupID: "great-wall"}).Error)
	require.NoError(t, db.Create(&models.User{ID: "root-a", Email: "root-a@test", Role: "super_admin", TenantID: "tenant-a"}).Error)

	principal := models.MQTTPrincipal{
		TenantID:  "tenant-a",
		OwnerType: models.MQTTPrincipalOwnerUser,
		OwnerID:   "root-a",
		Username:  "root-a",
	}
	require.EqualError(t, hydratePrincipalPolicy(db, &principal),
		`user role "super_admin" cannot own an mqtt principal`)
}
