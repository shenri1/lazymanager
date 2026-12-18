package ui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestMarks(t *testing.T) {
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system", Outdated: []string{"x"}, Upgrade: []string{"apt-get", "install"}}})
	press := func(keys ...string) {
		for _, k := range keys {
			msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
			switch k {
			case "space":
				msg = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
			case "ctrl+a":
				msg = tea.KeyMsg{Type: tea.KeyCtrlA}
			case "esc":
				msg = tea.KeyMsg{Type: tea.KeyEsc}
			}
			m = update(m, msg)
		}
	}
	marked := func(want ...string) {
		t.Helper()
		if got := m.markedNames(focusUpdates); !slices.Equal(got, want) {
			t.Fatalf("marked = %v, want %v", got, want)
		}
	}
	m.setUpdates([]manager.Package{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}})
	m.focus = focusUpdates

	press("space")
	marked("a")
	press("space")
	marked()

	press("j", "v", "j")
	marked("b", "c") // a pending range already counts
	press("v", "j")
	marked("b", "c")
	press("k", "v", "space") // space on a marked item unmarks it
	marked("b")

	press("ctrl+a")
	marked("a", "b", "c", "d")
	press("ctrl+a")
	marked()

	press("ctrl+a")
	m.updFilter = "a"
	m.applyUpdateFilter()
	marked("a", "b", "c", "d") // hidden items stay marked
	press("u")
	if cmd := m.confirmCommand(); m.confirm != confirmUpgrade || !strings.HasSuffix(cmd, "install a b c d") {
		t.Fatalf("confirm = %v, command = %q", m.confirm, cmd)
	}
	press("n")
	marked("a", "b", "c", "d")

	m.updMarks = pruneMarks(m.updMarks, []manager.Package{{Name: "b"}})
	marked("b")
	press("esc") // the filter goes first
	marked("b")
	press("esc")
	marked()

	press("space")
	m.managerChanged()
	if len(m.updMarks) != 0 {
		t.Error("changing manager must clear the marks")
	}
}
