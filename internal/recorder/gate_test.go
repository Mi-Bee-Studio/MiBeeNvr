package recorder

import "testing"

func TestRecordGateToggle(t *testing.T) {
	t.Parallel()
	g := NewRecordGate(true)
	if !g.Enabled() {
		t.Fatal("expected enabled")
	}
	g.Set(false)
	if g.Enabled() {
		t.Fatal("expected disabled after Set(false)")
	}
	g.Set(true)
	if !g.Enabled() {
		t.Fatal("expected enabled after Set(true)")
	}
	if NewRecordGate(false).Enabled() {
		t.Fatal("expected disabled at construction")
	}
}
