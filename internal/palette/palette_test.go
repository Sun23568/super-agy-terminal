package palette

import "testing"

func TestNextColorCyclesUnused(t *testing.T) {
	if got := NextColor(nil); got != Colors[0] {
		t.Fatalf("got %q", got)
	}
	if got := NextColor([]string{Colors[0]}); got != Colors[1] {
		t.Fatalf("got %q", got)
	}
	if got := NextColor(Colors); got != Colors[0] {
		t.Fatalf("all used: got %q", got)
	}
}

func TestNextColorLeastUsed(t *testing.T) {
	used := append([]string{}, Colors...)
	used = append(used, Colors[0])
	if got := NextColor(used); got != Colors[1] {
		t.Fatalf("got %q", got)
	}
}
