package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

// prepareUndo loads the last snapshot of the selected project and opens its
// confirmation. Project commands only run for trusted directories.
func (m *model) prepareUndo() (tea.Model, tea.Cmd) {
	mgr, ok := m.currentManager()
	if !ok {
		return m, nil
	}
	if mgr.Kind != "project" {
		m.status = "undo is only available for project managers"
		m.statusErr = false
		m.statusWarn = true
		return m, nil
	}
	if m.running || m.checkingSudo {
		busy := m.runLabel
		if m.checkingSudo {
			busy = m.pendingLabel
		}
		m.status = "busy: " + busy + " still running"
		m.statusErr = true
		m.statusWarn = false
		return m, nil
	}
	if !manager.RollbackSupported(mgr) {
		m.status = "undo is not supported for " + mgr.Name
		m.statusErr = true
		m.statusWarn = false
		return m, nil
	}
	snap, ok := manager.LoadSnapshot(mgr.Dir)
	if !ok {
		m.status = "no rollback snapshot for " + m.managerLabel(mgr)
		m.statusErr = false
		m.statusWarn = true
		return m, nil
	}
	if snap.Manager != mgr.Name {
		m.status = "last operation in " + m.managerDirLabel(mgr) + " was with " + snap.Manager
		m.statusErr = false
		m.statusWarn = true
		return m, nil
	}
	cmds, err := snap.UndoCommands(mgr)
	if err != nil {
		m.status = "undo: " + err.Error()
		m.statusErr = true
		m.statusWarn = false
		return m, nil
	}
	steps := make([]step, 0, len(cmds))
	for _, cmd := range cmds {
		steps = append(steps, step{mgr: mgr, cmd: cmd})
	}
	changed := snap.ChangedFiles()
	m.confirm = confirmUndo
	m.confirmSnapshot = snap
	m.confirmUndo = steps
	m.confirmChanged = changed
	m.setDetails("Details: undo "+manager.Sanitize(snap.Operation), m.undoText(snap, steps, changed))
	return m, nil
}

func (m model) undoText(snap *manager.Snapshot, steps []step, changed []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Undo %s\n", manager.Sanitize(snap.Operation))
	fmt.Fprintf(&b, "Manager: %s\n", snap.Manager)
	fmt.Fprintf(&b, "Directory: %s\n", manager.Sanitize(snap.Dir))
	if !snap.Time.IsZero() {
		fmt.Fprintf(&b, "Time: %s\n", snap.Time.Local().Format("2006-01-02 15:04:05"))
	}

	if len(snap.Files) > 0 {
		b.WriteString("\nRestore:\n")
		for _, f := range snap.Files {
			b.WriteString("  " + f.Name + "\n")
		}
	}
	if removed := snap.RemovedFiles(); len(removed) > 0 {
		b.WriteString("\nRemove (created by the operation):\n")
		for _, name := range removed {
			b.WriteString("  " + name + "\n")
		}
	}
	if len(changed) > 0 {
		b.WriteString("\nWarning: changed since the operation:\n")
		for _, name := range changed {
			b.WriteString("  " + name + "\n")
		}
	}
	if len(steps) > 0 {
		b.WriteString("\nSync:\n")
		for _, s := range steps {
			b.WriteString("  $ " + commandLine(s.cmd) + "\n")
		}
	}
	b.WriteString("\nInstall scripts already executed are not undone.\n")
	return strings.TrimRight(b.String(), "\n")
}

func (m model) undoStatus() string {
	snap := m.confirmSnapshot
	if snap == nil {
		return "Undo last operation?"
	}
	text := "Undo " + manager.Sanitize(snap.Operation) + "?"
	names := make([]string, 0, len(snap.Files))
	for _, f := range snap.Files {
		names = append(names, f.Name)
	}
	if len(names) > 0 {
		text += " restore " + strings.Join(names, ", ")
	}
	if len(m.confirmChanged) > 0 {
		text += " — changed since operation: " + strings.Join(m.confirmChanged, ", ")
	}
	return text
}
