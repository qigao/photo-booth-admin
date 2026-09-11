package api

import "testing"

func TestPhotoDeliveryCollectionStateIsHonestAboutAvailableContracts(t *testing.T) {
	checks := []struct {
		orderStatus string
		claimActive bool
		want        string
	}{
		{"paid", false, "available"},
		{"processing", true, "available"},
		{"cancelled", false, "unavailable"},
	}
	for _, check := range checks {
		if got := photoDeliveryCollectionState(check.orderStatus, check.claimActive); got != check.want {
			t.Fatalf("status=%s claimActive=%v: got %q, want %q", check.orderStatus, check.claimActive, got, check.want)
		}
	}
}
