package ui

import (
	"os/exec"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func cleanupModel(name string) model {
	m := New("/tmp", []manager.Manager{{Name: name, Kind: "system"}})
	m.width, m.height = 120, 30
	m.resize()
	return m
}

func press(m model, key string) (model, tea.Cmd) {
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	if p, ok := next.(*model); ok {
		return *p, cmd
	}
	return next.(model), cmd
}

func TestCleanupUnsupported(t *testing.T) {
	m, cmd := press(cleanupModel("zypper"), "c")
	if cmd != nil || m.status != "cleanup not supported for zypper" {
		t.Errorf("status = %q, cmd = %v", m.status, cmd != nil)
	}
}

func TestCleanupConfirmAndCancel(t *testing.T) {
	m, cmd := press(cleanupModel("brew"), "c")
	if cmd == nil || m.confirm != confirmNone {
		t.Fatal("c must start a preview without asking yet")
	}
	plan := manager.CleanupPlan{Preview: "Would remove: x", Cmds: []*exec.Cmd{exec.Command("brew", "cleanup")}}
	next, _ := m.Update(cleanupMsg{seq: m.cleanSeq, key: "brew", plan: plan})
	m = next.(model)
	if m.confirm != confirmCleanup || !strings.Contains(m.detailsRaw, "Would remove: x") || !strings.Contains(m.detailsRaw, "$ brew cleanup") {
		t.Fatalf("confirm = %v, details = %q", m.confirm, m.detailsRaw)
	}
	m, cmd = press(m, "n")
	if cmd != nil || m.running || m.confirm != confirmNone || m.confirmCleanup != nil {
		t.Error("cancel must run nothing")
	}
}

func TestCleanupStaleOrEmptyPreviewAsksNothing(t *testing.T) {
	m, _ := press(cleanupModel("brew"), "c")
	plan := manager.CleanupPlan{Cmds: []*exec.Cmd{exec.Command("brew", "cleanup")}}
	for _, msg := range []cleanupMsg{
		{seq: m.cleanSeq - 1, key: "brew", plan: plan},
		{seq: m.cleanSeq, key: "other", plan: plan},
		{seq: m.cleanSeq, key: "brew"},
	} {
		next, _ := m.Update(msg)
		if next.(model).confirm != confirmNone {
			t.Errorf("%+v must not ask for confirmation", msg)
		}
	}
	m.prompt = promptFilter // typing: a "y" must not confirm a removal
	next, _ := m.Update(cleanupMsg{seq: m.cleanSeq, key: "brew", plan: plan})
	if next.(model).confirm != confirmNone {
		t.Error("preview must not interrupt a prompt")
	}
}

func TestRefreshAfterRunUsesManagerKey(t *testing.T) {
	mgr := manager.Manager{Name: "npm", Kind: "project", Dir: "/p", Outdated: []string{"npm", "outdated"}}
	m := New("/tmp", nil)
	m.updatesCache[mgr.Key()] = []manager.Package{{Name: "x"}}
	m.runSteps = []step{{mgr: mgr}}
	m.refreshRunManager()
	if _, ok := m.updatesCache[mgr.Key()]; ok {
		t.Error("project updates cache not invalidated")
	}
}
