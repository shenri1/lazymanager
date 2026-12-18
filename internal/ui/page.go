package ui

import (
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"runtime"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

// clipboardOut is a var so tests do not write to the terminal.
var clipboardOut io.Writer = os.Stderr

// pageMsg carries the address of a package page, once found.
type pageMsg struct {
	pkg string
	url string
	err error
}

// openedMsg reports that the browser could not be started.
type openedMsg struct {
	pkg string
	url string
	err error
}

// openPage looks up the page of the package selected in the focused panel.
func (m *model) openPage() tea.Cmd {
	var pkg manager.Package
	var ok bool
	switch m.focus {
	case focusPackages:
		pkg, ok = m.currentPackage()
	case focusUpdates:
		pkg, ok = m.currentUpdate()
	default:
		m.status = "focus Packages or Updates to open a package page"
		m.statusErr = true
		return nil
	}
	mgr, hasMgr := m.currentManager()
	if !ok || !hasMgr {
		m.status = "no package selected"
		m.statusErr = true
		return nil
	}
	m.status = "looking up the page of " + pkg.Name + "…"
	return func() tea.Msg {
		address, err := mgr.PageURL(pkg.Name)
		return pageMsg{pkg: pkg.Name, url: address, err: err}
	}
}

// browserCommand returns the command that opens address, or false when there is
// no browser to open: over SSH or without a graphical session.
func browserCommand(goos, address string, getenv func(string) string) ([]string, bool) {
	if getenv("SSH_CONNECTION") != "" || getenv("SSH_TTY") != "" {
		return nil, false
	}
	switch goos {
	case "darwin":
		return []string{"open", address}, true
	case "windows":
		// Not "cmd /c start": cmd would interpret "&" in the address.
		return []string{"rundll32", "url.dll,FileProtocolHandler", address}, true
	}
	if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
		return nil, false
	}
	return []string{"xdg-open", address}, true
}

// showPage opens the address, or shows it when there is no browser.
func (m *model) showPage(msg pageMsg) tea.Cmd {
	m.statusErr, m.statusWarn = false, false
	if msg.err != nil {
		m.status = msg.err.Error()
		m.statusWarn = true
		return nil
	}
	argv, ok := browserCommand(runtime.GOOS, msg.url, os.Getenv)
	if ok {
		_, err := exec.LookPath(argv[0])
		ok = err == nil
	}
	if !ok {
		m.showAddress(msg.pkg, msg.url, "no browser here")
		return nil
	}
	m.status = "opening " + msg.url
	return func() tea.Msg {
		if err := exec.Command(argv[0], argv[1:]...).Run(); err != nil {
			return openedMsg{pkg: msg.pkg, url: msg.url, err: err}
		}
		return nil
	}
}

// showAddress puts the address in Details and asks the terminal to copy it
// (OSC 52). Terminals without support ignore the sequence.
func (m *model) showAddress(pkg, address, reason string) {
	_, _ = io.WriteString(clipboardOut, "\x1b]52;c;"+base64.StdEncoding.EncodeToString([]byte(address))+"\a")
	m.status = reason + " — address in Details, and copied if the terminal allows it"
	m.statusWarn = true
	// A running command or a pending confirmation owns Details.
	if m.running || m.confirm != confirmNone {
		m.status = reason + ": " + address
		return
	}
	m.infoPkg, m.loadInfo, m.holdRunOutput = "", false, false
	m.setDetails("Details: "+pkg, address)
}
