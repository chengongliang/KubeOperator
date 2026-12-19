package version

import "testing"

func TestIsNewerThan(t *testing.T) {
	tests := []struct {
		name string
		v1   string
		v2   string
		want bool
	}{
		{"patch newer", "v10.2.14", "v10.2.13", true},
		{"minor older with larger patch (regression)", "1.20.9", "1.21.0", false},
		{"minor newer with smaller patch", "v1.21.0", "v1.20.14", true},
		{"equal versions", "v1.22.16", "v1.22.16", false},
		{"ko suffix newer", "v1.22.16-ko2", "v1.22.16-ko1", true},
		{"ko suffix older", "v1.22.16-ko1", "v1.22.16-ko2", false},
		{"two-segment version", "v1.28", "v1.22", true},
		{"docker version compare", "20.10.12", "19.03.9", true},
		{"empty v1 no panic", "", "v1.22.16", false},
		{"empty v2 no panic", "v1.22.16", "", false},
		{"malformed no panic", "invalid", "v1.22.16", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsNewerThan(tt.v1, tt.v2); got != tt.want {
				t.Fatalf("IsNewerThan(%q, %q) = %v, want %v", tt.v1, tt.v2, got, tt.want)
			}
		})
	}
}

func TestStripSuffix(t *testing.T) {
	if got := StripSuffix("v1.22.16-ko1"); got != "v1.22.16" {
		t.Fatalf("got %q, want v1.22.16", got)
	}
	if got := StripSuffix("v1.28.15"); got != "v1.28.15" {
		t.Fatalf("got %q, want v1.28.15", got)
	}
	if got := StripSuffix(""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestMinorDiff(t *testing.T) {
	diff, err := MinorDiff("v1.22.16-ko1", "v1.23.17-ko1")
	if err != nil || diff != 1 {
		t.Fatalf("MinorDiff(1.22->1.23) = (%d, %v), want (1, nil)", diff, err)
	}
	diff, err = MinorDiff("v1.20.10-ko1", "v1.22.16-ko1")
	if err != nil || diff != 2 {
		t.Fatalf("MinorDiff(1.20->1.22) = (%d, %v), want (2, nil)", diff, err)
	}
	if _, err := MinorDiff("v1.28.0", "v2.0.0"); err == nil {
		t.Fatalf("expected error for cross-major upgrade")
	}
	if _, err := MinorDiff("bad", "v1.28.0"); err == nil {
		t.Fatalf("expected error for invalid version")
	}
}
