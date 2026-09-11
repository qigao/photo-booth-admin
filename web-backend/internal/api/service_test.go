package api

import "testing"

func TestServiceRequestTransitionsFollowLegacyWorkflow(t *testing.T) {
	valid := [][3]string{{"submitted", "confirm", "confirmed"}, {"confirmed", "ship", "shipped"}, {"shipped", "receive", "received"}}
	for _, transition := range valid {
		next, ok := serviceRequestStatus(transition[0], transition[1])
		if !ok || next != transition[2] {
			t.Fatalf("expected %s --%s--> %s", transition[0], transition[1], transition[2])
		}
	}
	if _, ok := serviceRequestStatus("received", "receive"); ok {
		t.Fatal("received requests must not receive twice")
	}
}
