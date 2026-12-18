package ui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/config"
	"github.com/shenri1/lazymanager/internal/manager"
)

func TestCustomCommandKey(t *testing.T) {
	cfg := config.Default()
	cfg.CustomCommands = []config.CustomCommand{{
		Key: "ctrl+o", Context: "packages", Managers: []string{"apt"},
		Command: []string{"xdg-open", "https://x/{{.Package}}"}, Confirm: true,
	}}
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system", Sudo: true}}, Options{Config: cfg})
	m.packages = []manager.Package{{Name: "bash", Version: "5.2"}}
	m.filtered = m.packages
	press := func(msg tea.KeyMsg) { m = update(m, msg) }

	m.focus = focusManagers
	press(tea.KeyMsg{Type: tea.KeyCtrlO})
	if m.confirm != confirmNone {
		t.Fatal("the command belongs to the Packages panel")
	}

	m.focus = focusPackages
	press(tea.KeyMsg{Type: tea.KeyCtrlO})
	if m.confirm != confirmCustom || m.confirmCommand() != "xdg-open https://x/bash" {
		t.Fatalf("confirm = %v, command = %q", m.confirm, m.confirmCommand())
	}
	if m.custom.mgr.Sudo {
		t.Error("custom commands never get sudo by themselves")
	}
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	if m.confirm != confirmNone || m.custom != nil || m.running {
		t.Fatal("n must cancel")
	}
}
