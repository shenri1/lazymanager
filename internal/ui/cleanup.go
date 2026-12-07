package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

type cleanupMsg struct {
	key  string
	seq  int // request id; stale responses are dropped
	plan manager.CleanupPlan
	err  error
}

// startCleanup runs the cleanup preview of the current manager in the background.
func (m *model) startCleanup() tea.Cmd {
	mgr, ok := m.currentManager()
	if !ok {
		return nil
	}
	m.statusErr = false
	m.statusWarn = true
	if !mgr.CanClean() {
		m.status = "cleanup not supported for " + mgr.Name
		return nil
	}
	if m.running || m.checkingSudo {
		m.status = "busy: a command is still running"
		return nil
	}
	m.status = ""
	m.statusWarn = false
	m.holdRunOutput = false
	m.infoPkg = "" // a late info reply must not replace the preview
	m.loadInfo = false
	m.loadClean = true
	m.cleanSeq++
	seq := m.cleanSeq
	m.setDetails("Details: cleanup "+mgr.Name, "loading cleanup preview…")
	return tea.Batch(m.ensureSpin(), func() tea.Msg {
		plan, err := mgr.PlanCleanup()
		return cleanupMsg{key: mgr.Key(), seq: seq, plan: plan, err: err}
	})
}

// showCleanup puts the preview in Details and asks for confirmation.
func (m model) showCleanup(msg cleanupMsg) model {
	if msg.seq != m.cleanSeq {
		return m
	}
	m.loadClean = false
	mgr, ok := m.currentManager()
	if !ok || mgr.Key() != msg.key {
		return m
	}
	// Do not interrupt typing or another dialog: a stray "y" would remove packages.
	if m.running || m.checkingSudo || m.sudoOpen || m.showLog || m.showHelp ||
		m.search.open || m.prompt != promptNone || m.confirm != confirmNone {
		m.status = "cleanup preview discarded, run it again"
		m.statusErr = false
		m.statusWarn = true
		return m
	}
	title := "Details: cleanup " + mgr.Name
	m.infoPkg = ""
	m.loadInfo = false
	if msg.err != nil {
		m.setDetails(title, manager.Sanitize(msg.err.Error()))
		m.status = "cleanup preview failed"
		m.statusErr = true
		m.statusWarn = false
		return m
	}
	var b strings.Builder
	b.WriteString(msg.plan.Preview)
	steps := make([]step, 0, len(msg.plan.Cmds))
	if len(msg.plan.Cmds) > 0 {
		b.WriteString("\n\nCommands:\n")
	}
	for _, cmd := range msg.plan.Cmds {
		steps = append(steps, step{mgr: mgr, cmd: cmd})
		b.WriteString("  $ " + commandLine(cmd) + "\n")
	}
	m.setDetails(title, strings.TrimRight(b.String(), "\n"))
	if len(steps) > 0 {
		m.confirm = confirmCleanup
		m.confirmCleanup = steps
	}
	return m
}
