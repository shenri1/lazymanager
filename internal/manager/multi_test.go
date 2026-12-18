package manager

import (
	"strings"
	"testing"
)

func TestMultiCmd(t *testing.T) {
	var m Manager
	for _, tt := range []struct{ action, want string }{
		{"npm update", "npm update a b"},
		{"cargo update -p", "cargo update -p a -p b"},
		{"uv lock --upgrade-package", "uv lock --upgrade-package a --upgrade-package b"},
	} {
		got := strings.Join(m.MultiCmd(strings.Fields(tt.action), []string{"a", "b"}).Args, " ")
		if got != tt.want {
			t.Errorf("MultiCmd(%q) = %q, want %q", tt.action, got, tt.want)
		}
	}
	if m.MultiCmd([]string{"cargo", "update", "-p"}, []string{"a", "--all"}).Err == nil {
		t.Error("a name starting with '-' must be refused")
	}
}
