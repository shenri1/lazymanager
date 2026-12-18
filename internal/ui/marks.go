package ui

import (
	"fmt"
	"maps"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

const markSymbol = "● "

// Marks are kept by package name, one set for Packages and one for Updates, so
// they survive filtering and reloading. panel is focusPackages or focusUpdates.

func (m model) panelItems(panel int) (all, visible []manager.Package, cursor int) {
	if panel == focusUpdates {
		return m.allUpdates, m.updates, m.updCursor
	}
	return m.allPackages(), m.filtered, m.pCursor
}

// rangeNames are the items between the range anchor and the cursor. A hidden
// anchor leaves only the item under the cursor.
func (m model) rangeNames(panel int) []string {
	_, visible, cursor := m.panelItems(panel)
	if !m.rangeOn || m.rangePanel != panel || cursor < 0 || cursor >= len(visible) {
		return nil
	}
	anchor := cursor
	for i, p := range visible {
		if p.Name == m.rangeAnchor {
			anchor = i
			break
		}
	}
	var names []string
	for _, p := range visible[minInt(anchor, cursor) : maxInt(anchor, cursor)+1] {
		names = append(names, p.Name)
	}
	return names
}

func (m model) markSet(panel int) map[string]bool {
	marks := m.pkgMarks
	if panel == focusUpdates {
		marks = m.updMarks
	}
	set := maps.Clone(marks)
	if set == nil {
		set = make(map[string]bool)
	}
	for _, name := range m.rangeNames(panel) {
		set[name] = true
	}
	return set
}

// markedNames lists every marked item in list order, including the ones the
// filter hides.
func (m model) markedNames(panel int) []string {
	set := m.markSet(panel)
	if len(set) == 0 {
		return nil
	}
	all, _, _ := m.panelItems(panel)
	var names []string
	for _, p := range all {
		if set[p.Name] {
			names = append(names, p.Name)
			delete(set, p.Name) // a name can be listed twice
		}
	}
	return names
}

func (m *model) setMarks(panel int, marks map[string]bool) {
	if panel == focusUpdates {
		m.updMarks = marks
	} else {
		m.pkgMarks = marks
	}
}

// toggle unmarks names when all of them are marked, and marks them otherwise.
func (m *model) toggle(panel int, names []string) {
	m.rangeOn = false // before markSet, so a pending range does not count as marked
	set := m.markSet(panel)
	mark := false
	for _, name := range names {
		mark = mark || !set[name]
	}
	for _, name := range names {
		if mark {
			set[name] = true
		} else {
			delete(set, name)
		}
	}
	m.setMarks(panel, set)
}

// markKey handles the three marking actions on the focused panel.
func (m *model) markKey(a action) {
	panel := m.focus
	if panel != focusPackages && panel != focusUpdates {
		return
	}
	_, visible, cursor := m.panelItems(panel)
	if cursor < 0 || cursor >= len(visible) {
		return
	}
	switch a {
	case actMark:
		names := m.rangeNames(panel)
		if names == nil {
			names = []string{visible[cursor].Name}
		}
		m.toggle(panel, names)
	case actMarkRange:
		if m.rangeOn && m.rangePanel == panel {
			set := m.markSet(panel)
			m.rangeOn = false
			m.setMarks(panel, set)
			return
		}
		m.rangeOn, m.rangePanel, m.rangeAnchor = true, panel, visible[cursor].Name
	case actMarkAll:
		m.rangeOn = false
		names := make([]string, len(visible))
		for i, p := range visible {
			names[i] = p.Name
		}
		m.toggle(panel, names)
	}
}

func (m *model) clearMarks() {
	m.pkgMarks, m.updMarks, m.rangeOn = nil, nil, false
}

// pruneMarks drops the marked names that are no longer listed.
func pruneMarks(marks map[string]bool, list []manager.Package) map[string]bool {
	kept := make(map[string]bool, len(marks))
	for _, p := range list {
		if marks[p.Name] {
			kept[p.Name] = true
		}
	}
	return kept
}

// confirmMarked asks to remove or upgrade all the marked items with one command
// and lists them in Details.
func (m *model) confirmMarked(kind confirmKind, names []string) tea.Cmd {
	mgr, ok := m.currentManager()
	if !ok {
		return nil
	}
	if m.running {
		m.status = "busy: " + m.runLabel + " still running"
		m.statusErr = true
		return nil
	}
	verb, action := "upgrade", mgr.Upgrade
	if kind == confirmRemove {
		verb, action = "remove", mgr.Remove
	}
	if len(action) == 0 {
		m.status = verb + " is not supported"
		m.statusErr = true
		return nil
	}
	m.confirm = kind
	m.confirmNames = names
	m.confirmVersion = ""

	title := fmt.Sprintf("%s %d packages", verb, len(names))
	var b strings.Builder
	b.WriteString("$ " + commandLine(mgr.MultiCmd(action, names)) + "\n")
	for _, name := range names {
		b.WriteString("\n  " + name)
		if _, bad := m.secReports[mgr.Key()].For(name); bad && kind == confirmUpgrade {
			b.WriteString("  (security advisory: upgrade it alone to get the fixed version)")
		}
	}
	m.infoPkg, m.loadInfo, m.holdRunOutput = "", false, false
	m.setDetails("Details: "+title, b.String())
	if kind == confirmUpgrade {
		if cmd, ok := mgr.PreviewCmd(action, names); ok {
			return m.startPreview(kind, mgr, cmd, b.String())
		}
	}
	return nil
}
