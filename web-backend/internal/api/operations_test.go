package api

import "testing"

func TestOperationTicketTransitionsFollowLegacyWorkflow(t *testing.T) {
	valid := [][2]string{{"open", "assigned"}, {"assigned", "in_progress"}, {"in_progress", "resolved"}, {"resolved", "closed"}, {"closed", "open"}}
	for _, transition := range valid {
		if !isValidOperationTransition(transition[0], transition[1]) {
			t.Fatalf("expected %s -> %s to be valid", transition[0], transition[1])
		}
	}
	invalid := [][2]string{{"open", "resolved"}, {"assigned", "closed"}, {"closed", "resolved"}, {"unknown", "open"}}
	for _, transition := range invalid {
		if isValidOperationTransition(transition[0], transition[1]) {
			t.Fatalf("expected %s -> %s to be invalid", transition[0], transition[1])
		}
	}
}
