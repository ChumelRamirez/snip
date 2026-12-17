package shortcode

import "testing"

func TestNewIsValidAndVaries(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		c := New()
		if len(c) != Length || !ValidCustom(c) {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 999 {
		t.Fatalf("only %d unique codes out of 1000", len(seen))
	}
}

func TestValidCustom(t *testing.T) {
	for code, want := range map[string]bool{
		"go":           false, // too short
		"my-link":      true,
		"My_Link_2026": true,
		"has space":    false,
		"emoji🙂":       false,
		"../etc":       false,
	} {
		if got := ValidCustom(code); got != want {
			t.Errorf("ValidCustom(%q) = %v, want %v", code, got, want)
		}
	}
}

func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		New()
	}
}
