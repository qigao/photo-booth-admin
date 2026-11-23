package rules

import (
	"strings"

	"github.com/hyperjumptech/grule-rule-engine/ast"
	"github.com/hyperjumptech/grule-rule-engine/builder"
	"github.com/hyperjumptech/grule-rule-engine/engine"
	"github.com/hyperjumptech/grule-rule-engine/pkg"
)

// DeviceEventFact is the only object exposed to platform-managed GRL rules.
// It intentionally contains no methods, pointers to application state, or
// persistence handles so rules cannot mutate anything outside this fact.
type DeviceEventFact struct {
	EventType   string
	Category    string
	Status      string
	Message     string
	Source      string
	IsFault     bool
	Alert       bool
	AlertKind   string
	AlertReason string
}

const defaultRule = `
rule DeviceFault "Raise an alert for a device fault" salience 10 {
    when MF.IsFault == true || MF.Status == "error"
    then
        MF.Alert = true;
        MF.AlertKind = "device_fault";
        MF.AlertReason = MF.Message;
        Retract("DeviceFault");
}
`

// Evaluate executes one GRL document against fact. A blank document uses the
// safe built-in fault rule. Callers should treat a returned error as a bad
// custom rule and keep MQTT ingestion alive with the default evaluator.
func Evaluate(content string, fact *DeviceEventFact) error {
	if fact == nil {
		return nil
	}
	content = strings.TrimSpace(content)
	if content == "" {
		content = defaultRule
	}
	library := ast.NewKnowledgeLibrary()
	builder := builder.NewRuleBuilder(library)
	if err := builder.BuildRuleFromResource("DeviceAlerts", "1.0.0", pkg.NewBytesResource([]byte(content))); err != nil {
		return err
	}
	data := ast.NewDataContext()
	if err := data.Add("MF", fact); err != nil {
		return err
	}
	return engine.NewGruleEngine().Execute(data, library.NewKnowledgeBaseInstance("DeviceAlerts", "1.0.0"))
}

func DefaultFact(eventType, category, status, message, source string) *DeviceEventFact {
	fault := strings.EqualFold(strings.TrimSpace(status), "error") || strings.Contains(strings.ToLower(eventType), ".failed") || strings.Contains(strings.ToLower(eventType), ".rejected")
	return &DeviceEventFact{EventType: eventType, Category: category, Status: status, Message: message, Source: source, IsFault: fault}
}
