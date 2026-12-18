package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestInstallPromptStartsEmpty(t *testing.T) {
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system", Install: []string{"apt-get", "install"}}})
	m.searchQuery = "is-even"
	m = update(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	if m.prompt != promptInstall || m.input.Value() != "" {
		t.Errorf("prompt = %v, value = %q", m.prompt, m.input.Value())
	}
}

func TestStartupWarningSurvivesBackgroundStatus(t *testing.T) {
	m := New("/tmp", nil, Options{Warnings: []string{"theme: unknown theme"}})
	m.width = 80
	m.status = "security check unavailable"
	if bar := m.statusBar(); !strings.Contains(bar, "unknown theme") {
		t.Errorf("bar = %q", bar)
	}
	m = update(m, tea.KeyMsg{Type: tea.KeyTab})
	if bar := m.statusBar(); strings.Contains(bar, "unknown theme") {
		t.Errorf("after a key, bar = %q", bar)
	}
}
