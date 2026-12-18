package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestUpdatesFilter(t *testing.T) {
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system", Outdated: []string{"x"}, Upgrade: []string{"x"}}})
	press := func(keys ...string) {
		for _, k := range keys {
			msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			switch k {
			case "enter":
				msg = tea.KeyMsg{Type: tea.KeyEnter}
			case "esc":
				msg = tea.KeyMsg{Type: tea.KeyEsc}
			}
			m = update(m, msg)
		}
	}
	m.packages = []manager.Package{{Name: "bash"}, {Name: "flask"}}
	m.filter = "bash"
	m.applyFilter()
	m.setUpdates([]manager.Package{{Name: "django"}, {Name: "flask"}, {Name: "flask-cors"}})
	m.focus = focusUpdates

	press("/", "f", "l", "a", "enter")
	if len(m.updates) != 2 || m.filter != "bash" || len(m.filtered) != 1 {
		t.Fatalf("updates=%v filter=%q packages=%v", m.updates, m.filter, m.filtered)
	}

	press("u")
	if m.confirm != confirmUpgrade || m.confirmAt != "flask" {
		t.Fatalf("u must act on the filtered selection: %v %q", m.confirm, m.confirmAt)
	}
	press("n")

	m.updCursor = 1
	press("esc")
	if u, _ := m.currentUpdate(); len(m.updates) != 3 || u.Name != "flask-cors" || m.filter != "bash" {
		t.Fatalf("esc: updates=%v selected=%q filter=%q", m.updates, u.Name, m.filter)
	}
}
