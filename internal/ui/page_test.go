package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestOpenPageWithoutBrowser(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/pts/0")
	old := clipboardOut
	var copied strings.Builder
	clipboardOut = &copied
	t.Cleanup(func() { clipboardOut = old })

	m := New("/tmp", []manager.Manager{{Name: "cargo", Kind: "system"}})
	m.setUpdates([]manager.Package{{Name: "serde"}})
	m.focus = focusUpdates

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	m = next.(model)
	if cmd == nil {
		t.Fatal("o must look up the page")
	}
	m = update(m, cmd())
	if m.detailsRaw != "https://crates.io/crates/serde" || !strings.HasPrefix(copied.String(), "\x1b]52;c;") {
		t.Fatalf("details = %q, copied = %q", m.detailsRaw, copied.String())
	}
}

func TestBrowserCommand(t *testing.T) {
	env := func(vars ...string) func(string) string {
		return func(name string) string {
			for _, v := range vars {
				if v == name {
					return "set"
				}
			}
			return ""
		}
	}
	tests := []struct {
		goos string
		env  []string
		want string // empty = no browser
	}{
		{"linux", []string{"DISPLAY"}, "xdg-open"},
		{"freebsd", []string{"WAYLAND_DISPLAY"}, "xdg-open"},
		{"linux", nil, ""},
		{"darwin", nil, "open"},
		{"windows", nil, "rundll32"},
		{"darwin", []string{"SSH_CONNECTION"}, ""},
	}
	for _, tt := range tests {
		argv, ok := browserCommand(tt.goos, "https://x", env(tt.env...))
		if ok != (tt.want != "") || (ok && argv[0] != tt.want) {
			t.Errorf("%s %v = %v, %v; want %q", tt.goos, tt.env, argv, ok, tt.want)
		}
	}
}
