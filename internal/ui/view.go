package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/shenri1/lazymanager/internal/manager"
)

type layout struct {
	leftW, rightW    int
	mgrH, pkgH, updH int
	bodyH            int
}

// minWidth and minHeight are the smallest terminal the panel layout supports;
// below it View shows a notice instead of overlapping, clipped panels.
const minWidth, minHeight = 60, 15

func (m model) tooSmall() bool { return m.width < minWidth || m.height < minHeight }

func (m model) layout() layout {
	leftW := maxInt(24, m.width*35/100)
	rightW := m.width - leftW
	bodyH := m.height - 1
	mgrH := bodyH * 25 / 100
	if mgrH < 4 {
		mgrH = 4
	}
	pkgH := bodyH * 45 / 100
	if pkgH < 3 {
		pkgH = 3
	}
	updH := bodyH - mgrH - pkgH
	if updH < 5 {
		need := 5 - updH
		take := minInt(need, pkgH-3)
		pkgH -= take
		need -= take
		if need > 0 {
			take = minInt(need, mgrH-4)
			mgrH -= take
		}
		updH = bodyH - mgrH - pkgH
		if updH < 1 {
			updH = 1
		}
	}
	return layout{leftW: leftW, rightW: rightW, mgrH: mgrH, pkgH: pkgH, updH: updH, bodyH: bodyH}
}

func (m *model) resize() {
	l := m.layout()
	m.details.Width = maxInt(1, l.rightW-2)
	m.details.Height = maxInt(1, l.bodyH-3)
	if m.running || m.runDone {
		m.renderRun()
	} else {
		m.refreshDetails()
	}
	m.input.Width = clamp(m.width-42, 6, 40)
	m.sudoInput.Width = clamp(m.width-18, 10, 42)
}

func (m model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "starting lazymanager…"
	}
	if m.tooSmall() {
		msg := fmt.Sprintf("terminal too small\nneed %d×%d, have %d×%d", minWidth, minHeight, m.width, m.height)
		lines := strings.Split(msg, "\n")
		for i := range lines {
			lines[i] = fit(lines[i], m.width)
		}
		return m.styles.paintScreen(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.styles.warn.Render(strings.Join(lines, "\n"))))
	}
	if m.showLog {
		return m.styles.paintScreen(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.logView()))
	}
	if m.showHelp {
		return m.styles.paintScreen(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.helpView()))
	}
	if m.search.open {
		return m.styles.paintScreen(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.searchView()))
	}
	if m.sudoOpen {
		return m.styles.paintScreen(lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, m.sudoView()))
	}

	l := m.layout()
	innerLeft := l.leftW - 2
	if innerLeft < 1 {
		innerLeft = 1
	}

	mgrBody := m.managerLines(innerLeft, l.mgrH-3)
	mgrTitle := m.styles.titleWith(m.styles.icons.managers, m.tabsTitle())
	mgrPanel := m.renderPanel(mgrTitle, mgrBody, l.leftW, l.mgrH, m.focus == focusManagers, m.scanning, m.spin.View(), m.styles.base)

	pkgTitle := "Packages"
	if mgr, ok := m.currentManager(); ok {
		pkgTitle += " — " + m.managerLabel(mgr)
	}
	if m.filter != "" {
		pkgTitle += " /" + m.filter
	}
	if n := len(m.markedNames(focusPackages)); n > 0 {
		pkgTitle += fmt.Sprintf(" (%d marked)", n)
	}
	if m.pkgCached {
		pkgTitle += " (cached)"
	}
	pkgTitle = m.styles.titleWith(m.styles.icons.packages, pkgTitle)
	pkgBody := m.packageLines(innerLeft, l.pkgH-3)
	pkgPanel := m.renderPanel(pkgTitle, pkgBody, l.leftW, l.pkgH, m.focus == focusPackages, m.loadPkgs, m.spin.View(), m.styles.title)

	updTitle, updStyle := m.updatesTitle()
	updTitle = m.styles.titleWith(m.styles.icons.updates, updTitle)
	updBody := m.updateLines(innerLeft, l.updH-3)
	updPanel := m.renderPanel(updTitle, updBody, l.leftW, l.updH, m.focus == focusUpdates, m.loadUpdates, m.spin.View(), updStyle)

	left := lipgloss.JoinVertical(lipgloss.Left, mgrPanel, pkgPanel, updPanel)

	detailBody := m.detailLines()
	detailsTitle := m.styles.titleWith(m.styles.icons.details, m.detailsTitle)
	detailsStyle := m.styles.title
	loading := m.loadInfo || m.preview == previewRunning
	if m.running {
		detailsTitle = m.spin.View() + " " + m.runLabel
		loading = false
	} else if m.runDone {
		if m.runErr != nil {
			detailsTitle = fmt.Sprintf("%s %s (exit %d)", m.styles.icons.error, m.runLabel, exitCode(m.runErr))
			detailsStyle = m.styles.errTitle
		} else {
			detailsTitle = m.styles.icons.check + " " + m.runLabel
			detailsStyle = m.styles.okTitle
		}
	}
	detailsPanel := m.renderPanel(detailsTitle, detailBody, l.rightW, l.bodyH, m.focus == focusDetails, loading, m.spin.View(), detailsStyle)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, detailsPanel)

	return m.styles.paintScreen(lipgloss.JoinVertical(lipgloss.Left, body, m.statusBar()))
}

func (m model) tabLabels() (system, project string, showProject bool) {
	system, project = "System", "Project"
	if m.mgrTab == tabSystem {
		system = "[System]"
	} else {
		project = "[Project]"
	}
	return system, project, m.projectTabVisible()
}

func (m model) tabsTitle() string {
	system, project, showProject := m.tabLabels()
	style := func(label string, active bool) string {
		if active {
			return m.styles.title.Render(label)
		}
		return m.styles.dim.Render(label)
	}
	title := style(system, m.mgrTab == tabSystem)
	if !showProject {
		return title
	}
	return title + m.styles.dim.Render(" │ ") + style(project, m.mgrTab == tabProject)
}

func (m model) tabAt(x, y int) (managerTab, bool) {
	if m.width <= 0 || m.height <= 0 || m.tooSmall() || y != 1 {
		return tabSystem, false
	}
	l := m.layout()
	if x < 1 || x >= l.leftW-1 {
		return tabSystem, false
	}
	pos := 1
	if icon := m.styles.icons.managers; icon != "" {
		pos += ansi.StringWidth(icon) + 1
	}
	system, project, showProject := m.tabLabels()
	if x >= pos && x < pos+ansi.StringWidth(system) {
		return tabSystem, true
	}
	pos += ansi.StringWidth(system)
	if !showProject {
		return tabSystem, false
	}
	pos += ansi.StringWidth(" │ ")
	if x >= pos && x < pos+ansi.StringWidth(project) {
		return tabProject, true
	}
	return tabSystem, false
}

func (m model) managerLines(w, visible int) []string {
	if len(m.managers) == 0 {
		if m.scanning {
			return []string{m.styles.dim.Render(fit("scanning project…", w))}
		}
		return []string{m.styles.dim.Render(fit(m.emptyManagersText(), w))}
	}
	if visible < 1 {
		return nil
	}
	start := scrollStart(m.mCursor, len(m.managers), visible)
	end := minInt(start+visible, len(m.managers))
	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, m.managerLine(m.managers[i], i == m.mCursor, w))
	}
	if m.mgrTab == tabProject && m.scanDone {
		for _, notice := range m.projectNotices {
			if len(lines) >= visible {
				break
			}
			lines = append(lines, m.styles.dim.Render(fit("! "+notice, w)))
		}
	}
	return lines
}

// managerLine renders one manager with its directory, cached security and
// pending-update badges, e.g. "npm  web/  2!  14↑". The security badge is red.
func (m model) managerLine(mgr manager.Manager, selected bool, w int) string {
	focused := m.focus == focusManagers
	key := mgr.Key()
	text := mgr.Name
	if m.mgrTab == tabProject {
		dir := m.managerDirLabel(mgr)
		if dir != "" {
			text += "  " + dir
		}
		if note := m.managerNote(mgr); note != "" {
			text += "  " + note
		}
	} else if mgr.Kind == "project" {
		text += " (project)"
	}
	if mgr.Missing {
		text += "  not installed"
		if selected {
			row := m.styles.icons.pointer + " " + text
			return m.styles.selection(focused).Render(padRight(fit(row, w), w))
		}
		return "  " + m.styles.dim.Render(fit(text, maxInt(0, w-2)))
	}
	pkgs, known := m.updatesCache[key]
	n := len(pkgs)
	malicious, vulnerable := m.secReports[key].Counts()

	var plain, styled []string
	if count := malicious + vulnerable; count > 0 {
		badge := fmt.Sprintf("%d!", count)
		plain = append(plain, badge)
		style := m.styles.err
		if malicious > 0 {
			style = m.styles.malicious
		}
		styled = append(styled, style.Render(badge))
	}
	switch {
	case m.updatesFailed[key] != "":
		plain = append(plain, m.styles.icons.failure)
		styled = append(styled, m.styles.err.Render(m.styles.icons.failure))
	case known && n > 0:
		badge := fmt.Sprintf("%d%s", n, m.styles.icons.updateBadge)
		plain = append(plain, badge)
		style := m.styles.allGood
		if n >= m.cfg.Managers.ManyUpdatesThreshold {
			style = m.styles.warn
		}
		styled = append(styled, style.Render(badge))
	}
	if len(plain) == 0 {
		return m.listItem(text, selected, focused, w)
	}
	combined := text + "  " + strings.Join(plain, "  ")
	avail := maxInt(0, w-2)
	if ansi.StringWidth(combined) > avail {
		return m.listItem(fit(combined, avail), selected, focused, w)
	}

	if selected {
		row := m.styles.icons.pointer + " " + combined
		return m.styles.selection(focused).Render(padRight(fit(row, w), w))
	}
	return "  " + text + "  " + strings.Join(styled, "  ")
}

func (m model) packageMarker(managerKey, name string) string {
	advisory, ok := m.secReports[managerKey].Worst(name)
	if !ok || m.hasUpdate(managerKey, name) {
		return ""
	}
	switch advisory.Rank() {
	case 0:
		return m.styles.malicious.Render("!! no fix") + " "
	case 1:
		return m.styles.err.Render("! no fix") + " "
	default:
		return m.styles.warn.Render("! no fix") + " "
	}
}

func (m model) updateMarker(managerKey string, pkg manager.Package) string {
	if advisory, ok := m.secReports[managerKey].Worst(pkg.Name); ok {
		switch advisory.Rank() {
		case 0:
			return m.styles.malicious.Render("!!") + " "
		case 1:
			return m.styles.err.Render("!") + " "
		default:
			return m.styles.warn.Render("!") + " "
		}
	}
	if m.secRecent[managerKey][pkg.Name] == pkg.Version {
		return m.styles.dim.Render("⏳") + " "
	}
	return ""
}

func (m model) packageLines(w, visible int) []string {
	if len(m.filtered) == 0 {
		msg := "no packages"
		if len(m.packages) > 0 {
			msg = "no matching packages"
		}
		return []string{m.styles.dim.Render(fit(msg, w))}
	}
	if visible < 1 {
		return nil
	}
	start := scrollStart(m.pCursor, len(m.filtered), visible)
	end := minInt(start+visible, len(m.filtered))
	var lines []string
	focused := m.focus == focusPackages
	mgrKey := ""
	if mgr, ok := m.currentManager(); ok {
		mgrKey = mgr.Key()
	}
	marked := m.markSet(focusPackages)
	for i := start; i < end; i++ {
		pkg := m.filtered[i]
		text := m.packageMarker(mgrKey, pkg.Name) + pkg.Name
		if marked[pkg.Name] {
			text = markSymbol + text
		}
		if pkg.Version != "" {
			text += "  " + pkg.Version
		}
		lines = append(lines, m.listItem(text, i == m.pCursor, focused, w))
	}
	return lines
}

func (m model) updatesTitle() (string, lipgloss.Style) {
	mgr, ok := m.currentManager()
	if !ok || len(mgr.Outdated) == 0 {
		return "Updates", m.styles.title
	}
	ctx := m.managerLabel(mgr)
	if m.loadUpdates || m.updatesErr != "" {
		return "Updates — " + ctx, m.styles.title
	}
	n := len(m.allUpdates)
	count := fmt.Sprint(n)
	if marked := len(m.markedNames(focusUpdates)); marked > 0 {
		count += fmt.Sprintf(", %d marked", marked)
	}
	title := fmt.Sprintf("Updates (%s) — %s", count, ctx)
	if m.updFilter != "" {
		title += " /" + m.updFilter
	}
	if n >= m.cfg.Managers.ManyUpdatesThreshold {
		title += " " + m.styles.icons.warning
		return title, m.styles.warnTitle
	}
	return title, m.styles.title
}

func (m model) updateLines(w, visible int) []string {
	mgr, ok := m.currentManager()
	if !ok {
		return []string{m.styles.dim.Render(fit("no manager selected", w))}
	}
	if len(mgr.Outdated) == 0 {
		return []string{m.styles.dim.Render(fit("updates not supported for "+mgr.Name, w))}
	}
	if m.updatesErr != "" {
		return []string{m.styles.err.Render(fit(m.updatesErr, w))}
	}
	if m.loadUpdates && len(m.updates) == 0 {
		return []string{m.styles.dim.Render(fit("loading updates…", w))}
	}
	if len(m.updates) == 0 && len(m.allUpdates) > 0 {
		return []string{m.styles.dim.Render(fit("no matching updates", w))}
	}
	if len(m.updates) == 0 {
		return m.allGoodLines(w, visible)
	}
	if visible < 1 {
		return nil
	}
	start := scrollStart(m.updCursor, len(m.updates), visible)
	end := minInt(start+visible, len(m.updates))
	focused := m.focus == focusUpdates
	var lines []string
	marked := m.markSet(focusUpdates)
	for i := start; i < end; i++ {
		pkg := m.updates[i]
		text := m.updateMarker(mgr.Key(), pkg) + pkg.Name
		if marked[pkg.Name] {
			text = markSymbol + text
		}
		if pkg.Version != "" {
			text += "  " + pkg.Version
		}
		lines = append(lines, m.listItem(text, i == m.updCursor, focused, w))
	}
	return lines
}

func (m model) allGoodLines(w, visible int) []string {
	art := []string{fit(m.styles.icons.check, w), fit("up to date", w)}
	top := 0
	if visible >= len(art)+2 {
		top = (visible - len(art)) / 2
	}
	center := m.styles.allGood.Width(w).Align(lipgloss.Center)
	lines := make([]string, 0, top+len(art))
	for i := 0; i < top; i++ {
		lines = append(lines, "")
	}
	for _, line := range art {
		lines = append(lines, center.Render(line))
	}
	if len(lines) > visible && visible >= 0 {
		lines = lines[:visible]
	}
	return lines
}

func (m model) detailLines() []string {
	// Content is wrapped to the viewport width before SetContent, so the
	// viewport already returns complete lines without truncation.
	return strings.Split(m.details.View(), "\n")
}

// securityDetails renders the OSV information shown above a package's regular
// details. OSV text is already sanitized when the advisory is built.
func (m model) securityDetails(name string) string {
	mgr, ok := m.currentManager()
	if !ok {
		return ""
	}
	finding, ok := m.secReports[mgr.Key()].For(name)
	if !ok {
		return ""
	}

	var b strings.Builder
	b.WriteString("Security")
	if len(finding.Advisories) > 1 {
		fmt.Fprintf(&b, " (%d advisories)", len(finding.Advisories))
	}
	b.WriteString("\n")
	if finding.Version != "" {
		b.WriteString("Installed: " + finding.Version)
		if finding.Via != "" {
			b.WriteString(" (via " + finding.Via + ")")
		}
		b.WriteString("\n")
	}

	malicious := false
	for _, a := range finding.Advisories {
		b.WriteString("\n")
		b.WriteString("ID: " + a.ID + "\n")
		if a.Summary != "" {
			b.WriteString("Summary: " + a.Summary + "\n")
		}
		severity := a.Severity
		if a.Malicious {
			severity = "malicious"
			malicious = true
		}
		if severity != "" {
			b.WriteString("Severity: " + severity + "\n")
		}
		if a.Affected != "" {
			b.WriteString("Affected: " + a.Affected + "\n")
		}
		if a.Fixed != "" {
			b.WriteString("Fixed: " + a.Fixed + "\n")
		}
		b.WriteString("Link: " + a.URL() + "\n")
	}

	fixed := finding.SafeVersion()

	b.WriteString("\nSuggested action: ")
	if fixed != "" {
		if cmd, ok := mgr.InstallVersionCmd(finding.Package, fixed); ok {
			b.WriteString(commandLine(cmd))
		} else {
			b.WriteString("install " + finding.Package + " " + fixed)
		}
	} else if len(mgr.Remove) > 0 {
		b.WriteString(commandLine(mgr.Cmd(true, mgr.Remove, finding.Package)))
	} else {
		b.WriteString("remove or replace " + finding.Package)
	}
	b.WriteString("\n")
	if malicious {
		b.WriteString("\nWarning: the code may have run during install. Rotate tokens and credentials used on this machine.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) statusBar() string {
	if m.prompt != promptNone {
		var prefix string
		switch m.prompt {
		case promptFilter:
			prefix = "filter packages: "
		case promptFilterUpdates:
			prefix = "filter updates: "
		case promptSearch:
			if mgr, ok := m.currentManager(); ok {
				prefix = "search " + mgr.Name + ": "
			} else {
				prefix = "search: "
			}
		case promptInstall:
			if mgr, ok := m.currentManager(); ok {
				prefix = "install with " + mgr.Name + ": "
			} else {
				prefix = "install: "
			}
		}
		return fit(prefix+m.input.View()+"  (enter/esc)", m.width)
	}
	if m.confirm != confirmNone {
		var text string
		switch m.confirm {
		case confirmRemove:
			text = "Remove " + m.confirmTarget() + "?"
		case confirmUpgrade:
			text = "Upgrade " + m.confirmTarget()
			if m.confirmVersion != "" {
				text += " to " + m.confirmVersion
			}
			text += "?"
		case confirmUpgradeAll:
			text = "Upgrade all packages?"
		case confirmUpgradeEverything:
			text = "Upgrade everything? " + upgradeSummary(m.confirmTargets, m.updatesCache, m.confirmSkipped)
		case confirmInstall:
			text = "Install " + m.confirmAt + "?"
		case confirmTrust:
			text = "Trust project " + m.confirmAt + "? Project commands may run code from there"
		case confirmCleanup:
			text = "Run cleanup? See the preview in Details"
		case confirmUndo:
			text = m.undoStatus()
		case confirmCustom:
			text = "Run " + m.custom.label + "?"
		}
		if m.preview == previewFailed {
			text = "Simulation failed. " + text
		}
		if cmd := m.confirmCommand(); cmd != "" {
			text += " $ " + cmd
		}
		if m.preview == previewRunning {
			return fitSuffix("Simulating the upgrade…", " (n to cancel)", m.width)
		}
		return fitSuffix(text, " (y/n)", m.width)
	}
	if m.startWarning != "" {
		return m.styles.warn.Render(fit(m.styles.icons.warning+" "+m.startWarning, m.width))
	}
	if m.status != "" {
		if m.statusErr {
			return m.styles.err.Render(fit(m.styles.icons.error+" "+m.status, m.width))
		}
		if m.statusWarn {
			return m.styles.warn.Render(fit(m.styles.icons.warning+" "+m.status, m.width))
		}
		if m.status == everythingUpToDate {
			return m.styles.allGood.Render(fit(m.styles.icons.check+" "+m.status, m.width))
		}
		return m.styles.status.Render(fit(m.status, m.width))
	}
	k := m.keys
	var hints string
	switch m.focus {
	case focusManagers:
		hints = fmt.Sprintf("%s move · %s tab · %s search · %s global search · %s install · %s upgrade everything · %s undo · %s refresh · %s focus · %s help · %s quit",
			k.hint(actUp, actDown), k.hint(actPrevTab, actNextTab), k.label(actSearch), k.label(actSearchGlobal), k.label(actInstall),
			k.label(actUpgradeEverything), k.label(actUndo), k.label(actRefresh), k.label(actNextPanel), k.label(actHelp), k.label(actQuit))
	case focusPackages:
		if mgr, ok := m.currentManager(); ok && len(mgr.Build) > 0 {
			hints = fmt.Sprintf("%s move · %s filter · %s info · %s install deps · %s build+install · %s refresh",
				k.hint(actUp, actDown), k.label(actFilter), k.label(actInfo),
				k.label(actInstall), k.label(actUpgrade), k.label(actRefresh))
			break
		}
		hints = fmt.Sprintf("%s move · %s mark · %s filter · %s info · %s web · %s install · %s remove · %s upgrade · %s upgrade-all · %s undo",
			k.hint(actUp, actDown), k.label(actMark), k.label(actFilter), k.label(actInfo), k.label(actOpen), k.label(actInstall),
			k.label(actRemove), k.label(actUpgrade), k.label(actUpgradeAll), k.label(actUndo))
	case focusUpdates:
		hints = fmt.Sprintf("%s move · %s mark · %s filter · %s info · %s web · %s upgrade · %s upgrade-all · %s upgrade everything · %s refresh · %s focus",
			k.hint(actUp, actDown), k.label(actMark), k.label(actFilter), k.label(actInfo), k.label(actOpen), k.label(actUpgrade), k.label(actUpgradeAll),
			k.label(actUpgradeEverything), k.label(actRefresh), k.label(actNextPanel))
	case focusDetails:
		hints = fmt.Sprintf("%s scroll · %s page · %s/%s top/bottom · %s focus · %s help · %s quit",
			k.hint(actUp, actDown), k.hint(actPageUp, actPageDown), k.label(actTop), k.label(actBottom),
			k.label(actNextPanel), k.label(actHelp), k.label(actQuit))
	}
	return m.styles.status.Render(fit(hints, m.width))
}

func (m model) confirmTarget() string {
	if n := len(m.confirmNames); n > 0 {
		return fmt.Sprintf("%d packages", n)
	}
	return m.confirmAt
}

func (m model) confirmCommand() string {
	if mgr, ok := m.currentManager(); ok && len(m.confirmNames) > 0 {
		if m.confirm == confirmRemove {
			return commandLine(mgr.MultiCmd(mgr.Remove, m.confirmNames))
		}
		return commandLine(mgr.UpgradeCmd(m.confirmNames, m.updatesCache[mgr.Key()]))
	}
	switch m.confirm {
	case confirmCustom:
		return m.custom.line
	case confirmRemove:
		if mgr, ok := m.currentManager(); ok {
			return commandLine(mgr.Cmd(true, mgr.Remove, m.confirmAt))
		}
	case confirmUpgrade:
		if mgr, ok := m.currentManager(); ok {
			if m.confirmVersion != "" {
				if cmd, ok := mgr.InstallVersionCmd(m.confirmAt, m.confirmVersion); ok {
					return commandLine(cmd)
				}
			}
			return commandLine(mgr.UpgradeCmd([]string{m.confirmAt}, m.updatesCache[mgr.Key()]))
		}
	case confirmUpgradeAll:
		if mgr, ok := m.currentManager(); ok {
			if argv := mgr.UpgradeAllArgv(m.updatesCache[mgr.Key()]); len(argv) > 0 {
				return commandLine(mgr.Cmd(true, argv))
			}
		}
	case confirmInstallDeps:
		if mgr, ok := m.currentManager(); ok {
			return commandLine(mgr.Cmd(true, mgr.Install, m.confirmDeps...))
		}
	case confirmBuild:
		if mgr, ok := m.currentManager(); ok {
			return commandLine(mgr.BuildCmd())
		}
	case confirmUpgradeEverything:
		var first string
		n := 0
		for _, mgr := range m.confirmTargets {
			if cmd := commandLine(mgr.Cmd(true, mgr.UpgradeAll)); cmd != "" {
				if first == "" {
					first = cmd
				}
				n++
			}
		}
		if n > 1 {
			return fmt.Sprintf("%s (+%d more)", first, n-1)
		}
		return first
	case confirmInstall:
		var first string
		n := 0
		for _, s := range m.confirmInstall {
			if cmd := commandLine(s.cmd); cmd != "" {
				if first == "" {
					first = cmd
				}
				n++
			}
		}
		if n > 1 {
			return fmt.Sprintf("%s (+%d more)", first, n-1)
		}
		return first
	case confirmUndo:
		var first string
		n := 0
		for _, s := range m.confirmUndo {
			if cmd := commandLine(s.cmd); cmd != "" {
				if first == "" {
					first = cmd
				}
				n++
			}
		}
		if n > 1 {
			return fmt.Sprintf("%s (+%d more)", first, n-1)
		}
		return first
	}
	return ""
}

// helpWindow returns how many body lines (everything under the title) fit and
// the clamped scroll offset into them.
func (m model) helpWindow() (visible, offset int) {
	body := strings.Count(helpText(m.keys), "\n") // lines after the title
	visible = minInt(body, m.height-3)            // border top/bottom + title
	offset = clamp(m.helpScroll, 0, maxInt(0, body-visible))
	return visible, offset
}

// helpView fits the key list to the terminal; when it is taller than the
// screen the title stays and the body becomes a window that j/k scroll.
func (m model) helpView() string {
	lines := strings.Split(helpText(m.keys), "\n")
	title, body := lines[0], lines[1:]
	visible, offset := m.helpWindow()
	if visible < len(body) {
		hint := m.keys.hint(actUp, actDown)
		if hint == "" {
			hint = "j/k"
		}
		title += " (" + hint + " scroll)"
	}
	lines = append([]string{title}, body[offset:offset+visible]...)
	w := minInt(76, m.width-4) // border + 1 col padding each side
	for i := range lines {
		lines[i] = fit(lines[i], w)
	}
	return m.styles.panelDim.Padding(0, 1).Render(strings.Join(lines, "\n"))
}

func (m model) logBodyLen() int {
	if len(m.cmdLog) == 0 {
		return 3 // header + blank + "no commands"
	}
	return 1 + len(m.cmdLog)
}

func (m model) logVisible() int {
	return minInt(m.logBodyLen(), maxInt(1, m.height-3))
}

func (m model) logMaxScroll() int {
	return maxInt(0, m.logBodyLen()-m.logVisible())
}

func (m model) logPageSize() int {
	return maxInt(1, m.logVisible()-1)
}

func (m model) logView() string {
	w := minInt(110, m.width-4)
	if w < 10 {
		w = maxInt(1, m.width-4)
	}
	body := []string{fmt.Sprintf("%-8s  %-4s  %-9s  %s", "TIME", "EXIT", "DURATION", "COMMAND")}
	if len(m.cmdLog) == 0 {
		body = append(body, "", "no commands in this session yet")
	} else {
		for _, e := range m.cmdLog {
			body = append(body, fmt.Sprintf("%-8s  %-4d  %-9s  %s",
				e.Time.Format("15:04:05"), e.ExitCode,
				e.Duration.Round(time.Millisecond).String(), e.Command))
		}
	}
	visible := minInt(len(body), maxInt(1, m.height-3))
	offset := clamp(m.logScroll, 0, maxInt(0, len(body)-visible))

	title := fmt.Sprintf("Command Log (%d)", len(m.cmdLog))
	closeKey := m.keys.label(actCommandLog)
	if visible < len(body) {
		scroll := m.keys.hint(actUp, actDown)
		if scroll == "" {
			scroll = "j/k"
		}
		title += " (" + scroll + " scroll"
		if closeKey != "" {
			title += " · " + closeKey + " close"
		}
		title += ")"
	} else if closeKey != "" {
		title += " (" + closeKey + " close)"
	}

	lines := append([]string{title}, body[offset:offset+visible]...)
	for i := range lines {
		lines[i] = fit(lines[i], w)
	}
	return m.styles.panelDim.Padding(0, 1).Render(strings.Join(lines, "\n"))
}

func (m model) renderPanel(title string, body []string, w, h int, focused, loading bool, spin string, tstyle lipgloss.Style) string {
	innerW := w - 2
	innerH := h - 2
	if innerW < 1 {
		innerW = 1
	}
	if innerH < 1 {
		innerH = 1
	}
	if loading && spin != "" {
		title = spin + " " + title
	}
	lines := make([]string, 0, innerH)
	lines = append(lines, tstyle.Render(fit(title, innerW)))
	for i := 0; i < innerH-1 && i < len(body); i++ {
		lines = append(lines, body[i])
	}
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	return m.styles.panel(focused).Width(innerW).Height(innerH).Render(strings.Join(lines, "\n"))
}

func (m model) listItem(text string, selected, focused bool, w int) string {
	if selected {
		row := m.styles.icons.pointer + " " + text
		return m.styles.selection(focused).Render(padRight(fit(row, w), w))
	}
	return "  " + fit(text, maxInt(0, w-2))
}

func scrollStart(cursor, total, visible int) int {
	if visible < 1 || total <= visible {
		return 0
	}
	start := 0
	if cursor >= visible {
		start = cursor - visible + 1
	}
	if start > total-visible {
		start = total - visible
	}
	if start < 0 {
		start = 0
	}
	return start
}

// fit shortens s to at most w terminal columns (wide CJK/emoji count as 2,
// ANSI styling is preserved), adding an ellipsis when it does not fit.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

func padRight(s string, w int) string {
	n := ansi.StringWidth(s)
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// fitSuffix truncates s but always keeps suffix visible, so prompts such as
// "(y/n)" are never cut off.
func fitSuffix(s, suffix string, w int) string {
	if ansi.StringWidth(s)+ansi.StringWidth(suffix) <= w {
		return s + suffix
	}
	return ansi.Truncate(s, maxInt(0, w-ansi.StringWidth(suffix)), "…") + suffix
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
