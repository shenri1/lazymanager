package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/config"
	"github.com/shenri1/lazymanager/internal/history"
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

func TestCustomCommandOutput(t *testing.T) {
	old := appendHistory
	appendHistory = func(history.Entry) error { return nil }
	t.Cleanup(func() { appendHistory = old })

	cfg := config.Default()
	cfg.CustomCommands = []config.CustomCommand{
		{Key: "ctrl+n", Context: "managers", Command: []string{"false"}, Output: "none", Description: "quiet"},
		{Key: "ctrl+o", Context: "managers", Command: []string{"true"}, Output: "details"},
	}
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system"}}, Options{Config: cfg})
	m.focus = focusManagers

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	m = next.(model)
	if cmd == nil || m.running {
		t.Fatal("a silent command must run without taking over Details")
	}
	m = update(m, cmd())
	if len(m.cmdLog) != 1 || m.cmdLog[0].ExitCode != 1 || !m.statusErr {
		t.Fatalf("log = %+v, status = %q", m.cmdLog, m.status)
	}

	m = update(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	if !m.running || !strings.Contains(strings.Join(m.runLines, "\n"), "$ true") {
		t.Fatalf("running = %v, lines = %q", m.running, m.runLines)
	}
}

func TestCustomCommandsInHelp(t *testing.T) {
	cfg := config.Default()
	cfg.CustomCommands = []config.CustomCommand{
		{Key: "ctrl+o", Context: "packages", Managers: []string{"npm", "pnpm"}, Description: "Open on npmjs.com", Command: []string{"xdg-open"}},
		{Key: "ctrl+n", Context: "managers", Command: []string{"npm", "audit"}},
	}
	help := helpText(New("/tmp", nil, Options{Config: cfg}).keys)
	for _, want := range []string{"custom commands", "Open on npmjs.com (packages: npm, pnpm)", "npm audit (managers)"} {
		if !strings.Contains(help, want) {
			t.Errorf("help missing %q:\n%s", want, help)
		}
	}
	if strings.Contains(helpText(New("/tmp", nil).keys), "custom commands") {
		t.Error("no custom commands, no section")
	}
}
