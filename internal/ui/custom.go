package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/config"
	"github.com/shenri1/lazymanager/internal/manager"
)

// customRun is a custom command with its variables filled in.
type customRun struct {
	label string
	line  string // what the user sees, with the variables of a shell command
	mgr   manager.Manager
	cmd   *exec.Cmd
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
	run := customRun{label: label, line: line, mgr: mgr, cmd: cmd}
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
	return m.startMutationMode(run.label, []step{{mgr: run.mgr, cmd: run.cmd, line: run.line}}, false)
}
