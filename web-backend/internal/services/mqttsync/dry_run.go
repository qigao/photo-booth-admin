package mqttsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/besscroft/picimpact/backend/internal/database"
	"github.com/besscroft/picimpact/backend/internal/models"
	"gorm.io/gorm"
)

var ErrFlowieUnavailable = errors.New("Flowie management RPC is unavailable")

const deviceACLTemplateDryRunPreviewLimit = 10

type DeviceACLTemplateDryRunSummary struct {
	PrincipalCount int    `json:"principal_count"`
	ChangeCount    int    `json:"change_count"`
	RuleCount      uint64 `json:"rule_count"`
	DenyRuleCount  uint64 `json:"deny_rule_count"`
}

type DeviceACLTemplateDryRunRemote struct {
	Checked       bool   `json:"checked"`
	StoreRevision uint64 `json:"store_revision"`
}

type DeviceACLTemplateDryRunDiagnostic struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	ChangeIndex *int   `json:"change_index,omitempty"`
	OwnerType   string `json:"owner_type,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	SubjectKind string `json:"subject_kind,omitempty"`
	SubjectID   string `json:"subject_id,omitempty"`
	Field       string `json:"field,omitempty"`
}

type DeviceACLTemplateDryRunPreview struct {
	OwnerType string `json:"owner_type"`
	OwnerID   string `json:"owner_id"`
	Username  string `json:"username"`
	Document  string `json:"document"`
}

type DeviceACLTemplateDryRunResult struct {
	Valid           bool                                `json:"valid"`
	ValidationLevel string                              `json:"validation_level"`
	TemplateSHA256  string                              `json:"template_sha256"`
	Summary         DeviceACLTemplateDryRunSummary      `json:"summary"`
	Diagnostics     []DeviceACLTemplateDryRunDiagnostic `json:"diagnostics"`
	Previews        []DeviceACLTemplateDryRunPreview    `json:"previews"`
	Remote          DeviceACLTemplateDryRunRemote       `json:"remote"`
}

func DryRunDeviceACLTemplate(ctx context.Context, db *gorm.DB, templateText string) (DeviceACLTemplateDryRunResult, error) {
	client := NewFlowieClientFromRuntime(database.ConfigDB)
	result, err := dryRunDeviceACLTemplate(ctx, db, templateText, client)
	if errors.Is(err, ErrFlowieUnavailable) {
		return result, fmt.Errorf("%w: %v", ErrFlowieUnavailable, flowieUnavailableError(client, "device ACL template dry-run"))
	}
	return result, err
}

func dryRunDeviceACLTemplate(ctx context.Context, db *gorm.DB, templateText string,
	client *FlowieClient) (DeviceACLTemplateDryRunResult, error) {
	result := newDeviceACLTemplateDryRunResult(templateText)
	if db == nil {
		return result, errors.New("database connection is required")
	}
	var principals []models.MQTTPrincipal
	if err := db.Where("owner_type IN ? AND enabled = ?", []string{
		models.MQTTPrincipalOwnerStation,
		models.MQTTPrincipalOwnerPrinter,
	}, true).Order("owner_type ASC, owner_id ASC").Find(&principals).Error; err != nil {
		return result, fmt.Errorf("load enabled device MQTT principals: %w", err)
	}
	result.Summary.PrincipalCount = len(principals)
	domainID := "validation-domain"
	if len(principals) != 0 {
		if client == nil || !client.Enabled() {
			return result, ErrFlowieUnavailable
		}
		domainID = client.rootGroup
		if err := hydratePrincipalPolicies(db, principals); err != nil {
			return result, err
		}
	}

	validationPrincipals := principals
	if len(validationPrincipals) == 0 {
		validationPrincipals = []models.MQTTPrincipal{
			{ID: "acl-template-station", OwnerType: models.MQTTPrincipalOwnerStation, OwnerID: "acl-template-station", Username: "acl-template-station", PolicyKind: principalPolicyStation, RegionID: "validation-region", GroupID: "validation-group"},
			{ID: "acl-template-printer", OwnerType: models.MQTTPrincipalOwnerPrinter, OwnerID: "acl-template-printer", Username: "acl-template-printer", PolicyKind: principalPolicyPrinter, RegionID: "validation-region", GroupID: "validation-group"},
		}
	}
	desired := make([]flowieACLDocumentSpec, 0, len(principals))
	for index := range validationPrincipals {
		principal := &validationPrincipals[index]
		spec, err := flowieDeviceACLDocumentForCandidate(principal, domainID, templateText)
		if err != nil {
			result.Diagnostics = append(result.Diagnostics, DeviceACLTemplateDryRunDiagnostic{
				Code: "template_invalid", Message: err.Error(), OwnerType: principal.OwnerType,
				OwnerID: principal.OwnerID, SubjectKind: "user", SubjectID: principal.Username,
				Field: "template",
			})
			continue
		}
		if len(principals) == 0 {
			continue
		}
		desired = append(desired, spec)
		if len(result.Previews) < deviceACLTemplateDryRunPreviewLimit {
			result.Previews = append(result.Previews, DeviceACLTemplateDryRunPreview{
				OwnerType: principal.OwnerType, OwnerID: principal.OwnerID,
				Username: principal.Username, Document: spec.Document,
			})
		}
	}
	if len(result.Diagnostics) != 0 {
		return result, nil
	}
	if len(principals) == 0 {
		result.Valid = true
		return result, nil
	}
	if len(desired) > flowiePolicyDryRunMaxChanges {
		result.Diagnostics = append(result.Diagnostics, DeviceACLTemplateDryRunDiagnostic{
			Code: "change_limit", Message: fmt.Sprintf("device ACL candidate contains %d changes; maximum is %d", len(desired), flowiePolicyDryRunMaxChanges), Field: "template",
		})
		return result, nil
	}
	remote, err := client.dryRunPolicy(ctx, desired)
	if err != nil {
		return result, err
	}
	result.ValidationLevel = "flowie"
	result.Valid = remote.Valid
	result.Summary.ChangeCount = len(desired)
	result.Summary.RuleCount = remote.RuleCount
	result.Summary.DenyRuleCount = remote.DenyRuleCount
	result.Remote.Checked = true
	result.Remote.StoreRevision = remote.StoreRevision
	for _, diagnostic := range remote.Diagnostics {
		mapped := DeviceACLTemplateDryRunDiagnostic{
			Code: diagnostic.Code, Message: diagnostic.Message, ChangeIndex: diagnostic.ChangeIndex,
			SubjectKind: diagnostic.SubjectKind, SubjectID: diagnostic.SubjectID, Field: diagnostic.Field,
		}
		if diagnostic.ChangeIndex != nil && *diagnostic.ChangeIndex >= 0 && *diagnostic.ChangeIndex < len(principals) {
			mapped.OwnerType = principals[*diagnostic.ChangeIndex].OwnerType
			mapped.OwnerID = principals[*diagnostic.ChangeIndex].OwnerID
		}
		result.Diagnostics = append(result.Diagnostics, mapped)
	}
	return result, nil
}

func newDeviceACLTemplateDryRunResult(templateText string) DeviceACLTemplateDryRunResult {
	digest := sha256.Sum256([]byte(templateText))
	return DeviceACLTemplateDryRunResult{
		ValidationLevel: "local",
		TemplateSHA256:  hex.EncodeToString(digest[:]),
		Diagnostics:     []DeviceACLTemplateDryRunDiagnostic{},
		Previews:        []DeviceACLTemplateDryRunPreview{},
	}
}
