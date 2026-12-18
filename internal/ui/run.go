package ui

import (
	"bufio"
	"io"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/history"
	"github.com/shenri1/lazymanager/internal/manager"
)

const maxRunLines = 2000

const maxCommandLog = 500

// runIdleTimeout is how long a command may print nothing before Details warns
// that it may be waiting for input.
const runIdleTimeout = 30 * time.Second

// appendHistory is a var so tests can avoid touching the real audit file.
var appendHistory = history.Append

func stripANSI(s string) string { return manager.Sanitize(s) }

// appendOutput adds one stream segment to the visible output. 'overwrite' is
// used for progress bars: the segment replaces the last line instead of
// starting a new one. The result never exceeds maxRunLines lines.
func appendOutput(lines []string, chunk string, overwrite bool) []string {
	chunk = stripANSI(chunk)
	if overwrite && len(lines) > 0 {
		lines[len(lines)-1] = chunk
	} else {
		lines = append(lines, chunk)
	}
	if len(lines) > maxRunLines {
		lines = lines[len(lines)-maxRunLines:]
	}
	return lines
}

type runMsg struct {
	text      string
	overwrite bool
	done      bool
	err       error
	command   *history.Entry
}

// runBatchMsg carries the segments received within one frame, so that long
// output is redrawn once per frame instead of once per line.
type runBatchMsg []runMsg

const runFrame = time.Second / 60

func (m model) applyRun(batch runBatchMsg) (tea.Model, tea.Cmd) {
	if !m.running {
		return m, nil
	}
	for _, msg := range batch {
		if msg.command != nil {
			m.addCommand(*msg.command)
		}
		if msg.done {
			m.renderRun()
			return m, m.finishRun(msg.err)
		}
		if msg.command == nil {
			m.runLastOutput = time.Now()
		}
		m.runLines = appendOutput(m.runLines, msg.text, msg.overwrite)
	}
	m.renderRun()
	return m, tea.Batch(waitRun(m.runCh), m.armRunIdle())
}

// runIdleMsg asks whether the run has been silent for runIdleTimeout. gen
// scopes the check to one run.
type runIdleMsg struct {
	gen int
}

// step is one command in a mutation. A mutation normally has a single step;
// A runs one step per manager.
type step struct {
	mgr      manager.Manager
	cmd      *exec.Cmd
	snapshot bool   // save the project state before running
	pipCheck bool   // run "pip check" after a successful pip mutation
	line     string // shown instead of the command line when set
	discard  bool   // drop the rollback snapshot if the whole run succeeds
}

func (s step) commandLine() string {
	if s.line != "" {
		return s.line
	}
	return commandLine(s.cmd)
}

type sudoCachedMsg struct {
	ok bool
}

type sudoAuthMsg struct {
	err error
}

// startMutation is the single entry point for every command that changes the
// system or a project. It refuses to start while another one is in flight and
// checks sudo credentials before opening the password modal.
func (m *model) startMutation(label string, steps []step) tea.Cmd {
	return m.startMutationMode(label, steps, true)
}

// startUndo runs an undo plan without taking a new snapshot, which would
// replace the state being restored.
func (m *model) startUndo(label string, steps []step) tea.Cmd {
	if len(steps) > 0 {
		steps[len(steps)-1].discard = true
	}
	return m.startMutationMode(label, steps, false)
}

func (m *model) startMutationMode(label string, steps []step, snapshot bool) tea.Cmd {
	if m.running || m.checkingSudo {
		busy := m.runLabel
		if m.checkingSudo {
			busy = m.pendingLabel
		}
		m.status = "busy: " + busy + " still running"
		m.statusErr = true
		m.statusWarn = false
		return nil
	}
	if len(steps) == 0 {
		return nil
	}
	if snapshot {
		for i := range steps {
			if manager.RollbackSupported(steps[i].mgr) {
				steps[i].snapshot = true
				steps[i].pipCheck = steps[i].mgr.Name == "pip"
			}
		}
	}
	needsSudo := false
	for _, s := range steps {
		if manager.NeedsSudo(s.mgr) {
			needsSudo = true
			break
		}
	}
	if !needsSudo {
		return m.beginRun(label, steps)
	}
	if !manager.HaveSudo() {
		m.status = "sudo not found — run lazymanager as root"
		m.statusErr = true
		m.statusWarn = false
		return nil
	}

	m.pendingLabel = label
	m.pendingSteps = steps
	m.checkingSudo = true
	m.status = "checking sudo…"
	m.statusErr = false
	m.statusWarn = false
	return func() tea.Msg {
		return sudoCachedMsg{ok: manager.SudoCached()}
	}
}

func (m *model) clearPending() {
	m.pendingLabel = ""
	m.pendingSteps = nil
	m.pendingPreview = nil
	m.checkingSudo = false
}

// beginRun starts the steps and wires their merged output into a channel that
// waitRun feeds back into the Update loop. Steps run one after another and a
// failed step does not stop the next ones.
func (m *model) beginRun(label string, steps []step) tea.Cmd {
	m.clearPending()
	m.clearMarks()
	m.running = true
	m.runLabel = label
	m.runSteps = steps
	m.runLines = nil
	m.runCh = nil
	m.runErr = nil
	m.runDone = false
	m.runFollow = true
	m.quitWarned = false
	m.quitWaiting = false
	m.holdRunOutput = false
	m.runGen++
	m.runIdlePending = false
	m.runIdleWarned = false
	m.runLastOutput = time.Now()
	m.infoPkg = ""
	m.loadInfo = false
	m.detailsTitle = ""
	m.details.SetContent("")
	m.status = ""
	m.statusErr = false
	m.statusWarn = false

	// The command line(s) stay at the top of the live output so the user can
	// see exactly what is about to run, including the sudo prefix.
	for _, s := range steps {
		if len(steps) > 1 {
			m.runLines = append(m.runLines, "── "+s.mgr.Name+" ──")
		}
		m.runLines = append(m.runLines, m.styles.dim.Render("$ "+s.commandLine()))
	}
	m.renderRun()

	ch := make(chan runMsg, 256)
	m.runCh = ch

	go func() {
		defer close(ch)
		var firstErr error
		for _, s := range steps {
			var snap *manager.Snapshot
			var err error
			if s.snapshot {
				snap, err = manager.SnapshotBefore(s.mgr, label)
				if err != nil {
					ch <- runMsg{text: "rollback snapshot: " + err.Error()}
				}
			}
			started := time.Now()
			if err == nil {
				err = streamStep(s.cmd, ch)
			}
			entry := history.Entry{
				Time:     started,
				Manager:  s.mgr.Name,
				Command:  s.commandLine(),
				ExitCode: exitCode(err),
				Duration: time.Since(started),
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
			if err != nil {
				if _, ok := err.(*exec.ExitError); !ok {
					// Start/pipe failures have no command output, so show why.
					ch <- runMsg{text: err.Error()}
				}
			}
			if err == nil && snap != nil {
				if rerr := manager.RecordSnapshot(snap); rerr != nil {
					ch <- runMsg{text: "rollback: could not record state: " + rerr.Error()}
				}
			}
			if err == nil && s.pipCheck {
				if check := s.mgr.PipCheckCmd(); check != nil {
					ch <- runMsg{text: ""}
					ch <- runMsg{text: "$ " + commandLine(check)}
					if cerr := streamStep(check, ch); cerr != nil {
						ch <- runMsg{text: "warning: pip check reports dependency conflicts (see above)"}
					}
				}
			}
			if s.discard && firstErr == nil {
				if derr := manager.DiscardSnapshot(s.mgr.Dir); derr != nil {
					ch <- runMsg{text: "rollback: could not discard the snapshot: " + derr.Error()}
				}
			}
			ch <- runMsg{command: &entry}
		}
		ch <- runMsg{done: true, err: firstErr}
	}()
	return tea.Batch(m.ensureSpin(), waitRun(ch), m.armRunIdle())
}

// armRunIdle schedules the next inactivity check. Only one check is
// outstanding; output received while it is pending delays the next one.
func (m *model) armRunIdle() tea.Cmd {
	if m.runIdlePending {
		return nil
	}
	delay := runIdleTimeout - time.Since(m.runLastOutput)
	if delay < 0 {
		delay = 0
	}
	m.runIdlePending = true
	gen := m.runGen
	return tea.Tick(delay, func(time.Time) tea.Msg {
		return runIdleMsg{gen: gen}
	})
}

func streamStep(c *exec.Cmd, ch chan<- runMsg) error {
	pipe, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	c.Stderr = c.Stdout
	c.Stdin = nil
	if err := c.Start(); err != nil {
		return err
	}
	readRunStream(pipe, ch)
	return c.Wait()
}

// readRunStream splits output on '\n' and '\r'. A bare '\r' marks an
// overwrite (progress bar); a CRLF pair is treated as a normal newline.
func readRunStream(r io.Reader, ch chan<- runMsg) {
	br := bufio.NewReader(r)
	var line strings.Builder
	for {
		b, err := br.ReadByte()
		if err != nil {
			if line.Len() > 0 {
				ch <- runMsg{text: line.String()}
			}
			return
		}
		switch b {
		case '\n':
			ch <- runMsg{text: line.String()}
			line.Reset()
		case '\r':
			if next, err := br.Peek(1); err == nil && next[0] == '\n' {
				_, _ = br.Discard(1)
				ch <- runMsg{text: line.String()}
			} else {
				ch <- runMsg{text: line.String(), overwrite: true}
			}
			line.Reset()
		default:
			line.WriteByte(b)
		}
	}
}

// waitRun waits for output, then collects what else arrives during one frame.
// It is re-issued after every batch until the run-done message arrives.
func waitRun(ch <-chan runMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-ch
		if !ok {
			return runBatchMsg{{done: true}}
		}
		batch := runBatchMsg{msg}
		frame := time.After(runFrame)
		for !batch[len(batch)-1].done && len(batch) < maxRunLines {
			select {
			case msg, ok := <-ch:
				if !ok {
					return append(batch, runMsg{done: true})
				}
				batch = append(batch, msg)
			case <-frame:
				return batch
			}
		}
		return batch
	}
}

func (m *model) renderRun() {
	text := strings.ReplaceAll(strings.Join(m.runLines, "\n"), "\t", "    ")
	m.details.SetContent(wrapOutput(text, m.details.Width))
	if m.runFollow {
		m.details.GotoBottom()
	}
}

func (m *model) finishRun(err error) tea.Cmd {
	m.running = false
	m.runCh = nil
	m.runErr = err
	m.runDone = true
	m.pkgCache, m.infoCache, m.pkgCached = nil, nil, false
	if err != nil && len(m.runLines) == 0 {
		m.runLines = []string{err.Error()}
		m.renderRun()
	}
	if err != nil {
		m.status = m.runLabel + ": failed"
		for _, l := range m.runLines {
			if strings.Contains(l, "a password is required") {
				m.status += " — sudo asks for a password every time (timestamp_timeout=0 in sudoers?)"
				break
			}
		}
		for _, l := range m.runLines {
			if strings.Contains(l, "externally-managed-environment") {
				m.status += " — system Python is externally managed (PEP 668)"
				m.runLines = append(m.runLines, "", "Create a virtualenv in the project and restart lazymanager:", "  python3 -m venv .venv")
				m.renderRun()
				break
			}
		}
		m.statusErr = true
	} else {
		m.status = m.runLabel + ": done"
		m.statusErr = false
	}
	m.statusWarn = false
	m.spinning = m.loadPkgs || m.loadInfo || m.loadUpdates || m.loadDeps
	if m.quitWaiting {
		return tea.Quit // user asked to quit; the command finished cleanly first
	}
	return m.refreshRunManager()
}

// refreshRunManager invalidates the update cache of every manager that ran.
// The current manager, when it was one of them, reloads packages and updates;
// the others only have their update counts fetched again for the badges.
func (m *model) refreshRunManager() tea.Cmd {
	if len(m.runSteps) == 0 {
		return nil
	}
	cur, hasCur := m.currentManager()
	seen := make(map[string]bool, len(m.runSteps))
	currentRan := false
	var cmds []tea.Cmd
	for _, s := range m.runSteps {
		mgr := s.mgr
		key := mgr.Key()
		if seen[key] {
			continue
		}
		seen[key] = true
		delete(m.updatesCache, key)
		delete(m.updatesFailed, key)
		if hasCur && cur.Key() == key {
			currentRan = true
			continue
		}
		if len(mgr.Outdated) > 0 {
			cmds = append(cmds, background(updatesCmd(mgr, m.nextUpdSeq(key))))
		}
	}
	if currentRan {
		m.holdRunOutput = true
		cmds = append(cmds, m.startPackages(true), m.startUpdates(true))
	}
	return tea.Batch(cmds...)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	return 1
}

// addCommand records a finished command in the session log and appends it to
// the audit file. Persistence is best-effort and never interrupts the TUI.
func (m *model) addCommand(e history.Entry) {
	m.cmdLog = append(m.cmdLog, e)
	if len(m.cmdLog) > maxCommandLog {
		m.cmdLog = m.cmdLog[len(m.cmdLog)-maxCommandLog:]
	}
	_ = appendHistory(e)
}

// commandLine renders a command for display. Arguments are shell-quoted and
// control characters are removed so untrusted output cannot corrupt the UI.
func commandLine(c *exec.Cmd) string {
	if c == nil {
		return ""
	}
	parts := make([]string, len(c.Args))
	for i, arg := range c.Args {
		parts[i] = shellQuote(arg)
	}
	line := manager.Sanitize(strings.Join(parts, " "))
	return strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(line)
}

func shellQuote(arg string) string {
	if arg == "" {
		return "''"
	}
	safe := true
	for _, r := range arg {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:=@+,%^", r) {
			continue
		}
		safe = false
		break
	}
	if safe {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// sudoErrText maps a SudoAuth error to modal text. retry is true only for a
// wrong password; anything else (not in sudoers, sudo missing, ...) cannot be
// fixed by retyping, so the caller should close the modal and show the reason.
func sudoErrText(err error) (text string, retry bool) {
	s := strings.ToLower(err.Error())
	for _, k := range []string{"incorrect password", "try again", "no password was provided"} {
		if strings.Contains(s, k) {
			return "wrong password, try again", true
		}
	}
	return firstLine(strings.TrimPrefix(err.Error(), "sudo: ")), false
}

func (m *model) openSudo() tea.Cmd {
	m.sudoOpen = true
	m.sudoChecking = false
	m.sudoErr = ""
	m.sudoAttempts = 0
	m.sudoInput.SetValue("")
	m.status = ""
	m.statusErr = false
	m.statusWarn = false
	return m.sudoInput.Focus()
}

func (m *model) closeSudo() {
	if m.pendingPreview != nil { // closed without a password
		m.endPreview()
		m.confirm = confirmNone
	}
	m.sudoOpen = false
	m.sudoChecking = false
	m.sudoErr = ""
	m.sudoAttempts = 0
	m.sudoInput.SetValue("")
	m.sudoInput.Blur()
	m.clearPending()
}

// submitSudo copies the password into a command closure and clears the input
// immediately, so the model never keeps it.
func (m model) submitSudo() (tea.Model, tea.Cmd) {
	if m.sudoChecking {
		return m, nil
	}
	password := m.sudoInput.Value()
	m.sudoInput.SetValue("")
	m.sudoChecking = true
	m.sudoErr = ""
	return m, func() tea.Msg {
		return sudoAuthMsg{err: manager.SudoAuth(password)}
	}
}

func (m model) sudoView() string {
	w := 50
	if m.width > 0 && m.width < w+6 {
		w = maxInt(12, m.width-6)
	}
	label := m.pendingLabel
	if label == "" {
		label = "command"
	}

	var b strings.Builder
	b.WriteString(m.styles.warnTitle.Render(fit("sudo password", w-2)))
	b.WriteString("\n\n")
	b.WriteString(fit("required to: "+label, w-2))
	b.WriteString("\n\n")
	b.WriteString(m.sudoInput.View())
	b.WriteString("\n")

	switch {
	case m.sudoChecking:
		b.WriteString(m.styles.dim.Render("checking…"))
	case m.sudoErr != "":
		b.WriteString(m.styles.err.Render(fit(m.sudoErr, w-2)))
	default:
		b.WriteString(" ")
	}
	b.WriteString("\n")
	b.WriteString(m.styles.dim.Render(fit("enter confirm · esc cancel", w-2)))

	return m.styles.sudoBox.Render(b.String())
}
