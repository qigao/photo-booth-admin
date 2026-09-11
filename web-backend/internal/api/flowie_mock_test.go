package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type flowieMockUser struct {
	Type    string
	Enabled bool
}

type flowieMockGroup struct {
	ParentID string
	Depth    uint64
	Enabled  bool
}

type flowieMockPolicyEntry struct {
	Effect string `json:"effect"`
	Access string `json:"access"`
	Topic  string `json:"topic"`
}

type flowieMockPolicyRule struct {
	SubjectKind string                  `json:"subject_kind"`
	SubjectID   string                  `json:"subject_id"`
	Ordinal     uint32                  `json:"ordinal"`
	Connection  string                  `json:"connection"`
	Entries     []flowieMockPolicyEntry `json:"entries"`
	Revision    uint64                  `json:"revision"`
	UpdatedAt   uint64                  `json:"updated_at"`
}

type flowieMockState struct {
	mu            sync.Mutex
	revision      uint64
	policyVersion uint64
	users         map[string]flowieMockUser
	groups        map[string]flowieMockGroup
	memberships   map[string]map[string]bool
	passwords     map[string]string
	rules         map[string]flowieMockPolicyRule
	published     []flowieMockPolicyRule
}

type flowieMockACLCheckRequest struct {
	Version   int    `json:"version"`
	Access    string `json:"access"`
	Topic     string `json:"topic"`
	Username  string `json:"username"`
	ClientID  string `json:"client_id"`
	Principal struct {
		ID            string   `json:"id"`
		Type          string   `json:"type"`
		Domain        string   `json:"domain"`
		ExpiresAt     uint64   `json:"expires_at"`
		PolicyVersion uint64   `json:"policy_version"`
		Roles         []string `json:"roles"`
		Groups        []string `json:"groups"`
	} `json:"principal"`
}

func startFlowieMock(t *testing.T) {
	t.Helper()
	sessionToken := strings.Repeat("s", 64)
	state := &flowieMockState{
		revision:      1,
		policyVersion: 0,
		users:         make(map[string]flowieMockUser),
		groups:        make(map[string]flowieMockGroup),
		memberships:   make(map[string]map[string]bool),
		passwords:     make(map[string]string),
		rules:         make(map[string]flowieMockPolicyRule),
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/control/login":
			if r.Method != http.MethodPost || r.FormValue("domain") != "booth" ||
				r.FormValue("principal") != "booth" || r.FormValue("password") != "management-password-2026" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "flowie_session", Value: sessionToken, Path: "/v2/control"})
			w.Header().Set("Location", "/dashboard")
			w.WriteHeader(http.StatusSeeOther)
		case "/v2/control/rpc":
			if r.Header.Get("Authorization") != "Bearer "+sessionToken {
				writeFlowieRPCError(w, nil, -32001, "Auth required")
				return
			}
			var request struct {
				ID     any            `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			state.handleRPC(w, request.ID, request.Method, request.Params)
		case "/v4/authenticate":
			state.handleAuthenticate(w, r)
		case "/v4/acl/check":
			state.handleACLCheck(w, r)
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
	t.Setenv("FLOWIE_ACL_ORDINAL_START", "1024")
}

func (s *flowieMockState) handleRPC(w http.ResponseWriter, id any, method string, params map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if domainID, _ := params["domain_id"].(string); domainID != "booth" {
		writeFlowieRPCError(w, id, -32602, "Invalid params")
		return
	}
	if _, hasRevision := params["expected_revision"]; hasRevision {
		writeFlowieRPCError(w, id, -32602, "Invalid params")
		return
	}

	principalID, _ := params["principal_id"].(string)
	switch method {
	case "control.system.status":
		writeFlowieRPCResult(w, id, map[string]any{
			"domain": "booth", "policy_version": s.policyVersion,
			"draft_rules": len(s.rules), "published_rules": len(s.published),
		})
	case "control.user.get":
		user, ok := s.users[principalID]
		if !ok {
			writeFlowieRPCError(w, id, -32004, "Not found")
			return
		}
		writeFlowieRPCResult(w, id, map[string]any{
			"id": principalID, "type": user.Type, "enabled": user.Enabled,
		})
	case "control.group.list":
		ids := make([]string, 0, len(s.groups))
		for groupID := range s.groups {
			ids = append(ids, groupID)
		}
		sort.Strings(ids)
		items := make([]map[string]any, 0, len(ids))
		for _, groupID := range ids {
			group := s.groups[groupID]
			items = append(items, map[string]any{
				"id": groupID, "parent_id": group.ParentID, "depth": group.Depth,
				"enabled": group.Enabled,
			})
		}
		writeFlowieRPCResult(w, id, map[string]any{"items": items, "has_more": false})
	case "control.group.effective":
		if _, ok := s.users[principalID]; !ok {
			writeFlowieRPCError(w, id, -32004, "Not found")
			return
		}
		writeFlowieRPCResult(w, id, s.effectiveGroups(principalID))
	case "control.policy.subject_rule.list":
		writeFlowieRPCResult(w, id, map[string]any{"items": s.sortedRules(), "has_more": false})
	case "control.policy.validate":
		if validationErr := validateFlowieMockRules(s.sortedRules()); validationErr != nil {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		denyRuleCount := 0
		for _, rule := range s.rules {
			for _, entry := range rule.Entries {
				if entry.Effect == "deny" {
					denyRuleCount++
				}
			}
		}
		writeFlowieRPCResult(w, id, map[string]any{"rule_count": len(s.rules), "deny_rule_count": denyRuleCount})
	case "control.user.create":
		principalType, _ := params["principal_type"].(string)
		s.users[principalID] = flowieMockUser{Type: principalType, Enabled: true}
		s.bumpCommand(w, id)
	case "control.group.create":
		groupID, _ := params["group_id"].(string)
		parentID, _ := params["parent_group_id"].(string)
		if groupID == "" {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		depth := uint64(0)
		if parentID != "" {
			parent, exists := s.groups[parentID]
			if !exists || !parent.Enabled || parent.Depth != 0 {
				writeFlowieRPCError(w, id, -32602, "Invalid params")
				return
			}
			depth = 1
		}
		s.groups[groupID] = flowieMockGroup{ParentID: parentID, Depth: depth, Enabled: true}
		s.bumpCommand(w, id)
	case "control.group.member.add":
		groupID, _ := params["group_id"].(string)
		group, groupExists := s.groups[groupID]
		if _, userExists := s.users[principalID]; !userExists || !groupExists || !group.Enabled {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		if s.memberships[principalID] == nil {
			s.memberships[principalID] = make(map[string]bool)
		}
		s.memberships[principalID][groupID] = true
		s.bumpCommand(w, id)
	case "control.group.member.remove":
		groupID, _ := params["group_id"].(string)
		if !s.memberships[principalID][groupID] {
			writeFlowieRPCError(w, id, -32004, "Not found")
			return
		}
		delete(s.memberships[principalID], groupID)
		s.bumpCommand(w, id)
	case "control.password.set":
		if user := s.users[principalID]; user.Type != "service" {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		password, _ := params["new_password"].(string)
		s.passwords[principalID] = password
		s.bumpCommand(w, id)
	case "control.credential.generate":
		if _, exists := s.passwords[principalID]; exists {
			writeFlowieRPCError(w, id, -32010, "Credential secret is unavailable; use a new request_id")
			return
		}
		s.bumpCredential(w, id, principalID)
	case "control.credential.rotate":
		s.bumpCredential(w, id, principalID)
	case "control.policy.subject_rule.put":
		rule, parseErr := flowieMockSubjectRule(params)
		if parseErr != nil || validateFlowieMockRules([]flowieMockPolicyRule{rule}) != nil {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		for key, existing := range s.rules {
			if key != flowieMockSubjectKey(rule.SubjectKind, rule.SubjectID) && existing.Ordinal == rule.Ordinal {
				writeFlowieRPCError(w, id, -32009, "Concurrent update conflict")
				return
			}
		}
		rule.Revision = s.revision + 1
		rule.UpdatedAt = uint64(time.Now().Unix())
		s.rules[flowieMockSubjectKey(rule.SubjectKind, rule.SubjectID)] = rule
		s.bumpCommand(w, id)
	case "control.policy.subject_rule.delete":
		subjectKind, _ := params["subject_kind"].(string)
		subjectID, _ := params["subject_id"].(string)
		delete(s.rules, flowieMockSubjectKey(subjectKind, subjectID))
		s.bumpCommand(w, id)
	case "control.policy.publish":
		rules := s.sortedRules()
		if validationErr := validateFlowieMockRules(rules); validationErr != nil {
			writeFlowieRPCError(w, id, -32602, "Invalid params")
			return
		}
		s.published = append([]flowieMockPolicyRule(nil), rules...)
		s.revision++
		s.policyVersion++
		writeFlowieRPCResult(w, id, map[string]any{"policy_version": s.policyVersion, "replayed": false})
	case "control.credential.revoke":
		delete(s.passwords, principalID)
		s.bumpCommand(w, id)
	case "control.user.disable":
		if len(s.memberships[principalID]) != 0 {
			writeFlowieRPCError(w, id, -32009, "Revision conflict")
			return
		}
		user := s.users[principalID]
		user.Enabled = false
		s.users[principalID] = user
		s.bumpCommand(w, id)
	default:
		writeFlowieRPCError(w, id, -32601, "Method not found")
	}
}

func (s *flowieMockState) handleAuthenticate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-service-token" ||
		r.Header.Get("X-Flowie-Service-Id") != "xxxxxx" ||
		r.Header.Get("X-Flowie-Service-Domain") != "booth" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var request struct {
		Version       int    `json:"version"`
		Identity      string `json:"identity"`
		SecretBase64  string `json:"secret_base64"`
		Protocol      string `json:"protocol"`
		RemoteAddress string `json:"remote_address"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if request.Version != 3 || request.Protocol != "mqtt5" || request.RemoteAddress != "local" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	secretBytes, err := base64.StdEncoding.Strict().DecodeString(request.SecretBase64)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	secret := string(secretBytes)
	s.mu.Lock()
	user, exists := s.users[request.Identity]
	valid := exists && user.Enabled && s.passwords[request.Identity] == secret
	policyVersion := s.policyVersion
	groups := s.effectiveGroups(request.Identity)
	s.mu.Unlock()
	if !valid {
		writeFlowieJSON(w, http.StatusForbidden, map[string]any{"version": 3, "authenticated": false})
		return
	}
	writeFlowieJSON(w, http.StatusOK, map[string]any{
		"version": 3, "authenticated": true,
		"principal": map[string]any{
			"id": request.Identity, "type": user.Type, "domain": "booth", "auth_method": "password",
			"scope": "domain", "roles": []string{}, "groups": groups,
			"expires_at": uint64(time.Now().Add(time.Hour).Unix()), "policy_version": policyVersion,
		},
	})
}

func (s *flowieMockState) handleACLCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-service-token" ||
		r.Header.Get("X-Flowie-Service-Id") != "xxxxxx" ||
		r.Header.Get("X-Flowie-Service-Domain") != "booth" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var request flowieMockACLCheckRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Version != 4 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	policyVersion := s.policyVersion
	allowed, reason := false, "policy_version_mismatch"
	if request.Principal.PolicyVersion == policyVersion {
		allowed, reason = flowieMockACLDecision(s.published, request)
	}
	s.mu.Unlock()
	writeFlowieJSON(w, http.StatusOK, map[string]any{
		"version": 4, "allowed": allowed, "reason": reason, "policy_version": policyVersion,
	})
}

func (s *flowieMockState) bumpCommand(w http.ResponseWriter, id any) {
	s.revision++
	writeFlowieRPCResult(w, id, map[string]any{"replayed": false})
}

func (s *flowieMockState) bumpCredential(w http.ResponseWriter, id any, principalID string) {
	s.revision++
	secret := sha256.Sum256([]byte(fmt.Sprintf("flowie-credential-%d", s.revision)))
	token := "flw_mqtt_v1_" + base64.RawURLEncoding.EncodeToString(secret[:])
	s.passwords[principalID] = token
	writeFlowieRPCResult(w, id, map[string]any{
		"token": token,
	})
}

func (s *flowieMockState) sortedRules() []flowieMockPolicyRule {
	rules := make([]flowieMockPolicyRule, 0, len(s.rules))
	for _, rule := range s.rules {
		rules = append(rules, rule)
	}
	sort.Slice(rules, func(left, right int) bool { return rules[left].Ordinal < rules[right].Ordinal })
	return rules
}

func flowieMockSubjectRule(params map[string]any) (flowieMockPolicyRule, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return flowieMockPolicyRule{}, err
	}
	var rule flowieMockPolicyRule
	if err := json.Unmarshal(body, &rule); err != nil {
		return flowieMockPolicyRule{}, err
	}
	return rule, nil
}

func flowieMockSubjectKey(subjectKind, subjectID string) string {
	return subjectKind + "\x00" + subjectID
}

func validateFlowieMockRules(rules []flowieMockPolicyRule) error {
	for _, rule := range rules {
		if rule.SubjectKind != "user" || rule.SubjectID == "" ||
			(rule.Connection != "allow" && rule.Connection != "deny") || len(rule.Entries) == 0 {
			return fmt.Errorf("invalid ACL subject rule")
		}
		for _, entry := range rule.Entries {
			if (entry.Effect != "allow" && entry.Effect != "deny") || entry.Topic == "" {
				return fmt.Errorf("invalid ACL topic entry")
			}
			switch entry.Access {
			case "read", "readwrite", "write":
			default:
				return fmt.Errorf("invalid ACL access")
			}
		}
	}
	return nil
}

func flowieMockACLDecision(rules []flowieMockPolicyRule, request flowieMockACLCheckRequest) (bool, string) {
	if request.Principal.Domain != "booth" {
		return false, "domain_mismatch"
	}
	if request.Principal.ExpiresAt <= uint64(time.Now().Unix()) {
		return false, "principal_expired"
	}
	if request.Principal.ID != request.Username {
		return false, "default_deny"
	}
	allowed := false
	for _, rule := range rules {
		if rule.SubjectKind != "user" || rule.SubjectID != request.Principal.ID {
			continue
		}
		if request.Access == "connect" {
			if rule.Connection == "deny" {
				return false, "deny_rule"
			}
			allowed = true
			continue
		}
		for _, entry := range rule.Entries {
			if !flowieMockAccessMatches(entry.Access, request.Access) {
				continue
			}
			for _, pattern := range expandFlowieMockAlternatives(entry.Topic) {
				pattern = strings.ReplaceAll(pattern, "%u", request.Username)
				if strings.Contains(pattern, "%camera") {
					if !strings.HasSuffix(request.ClientID, "-camera") {
						continue
					}
					pattern = strings.ReplaceAll(pattern, "%camera", strings.TrimSuffix(request.ClientID, "-camera"))
				}
				if strings.Contains(pattern, "%trident") {
					if !strings.HasSuffix(request.ClientID, "-trident") {
						continue
					}
					pattern = strings.ReplaceAll(pattern, "%trident", strings.TrimSuffix(request.ClientID, "-trident"))
				}
				pattern = strings.ReplaceAll(pattern, "%c", request.ClientID)
				if !flowieMockTopicMatches(pattern, request.Topic) {
					continue
				}
				if entry.Effect == "deny" {
					return false, "deny_rule"
				}
				allowed = true
			}
		}
	}
	if allowed {
		return true, "allow_rule"
	}
	return false, "default_deny"
}

func flowieMockAccessMatches(statement, access string) bool {
	return statement == access || statement == "readwrite" && (access == "read" || access == "write")
}

func flowieMockTopicMatches(pattern, topic string) bool {
	patternParts := strings.Split(pattern, "/")
	topicParts := strings.Split(topic, "/")
	for index, part := range patternParts {
		if part == "#" {
			return index == len(patternParts)-1
		}
		if index >= len(topicParts) || part != "+" && part != topicParts[index] {
			return false
		}
	}
	return len(patternParts) == len(topicParts)
}

func expandFlowieMockAlternatives(pattern string) []string {
	open := strings.LastIndexByte(pattern, '{')
	if open < 0 || !strings.HasSuffix(pattern, "}") {
		return []string{pattern}
	}
	prefix := pattern[:open]
	values := strings.Split(pattern[open+1:len(pattern)-1], ",")
	for index := range values {
		values[index] = prefix + values[index]
	}
	return values
}

func (s *flowieMockState) effectiveGroups(principalID string) []string {
	groups := make([]string, 0, len(s.memberships[principalID]))
	for groupID := range s.memberships[principalID] {
		groups = append(groups, groupID)
	}
	sort.Strings(groups)
	return groups
}

func writeFlowieRPCResult(w http.ResponseWriter, id any, result any) {
	writeFlowieJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeFlowieRPCError(w http.ResponseWriter, id any, code int, message string) {
	writeFlowieJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

func writeFlowieJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		panic(fmt.Sprintf("encode Flowie mock response: %v", err))
	}
}
