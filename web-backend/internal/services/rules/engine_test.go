package rules

import "testing"

func TestEvaluateDefaultAndCustomRule(t *testing.T) {
	fact := DefaultFact("print.invoke.rejected", "printer", "error", "纸张不足", "mqtt")
	if err := Evaluate("", fact); err != nil {
		t.Fatal(err)
	}
	if !fact.Alert || fact.AlertKind != "device_fault" {
		t.Fatalf("default rule did not raise alert: %+v", fact)
	}
	custom := `rule PrinterOnly "printer only" { when MF.Category == "printer" then MF.Alert = true; MF.AlertKind = "paper"; MF.AlertReason = "custom"; Retract("PrinterOnly"); }`
	customFact := DefaultFact("device.ready", "printer", "ok", "", "mqtt")
	if err := Evaluate(custom, customFact); err != nil {
		t.Fatal(err)
	}
	if !customFact.Alert || customFact.AlertKind != "paper" || customFact.AlertReason != "custom" {
		t.Fatalf("custom rule did not mutate fact: %+v", customFact)
	}
}
