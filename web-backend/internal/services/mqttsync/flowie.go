package mqttsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/flowieconfig"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	flowieManagementLoginPath = "/v2/control/login"
	flowieManagementRPCPath   = "/v2/control/rpc"
	flowieAuthPath            = "/v4/authenticate"
	flowieACLCheckPath        = "/v4/acl/check"
	flowieSessionCookie       = "flowie_session"
	flowieRPCAuthRequired     = -32001
	flowieRPCNotFound         = -32004
	flowieRPCConflict         = -32009
	flowieRPCSecretLost       = -32010

	flowieDefaultTimeout         = 5 * time.Second
	flowieMaxResponseSize        = 1 << 20
	flowieMaxRules               = 4096
	flowieDefaultOrdinalStart    = 1024
	flowiePolicyDryRunMaxChanges = 256
	flowieMaxReconcileRetries    = 3
	flowieCredentialSecretSize   = 32
	flowieCredentialTokenPrefix  = "flw_mqtt_v1_"
)

type FlowiePrincipalStatus struct {
	Configured       bool
	UserExists       bool
	UserEnabled      bool
	GroupSynced      bool
	CredentialValid  bool
	DraftRulesSynced bool
	PolicyPublished  bool
	PolicyVersion    uint64
	Domain           string
}

type FlowieClient struct {
	configured          bool
	configErr           error
	origin              string
	loginURL            string
	rpcURL              string
	authURL             string
	aclURL              string
	rootGroup           string
	managementPrincipal string
	managementPassword  string
	serviceID           string
	serviceDomain       string
	serviceToken        string
	ordinalStart        uint32
	httpClient          *http.Client

	mu           sync.Mutex
	sessionToken string
	nextRPCID    uint64
}

type flowieClientConfig struct {
	ControlURL          string
	ManagementRPCURL    string
	RootGroup           string
	ManagementPrincipal string
	ManagementPassword  string
	ServiceID           string
	ServiceDomain       string
	ServiceToken        string
	CAFile              string
	Timeout             time.Duration
	OrdinalStart        uint32
	AllowInsecureHTTP   bool
}

type flowieRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type flowieTransportError struct {
	err error
}

func (e *flowieTransportError) Error() string {
	if e == nil || e.err == nil {
		return "Flowie RPC transport failed"
	}
	return e.err.Error()
}

func (e *flowieTransportError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func (e *flowieRPCError) Error() string {
	if e == nil {
		return "flowie RPC error"
	}
	return fmt.Sprintf("flowie RPC error %d: %s", e.Code, e.Message)
}

type flowieRPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      uint64          `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *flowieRPCError `json:"error"`
}

type flowieCommandResult struct {
	PolicyVersion uint64 `json:"policy_version,omitempty"`
	Replayed      bool   `json:"replayed"`
}

type flowieCredentialResult struct {
	Token string `json:"token"`
}

type flowieSystemStatus struct {
	Domain         string `json:"domain"`
	PolicyVersion  uint64 `json:"policy_version"`
	DraftRules     uint64 `json:"draft_rules"`
	PublishedRules uint64 `json:"published_rules"`
}

type flowieUser struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

type flowieGroup struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id"`
	Depth    uint64 `json:"depth"`
	Enabled  bool   `json:"enabled"`
}

type flowieGroupPage struct {
	Items   []flowieGroup `json:"items"`
	HasMore bool          `json:"has_more"`
}

type flowiePolicyEntry struct {
	Effect string `json:"effect"`
	Access string `json:"access"`
	Topic  string `json:"topic"`
}

type flowiePolicyRule struct {
	SubjectKind string              `json:"subject_kind"`
	SubjectID   string              `json:"subject_id"`
	Ordinal     uint32              `json:"ordinal"`
	Connection  string              `json:"connection"`
	Entries     []flowiePolicyEntry `json:"entries"`
	Revision    uint64              `json:"revision"`
	UpdatedAt   uint64              `json:"updated_at"`
}

type flowiePolicyRulePage struct {
	Items   []flowiePolicyRule `json:"items"`
	HasMore bool               `json:"has_more"`
}

type flowiePolicyDryRunChange struct {
	Operation   string              `json:"operation"`
	SubjectKind string              `json:"subject_kind"`
	SubjectID   string              `json:"subject_id"`
	Ordinal     uint32              `json:"ordinal"`
	Connection  string              `json:"connection"`
	Entries     []flowiePolicyEntry `json:"entries"`
}

type FlowiePolicyDiagnostic struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	ChangeIndex *int   `json:"change_index,omitempty"`
	SubjectKind string `json:"subject_kind,omitempty"`
	SubjectID   string `json:"subject_id,omitempty"`
	Field       string `json:"field,omitempty"`
}

type FlowiePolicyDryRunResult struct {
	Valid         bool                     `json:"valid"`
	StoreRevision uint64                   `json:"store_revision"`
	RuleCount     uint64                   `json:"rule_count"`
	DenyRuleCount uint64                   `json:"deny_rule_count"`
	Diagnostics   []FlowiePolicyDiagnostic `json:"diagnostics"`
}

type flowieAuthenticatedPrincipal struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	Domain        string   `json:"domain"`
	AuthMethod    string   `json:"auth_method"`
	Scope         string   `json:"scope"`
	Roles         []string `json:"roles"`
	Groups        []string `json:"groups"`
	ExpiresAt     uint64   `json:"expires_at"`
	PolicyVersion uint64   `json:"policy_version"`
}

type flowieAuthResponse struct {
	Version       int                          `json:"version"`
	Authenticated bool                         `json:"authenticated"`
	Principal     flowieAuthenticatedPrincipal `json:"principal"`
}

type flowieACLPrincipalSnapshot struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	Domain        string   `json:"domain"`
	ExpiresAt     uint64   `json:"expires_at"`
	PolicyVersion uint64   `json:"policy_version"`
	Roles         []string `json:"roles"`
	Groups        []string `json:"groups"`
}

type flowieACLCheckRequest struct {
	Version   int                        `json:"version"`
	Access    string                     `json:"access"`
	Topic     string                     `json:"topic"`
	Username  string                     `json:"username"`
	ClientID  string                     `json:"client_id"`
	Principal flowieACLPrincipalSnapshot `json:"principal"`
}

type flowieACLDecision struct {
	Version       int    `json:"version"`
	Allowed       bool   `json:"allowed"`
	Reason        string `json:"reason"`
	PolicyVersion uint64 `json:"policy_version"`
}

func NewFlowieClientFromEnv() *FlowieClient {
	return newFlowieClientFromConfigDB(nil)
}

func NewFlowieClientFromRuntime(configDB *gorm.DB) *FlowieClient {
	return newFlowieClientFromConfigDB(configDB)
}

func newFlowieClientFromConfigDB(configDB *gorm.DB) *FlowieClient {
	configured := true
	config, err := flowieConfigFromRuntime(configDB)
	if err != nil {
		return &FlowieClient{configured: configured, configErr: err}
	}
	client, err := newFlowieClient(config, nil)
	if err != nil {
		return &FlowieClient{configured: configured, configErr: err}
	}
	return client
}

func flowieConfigFromEnv() (flowieClientConfig, error) {
	return flowieConfigFromRuntime(nil)
}

func flowieConfigFromRuntime(configDB *gorm.DB) (flowieClientConfig, error) {
	managementConfig, err := flowieconfig.Load(configDB)
	if err != nil {
		return flowieClientConfig{}, err
	}
	rootGroup := managementConfig.BusinessDomain
	if rootGroup == "" {
		return flowieClientConfig{}, errors.New("PICIMPACT_DOMAIN is required")
	}
	managementPrincipal := managementConfig.ManagementPrincipal
	if managementPrincipal == "" {
		return flowieClientConfig{}, errors.New("FLOWIE_MANAGEMENT_PRINCIPAL is required")
	}
	timeout := flowieDefaultTimeout
	if raw := strings.TrimSpace(os.Getenv("FLOWIE_HTTP_TIMEOUT")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			return flowieClientConfig{}, errors.New("FLOWIE_HTTP_TIMEOUT must be a positive duration")
		}
		timeout = parsed
	}
	ordinalStart := uint64(flowieDefaultOrdinalStart)
	if raw := strings.TrimSpace(os.Getenv("FLOWIE_ACL_ORDINAL_START")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || parsed >= flowieMaxRules {
			return flowieClientConfig{}, fmt.Errorf("FLOWIE_ACL_ORDINAL_START must be between 0 and %d", flowieMaxRules-1)
		}
		ordinalStart = parsed
	}
	allowHTTP, err := strconv.ParseBool(firstNonEmpty(os.Getenv("FLOWIE_ALLOW_INSECURE_HTTP"), "false"))
	if err != nil {
		return flowieClientConfig{}, errors.New("FLOWIE_ALLOW_INSECURE_HTTP must be true or false")
	}
	return flowieClientConfig{
		ControlURL:          managementConfig.ControlEndpoint,
		ManagementRPCURL:    managementConfig.ManagementRPCEndpoint,
		RootGroup:           rootGroup,
		ManagementPrincipal: managementPrincipal,
		ManagementPassword:  managementConfig.ManagementPassword,
		ServiceID:           strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_ID")),
		ServiceDomain:       strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_DOMAIN")),
		ServiceToken:        strings.TrimSpace(os.Getenv("FLOWIE_AUTH_SERVICE_TOKEN")),
		CAFile:              strings.TrimSpace(os.Getenv("FLOWIE_CA_FILE")),
		Timeout:             timeout,
		OrdinalStart:        uint32(ordinalStart),
		AllowInsecureHTTP:   allowHTTP,
	}, nil
}

func newFlowieClient(config flowieClientConfig, injectedHTTPClient *http.Client) (*FlowieClient, error) {
	parsed, err := url.Parse(strings.TrimSpace(config.ControlURL))
	if err != nil || parsed.Host == "" || parsed.Scheme == "" {
		return nil, errors.New("FLOWIE_CONTROL_URL must be an absolute URL")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("FLOWIE_CONTROL_URL must not contain userinfo, path, query, or fragment")
	}
	if parsed.Scheme != "https" && !(config.AllowInsecureHTTP && parsed.Scheme == "http") {
		return nil, errors.New("FLOWIE_CONTROL_URL must use HTTPS")
	}
	if strings.TrimSpace(config.RootGroup) == "" || strings.TrimSpace(config.ManagementPrincipal) == "" ||
		strings.TrimSpace(config.ManagementPassword) == "" || strings.TrimSpace(config.ServiceID) == "" ||
		strings.TrimSpace(config.ServiceDomain) == "" || strings.TrimSpace(config.ServiceToken) == "" {
		return nil, errors.New("Flowie Domain, management principal/password, and auth service ID/Domain/token are required")
	}
	if !flowieIDValid(strings.TrimSpace(config.RootGroup)) ||
		!flowieIDValid(strings.TrimSpace(config.ManagementPrincipal)) ||
		!flowieIDValid(strings.TrimSpace(config.ServiceID)) ||
		!flowieIDValid(strings.TrimSpace(config.ServiceDomain)) {
		return nil, errors.New("Flowie Domain, management principal, service ID, and service Domain must be valid Flowie IDs")
	}
	if config.Timeout <= 0 {
		config.Timeout = flowieDefaultTimeout
	}
	if config.OrdinalStart >= flowieMaxRules {
		return nil, errors.New("Flowie ACL ordinal start is out of range")
	}
	origin := parsed.Scheme + "://" + parsed.Host
	managementRPCURL := strings.TrimSpace(config.ManagementRPCURL)
	if managementRPCURL == "" {
		managementRPCURL = origin + flowieManagementRPCPath
	}
	rpcEndpoint, err := url.Parse(managementRPCURL)
	if err != nil || rpcEndpoint.Host == "" || rpcEndpoint.Scheme == "" {
		return nil, errors.New("FLOWIE_MANAGEMENT_RPC_URL must be an absolute URL")
	}
	if rpcEndpoint.User != nil || rpcEndpoint.RawQuery != "" || rpcEndpoint.Fragment != "" ||
		rpcEndpoint.EscapedPath() == "" || rpcEndpoint.EscapedPath() == "/" {
		return nil, errors.New("FLOWIE_MANAGEMENT_RPC_URL must contain a path and must not contain userinfo, query, or fragment")
	}
	if rpcEndpoint.Scheme != "https" && !(config.AllowInsecureHTTP && rpcEndpoint.Scheme == "http") {
		return nil, errors.New("FLOWIE_MANAGEMENT_RPC_URL must use HTTPS")
	}
	if !flowieSameOrigin(parsed, rpcEndpoint) {
		return nil, errors.New("FLOWIE_MANAGEMENT_RPC_URL must use the FLOWIE_CONTROL_URL origin")
	}
	managementRPCURL = rpcEndpoint.Scheme + "://" + rpcEndpoint.Host + rpcEndpoint.EscapedPath()
	httpClient := injectedHTTPClient
	if httpClient == nil {
		httpClient, err = newFlowieHTTPClient(config.Timeout, config.CAFile)
		if err != nil {
			return nil, err
		}
	}
	return &FlowieClient{
		configured:          true,
		origin:              origin,
		loginURL:            origin + flowieManagementLoginPath,
		rpcURL:              managementRPCURL,
		authURL:             origin + flowieAuthPath,
		aclURL:              origin + flowieACLCheckPath,
		rootGroup:           strings.TrimSpace(config.RootGroup),
		managementPrincipal: strings.TrimSpace(config.ManagementPrincipal),
		managementPassword:  config.ManagementPassword,
		serviceID:           strings.TrimSpace(config.ServiceID),
		serviceDomain:       strings.TrimSpace(config.ServiceDomain),
		serviceToken:        config.ServiceToken,
		ordinalStart:        config.OrdinalStart,
		httpClient:          httpClient,
	}, nil
}

func flowieSameOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		strings.EqualFold(left.Hostname(), right.Hostname()) &&
		flowieEffectivePort(left) == flowieEffectivePort(right)
}

func flowieEffectivePort(value *url.URL) string {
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

func newFlowieHTTPClient(timeout time.Duration, caFile string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// The Flowie control listener uses HTTP/1.1 over TLS without ALPN.
	transport.Protocols = new(http.Protocols)
	transport.Protocols.SetHTTP1(true)
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read Flowie CA file: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("FLOWIE_CA_FILE does not contain a valid CA certificate")
		}
		tlsConfig.RootCAs = roots
	}
	transport.TLSClientConfig = tlsConfig
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

func (c *FlowieClient) Enabled() bool {
	return c != nil && c.configured && c.configErr == nil
}

func (c *FlowieClient) ConfigurationError() error {
	if c == nil {
		return errors.New("Flowie client is nil")
	}
	return c.configErr
}

func (c *FlowieClient) UpsertPrincipal(ctx context.Context, principal *models.MQTTPrincipal) error {
	return c.upsertPrincipal(ctx, principal, nil)
}

func (c *FlowieClient) upsertPrincipal(ctx context.Context, principal *models.MQTTPrincipal,
	persistCredential func(string) error) error {
	if err := c.validatePrincipal(principal); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt < flowieMaxReconcileRetries; attempt++ {
		lastErr = c.upsertPrincipalLocked(ctx, principal, persistCredential)
		if !isFlowieConflict(lastErr) {
			return lastErr
		}
	}
	return fmt.Errorf("Flowie principal reconcile exceeded conflict retries: %w", lastErr)
}

func (c *FlowieClient) DeletePrincipal(ctx context.Context, principal *models.MQTTPrincipal) error {
	if err := c.validatePrincipalIdentity(principal); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt < flowieMaxReconcileRetries; attempt++ {
		lastErr = c.deletePrincipalLocked(ctx, principal)
		if !isFlowieConflict(lastErr) {
			return lastErr
		}
	}
	return fmt.Errorf("Flowie principal delete exceeded conflict retries: %w", lastErr)
}

func (c *FlowieClient) InspectPrincipal(ctx context.Context, principal *models.MQTTPrincipal) (FlowiePrincipalStatus, error) {
	if err := c.validatePrincipal(principal); err != nil {
		return FlowiePrincipalStatus{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inspectPrincipalLocked(ctx, principal)
}

func (c *FlowieClient) dryRunPolicy(ctx context.Context, desired []flowieACLDocumentSpec) (FlowiePolicyDryRunResult, error) {
	if c == nil {
		return FlowiePolicyDryRunResult{}, errors.New("Flowie client is nil")
	}
	if c.configErr != nil {
		return FlowiePolicyDryRunResult{}, c.configErr
	}
	if len(desired) == 0 || len(desired) > flowiePolicyDryRunMaxChanges {
		return FlowiePolicyDryRunResult{}, fmt.Errorf("Flowie policy dry-run requires 1..%d candidate changes", flowiePolicyDryRunMaxChanges)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	rules, err := c.policyRulesLocked(ctx)
	if err != nil {
		return FlowiePolicyDryRunResult{}, err
	}
	changes, err := planFlowiePolicyDryRunChanges(desired, rules, c.ordinalStart)
	if err != nil {
		return FlowiePolicyDryRunResult{}, err
	}
	var result FlowiePolicyDryRunResult
	err = c.rpcLocked(ctx, "control.policy.dry_run", map[string]any{"changes": changes}, &result)
	if result.Diagnostics == nil {
		result.Diagnostics = []FlowiePolicyDiagnostic{}
	}
	return result, err
}

func planFlowiePolicyDryRunChanges(desired []flowieACLDocumentSpec, rules []flowiePolicyRule,
	ordinalStart uint32) ([]flowiePolicyDryRunChange, error) {
	used := make(map[uint32]struct{}, len(rules)+len(desired))
	existing := make(map[string]uint32, len(rules))
	for _, rule := range rules {
		used[rule.Ordinal] = struct{}{}
		key := rule.SubjectKind + "\x00" + rule.SubjectID
		if _, duplicate := existing[key]; duplicate {
			return nil, fmt.Errorf("Flowie returned duplicate policy subjects for %s %q", rule.SubjectKind, rule.SubjectID)
		}
		existing[key] = rule.Ordinal
	}
	seen := make(map[string]struct{}, len(desired))
	changes := make([]flowiePolicyDryRunChange, 0, len(desired))
	for _, candidate := range desired {
		key := candidate.SubjectKind + "\x00" + candidate.SubjectID
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("duplicate Flowie policy candidate for %s %q", candidate.SubjectKind, candidate.SubjectID)
		}
		seen[key] = struct{}{}
		ordinal, found := existing[key]
		if !found {
			var ok bool
			ordinal, ok = nextFlowieOrdinal(used, ordinalStart)
			if !ok {
				return nil, errors.New("Flowie ACL ordinal range is exhausted")
			}
			used[ordinal] = struct{}{}
		}
		changes = append(changes, flowiePolicyDryRunChange{
			Operation: "put", SubjectKind: candidate.SubjectKind, SubjectID: candidate.SubjectID,
			Ordinal: ordinal, Connection: candidate.Connection,
			Entries: append([]flowiePolicyEntry(nil), candidate.Entries...),
		})
	}
	return changes, nil
}

func (c *FlowieClient) validatePrincipal(principal *models.MQTTPrincipal) error {
	if err := c.validatePrincipalIdentity(principal); err != nil {
		return err
	}
	_, err := flowieACLDocument(principal, c.rootGroup)
	return err
}

func (c *FlowieClient) validatePrincipalIdentity(principal *models.MQTTPrincipal) error {
	if c == nil {
		return errors.New("Flowie client is nil")
	}
	if c.configErr != nil {
		return c.configErr
	}
	if !c.configured {
		return errors.New("FLOWIE_CONTROL_URL is not configured")
	}
	if principal == nil || strings.TrimSpace(principal.Username) == "" {
		return errors.New("Flowie principal username is required")
	}
	if !flowieIDValid(strings.TrimSpace(principal.Username)) {
		return errors.New("Flowie principal username is invalid")
	}
	_, err := desiredFlowieGroupID(principal, c.rootGroup)
	return err
}

func (c *FlowieClient) upsertPrincipalLocked(ctx context.Context, principal *models.MQTTPrincipal,
	persistCredential func(string) error) error {
	status, err := c.systemStatusLocked(ctx)
	if err != nil {
		return err
	}
	groupID, err := desiredFlowieGroupID(principal, c.rootGroup)
	if err != nil {
		return err
	}
	if groupID != "" {
		regionID, regionErr := desiredFlowieRegionID(principal)
		if regionErr != nil {
			return regionErr
		}
		region, regionFound, regionLookupErr := c.groupLocked(ctx, regionID)
		if regionLookupErr != nil {
			return regionLookupErr
		}
		if !regionFound {
			_, createErr := c.commandLocked(ctx, "control.group.create", map[string]any{
				"group_id":   regionID,
				"request_id": flowieRequestID("group-create", regionID, c.rootGroup),
			})
			if createErr != nil {
				return createErr
			}
		} else if !region.Enabled || region.ParentID != "" || region.Depth != 0 {
			return fmt.Errorf("Flowie region %q is not an enabled top-level Group in Domain %q", regionID, c.rootGroup)
		}
		group, found, groupErr := c.groupLocked(ctx, groupID)
		if groupErr != nil {
			return groupErr
		}
		if !found {
			_, createErr := c.commandLocked(ctx, "control.group.create", map[string]any{
				"group_id":        groupID,
				"parent_group_id": regionID,
				"request_id":      flowieRequestID("group-create", groupID, regionID),
			})
			if createErr != nil {
				return createErr
			}
		} else if !group.Enabled || group.ParentID != regionID || group.Depth != 1 {
			return fmt.Errorf("Flowie group %q is not an enabled child of region %q in Domain %q", groupID, regionID, c.rootGroup)
		}
	}
	user, found, err := c.userLocked(ctx, principal.Username)
	if err != nil {
		return err
	}
	created := false
	if !found {
		_, err := c.commandLocked(ctx, "control.user.create", map[string]any{
			"principal_id":   principal.Username,
			"principal_type": flowiePrincipalType(principal),
			"request_id":     flowieRequestID("user-create", principal.Username, flowiePrincipalType(principal)),
		})
		if err != nil {
			return err
		}
		created = true
	} else if !user.Enabled {
		return fmt.Errorf("Flowie principal %q is disabled and cannot be re-enabled", principal.Username)
	}
	if groupID != "" {
		groups, groupErr := c.effectiveGroupsLocked(ctx, principal.Username)
		if groupErr != nil {
			return groupErr
		}
		if !containsString(groups, groupID) {
			_, addErr := c.commandLocked(ctx, "control.group.member.add", map[string]any{
				"principal_id": principal.Username,
				"group_id":     groupID,
				"request_id":   flowieRequestID("group-member-add", principal.Username, groupID),
			})
			if addErr != nil {
				return addErr
			}
		}
	}

	credentialValid := false
	if principal.OwnerType == models.MQTTPrincipalOwnerService {
		if principal.Password == "" {
			return errors.New("Flowie service principal password is required")
		}
		if status.PolicyVersion > 0 {
			credentialValid, err = c.authenticateLocked(ctx, principal)
			if err != nil {
				return err
			}
		}
	} else if !created && flowieCredentialTokenValid(principal.Password) {
		credentialValid = status.PolicyVersion == 0
		if status.PolicyVersion > 0 {
			credentialValid, err = c.authenticateLocked(ctx, principal)
			if err != nil {
				return err
			}
		}
	}
	if !credentialValid && principal.OwnerType == models.MQTTPrincipalOwnerService {
		mode := "replace"
		if created {
			mode = "create"
		}
		_, err := c.commandLocked(ctx, "control.password.set", map[string]any{
			"principal_id": principal.Username,
			"new_password": principal.Password,
			"mode":         mode,
			"request_id":   flowieRequestID("password-"+mode, principal.Username, "credential"),
		})
		if isFlowieNotFound(err) && mode == "replace" {
			_, err = c.commandLocked(ctx, "control.password.set", map[string]any{
				"principal_id": principal.Username,
				"new_password": principal.Password,
				"mode":         "create",
				"request_id":   flowieRequestID("password-create", principal.Username, "credential"),
			})
		}
		if err != nil {
			return err
		}
	} else if !credentialValid {
		result, issueErr := c.issueCredentialLocked(ctx, principal.Username,
			created || !flowieCredentialTokenValid(principal.Password))
		if issueErr != nil {
			return issueErr
		}
		principal.Password = result.Token
		if persistCredential != nil {
			if persistErr := persistCredential(result.Token); persistErr != nil {
				return fmt.Errorf("persist generated Flowie credential: %w", persistErr)
			}
		}
	}

	rules, err := c.policyRulesLocked(ctx)
	if err != nil {
		return err
	}
	desired, err := flowieACLDocument(principal, c.rootGroup)
	if err != nil {
		return err
	}
	rules, draftChanged, err := c.reconcileRulesLocked(ctx, desired, rules)
	if err != nil {
		return err
	}
	needsPublish := draftChanged || status.PolicyVersion == 0
	if !needsPublish {
		authenticated, valid, authErr := c.authenticatePrincipalLocked(ctx, principal)
		if authErr != nil {
			return authErr
		}
		if valid {
			published, checkErr := c.principalPolicyAllowsLocked(ctx, principal, desired.Checks, authenticated)
			if checkErr != nil {
				return checkErr
			}
			needsPublish = !published
		} else {
			needsPublish = true
		}
	}
	if needsPublish {
		if err := c.validatePolicyLocked(ctx); err != nil {
			return err
		}
		if _, err := c.publishPolicyLocked(ctx); err != nil {
			return err
		}
	}

	finalStatus, err := c.inspectPrincipalLocked(ctx, principal)
	if err != nil {
		return err
	}
	if !finalStatus.UserExists || !finalStatus.UserEnabled || !finalStatus.GroupSynced || !finalStatus.CredentialValid ||
		!finalStatus.DraftRulesSynced || !finalStatus.PolicyPublished {
		return fmt.Errorf("Flowie principal %q did not converge", principal.Username)
	}
	return nil
}

func (c *FlowieClient) issueCredentialLocked(ctx context.Context, principalID string,
	preferGenerate bool) (flowieCredentialResult, error) {
	if preferGenerate {
		result, err := c.credentialCommandLocked(ctx, "control.credential.generate", principalID,
			flowieStableRequestID("credential-generate", principalID, "machine-v3-token"))
		if err == nil {
			return result, nil
		}
		if !isFlowieSecretUnavailable(err) {
			return flowieCredentialResult{}, err
		}
	}
	result, err := c.credentialCommandLocked(ctx, "control.credential.rotate", principalID,
		flowieRequestID("credential-rotate", principalID, "machine"))
	if !isFlowieNotFound(err) {
		return result, err
	}
	return c.credentialCommandLocked(ctx, "control.credential.generate", principalID,
		flowieStableRequestID("credential-generate", principalID, "machine-v3-token"))
}

func (c *FlowieClient) credentialCommandLocked(ctx context.Context, method, principalID string,
	requestID string) (flowieCredentialResult, error) {
	var result flowieCredentialResult
	err := c.rpcLocked(ctx, method, map[string]any{
		"principal_id": principalID,
		"request_id":   requestID,
	}, &result)
	if err != nil {
		return flowieCredentialResult{}, err
	}
	if !flowieCredentialTokenValid(result.Token) {
		return flowieCredentialResult{}, fmt.Errorf("%s returned an invalid credential result", method)
	}
	return result, nil
}

func (c *FlowieClient) deletePrincipalLocked(ctx context.Context, principal *models.MQTTPrincipal) error {
	status, err := c.systemStatusLocked(ctx)
	if err != nil {
		return err
	}
	user, found, err := c.userLocked(ctx, principal.Username)
	if err != nil {
		return err
	}

	rules, err := c.policyRulesLocked(ctx)
	if err != nil {
		return err
	}
	draftChanged := false
	for _, rule := range rules {
		if rule.SubjectKind != "user" || rule.SubjectID != principal.Username {
			continue
		}
		_, commandErr := c.commandLocked(ctx, "control.policy.subject_rule.delete", map[string]any{
			"subject_kind": "user",
			"subject_id":   principal.Username,
			"request_id":   flowieRequestID("subject-rule-delete", principal.Username, "user"),
		})
		if commandErr != nil {
			return commandErr
		}
		draftChanged = true
		break
	}
	needsPublish := draftChanged || (found && status.PolicyVersion > 0)
	if needsPublish {
		if err := c.validatePolicyLocked(ctx); err != nil {
			return err
		}
		_, publishErr := c.publishPolicyLocked(ctx)
		if publishErr != nil {
			return publishErr
		}
	}

	if !found {
		return nil
	}
	groupID, err := desiredFlowieGroupID(principal, c.rootGroup)
	if err != nil {
		return err
	}
	if groupID != "" {
		groups, groupErr := c.effectiveGroupsLocked(ctx, principal.Username)
		if groupErr != nil {
			return groupErr
		}
		if containsString(groups, groupID) {
			_, removeErr := c.commandLocked(ctx, "control.group.member.remove", map[string]any{
				"principal_id": principal.Username,
				"group_id":     groupID,
				"request_id":   flowieRequestID("group-member-remove", principal.Username, groupID),
			})
			if removeErr != nil && !isFlowieNotFound(removeErr) {
				return removeErr
			}
		}
	}

	_, err = c.commandLocked(ctx, "control.credential.revoke", map[string]any{
		"principal_id": principal.Username,
		"request_id":   flowieRequestID("credential-revoke", principal.Username, "credential"),
	})
	if err != nil && !isFlowieNotFound(err) {
		return err
	}
	if user.Enabled {
		_, err = c.commandLocked(ctx, "control.user.disable", map[string]any{
			"principal_id": principal.Username,
			"request_id":   flowieRequestID("user-disable", principal.Username, "user"),
		})
	}
	return err
}

func (c *FlowieClient) inspectPrincipalLocked(ctx context.Context, principal *models.MQTTPrincipal) (FlowiePrincipalStatus, error) {
	system, err := c.systemStatusLocked(ctx)
	if err != nil {
		return FlowiePrincipalStatus{Configured: true, Domain: c.rootGroup}, err
	}
	rules, err := c.policyRulesLocked(ctx)
	if err != nil {
		return FlowiePrincipalStatus{Configured: true, Domain: c.rootGroup}, err
	}
	return c.inspectPrincipalSnapshotLocked(ctx, principal, system, rules)
}

func (c *FlowieClient) inspectPrincipalSnapshotLocked(ctx context.Context, principal *models.MQTTPrincipal,
	system flowieSystemStatus, rules []flowiePolicyRule) (FlowiePrincipalStatus, error) {
	status := FlowiePrincipalStatus{
		Configured:    true,
		PolicyVersion: system.PolicyVersion,
		Domain:        c.rootGroup,
	}
	user, found, err := c.userLocked(ctx, principal.Username)
	if err != nil {
		return status, err
	}
	status.UserExists = found
	status.UserEnabled = found && user.Enabled
	if found && user.Enabled {
		groupID, groupErr := desiredFlowieGroupID(principal, c.rootGroup)
		if groupErr != nil {
			return status, groupErr
		}
		if groupID == "" {
			status.GroupSynced = true
		} else {
			groups, groupsErr := c.effectiveGroupsLocked(ctx, principal.Username)
			if groupsErr != nil {
				return status, groupsErr
			}
			status.GroupSynced = containsString(groups, groupID)
		}
	}
	var authenticated flowieAuthenticatedPrincipal
	if found && user.Enabled && system.PolicyVersion > 0 && principal.Password != "" {
		authenticated, status.CredentialValid, err = c.authenticatePrincipalLocked(ctx, principal)
		if err != nil {
			return status, err
		}
		if status.CredentialValid {
			status.PolicyVersion = authenticated.PolicyVersion
		}
	}
	desired, err := flowieACLDocument(principal, c.rootGroup)
	if err != nil {
		return status, err
	}
	status.DraftRulesSynced = principalDraftDocumentMatches(rules, desired)
	if status.CredentialValid {
		status.PolicyPublished, err = c.principalPolicyAllowsLocked(ctx, principal, desired.Checks, authenticated)
		if err != nil {
			return status, err
		}
	}
	return status, nil
}

func (c *FlowieClient) reconcileRulesLocked(ctx context.Context, desired flowieACLDocumentSpec,
	rules []flowiePolicyRule) ([]flowiePolicyRule, bool, error) {
	used := make(map[uint32]struct{}, len(rules)+1)
	matchingIndex := -1
	for index, rule := range rules {
		used[rule.Ordinal] = struct{}{}
		if rule.SubjectKind != desired.SubjectKind || rule.SubjectID != desired.SubjectID {
			continue
		}
		if matchingIndex >= 0 {
			return nil, false, fmt.Errorf("Flowie returned duplicate policy subjects for %s %q", desired.SubjectKind, desired.SubjectID)
		}
		matchingIndex = index
	}
	if matchingIndex >= 0 && flowiePolicyRuleMatches(rules[matchingIndex], desired) {
		return rules, false, nil
	}

	ordinal := uint32(0)
	if matchingIndex >= 0 {
		ordinal = rules[matchingIndex].Ordinal
	} else {
		var ok bool
		ordinal, ok = nextFlowieOrdinal(used, c.ordinalStart)
		if !ok {
			return nil, false, errors.New("Flowie ACL ordinal range is exhausted")
		}
	}
	_, err := c.commandLocked(ctx, "control.policy.subject_rule.put", map[string]any{
		"subject_kind": desired.SubjectKind,
		"subject_id":   desired.SubjectID,
		"ordinal":      ordinal,
		"connection":   desired.Connection,
		"entries":      desired.Entries,
		"request_id":   flowieRequestID("subject-rule-put", desired.SubjectID, strconv.FormatUint(uint64(ordinal), 10)+":"+desired.Document),
	})
	if err != nil {
		return nil, false, err
	}
	replacement := flowiePolicyRule{
		SubjectKind: desired.SubjectKind,
		SubjectID:   desired.SubjectID,
		Ordinal:     ordinal,
		Connection:  desired.Connection,
		Entries:     append([]flowiePolicyEntry(nil), desired.Entries...),
	}
	if matchingIndex >= 0 {
		rules[matchingIndex] = replacement
	} else {
		rules = append(rules, replacement)
	}
	sort.Slice(rules, func(left, right int) bool { return rules[left].Ordinal < rules[right].Ordinal })
	return rules, true, nil
}

func (c *FlowieClient) systemStatusLocked(ctx context.Context) (flowieSystemStatus, error) {
	var result flowieSystemStatus
	err := c.rpcLocked(ctx, "control.system.status", map[string]any{}, &result)
	if err == nil && result.Domain != c.rootGroup {
		err = fmt.Errorf("Flowie management session resolved Domain %q, expected %q", result.Domain, c.rootGroup)
	}
	return result, err
}

func (c *FlowieClient) userLocked(ctx context.Context, principalID string) (flowieUser, bool, error) {
	var result flowieUser
	err := c.rpcLocked(ctx, "control.user.get", map[string]any{"principal_id": principalID}, &result)
	if isFlowieNotFound(err) {
		return flowieUser{}, false, nil
	}
	return result, err == nil, err
}

func (c *FlowieClient) groupLocked(ctx context.Context, groupID string) (flowieGroup, bool, error) {
	var after string
	for {
		params := map[string]any{"limit": 100}
		if after != "" {
			params["after"] = after
		}
		var page flowieGroupPage
		if err := c.rpcLocked(ctx, "control.group.list", params, &page); err != nil {
			return flowieGroup{}, false, err
		}
		for _, group := range page.Items {
			if group.ID == groupID {
				return group, true, nil
			}
		}
		if !page.HasMore {
			return flowieGroup{}, false, nil
		}
		if len(page.Items) == 0 {
			return flowieGroup{}, false, errors.New("Flowie group pagination did not advance")
		}
		nextAfter := page.Items[len(page.Items)-1].ID
		if nextAfter == after {
			return flowieGroup{}, false, errors.New("Flowie group pagination did not advance")
		}
		after = nextAfter
	}
}

func (c *FlowieClient) effectiveGroupsLocked(ctx context.Context, principalID string) ([]string, error) {
	var result []string
	if err := c.rpcLocked(ctx, "control.group.effective", map[string]any{"principal_id": principalID}, &result); err != nil {
		return nil, err
	}
	if len(result) > 16 {
		return nil, errors.New("Flowie effective Group response exceeded the protocol limit")
	}
	for _, groupID := range result {
		if !flowieIDValid(groupID) {
			return nil, errors.New("Flowie effective Group response contained an invalid ID")
		}
	}
	return result, nil
}

func (c *FlowieClient) policyRulesLocked(ctx context.Context) ([]flowiePolicyRule, error) {
	rules := make([]flowiePolicyRule, 0, 64)
	var after uint32
	hasAfter := false
	for {
		params := map[string]any{"limit": 100}
		if hasAfter {
			params["after_ordinal"] = after
		}
		var page flowiePolicyRulePage
		if err := c.rpcLocked(ctx, "control.policy.subject_rule.list", params, &page); err != nil {
			return nil, err
		}
		if len(rules)+len(page.Items) > flowieMaxRules {
			return nil, errors.New("Flowie ACL response exceeded the rule limit")
		}
		if page.HasMore && len(page.Items) == 0 {
			return nil, errors.New("Flowie ACL pagination did not advance")
		}
		rules = append(rules, page.Items...)
		if !page.HasMore {
			return rules, nil
		}
		after = page.Items[len(page.Items)-1].Ordinal
		hasAfter = true
	}
}

func (c *FlowieClient) commandLocked(ctx context.Context, method string, params map[string]any) (flowieCommandResult, error) {
	var result flowieCommandResult
	err := c.rpcLocked(ctx, method, params, &result)
	return result, err
}

func (c *FlowieClient) validatePolicyLocked(ctx context.Context) error {
	var result struct {
		RuleCount uint64 `json:"rule_count"`
	}
	return c.rpcLocked(ctx, "control.policy.validate", map[string]any{}, &result)
}

func (c *FlowieClient) publishPolicyLocked(ctx context.Context) (flowieCommandResult, error) {
	return c.commandLocked(ctx, "control.policy.publish", map[string]any{
		"request_id": flowieRequestID("policy-publish", c.rootGroup, "draft"),
		"expires_at": 0,
	})
}

func (c *FlowieClient) rpcLocked(ctx context.Context, method string, params map[string]any, target any) error {
	if target == nil {
		return errors.New("Flowie RPC target is required")
	}
	if flowieMethodUsesRootScope(method) {
		rootParams := make(map[string]any, len(params)+1)
		for key, value := range params {
			rootParams[key] = value
		}
		rootParams["domain_id"] = c.rootGroup
		params = rootParams
	}
	authRenewed := false
	transportRetried := false
	for {
		if c.sessionToken == "" {
			if err := c.loginLocked(ctx); err != nil {
				return err
			}
		}
		err := c.rpcOnceLocked(ctx, method, params, target)
		var rpcErr *flowieRPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == flowieRPCAuthRequired && !authRenewed {
			c.sessionToken = ""
			authRenewed = true
			continue
		}
		var transportErr *flowieTransportError
		if errors.As(err, &transportErr) && !transportRetried && ctx.Err() == nil &&
			flowieWriteMayRetryTransport(method, params) {
			transportRetried = true
			continue
		}
		return err
	}
}

func (c *FlowieClient) rpcOnceLocked(ctx context.Context, method string, params map[string]any, target any) error {
	c.nextRPCID++
	id := c.nextRPCID
	payload := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.rpcURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.sessionToken)
	status, responseBody, contentType, err := c.doLocked(request)
	if err != nil {
		return &flowieTransportError{err: err}
	}
	if status == http.StatusUnauthorized {
		return &flowieRPCError{Code: flowieRPCAuthRequired, Message: "management session expired"}
	}
	if status != http.StatusOK {
		return fmt.Errorf("Flowie RPC returned HTTP status %d", status)
	}
	if !isJSONContentType(contentType) {
		return errors.New("Flowie RPC response is not JSON")
	}
	var envelope flowieRPCEnvelope
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return fmt.Errorf("decode Flowie RPC response: %w", err)
	}
	if envelope.JSONRPC != "2.0" || envelope.ID != id {
		return errors.New("Flowie RPC response id or version did not match the request")
	}
	if envelope.Error != nil {
		return envelope.Error
	}
	if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return errors.New("Flowie RPC response did not contain a result")
	}
	if err := json.Unmarshal(envelope.Result, target); err != nil {
		return fmt.Errorf("decode Flowie RPC result for %s: %w", method, err)
	}
	return nil
}

func (c *FlowieClient) loginLocked(ctx context.Context) error {
	form := url.Values{
		"domain":    {c.rootGroup},
		"principal": {c.managementPrincipal},
		"password":  {c.managementPassword},
	}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.loginURL, strings.NewReader(form))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", c.origin)
	request.Header.Set("Accept", "text/plain")
	status, _, _, err := c.doLocked(request)
	if err != nil {
		return err
	}
	if status != http.StatusSeeOther {
		return fmt.Errorf("Flowie management login returned HTTP status %d", status)
	}
	for _, cookie := range request.Response.Cookies() {
		if cookie.Name != flowieSessionCookie {
			continue
		}
		if !flowieSessionTokenValid(cookie.Value) {
			return errors.New("Flowie management login returned an invalid session cookie")
		}
		c.sessionToken = cookie.Value
		return nil
	}
	return errors.New("Flowie management login did not return a session cookie")
}

func (c *FlowieClient) authenticateLocked(ctx context.Context, principal *models.MQTTPrincipal) (bool, error) {
	_, valid, err := c.authenticatePrincipalLocked(ctx, principal)
	return valid, err
}

func (c *FlowieClient) authenticatePrincipalLocked(ctx context.Context,
	principal *models.MQTTPrincipal) (flowieAuthenticatedPrincipal, bool, error) {
	authenticated, valid, err := c.authenticateCredentialsLocked(ctx, principal.Username, principal.Password)
	if err != nil || valid {
		return authenticated, valid, err
	}
	if principal.Username == c.managementPrincipal {
		return flowieAuthenticatedPrincipal{}, false, errors.New("Flowie Auth service caller validation failed")
	}
	_, callerValid, callerErr := c.authenticateCredentialsLocked(ctx, c.managementPrincipal, c.managementPassword)
	if callerErr != nil {
		return flowieAuthenticatedPrincipal{}, false, callerErr
	}
	if !callerValid {
		return flowieAuthenticatedPrincipal{}, false,
			errors.New("Flowie Auth rejected the configured service caller or management credential")
	}
	return flowieAuthenticatedPrincipal{}, false, nil
}

func (c *FlowieClient) authenticateCredentialsLocked(ctx context.Context, username,
	password string) (flowieAuthenticatedPrincipal, bool, error) {
	secretBase64 := base64.StdEncoding.EncodeToString([]byte(password))
	payload := map[string]any{
		"version":                 3,
		"identity":                username,
		"method":                  "password",
		"secret_base64":           secretBase64,
		"protocol":                "mqtt5",
		"remote_address":          "local",
		"peer_certificate_sha256": "",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return flowieAuthenticatedPrincipal{}, false, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authURL, bytes.NewReader(body))
	if err != nil {
		return flowieAuthenticatedPrincipal{}, false, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	c.setServiceHeaders(request)
	status, responseBody, contentType, err := c.doLocked(request)
	if err != nil {
		return flowieAuthenticatedPrincipal{}, false, err
	}
	if status == http.StatusForbidden {
		return flowieAuthenticatedPrincipal{}, false, nil
	}
	if status != http.StatusOK {
		return flowieAuthenticatedPrincipal{}, false, fmt.Errorf("Flowie Auth returned HTTP status %d", status)
	}
	if !isJSONContentType(contentType) {
		return flowieAuthenticatedPrincipal{}, false, errors.New("Flowie Auth response is not JSON")
	}
	var response flowieAuthResponse
	if err := decodeFlowieJSON(responseBody, &response); err != nil {
		return flowieAuthenticatedPrincipal{}, false, fmt.Errorf("decode Flowie Auth response: %w", err)
	}
	if response.Version != 3 || !response.Authenticated || response.Principal.ID != username ||
		response.Principal.Domain != c.rootGroup || response.Principal.AuthMethod != "password" ||
		response.Principal.Scope != "domain" || response.Principal.PolicyVersion == 0 {
		return flowieAuthenticatedPrincipal{}, false,
			errors.New("Flowie Auth response did not match the requested principal")
	}
	return response.Principal, true, nil
}

func (c *FlowieClient) principalPolicyAllowsLocked(ctx context.Context, principal *models.MQTTPrincipal,
	checks []flowieACLCheck, authenticated flowieAuthenticatedPrincipal) (bool, error) {
	for _, check := range checks {
		decision, err := c.aclCheckLocked(ctx, principal, authenticated, check)
		if err != nil {
			return false, err
		}
		if !decision.Allowed {
			return false, nil
		}
	}
	return true, nil
}

func (c *FlowieClient) aclCheckLocked(ctx context.Context, principal *models.MQTTPrincipal,
	authenticated flowieAuthenticatedPrincipal, check flowieACLCheck) (flowieACLDecision, error) {
	clientID := strings.TrimSpace(check.ClientID)
	if clientID == "" {
		var err error
		clientID, err = ClientIDForPrincipal(principal)
		if err != nil {
			return flowieACLDecision{}, err
		}
	}
	payload := flowieACLCheckRequest{
		Version:  4,
		Access:   check.Access,
		Topic:    check.Topic,
		Username: principal.Username,
		ClientID: clientID,
		Principal: flowieACLPrincipalSnapshot{
			ID:            authenticated.ID,
			Type:          authenticated.Type,
			Domain:        authenticated.Domain,
			ExpiresAt:     authenticated.ExpiresAt,
			PolicyVersion: authenticated.PolicyVersion,
			Roles:         authenticated.Roles,
			Groups:        authenticated.Groups,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return flowieACLDecision{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.aclURL, bytes.NewReader(body))
	if err != nil {
		return flowieACLDecision{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	c.setServiceHeaders(request)
	status, responseBody, contentType, err := c.doLocked(request)
	if err != nil {
		return flowieACLDecision{}, err
	}
	if status != http.StatusOK {
		return flowieACLDecision{}, fmt.Errorf("Flowie ACL check returned HTTP status %d", status)
	}
	if !isJSONContentType(contentType) {
		return flowieACLDecision{}, errors.New("Flowie ACL check response is not JSON")
	}
	var decision flowieACLDecision
	if err := decodeFlowieJSON(responseBody, &decision); err != nil {
		return flowieACLDecision{}, fmt.Errorf("decode Flowie ACL check response: %w", err)
	}
	if decision.Version != 4 || decision.PolicyVersion != authenticated.PolicyVersion ||
		!flowieACLDecisionReasonValid(decision.Reason) ||
		(decision.Allowed && decision.Reason != "allow_rule") ||
		(!decision.Allowed && decision.Reason == "allow_rule") {
		return flowieACLDecision{}, errors.New("Flowie ACL check response violated the decision contract")
	}
	return decision, nil
}

func (c *FlowieClient) setServiceHeaders(request *http.Request) {
	request.Header.Set("Authorization", "Bearer "+c.serviceToken)
	request.Header.Set("X-Flowie-Service-Id", c.serviceID)
	request.Header.Set("X-Flowie-Service-Domain", c.serviceDomain)
}

func flowieACLDecisionReasonValid(reason string) bool {
	switch reason {
	case "allow_rule", "deny_rule", "default_deny", "domain_mismatch", "principal_expired",
		"policy_version_mismatch":
		return true
	default:
		return false
	}
}

func decodeFlowieJSON(body []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func (c *FlowieClient) doLocked(request *http.Request) (int, []byte, string, error) {
	response, err := c.httpClient.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	request.Response = response
	defer response.Body.Close()
	limited := io.LimitReader(response.Body, flowieMaxResponseSize+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return 0, nil, "", err
	}
	if len(body) > flowieMaxResponseSize {
		return 0, nil, "", errors.New("Flowie HTTP response exceeded the configured limit")
	}
	return response.StatusCode, body, response.Header.Get("Content-Type"), nil
}

func flowiePrincipalType(principal *models.MQTTPrincipal) string {
	if principal == nil {
		return "device"
	}
	switch principal.OwnerType {
	case models.MQTTPrincipalOwnerService:
		return "service"
	case models.MQTTPrincipalOwnerUser:
		return "user"
	case models.MQTTPrincipalOwnerPrinter:
		return "printer"
	default:
		return "device"
	}
}

func desiredFlowieGroupID(principal *models.MQTTPrincipal, rootGroup string) (string, error) {
	if principal == nil {
		return "", errors.New("Flowie principal is required")
	}
	rootGroup = strings.TrimSpace(rootGroup)
	if !flowieIDValid(rootGroup) {
		return "", errors.New("Flowie Domain ID is invalid")
	}
	if principal.OwnerType == models.MQTTPrincipalOwnerService {
		return "", nil
	}
	regionID, err := desiredFlowieRegionID(principal)
	if err != nil {
		return "", err
	}
	groupID := strings.TrimSpace(principal.GroupID)
	if groupID == "" {
		return "", fmt.Errorf("Flowie principal %q requires a Group", principal.Username)
	}
	if !flowieIDValid(groupID) {
		return "", fmt.Errorf("Flowie Group ID %q is invalid", groupID)
	}
	if groupID == regionID {
		return "", errors.New("Flowie Region and Group IDs must be different")
	}
	return groupID, nil
}

func desiredFlowieRegionID(principal *models.MQTTPrincipal) (string, error) {
	if principal == nil {
		return "", errors.New("Flowie principal is required")
	}
	if principal.OwnerType == models.MQTTPrincipalOwnerService {
		return "", nil
	}
	regionID := strings.TrimSpace(principal.RegionID)
	if !flowieIDValid(regionID) {
		return "", fmt.Errorf("Flowie Region ID %q is invalid", regionID)
	}
	return regionID, nil
}

func flowieMethodUsesRootScope(method string) bool {
	switch method {
	case "control.system.status",
		"control.user.get", "control.user.list", "control.user.create", "control.user.disable",
		"control.password.set",
		"control.credential.generate", "control.credential.rotate", "control.credential.revoke",
		"control.group.list", "control.group.create", "control.group.delete",
		"control.group.member.add", "control.group.member.remove", "control.group.effective",
		"control.role.list", "control.role.create", "control.role.disable", "control.role.assign",
		"control.role.remove", "control.role.effective",
		"control.policy.status", "control.policy.subject_rule.get", "control.policy.subject_rule.list",
		"control.policy.subject_rule.put", "control.policy.subject_rule.delete",
		"control.policy.validate", "control.policy.dry_run", "control.policy.publish",
		"control.audit.list":
		return true
	default:
		return false
	}
}

func flowieWriteMayRetryTransport(method string, params map[string]any) bool {
	requestID, _ := params["request_id"].(string)
	if strings.TrimSpace(requestID) == "" {
		return false
	}
	switch method {
	case "control.domain.create", "control.domain.disable",
		"control.user.create", "control.user.disable",
		"control.password.set", "control.password.change",
		"control.group.create", "control.group.delete",
		"control.group.member.add", "control.group.member.remove",
		"control.role.create", "control.role.disable", "control.role.assign", "control.role.remove",
		"control.policy.subject_rule.put", "control.policy.subject_rule.delete", "control.policy.publish",
		"control.credential.revoke":
		return true
	default:
		return false
	}
}

func containsASCIIControl(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] < 0x20 || value[index] == 0x7f {
			return true
		}
	}
	return false
}

func flowieIDValid(value string) bool {
	return value != "" && len(value) <= 255 && !containsASCIIControl(value)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func flowieRequestID(operation, principal, detail string) string {
	digest := sha256.Sum256([]byte(operation + "\x00" + principal + "\x00" + detail + "\x00" + uuid.NewString()))
	return "picimpact-" + operation + "-" + hex.EncodeToString(digest[:16])
}

func flowieStableRequestID(operation, principal, detail string) string {
	digest := sha256.Sum256([]byte(operation + "\x00" + principal + "\x00" + detail))
	return "picimpact-" + operation + "-" + hex.EncodeToString(digest[:16])
}

func nextFlowieOrdinal(used map[uint32]struct{}, start uint32) (uint32, bool) {
	for ordinal := start; ordinal < flowieMaxRules; ordinal++ {
		if _, exists := used[ordinal]; !exists {
			return ordinal, true
		}
	}
	return 0, false
}

func principalDraftDocumentMatches(rules []flowiePolicyRule, desired flowieACLDocumentSpec) bool {
	matched := false
	for _, rule := range rules {
		if rule.SubjectKind != desired.SubjectKind || rule.SubjectID != desired.SubjectID {
			continue
		}
		if matched || !flowiePolicyRuleMatches(rule, desired) {
			return false
		}
		matched = true
	}
	return matched
}

func flowiePolicyRuleMatches(rule flowiePolicyRule, desired flowieACLDocumentSpec) bool {
	if rule.SubjectKind != desired.SubjectKind || rule.SubjectID != desired.SubjectID ||
		rule.Connection != desired.Connection || len(rule.Entries) != len(desired.Entries) {
		return false
	}
	for index := range rule.Entries {
		if rule.Entries[index] != desired.Entries[index] {
			return false
		}
	}
	return true
}

func isFlowieConflict(err error) bool {
	var rpcErr *flowieRPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == flowieRPCConflict
}

func isFlowieSecretUnavailable(err error) bool {
	var rpcErr *flowieRPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == flowieRPCSecretLost
}

func flowieCredentialTokenValid(value string) bool {
	if len(value) != len(flowieCredentialTokenPrefix)+43 || !strings.HasPrefix(value, flowieCredentialTokenPrefix) {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(value, flowieCredentialTokenPrefix))
	return err == nil && len(decoded) == flowieCredentialSecretSize
}

func flowieSessionTokenValid(value string) bool {
	return len(value) == 64 && !containsASCIIControl(value)
}

func isFlowieNotFound(err error) bool {
	var rpcErr *flowieRPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == flowieRPCNotFound
}

func isJSONContentType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	return err == nil && mediaType == "application/json"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
