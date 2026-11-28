package main

import "testing"

func TestIsNewerVersion(t *testing.T) {
	tests := []struct {
		name    string
		current string
		latest  string
		want    bool
	}{
		{"same version", "1.0.4", "1.0.4", false},
		{"same version with v prefix", "1.0.4", "v1.0.4", false},
		{"same version with uppercase V prefix", "1.0.4", "V1.0.4", false},
		{"same version with spaces", "1.0.4", " v1.0.4 ", false},
		{"newer patch", "1.0.4", "v1.0.5", true},
		{"newer minor", "1.0.4", "v1.1.0", true},
		{"newer major", "1.0.4", "v2.0.0", true},
		{"older patch", "1.0.4", "v1.0.3", false},
		{"older minor", "1.0.4", "v0.9.9", false},
		{"prerelease suffix same", "1.0.4", "v1.0.4-beta", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isNewerVersion(tt.current, tt.latest)
			if got != tt.want {
				t.Errorf("isNewerVersion(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
			}
		})
	}
}
