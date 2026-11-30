package cache

import (
	"strings"
	"testing"
)

func TestValidHash(t *testing.T) {
	tests := []struct {
		name string
		hash string
		want bool
	}{
		{"minimum length", "12345678", true},
		{"maximum length", strings.Repeat("a", 128), true},
		{"nx numeric hash", "1234567890123456789", true},
		{"mixed case hex", "0123456789abcdefABCDEF00", true},
		{"empty", "", false},
		{"too short", "1234567", false},
		{"too long", strings.Repeat("a", 129), false},
		{"dot", ".", false},
		{"dot dot", "..", false},
		{"not hex", "xyz12345", false},
		{"slash", "abc/def0", false},
		{"backslash traversal", `..\..\evil00`, false},
		{"trailing space", "abcdef1 ", false},
		{"0x prefix", "0x123456", false},
		{"non-ASCII", "abcdef1é", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ValidHash(tt.hash); got != tt.want {
				t.Errorf("ValidHash(%q) = %v, want %v", tt.hash, got, tt.want)
			}
		})
	}
}
