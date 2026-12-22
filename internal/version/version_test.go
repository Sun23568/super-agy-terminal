package version

import "testing"

func TestParseAndCompare(t *testing.T) {
	if _, ok := Parse("dev"); ok {
		t.Fatal("dev should not parse as semver")
	}
	if _, ok := Parse("1.2"); ok {
		t.Fatal("1.2 should not parse as semver")
	}
	if _, ok := Parse("1.2.3-"); ok {
		t.Fatal("trailing dash should fail")
	}
	if got, ok := Normalize("v1.2.3+build.9"); !ok || got != "1.2.3" {
		t.Fatalf("Normalize = (%q, %v), want (1.2.3, true)", got, ok)
	}
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"v0.1.0", "0.1.0", 0, true},
		{"0.1.0", "0.2.0", -1, true},
		{"1.0.0", "0.9.9", 1, true},
		{"1.0.0-alpha.1", "1.0.0", -1, true},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1, true},
		{"dev", "1.0.0", 0, false},
		{"1.0.0", "bad", 0, false},
	}
	for _, tc := range cases {
		got, ok := Compare(tc.a, tc.b)
		if got != tc.want || ok != tc.ok {
			t.Errorf("Compare(%q, %q) = (%d, %v), want (%d, %v)", tc.a, tc.b, got, ok, tc.want, tc.ok)
		}
	}
}
