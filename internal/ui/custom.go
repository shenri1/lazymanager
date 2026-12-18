package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/config"
	"github.com/shenri1/lazymanager/internal/history"
	"github.com/shenri1/lazymanager/internal/manager"
)

// customRun is a custom command with its variables filled in.
type customRun struct {
	label  string
	line   string // what the user sees, with the variables of a shell command
	mgr    manager.Manager
	cmd    *exec.Cmd
	silent bool // output = "none": Details is left alone
}

// customDoneMsg reports the end of a silent command.
type customDoneMsg struct {
	label string
	entry history.Entry
	err   error
}

var customContexts = map[int]string{
	focusManagers: "managers",
	focusPackages: "packages",
	focusUpdates:  "updates",
}

// customFor returns the custom command that key triggers in the focused panel.
func (m model) customFor(key string) (config.CustomCommand, bool) {
	if key == " " {
		key = "space"
	}
	mgr, ok := m.currentManager()
	if !ok {
		return config.CustomCommand{}, false
	}
	for _, cc := range m.cfg.CustomCommands {
		if cc.Key == key && cc.Context == customContexts[m.focus] && cc.For(mgr.Name) {
			return cc, true
		}
	}
	return config.CustomCommand{}, false
}

// customValues are the variables of the selection in the focused panel.
func (m model) customValues(mgr manager.Manager) map[string]string {
	dir := mgr.Dir
	if dir == "" {
		dir = m.cwd
	}
	values := map[string]string{"Manager": mgr.Name, "Dir": dir}
	switch m.focus {
	case focusPackages:
		if p, ok := m.currentPackage(); ok {
			values["Package"], values["Version"] = p.Name, p.Version
		}
	case focusUpdates:
		if u, ok := m.currentUpdate(); ok {
			values["Package"], values["NewVersion"] = u.Name, u.Version
			for _, p := range m.packages {
				if p.Name == u.Name {
					values["Version"] = p.Version
					break
				}
			}
		}
	}
	return values
}

// startCustom runs cc, or asks for confirmation first.
func (m *model) startCustom(cc config.CustomCommand) tea.Cmd {
	mgr, ok := m.currentManager()
	if !ok {
		return nil
	}
	// A command may run code from the project, so it needs the same trust.
	if !m.canRun(mgr) {
		m.blockManager(mgr)
		return nil
	}
	if m.running {
		m.status = "busy: " + m.runLabel + " still running"
		m.statusErr = true
		return nil
	}
	values := m.customValues(mgr)
	argv, env, err := cc.Expand(values)
	if err != nil {
		m.status = err.Error()
		m.statusErr = true
		return nil
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = values["Dir"]
	line := commandLine(cmd)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
		shown := make([]string, len(env))
		for i, pair := range env {
			name, value, _ := strings.Cut(pair, "=")
			shown[i] = name + "=" + shellQuote(manager.Sanitize(value))
		}
		line = strings.Join(shown, " ") + " " + line
	}
	// Never add sudo. A command that starts with it gets the password modal.
	mgr.Sudo = filepath.Base(argv[0]) == "sudo"

	label := cc.Description
	if label == "" {
		label = filepath.Base(argv[0])
	}
	// The sudo password is asked by the run that owns Details.
	silent := cc.Output == "none" && !mgr.Sudo
	run := customRun{label: label, line: line, mgr: mgr, cmd: cmd, silent: silent}
	if !cc.Confirm {
		return m.runCustom(run)
	}
	m.confirm = confirmCustom
	m.custom = &run
	m.infoPkg, m.loadInfo, m.holdRunOutput = "", false, false
	m.setDetails("Details: "+label, "$ "+line)
	return nil
}

// runCustom takes no rollback snapshot: it would replace the one of the last
// operation, and lazymanager cannot know what the command changes.
func (m *model) runCustom(run customRun) tea.Cmd {
	if run.silent {
		return silentCmd(run)
	}
	return m.startMutationMode(run.label, []step{{mgr: run.mgr, cmd: run.cmd, line: run.line}}, false)
}

func silentCmd(run customRun) tea.Cmd {
	return func() tea.Msg {
		started := time.Now()
		err := run.cmd.Run()
		return customDoneMsg{label: run.label, err: err, entry: history.Entry{
			Time:     started,
			Manager:  run.mgr.Name,
			Command:  run.line,
			ExitCode: exitCode(err),
			Duration: time.Since(started),
		}}
	}
}

func (m *model) finishSilent(msg customDoneMsg) {
	m.addCommand(msg.entry)
	m.status = msg.label + ": done"
	m.statusErr, m.statusWarn = false, false
	if msg.err != nil {
		m.status = msg.label + ": failed: " + msg.err.Error()
		m.statusErr = true
	}
}
