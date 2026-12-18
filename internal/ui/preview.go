package ui

import (
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

// previewState tracks the simulation shown while an upgrade waits for "y".
type previewState int

const (
	previewNone previewState = iota
	previewRunning
	previewDone
	previewFailed
)

type previewMsg struct {
	seq int
	out string
	err error
}

// startPreview opens the upgrade confirmation kind and simulates cmd in the
// background, asking for the sudo password first when the simulation needs it.
func (m *model) startPreview(kind confirmKind, mgr manager.Manager, cmd *exec.Cmd, head string) tea.Cmd {
	if m.running || m.checkingSudo {
		m.status = "busy: a command is still running"
		m.statusErr = true
		return nil
	}
	sudo := mgr.SimulateRoot && manager.NeedsSudo(mgr)
	if sudo && !manager.HaveSudo() {
		m.status = "sudo not found — run lazymanager as root"
		m.statusErr = true
		return nil
	}
	m.confirm = kind
	m.preview = previewRunning
	m.previewSeq++
	m.previewHead = strings.TrimLeft(head+"\n\n$ "+commandLine(cmd), "\n")
	m.infoPkg, m.loadInfo, m.holdRunOutput = "", false, false
	m.setDetails("Details: upgrade preview", m.previewHead+"\n\nsimulating…")
	if !sudo {
		return tea.Batch(m.ensureSpin(), previewCmd(cmd, m.previewSeq))
	}
	m.pendingLabel = "preview upgrade"
	m.pendingPreview = cmd
	m.checkingSudo = true
	return func() tea.Msg {
		return sudoCachedMsg{ok: manager.SudoCached()}
	}
}

func previewCmd(cmd *exec.Cmd, seq int) tea.Cmd {
	return func() tea.Msg {
		raw, err := cmd.CombinedOutput()
		out := manager.Sanitize(string(raw))
		return previewMsg{seq: seq, out: out, err: manager.PreviewError(out, err)}
	}
}

func (m *model) showPreview(msg previewMsg) {
	if msg.seq != m.previewSeq || m.preview != previewRunning {
		return // cancelled or superseded
	}
	m.preview = previewDone
	text := m.previewHead + "\n\n" + msg.out
	if msg.err != nil {
		m.preview = previewFailed
		text += "\nsimulation failed: " + msg.err.Error()
	}
	m.setDetails("Details: upgrade preview", text)
}

// endPreview forgets the simulation; a result still on its way is ignored.
func (m *model) endPreview() {
	m.preview = previewNone
	m.previewSeq++
	if m.pendingPreview != nil {
		m.clearPending()
	}
}
