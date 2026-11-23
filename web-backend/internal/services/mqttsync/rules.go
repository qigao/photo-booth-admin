package mqttsync

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"text/template"

	"github.com/besscroft/picimpact/backend/internal/models"
	"github.com/besscroft/picimpact/backend/internal/services/mqttprotocol"
	"gorm.io/gorm"
)

const (
	flowieACLDocumentMaxBytes     = 2047
	flowieACLDocumentMaxRules     = 64
	flowieACLPrivateSuffix        = "private"
	principalPolicyBackendService = "backend_service"
	principalPolicyPrinterStore   = "printer_store"
	principalPolicyTenantAdmin    = "tenant_admin"
	principalPolicyTenantUser     = "tenant_user"
	principalPolicyStation        = "station"
	principalPolicyPrinter        = "printer"
)

type flowieACLDocumentSpec struct {
	Document    string
	SubjectKind string
	SubjectID   string
	Connection  string
	Entries     []flowiePolicyEntry
	Checks      []flowieACLCheck
}

type flowieACLCheck struct {
	Access   string
	Topic    string
	ClientID string
}

type flowieACLTopicEntry struct {
	Access  string
	Pattern string
}

func ClientIDForPrincipal(principal *models.MQTTPrincipal) (string, error) {
	if principal == nil {
		return "", errors.New("mqtt principal is required")
	}
	clientID := strings.TrimSpace(principal.ID)
	if clientID == "" {
		return "", errors.New("mqtt principal client ID is required")
	}
	return clientID, nil
}

// UsernameForOwner 返回设备 owner 的全局唯一 MQTT username，仅用于认证主体。
func UsernameForOwner(db *gorm.DB, ownerType, ownerID string) (string, error) {
	if db == nil {
		return "", errors.New("database connection is required")
	}
	var principal models.MQTTPrincipal
	if err := db.Select("username").Where("owner_type = ? AND owner_id = ?", ownerType, ownerID).First(&principal).Error; err != nil {
		return "", fmt.Errorf("load mqtt principal username for %s/%s: %w", ownerType, ownerID, err)
	}
	username := strings.TrimSpace(principal.Username)
	if !flowieACLIdentifierValid(username) {
		return "", errors.New("mqtt principal username is invalid")
	}
	return username, nil
}

// ClientIDForOwner 返回设备 owner 的 base MQTT client ID。客户端进程在该值后追加唯一性后缀，
// topic 的 devices segment 始终使用不带后缀的 base ID。
func ClientIDForOwner(db *gorm.DB, ownerType, ownerID string) (string, error) {
	if db == nil {
		return "", errors.New("database connection is required")
	}
	var principal models.MQTTPrincipal
	if err := db.Select("id").Where("owner_type = ? AND owner_id = ?", ownerType, ownerID).First(&principal).Error; err != nil {
		return "", fmt.Errorf("load mqtt principal client ID for %s/%s: %w", ownerType, ownerID, err)
	}
	return ClientIDForPrincipal(&principal)
}

func flowieACLDocument(principal *models.MQTTPrincipal, domainID string) (flowieACLDocumentSpec, error) {
	if principal == nil {
		return flowieACLDocumentSpec{}, errors.New("mqtt principal is required")
	}
	username := strings.TrimSpace(principal.Username)
	domainID = strings.TrimSpace(domainID)
	if !flowieACLIdentifierValid(username) || !flowieACLIdentifierValid(domainID) {
		return flowieACLDocumentSpec{}, errors.New("flowie ACL principal or Domain is not a valid identifier")
	}

	if principal.PolicyKind == principalPolicyStation || principal.PolicyKind == principalPolicyPrinter {
		return flowieDeviceACLDocument(principal, domainID)
	}

	entries, checks, err := flowieACLPolicyParts(principal, domainID)
	if err != nil {
		return flowieACLDocumentSpec{}, err
	}
	if len(entries) > flowieACLDocumentMaxRules {
		return flowieACLDocumentSpec{}, fmt.Errorf("flowie ACL document exceeds %d topic statements", flowieACLDocumentMaxRules)
	}

	document := "user " + username + " allow"
	if len(entries) > 0 {
		var builder strings.Builder
		builder.WriteString(document)
		builder.WriteString(" {\n")
		for index, entry := range entries {
			builder.WriteString("  ")
			builder.WriteString(entry.Access)
			builder.WriteString(" topic ")
			builder.WriteString(entry.Pattern)
			builder.WriteByte('\n')
			if index == len(entries)-1 {
				builder.WriteByte('}')
			}
		}
		document = builder.String()
	}
	if len(document) > flowieACLDocumentMaxBytes {
		return flowieACLDocumentSpec{}, fmt.Errorf("flowie ACL document is %d bytes; maximum is %d", len(document), flowieACLDocumentMaxBytes)
	}

	policyEntries := make([]flowiePolicyEntry, 0, len(entries))
	for _, entry := range entries {
		policyEntries = append(policyEntries, flowiePolicyEntry{
			Effect: "allow",
			Access: entry.Access,
			Topic:  entry.Pattern,
		})
	}
	return flowieACLDocumentSpec{
		Document:    document,
		SubjectKind: "user",
		SubjectID:   username,
		Connection:  "allow",
		Entries:     policyEntries,
		Checks:      checks,
	}, nil
}

func flowieACLPolicyParts(principal *models.MQTTPrincipal, domainID string) ([]flowieACLTopicEntry, []flowieACLCheck, error) {
	entries, err := flowieACLTopicEntries(principal, domainID)
	if err != nil {
		return nil, nil, err
	}
	checks, err := flowieACLChecks(principal, domainID)
	if err != nil {
		return nil, nil, err
	}
	return entries, checks, nil
}

const defaultStationACLTemplate = `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/camera/event
  read topic {{.Domain}}/groups/{{.Group}}/devices/{{.ClientID}}/camera/command
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
  read topic {{.Domain}}/groups/{{.Group}}/devices/{{.ClientID}}/trident/command
}`

const defaultPrinterACLTemplate = `user {{.Username}} allow {
  write topic {{.Domain}}/service/{{.ClientID}}/trident/event
  read topic {{.Domain}}/groups/{{.Group}}/devices/{{.ClientID}}/trident/command
}`

const (
	DeviceACLTemplateConfigKey         = "FLOWIE_DEVICE_ACL_TEMPLATE"
	DeviceACLTemplateSourceRuntime     = "super_admin"
	DeviceACLTemplateSourceEnvironment = "environment"
	DeviceACLTemplateSourceBuiltIn     = "built_in"
)

var deviceACLTemplateRuntime = struct {
	sync.RWMutex
	template string
}{}

func ValidateDeviceACLTemplate(templateText string) error {
	if templateText == "" {
		return nil
	}
	principal := models.MQTTPrincipal{
		ID:         "acl-template-validation-client",
		TenantID:   "acl-template-validation-tenant",
		OwnerType:  models.MQTTPrincipalOwnerStation,
		OwnerID:    "acl-template-validation-station",
		Username:   "acl-template-validation-station",
		PolicyKind: principalPolicyStation,
		RegionID:   "validation-region",
		GroupID:    "validation-group",
	}
	if _, err := flowieDeviceACLDocumentWithTemplate(&principal, "validation-domain", templateText); err != nil {
		return err
	}
	principal.OwnerType = models.MQTTPrincipalOwnerPrinter
	principal.PolicyKind = principalPolicyPrinter
	_, err := flowieDeviceACLDocumentWithTemplate(&principal, "validation-domain", templateText)
	return err
}

// SetDeviceACLTemplateOverride 更新由持久化配置派生出的进程内快照。
// 空字符串清除快照，使环境变量或内置模板重新生效。
func SetDeviceACLTemplateOverride(templateText string) error {
	if err := ValidateDeviceACLTemplate(templateText); err != nil {
		return err
	}
	deviceACLTemplateRuntime.Lock()
	deviceACLTemplateRuntime.template = templateText
	deviceACLTemplateRuntime.Unlock()
	return nil
}

func DeviceACLTemplateOverride() string {
	deviceACLTemplateRuntime.RLock()
	defer deviceACLTemplateRuntime.RUnlock()
	return deviceACLTemplateRuntime.template
}

func DeviceACLTemplateSource() string {
	if DeviceACLTemplateOverride() != "" {
		return DeviceACLTemplateSourceRuntime
	}
	if strings.TrimSpace(os.Getenv(DeviceACLTemplateConfigKey)) != "" {
		return DeviceACLTemplateSourceEnvironment
	}
	return DeviceACLTemplateSourceBuiltIn
}

// deviceACLTemplateSource 按 SuperAdmin 持久化配置、环境变量、内置模板的顺序解析模板。
func deviceACLTemplateSource(principal *models.MQTTPrincipal) string {
	if raw := DeviceACLTemplateOverride(); raw != "" {
		return raw
	}
	return inheritedDeviceACLTemplate(principal)
}

func inheritedDeviceACLTemplate(principal *models.MQTTPrincipal) string {
	if raw := os.Getenv(DeviceACLTemplateConfigKey); strings.TrimSpace(raw) != "" {
		return raw
	}
	if principal != nil && principal.PolicyKind == principalPolicyPrinter {
		return defaultPrinterACLTemplate
	}
	return defaultStationACLTemplate
}

type flowieDeviceACLData struct {
	Username   string
	ClientID   string
	Domain     string
	Region     string
	Group      string
	DeviceType string
}

// flowieDeviceACLDocument 从模板渲染设备（station/printer）ACL 文档，并从同一份文档推导
// checks，保证模板是唯一事实源。Topic 设备段使用精确 base client ID。
func flowieDeviceACLDocument(principal *models.MQTTPrincipal, domainID string) (flowieACLDocumentSpec, error) {
	return flowieDeviceACLDocumentWithTemplate(principal, domainID, deviceACLTemplateSource(principal))
}

// flowieDeviceACLDocumentForCandidate 解析用户尚未保存的候选模板；空值只回退到环境变量或内置模板，
// 不读取当前 runtime override，避免“清空模板”的 dry-run 实际校验旧配置。
func flowieDeviceACLDocumentForCandidate(principal *models.MQTTPrincipal, domainID, templateText string) (flowieACLDocumentSpec, error) {
	if templateText == "" {
		templateText = inheritedDeviceACLTemplate(principal)
	}
	return flowieDeviceACLDocumentWithTemplate(principal, domainID, templateText)
}

func flowieDeviceACLDocumentWithTemplate(principal *models.MQTTPrincipal, domainID, templateText string) (flowieACLDocumentSpec, error) {
	username := strings.TrimSpace(principal.Username)
	if !flowieACLIdentifierValid(username) {
		return flowieACLDocumentSpec{}, errors.New("mqtt principal username is invalid")
	}
	clientID, err := ClientIDForPrincipal(principal)
	if err != nil {
		return flowieACLDocumentSpec{}, err
	}
	tmpl, err := template.New("device-acl").Option("missingkey=error").Parse(templateText)
	if err != nil {
		return flowieACLDocumentSpec{}, fmt.Errorf("parse Flowie device ACL template: %w", err)
	}
	var builder strings.Builder
	deviceType := "station"
	if principal.PolicyKind == principalPolicyPrinter {
		deviceType = "printer"
	}
	if err := tmpl.Execute(&builder, flowieDeviceACLData{
		Username:   username,
		ClientID:   clientID,
		Domain:     strings.TrimSpace(domainID),
		Region:     strings.TrimSpace(principal.RegionID),
		Group:      strings.TrimSpace(principal.GroupID),
		DeviceType: deviceType,
	}); err != nil {
		return flowieACLDocumentSpec{}, fmt.Errorf("render Flowie device ACL template: %w", err)
	}
	document := builder.String()
	if len(document) > flowieACLDocumentMaxBytes {
		return flowieACLDocumentSpec{}, fmt.Errorf("flowie ACL document is %d bytes; maximum is %d", len(document), flowieACLDocumentMaxBytes)
	}
	connection, entries, err := flowiePolicyEntriesFromDocument(document, username)
	if err != nil {
		return flowieACLDocumentSpec{}, err
	}
	if err := validateDeviceACLTopics(entries, principal, domainID); err != nil {
		return flowieACLDocumentSpec{}, err
	}
	checks, err := flowieDeviceACLChecksFromEntries(entries, principal, clientID)
	if err != nil {
		return flowieACLDocumentSpec{}, err
	}
	return flowieACLDocumentSpec{
		Document:    document,
		SubjectKind: "user",
		SubjectID:   username,
		Connection:  connection,
		Entries:     entries,
		Checks:      checks,
	}, nil
}

func validateDeviceACLTopics(entries []flowiePolicyEntry, principal *models.MQTTPrincipal, domainID string) error {
	expectedPrefix := []string{
		strings.TrimSpace(domainID), "groups", strings.TrimSpace(principal.GroupID), "devices",
	}
	for _, entry := range entries {
		parts := strings.Split(entry.Topic, "/")
		if len(parts) == 5 && parts[0] == strings.TrimSpace(domainID) && parts[1] == "service" {
			if parts[2] != strings.TrimSpace(principal.ID) || !mqttprotocol.IsEventSuffix(parts[3]+"/"+parts[4]) || entry.Access != "write" {
				return fmt.Errorf("device ACL service topic %q must write events for its exact base client ID", entry.Topic)
			}
			continue
		}
		if len(parts) != 7 || !equalStringSlices(parts[:4], expectedPrefix) {
			return fmt.Errorf("device ACL topic %q is outside the canonical device scope", entry.Topic)
		}
		if parts[4] != strings.TrimSpace(principal.ID) {
			return fmt.Errorf("device ACL topic %q must use its exact base client ID", entry.Topic)
		}
		if !mqttprotocol.IsCommandSuffix(parts[5]+"/"+parts[6]) || entry.Access != "read" {
			return fmt.Errorf("device ACL topic %q must read commands for its exact base client ID", entry.Topic)
		}
	}
	return nil
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func flowiePolicyEntriesFromDocument(document, username string) (string, []flowiePolicyEntry, error) {
	if strings.ContainsRune(document, '\r') || document != strings.TrimSpace(document) {
		return "", nil, errors.New("device ACL document must use canonical LF line endings and whitespace")
	}
	lines := strings.Split(document, "\n")
	if len(lines) < 3 || lines[0] != "user "+username+" allow {" || lines[len(lines)-1] != "}" {
		return "", nil, errors.New("device ACL document must contain one user allow block")
	}
	entries := make([]flowiePolicyEntry, 0, len(lines)-2)
	for _, rawLine := range lines[1 : len(lines)-1] {
		line := strings.TrimSpace(rawLine)
		if rawLine != "  "+line {
			return "", nil, errors.New("device ACL document must use canonical LF line endings and whitespace")
		}
		effect := "allow"
		if strings.HasPrefix(line, "deny ") {
			effect = "deny"
			line = strings.TrimSpace(strings.TrimPrefix(line, "deny "))
		}
		parts := strings.SplitN(line, " topic ", 2)
		if len(parts) != 2 || (parts[0] != "read" && parts[0] != "write" && parts[0] != "readwrite") || strings.TrimSpace(parts[1]) == "" {
			return "", nil, fmt.Errorf("device ACL document contains an unsupported statement %q", strings.TrimSpace(rawLine))
		}
		topic := strings.TrimSpace(parts[1])
		canonicalLine := parts[0] + " topic " + topic
		if effect == "deny" {
			canonicalLine = "deny " + canonicalLine
		}
		if rawLine != "  "+canonicalLine {
			return "", nil, errors.New("device ACL document must use canonical LF line endings and whitespace")
		}
		entries = append(entries, flowiePolicyEntry{Effect: effect, Access: parts[0], Topic: topic})
	}
	if len(entries) == 0 {
		return "", nil, errors.New("device ACL document has no topic statements")
	}
	return "allow", entries, nil
}

// flowieDeviceACLChecksFromEntries 从结构化规则推导 checks，并展开 {a,b} 叶子组；
// deny 规则只参与策略下发，不作为正向授权校验。
func flowieDeviceACLChecksFromEntries(entries []flowiePolicyEntry, principal *models.MQTTPrincipal, clientID string) ([]flowieACLCheck, error) {
	clientIDs := []string{clientID + "-trident"}
	if principal.PolicyKind == principalPolicyStation {
		clientIDs = []string{clientID + "-camera", clientID + "-trident"}
	}
	checks := make([]flowieACLCheck, 0, len(clientIDs)+4)
	for _, clientID := range clientIDs {
		checks = append(checks, flowieACLCheck{Access: "connect", Topic: clientID, ClientID: clientID})
	}
	for _, entry := range entries {
		if entry.Effect == "deny" {
			continue
		}
		if entry.Effect != "allow" || (entry.Access != "read" && entry.Access != "write" && entry.Access != "readwrite") {
			return nil, fmt.Errorf("device ACL entries contain an unsupported %s %s rule", entry.Effect, entry.Access)
		}
		accesses := []string{entry.Access}
		if entry.Access == "readwrite" {
			accesses = []string{"read", "write"}
		}
		topics, err := materializeDeviceACLCheckTopics(entry.Topic)
		if err != nil {
			return nil, err
		}
		for _, topic := range topics {
			connectionID := clientID + "-trident"
			if strings.Contains(topic, "/camera/") {
				connectionID = clientID + "-camera"
			}
			for _, access := range accesses {
				checks = append(checks, flowieACLCheck{Access: access, Topic: topic, ClientID: connectionID})
			}
		}
	}
	if len(checks) <= len(clientIDs) {
		return nil, errors.New("device ACL document has no topic statements")
	}
	return checks, nil
}

func materializeDeviceACLCheckTopics(pattern string) ([]string, error) {
	open := strings.IndexByte(pattern, '{')
	close := strings.LastIndexByte(pattern, '}')
	if open < 0 && close < 0 {
		if _, deviceOK := mqttprotocol.ParseDeviceTopic(pattern); !deviceOK {
			if _, serviceOK := mqttprotocol.ParseServiceEventTopic(pattern); !serviceOK {
				return nil, fmt.Errorf("device ACL template produced an invalid topic %q", pattern)
			}
		}
		return []string{pattern}, nil
	}
	if open < 0 || close <= open {
		return nil, errors.New("device ACL template contains an invalid brace group")
	}
	prefix := pattern[:open]
	suffix := pattern[close+1:]
	leaves := strings.Split(pattern[open+1:close], ",")
	topics := make([]string, 0, len(leaves))
	for _, leaf := range leaves {
		leaf = strings.TrimSpace(leaf)
		if leaf == "" || !flowieACLIdentifierValid(leaf) {
			return nil, fmt.Errorf("device ACL template contains an invalid leaf %q", leaf)
		}
		topic := prefix + leaf + suffix
		if _, deviceOK := mqttprotocol.ParseDeviceTopic(topic); !deviceOK {
			if _, serviceOK := mqttprotocol.ParseServiceEventTopic(topic); !serviceOK {
				return nil, fmt.Errorf("device ACL template produced an invalid topic %q", topic)
			}
		}
		topics = append(topics, topic)
	}
	return topics, nil
}

func flowieACLChecks(principal *models.MQTTPrincipal, domainID string) ([]flowieACLCheck, error) {
	clientID, err := ClientIDForPrincipal(principal)
	if err != nil {
		return nil, err
	}
	subscribeFilters, publishFilters, err := topicFiltersForPrincipal(principal, domainID)
	if err != nil {
		return nil, err
	}
	clientIDs := []string{clientID}
	explicitClientID := false
	if principal.PolicyKind == principalPolicyStation {
		clientIDs = []string{clientID + "-camera", clientID + "-trident"}
		explicitClientID = true
	} else if principal.PolicyKind == principalPolicyPrinter {
		clientIDs = []string{clientID + "-trident"}
		explicitClientID = true
	}
	checks := make([]flowieACLCheck, 0, len(clientIDs)+len(subscribeFilters)+len(publishFilters))
	for _, connectionID := range clientIDs {
		check := flowieACLCheck{Access: "connect", Topic: connectionID}
		if explicitClientID {
			check.ClientID = connectionID
		}
		checks = append(checks, check)
	}
	for _, filter := range subscribeFilters {
		topic := strings.TrimSpace(filter)
		checks = append(checks, flowieACLCheck{Access: "read", Topic: topic,
			ClientID: flowieDeviceClientIDForTopic(principal, clientID, topic)})
	}
	for _, filter := range publishFilters {
		topic, materializeErr := flowieACLPublishCheckTopic(filter, principal)
		if materializeErr != nil {
			return nil, materializeErr
		}
		checks = append(checks, flowieACLCheck{Access: "write", Topic: topic,
			ClientID: flowieDeviceClientIDForTopic(principal, clientID, topic)})
	}
	return checks, nil
}

func flowieDeviceClientIDForTopic(principal *models.MQTTPrincipal, clientID, topic string) string {
	if principal == nil || (principal.PolicyKind != principalPolicyStation && principal.PolicyKind != principalPolicyPrinter) {
		return ""
	}
	if strings.Contains(topic, "/camera/") {
		return clientID + "-camera"
	}
	return clientID + "-trident"
}

func flowieACLPublishCheckTopic(filter string, principal *models.MQTTPrincipal) (string, error) {
	parts := strings.Split(strings.TrimSpace(filter), "/")
	if err := mqttprotocol.ValidateTopicFilter(filter); err != nil {
		return "", fmt.Errorf("mqtt publish filter %q is invalid: %w", filter, err)
	}
	materialized := strings.TrimSpace(principal.DeviceName)
	if materialized == "" {
		materialized = strings.TrimSpace(principal.Username)
	}
	if principal.PolicyKind == principalPolicyBackendService {
		materialized = "acl-check"
	}
	for index := range parts {
		switch parts[index] {
		case "+":
			parts[index] = materialized
		case "#":
			return "", fmt.Errorf("mqtt publish filter %q cannot be checked as a concrete topic", filter)
		}
	}
	return strings.Join(parts, "/"), nil
}

func flowieACLTopicEntries(principal *models.MQTTPrincipal, domainID string) ([]flowieACLTopicEntry, error) {
	subscribeFilters, publishFilters, err := topicFiltersForPrincipal(principal, domainID)
	if err != nil {
		return nil, err
	}

	type entryGroup struct {
		access string
		prefix string
		leaves []string
	}
	groups := make(map[string]*entryGroup)
	addFilters := func(access string, filters []string) error {
		for _, filter := range filters {
			prefix, leaf, patternErr := flowieACLTopicParts(filter, domainID)
			if patternErr != nil {
				return patternErr
			}
			key := access + "\x00" + prefix
			group := groups[key]
			if group == nil {
				group = &entryGroup{access: access, prefix: prefix}
				groups[key] = group
			}
			if !containsString(group.leaves, leaf) {
				group.leaves = append(group.leaves, leaf)
			}
		}
		return nil
	}
	if err := addFilters("write", publishFilters); err != nil {
		return nil, err
	}
	if err := addFilters("read", subscribeFilters); err != nil {
		return nil, err
	}

	ordered := make([]*entryGroup, 0, len(groups))
	for _, group := range groups {
		sort.Strings(group.leaves)
		ordered = append(ordered, group)
	}
	sort.Slice(ordered, func(left, right int) bool {
		if ordered[left].access != ordered[right].access {
			return ordered[left].access == "write"
		}
		return ordered[left].prefix < ordered[right].prefix
	})

	entries := make([]flowieACLTopicEntry, 0, len(ordered))
	for _, group := range ordered {
		leaf := group.leaves[0]
		if len(group.leaves) > 1 {
			leaf = "{" + strings.Join(group.leaves, ",") + "}"
		}
		entries = append(entries, flowieACLTopicEntry{Access: group.access, Pattern: group.prefix + "/" + leaf})
	}
	return entries, nil
}

func flowieACLTopicParts(filter, domainID string) (string, string, error) {
	parts := strings.Split(strings.TrimSpace(filter), "/")
	if len(parts) < 2 || parts[0] != domainID {
		return "", "", fmt.Errorf("mqtt topic filter %q does not use the selected Flowie Domain topic tree", filter)
	}
	if err := mqttprotocol.ValidateTopicFilter(filter); err != nil {
		return "", "", fmt.Errorf("mqtt topic filter %q is invalid: %w", filter, err)
	}
	leaf := parts[len(parts)-1]
	if !flowieACLIdentifierValid(leaf) {
		return "", "", fmt.Errorf("mqtt topic filter %q has an unsupported final segment", filter)
	}
	return strings.Join(parts[:len(parts)-1], "/"), leaf, nil
}

func isFlowieOwnedDraftRule(line, principalID string) bool {
	return flowieACLDocumentSubject(line) == principalID
}

func flowieACLDocumentSubject(document string) string {
	firstLine := document
	newline := strings.IndexByte(firstLine, '\n')
	if newline >= 0 {
		firstLine = firstLine[:newline]
	}
	fields := strings.Fields(firstLine)
	if len(fields) < 3 || fields[0] != "user" || (fields[2] != "allow" && fields[2] != "deny") {
		return ""
	}
	if len(fields) == 4 && fields[3] != "{" {
		return ""
	}
	if len(fields) > 4 || !flowieACLIdentifierValid(fields[1]) {
		return ""
	}
	expected := "user " + fields[1] + " " + fields[2]
	if len(fields) == 3 && (newline >= 0 || document != expected) {
		return ""
	}
	if len(fields) == 4 && (fields[2] != "allow" || firstLine != expected+" {" || newline < 0 ||
		!strings.HasSuffix(document, "\n}")) {
		return ""
	}
	return fields[1]
}

func flowieACLIdentifierValid(value string) bool {
	if value == "" || len(value) > 255 {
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

func topicFiltersForPrincipal(principal *models.MQTTPrincipal, domainID string) ([]string, []string, error) {
	switch principal.PolicyKind {
	case principalPolicyBackendService:
		return append([]string(nil), principal.SubscribeTopicFilters...), append([]string(nil), principal.PublishTopicFilters...), nil
	case principalPolicyStation:
		return []string{
				mqttprotocol.DeviceTopicNameInDomain(domainID, principal.GroupID, principal.ID, mqttprotocol.SuffixCameraCommand),
				mqttprotocol.DeviceTopicNameInDomain(domainID, principal.GroupID, principal.ID, mqttprotocol.SuffixTridentCommand),
			}, []string{
				mqttprotocol.ServiceEventTopicNameInDomain(domainID, principal.ID, mqttprotocol.SuffixCameraEvent),
				mqttprotocol.ServiceEventTopicNameInDomain(domainID, principal.ID, mqttprotocol.SuffixTridentEvent),
			}, nil
	case principalPolicyPrinter:
		return []string{
				mqttprotocol.DeviceTopicNameInDomain(domainID, principal.GroupID, principal.ID, mqttprotocol.SuffixTridentCommand),
			}, []string{
				mqttprotocol.ServiceEventTopicNameInDomain(domainID, principal.ID, mqttprotocol.SuffixTridentEvent),
			}, nil
	case principalPolicyPrinterStore:
		return nil, []string{
			mqttprotocol.GroupDeviceTopicFilterInDomain(domainID, principal.GroupID, mqttprotocol.SuffixTridentCommand),
		}, nil
	case principalPolicyTenantAdmin:
		return nil, []string{
			mqttprotocol.GroupDeviceTopicFilterInDomain(domainID, principal.GroupID, mqttprotocol.SuffixCameraCommand),
			mqttprotocol.GroupDeviceTopicFilterInDomain(domainID, principal.GroupID, mqttprotocol.SuffixTridentCommand),
		}, nil
	case principalPolicyTenantUser:
		return []string{
			mqttprotocol.DeviceTopicNameInDomain(domainID, principal.GroupID, principal.ID, mqttprotocol.SuffixCameraCommand),
		}, nil, nil
	default:
		return nil, nil, fmt.Errorf("mqtt principal policy is unresolved for %s/%s",
			principal.OwnerType, principal.OwnerID)
	}
}

// EffectiveDeviceACLTemplates exposes the same templates used by device synchronization.
func EffectiveDeviceACLTemplates() (string, string) {
	return deviceACLTemplateSource(nil), deviceACLTemplateSource(&models.MQTTPrincipal{PolicyKind: principalPolicyPrinter})
}

func InheritedDeviceACLTemplates() (string, string) {
	return inheritedDeviceACLTemplate(nil), inheritedDeviceACLTemplate(&models.MQTTPrincipal{PolicyKind: principalPolicyPrinter})
}
