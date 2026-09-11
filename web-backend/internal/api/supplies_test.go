package api

import "testing"

func TestSupplyCopiesRemainUnknownWithoutACompleteObservation(t *testing.T) {
	if got := supplyAvailableCopies(nil, supplyProfileView{paperPerCopy: 1, ribbonPerCopy: 1}); got != nil {
		t.Fatalf("missing observation must remain unknown, got %v", *got)
	}
	value := 100
	if got := supplyAvailableCopies(&supplyObservation{paper: &value}, supplyProfileView{paperPerCopy: 1, ribbonPerCopy: 1}); got != nil {
		t.Fatalf("partial observation must remain unknown, got %v", *got)
	}
}

func TestSupplyCopiesUseTheTighterConsumableBound(t *testing.T) {
	paper, ribbon := 100, 30
	got := supplyAvailableCopies(&supplyObservation{paper: &paper, ribbon: &ribbon}, supplyProfileView{paperPerCopy: 1, ribbonPerCopy: 2})
	if got == nil || *got != 15 {
		t.Fatalf("expected ribbon bound of 15 copies, got %v", got)
	}
}
