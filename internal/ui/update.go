package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
	"github.com/shenri1/lazymanager/internal/security"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resize()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		if m.scanning || m.preview == previewRunning || m.loadPkgs || m.loadInfo || m.loadUpdates || m.loadClean || m.running || m.search.loading {
			return m, cmd
		}
		m.spinning = false
		return m, nil

	case pageMsg:
		return m, m.showPage(msg)

	case openedMsg:
		m.showAddress(msg.pkg, msg.url, "could not open the browser: "+msg.err.Error())
		return m, nil

	case customDoneMsg:
		m.finishSilent(msg)
		return m, nil

	case previewMsg:
		m.showPreview(msg)
		return m, nil

	case cleanupMsg:
		return m.showCleanup(msg), nil

	case projectScanMsg:
		m.scanning = false
		m.scanDone = true
		m.projectNotices = msg.notices
		if msg.err != nil {
			m.status = "project scan: " + firstLine(msg.err.Error())
			m.statusErr = false
			m.statusWarn = true
		} else if msg.truncated && m.status == "" {
			m.status = "project scan stopped at the scan limit"
			m.statusErr = false
			m.statusWarn = true
		}
		msg.managers = slices.DeleteFunc(msg.managers, func(mgr manager.Manager) bool {
			return m.cfg.IsManagerDisabled(mgr.Name)
		})
		if len(msg.managers) > 0 {
			m.projectManagers = mergeProjectManagers(m.projectManagers, msg.managers)
		}
		if m.startAuto && !m.tabChosen && len(m.projectManagers) > 0 && m.mgrTab != tabProject {
			if m.autoProject {
				return m, m.setTab(tabProject)
			}
			if m.status == "" {
				m.status = "projects found in subfolders — " + m.keys.keysLabel(actNextTab) + " to view"
			}
		}
		if m.mgrTab != tabProject {
			return m, nil
		}
		var selected string
		if mgr, ok := m.currentManager(); ok {
			selected = mgr.Key()
		}
		m.managers = m.projectManagers
		idx, found := 0, false
		for i, mgr := range m.managers {
			if mgr.Key() == selected {
				idx, found = i, true
				break
			}
		}
		m.mCursor = clamp(idx, 0, maxInt(0, len(m.managers)-1))
		if !found && len(m.managers) > 0 {
			return m, m.managerChanged()
		}
		return m, nil

	case packagesMsg:
		mgr, ok := m.currentManager()
		current := ok && msg.key == mgr.Key()
		if msg.err == nil && (!current || msg.seq == m.pkgSeq) {
			m.setInstalled(msg.key, msg.pkgs)
			if !m.running {
				if m.pkgCache == nil {
					m.pkgCache = make(map[string][]manager.Package)
				}
				m.pkgCache[msg.key] = msg.pkgs
			}
		}
		if !current || msg.seq != m.pkgSeq {
			return m, nil // another manager, or superseded by a newer request
		}
		m.loadPkgs = false
		hold := m.holdRunOutput
		m.holdRunOutput = false
		wasCached := m.pkgCached
		m.pkgCached = false
		if msg.err != nil && wasCached {
			m.status = msg.manager + ": reload failed, showing cached list: " + firstLine(msg.err.Error())
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		if msg.err != nil {
			m.packages = nil
			m.filtered = nil
			m.pCursor = 0
			m.status = msg.manager + ": " + msg.err.Error()
			m.statusErr = true
			m.statusWarn = false
			if !m.running && !hold {
				m.setDetails("Details: "+msg.manager, msg.err.Error())
			}
			return m, nil
		}
		selected := ""
		if p, ok := m.currentPackage(); ok && wasCached {
			selected = p.Name
		}
		m.packages = msg.pkgs
		m.pkgMarks = pruneMarks(m.pkgMarks, m.allPackages())
		m.applyFilter()
		for i, p := range m.filtered {
			if p.Name == selected {
				m.pCursor = i
				break
			}
		}
		if m.status == "refreshing packages…" || m.status == "refreshing…" {
			m.status = ""
		}
		if len(m.filtered) > 0 {
			// Details already follows the cached selection; leave it alone.
			if p, _ := m.currentPackage(); hold || (wasCached && p.Name == selected) {
				return m, nil
			}
			return m, m.packageChanged()
		}
		if !m.running && !hold {
			m.setDetails("Details", "no packages")
		}
		return m, nil

	case updatesMsg:
		key := msg.key
		if key == "" {
			key = msg.manager
		}
		if msg.seq != m.updSeq[key] {
			return m, nil // superseded by a newer request for this manager
		}
		if m.updatesCache == nil {
			m.updatesCache = make(map[string][]manager.Package)
		}
		if m.updateWarned == nil {
			m.updateWarned = make(map[string]bool)
		}
		if m.updatesFailed == nil {
			m.updatesFailed = make(map[string]string)
		}
		if msg.err == nil {
			msg.pkgs = m.sortUpdates(key, msg.pkgs)
			m.updatesCache[key] = msg.pkgs
			delete(m.updatesFailed, key)
		} else {
			m.updatesFailed[key] = firstLine(msg.err.Error())
		}
		mgr, ok := m.currentManager()
		if !ok || key != mgr.Key() {
			return m, nil
		}
		m.loadUpdates = false
		sel, idx := m.updSel, m.updIdx
		m.updSel = ""
		if msg.err != nil {
			m.setUpdates(nil)
			m.updCursor = 0
			m.updatesErr = msg.err.Error()
			m.status = msg.manager + " updates: " + strings.Join(strings.Fields(msg.err.Error()), " ")
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		m.setUpdates(msg.pkgs)
		m.updMarks = pruneMarks(m.updMarks, m.allUpdates)
		m.updCursor = 0
		if sel != "" && len(m.updates) > 0 { // refresh: keep the selection by name, else by position
			m.updCursor = clamp(idx, 0, len(m.updates)-1)
			for i, p := range m.updates {
				if p.Name == sel {
					m.updCursor = i
					break
				}
			}
		}
		m.updatesErr = ""
		malicious, vulnerable := m.secReports[key].Counts()
		if len(msg.pkgs) >= m.cfg.Managers.ManyUpdatesThreshold && malicious+vulnerable == 0 && !m.updateWarned[key] {
			m.updateWarned[key] = true
			m.status = fmt.Sprintf("%s: %d updates pending — press %s to upgrade all", msg.manager, len(msg.pkgs), m.keys.label(actUpgradeAll))
			m.statusErr = false
			m.statusWarn = true
		}
		return m, m.securityScan(mgr, m.allUpdates)

	case securityMsg:
		if msg.seq != m.secSeq[msg.key] {
			return m, nil // superseded by a newer check
		}
		if m.secReports == nil {
			m.secReports = make(map[string]security.Report)
		}
		if m.secRecent == nil {
			m.secRecent = make(map[string]map[string]string)
		}
		if msg.err == nil || len(msg.report.Findings) > 0 {
			m.secReports[msg.key] = msg.report
		}
		if msg.recent != nil {
			m.secRecent[msg.key] = msg.recent
		}
		if cached, ok := m.updatesCache[msg.key]; ok {
			m.updatesCache[msg.key] = m.sortUpdates(msg.key, cached)
		}
		mgr, ok := m.currentManager()
		if !ok || mgr.Key() != msg.key {
			return m, nil
		}
		selectedUpdate := ""
		if u, ok := m.currentUpdate(); ok {
			selectedUpdate = u.Name
		}
		m.setUpdates(m.sortUpdates(msg.key, m.allUpdates))
		if selectedUpdate != "" {
			for i, u := range m.updates {
				if u.Name == selectedUpdate {
					m.updCursor = i
					break
				}
			}
		}
		selected := ""
		if p, ok := m.currentPackage(); ok {
			selected = p.Name
		}
		m.applyFilter()
		if selected != "" {
			for i, p := range m.filtered {
				if p.Name == selected {
					m.pCursor = i
					break
				}
			}
		}
		malicious, vulnerable := m.secReports[msg.key].Counts()
		if !m.running && !m.statusErr {
			switch {
			case malicious > 0 || vulnerable > 0:
				m.status = securitySummary(msg.manager, malicious, vulnerable)
				m.statusErr = false
				m.statusWarn = true
			case msg.err != nil:
				m.status = "security check unavailable"
				m.statusErr = false
				m.statusWarn = true
			case m.status == "security check unavailable":
				m.status = ""
			}
		}
		return m, nil

	case missingDepsMsg:
		mgr, ok := m.currentManager()
		if !ok || msg.key != mgr.Key() {
			m.loadDeps = false
			return m, nil // the selected manager changed
		}
		if msg.seq != m.depsSeq {
			return m, nil // superseded by a newer request
		}
		m.loadDeps = false
		if msg.err != nil {
			m.status = msg.err.Error()
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		if len(msg.deps) == 0 {
			m.status = "all dependencies installed"
			m.statusErr = false
			m.statusWarn = false
			return m, nil
		}
		if len(mgr.Install) == 0 {
			m.status = mgr.Name + " does not support install"
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		m.confirm = confirmInstallDeps
		m.confirmDeps = msg.deps
		return m, nil

	case infoDueMsg:
		if msg.seq != m.infoSeq || msg.pkg != m.infoPkg || m.running {
			return m, nil
		}
		return m, infoCmd(msg.mgr, msg.pkg)

	case infoMsg:
		if msg.err == nil && !m.running {
			if m.infoCache == nil {
				m.infoCache = make(map[string]string)
			}
			m.infoCache[infoKey(msg.key, msg.pkg)] = msg.text
		}
		mgr, ok := m.currentManager()
		if !ok || mgr.Key() != msg.key || msg.pkg != m.infoPkg || m.running {
			return m, nil // stale response (spinner keeps going), or the run owns Details
		}
		m.loadInfo = false
		text := msg.text
		if msg.err != nil {
			m.status = "info " + msg.pkg + ": " + msg.err.Error()
			m.statusErr = true
			m.statusWarn = false
			text = msg.err.Error() + "\n\n" + text
		}
		m.showInfo(msg.pkg, text)
		return m, nil

	case searchMsg:
		if msg.query != m.searchQuery || m.running {
			return m, nil
		}
		m.loadInfo = false
		text := msg.text
		if msg.err != nil {
			m.status = "search " + msg.query + ": " + msg.err.Error()
			m.statusErr = true
			m.statusWarn = false
			text = msg.err.Error() + "\n\n" + text
		} else if strings.TrimSpace(text) == "" {
			text = "no results"
		}
		m.setDetails("Details: search "+msg.query, text)
		return m, nil

	case installedMsg:
		if msg.err == nil {
			m.setInstalled(msg.key, msg.pkgs)
		}
		return m, nil

	case searchDebounceMsg:
		if !m.search.open || msg.gen != m.search.gen {
			return m, nil
		}
		return m, m.launchSearch()

	case registrySearchMsg:
		if !m.search.open || msg.registry != m.search.registry || msg.seq != m.search.seq {
			return m, nil // stale response or another registry
		}
		m.search.cancelSearch()
		m.search.loading = false
		if msg.fallback {
			m.closeSearch()
			text := msg.text
			if msg.err != nil {
				m.status = "search " + msg.query + ": " + msg.err.Error()
				m.statusErr = true
				m.statusWarn = false
				text = msg.err.Error() + "\n\n" + text
			} else {
				reason := "registry unavailable"
				if msg.apiErr != nil {
					reason += " (" + firstLine(msg.apiErr.Error()) + ")"
				}
				m.status = reason + " — using CLI search"
				m.statusErr = false
				m.statusWarn = true
			}
			m.setDetails("Details: search "+msg.query, text)
			return m, nil
		}
		if msg.err != nil {
			m.search.results = nil
			m.search.cursor = 0
			m.search.err = msg.err.Error()
			m.status = "search " + msg.registry + ": " + msg.err.Error()
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		m.search.results = msg.results
		m.search.cursor = 0
		m.search.err = ""
		if m.search.cache == nil {
			m.search.cache = make(map[string][]manager.SearchResult)
		}
		m.search.cache[searchCacheKey(msg.registry, msg.query)] = msg.results
		return m, nil

	case sudoCachedMsg:
		if !m.checkingSudo {
			return m, nil
		}
		m.checkingSudo = false
		if !msg.ok {
			return m, m.openSudo()
		}
		if cmd := m.pendingPreview; cmd != nil {
			m.clearPending()
			return m, tea.Batch(m.ensureSpin(), previewCmd(cmd, m.previewSeq))
		}
		label, steps := m.pendingLabel, m.pendingSteps
		m.clearPending()
		if len(steps) == 0 {
			return m, nil
		}
		return m, m.beginRun(label, steps)

	case sudoAuthMsg:
		if !m.sudoOpen {
			return m, nil
		}
		m.sudoChecking = false
		if msg.err != nil {
			text, retry := sudoErrText(msg.err)
			if !retry {
				m.closeSudo()
				m.status = "sudo: " + text
				m.statusErr = true
				m.statusWarn = false
				return m, nil
			}
			m.sudoAttempts++
			if m.sudoAttempts >= 3 {
				m.closeSudo()
				m.status = "sudo: 3 failed attempts — " + msg.err.Error()
				m.statusErr = true
				m.statusWarn = false
				return m, nil
			}
			m.sudoErr = text
			m.sudoInput.SetValue("")
			return m, m.sudoInput.Focus()
		}
		if cmd := m.pendingPreview; cmd != nil {
			m.pendingPreview = nil // authenticated: closeSudo must not cancel it
			m.closeSudo()
			return m, tea.Batch(m.ensureSpin(), previewCmd(cmd, m.previewSeq))
		}
		label, steps := m.pendingLabel, m.pendingSteps
		m.closeSudo()
		if len(steps) == 0 {
			return m, nil
		}
		return m, m.beginRun(label, steps)

	case runMsg:
		return m.applyRun(runBatchMsg{msg})

	case runBatchMsg:
		return m.applyRun(msg)

	case runIdleMsg:
		if !m.running || msg.gen != m.runGen {
			return m, nil
		}
		m.runIdlePending = false
		if time.Since(m.runLastOutput) < runIdleTimeout {
			return m, m.armRunIdle()
		}
		if !m.runIdleWarned {
			m.runIdleWarned = true
			notice := fmt.Sprintf("no output for %s — the command may be waiting for input", runIdleTimeout)
			m.runLines = append(m.runLines, m.styles.warn.Render(notice))
			m.renderRun()
		}
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	if m.sudoOpen {
		var cmd tea.Cmd
		m.sudoInput, cmd = m.sudoInput.Update(msg)
		return m, cmd
	}
	if m.prompt != promptNone {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	if m.search.open {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

// requestQuit is shared by q and ctrl+c. While a command runs, quitting needs
// confirmation; the confirmed quit waits for the command to finish (killing a
// package manager mid-transaction can corrupt its database), and a further
// press forces the exit.
func (m model) requestQuit() (tea.Model, tea.Cmd) {
	switch {
	case !m.running:
		return m, tea.Quit
	case !m.quitWarned:
		m.quitWarned = true
		m.status = fmt.Sprintf("a command is running — press %s again to quit after it finishes", m.keys.label(actQuit))
	case !m.quitWaiting:
		m.quitWaiting = true
		m.status = fmt.Sprintf("waiting for %s to finish… (%s again forces quit; may corrupt the package database)", m.runLabel, m.keys.label(actQuit))
	default:
		return m, tea.Quit
	}
	m.statusErr = false
	m.statusWarn = true
	return m, nil
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	m.startWarning = ""
	if key == "ctrl+c" {
		return m.requestQuit()
	}
	if m.sudoOpen {
		return m.handleSudoKey(msg)
	}
	if m.showLog {
		switch m.keys.action(key) {
		case actQuit:
			return m.requestQuit()
		case actCommandLog:
			m.showLog = false
		case actUp:
			m.logScroll = maxInt(0, m.logScroll-1)
		case actDown:
			m.logScroll = minInt(m.logScroll+1, m.logMaxScroll())
		case actPageUp:
			m.logScroll = maxInt(0, m.logScroll-m.logPageSize())
		case actPageDown:
			m.logScroll = minInt(m.logScroll+m.logPageSize(), m.logMaxScroll())
		default:
			if key == "esc" {
				m.showLog = false
			}
		}
		return m, nil
	}
	if m.showHelp {
		switch m.keys.action(key) {
		case actQuit:
			return m.requestQuit()
		case actHelp:
			m.showHelp = false
		case actDown:
			_, off := m.helpWindow()
			m.helpScroll = off + 1
		case actUp:
			_, off := m.helpWindow()
			m.helpScroll = maxInt(0, off-1)
		default:
			if key == "esc" {
				m.showHelp = false
			}
		}
		return m, nil
	}
	if m.search.open {
		return m.handleSearchKey(msg)
	}
	m.status = ""
	m.statusErr = false
	m.statusWarn = false

	if m.confirm != confirmNone {
		return m.handleConfirm(key)
	}
	if m.prompt != promptNone {
		switch key {
		case "esc":
			var cmd tea.Cmd
			switch m.prompt {
			case promptFilter:
				cmd = m.clearFilter(focusPackages)
			case promptFilterUpdates:
				cmd = m.clearFilter(focusUpdates)
			}
			m.prompt = promptNone
			m.input.Blur()
			return m, cmd
		case "enter":
			return m.commitPrompt()
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		if m.prompt == promptFilter {
			old, _ := m.currentPackage()
			m.filter = m.input.Value()
			m.applyFilter()
			cmd = tea.Batch(cmd, m.infoIfChanged(old.Name))
		}
		if m.prompt == promptFilterUpdates {
			m.updFilter = m.input.Value()
			m.applyUpdateFilter()
		}
		return m, cmd
	}

	// Built-in keys cannot be rebound here: the config drops such entries.
	if cc, ok := m.customFor(key); ok {
		return m, m.startCustom(cc)
	}

	a := m.keys.action(key)
	if key == "esc" && a == actNone {
		filter := m.filter
		if m.focus == focusUpdates {
			filter = m.updFilter
		}
		switch {
		case m.rangeOn && m.rangePanel == m.focus:
			m.rangeOn = false
		case filter != "":
			return m, m.clearFilter(m.focus)
		case m.focus == focusPackages || m.focus == focusUpdates:
			m.setMarks(m.focus, nil)
		}
		return m, nil
	}
	if commandAction(a) && (a != actInfo || m.focus != focusDetails) {
		if mgr, ok := m.currentManager(); ok && !m.canRun(mgr) {
			m.blockManager(mgr)
			return m, nil
		}
	}
	switch a {
	case actMark, actMarkRange, actMarkAll:
		m.markKey(a)
	case actOpen:
		return m, m.openPage()
	case actQuit:
		return m.requestQuit()
	case actHelp:
		m.showHelp = true
		m.helpScroll = 0
	case actCommandLog:
		m.showLog = true
		m.logScroll = 0
	case actNextPanel:
		m.focus = (m.focus + 1) % 4
	case actPrevPanel:
		m.focus = (m.focus + 3) % 4
	case actNextTab:
		return m, m.switchTab(1)
	case actPrevTab:
		return m, m.switchTab(-1)
	case actFocusManagers:
		m.focus = focusManagers
	case actFocusPackages:
		m.focus = focusPackages
	case actFocusUpdates:
		m.focus = focusUpdates
	case actFocusDetails:
		m.focus = focusDetails
	case actUp:
		return m.moveBy(-1, 1)
	case actDown:
		return m.moveBy(1, 1)
	case actPageDown:
		return m.moveBy(1, m.pageSize())
	case actPageUp:
		return m.moveBy(-1, m.pageSize())
	case actTop:
		return m.jump(-1)
	case actBottom:
		return m.jump(1)
	case actFilter:
		value := m.updFilter
		m.prompt = promptFilterUpdates
		if m.focus != focusUpdates {
			m.focus = focusPackages
			value = m.filter
			m.prompt = promptFilter
		}
		m.input.Placeholder = ""
		m.input.SetValue(value)
		m.input.CursorEnd()
		return m, m.input.Focus()
	case actSearch:
		mgr, ok := m.currentManager()
		if !ok {
			return m, m.openSearch(true) // search is available outside projects
		}
		if _, has := manager.RegistryNameFor(mgr.Name); has {
			return m, m.openSearch(false)
		}
		if len(mgr.Search) == 0 {
			m.status = mgr.Name + " does not support search"
			m.statusErr = true
			return m, nil
		}
		m.prompt = promptSearch
		m.input.SetValue("")
		m.input.Placeholder = "package name"
		return m, m.input.Focus()
	case actSearchGlobal:
		return m, m.openSearch(true)
	case actInstall:
		mgr, ok := m.currentManager()
		if !ok {
			return m, nil
		}
		if mgr.MissingDeps != nil {
			m.depsSeq++
			m.loadDeps = true
			m.status = "checking dependencies…"
			m.statusErr = false
			m.statusWarn = false
			return m, tea.Batch(m.ensureSpin(), missingDepsCmd(mgr, m.depsSeq))
		}
		if len(mgr.Install) == 0 {
			m.status = mgr.Name + " does not support install"
			m.statusErr = true
			return m, nil
		}
		m.prompt = promptInstall
		m.input.SetValue("")
		m.input.Placeholder = "package name"
		m.input.CursorEnd()
		return m, m.input.Focus()
	case actRemove:
		// Remove the items of the focused panel, never ones from another.
		if m.focus == focusPackages || m.focus == focusUpdates {
			if names := m.markedNames(m.focus); len(names) > 0 {
				return m, m.confirmMarked(confirmRemove, names)
			}
		}
		var name string
		switch m.focus {
		case focusPackages:
			if p, ok := m.currentPackage(); ok {
				name = p.Name
			}
		case focusUpdates:
			if u, ok := m.currentUpdate(); ok {
				name = u.Name
			}
		default:
			m.status = "focus Packages or Updates to remove a package"
			m.statusErr = true
			return m, nil
		}
		if name == "" {
			m.status = "no package selected"
			m.statusErr = true
			return m, nil
		}
		mgr, ok := m.currentManager()
		if !ok || len(mgr.Remove) == 0 {
			m.status = "remove is not supported"
			m.statusErr = true
			return m, nil
		}
		m.confirm = confirmRemove
		m.confirmAt = name
		return m, nil
	case actUpgrade:
		if mgr, ok := m.currentManager(); ok && len(mgr.Build) > 0 {
			m.confirm = confirmBuild
			return m, nil
		}
		panel := focusPackages
		if m.focus == focusUpdates {
			panel = focusUpdates
		}
		if names := m.markedNames(panel); len(names) > 0 {
			return m, m.confirmMarked(confirmUpgrade, names)
		}
		if m.focus == focusUpdates {
			pkg, ok := m.currentUpdate()
			if !ok {
				m.status = "no update selected"
				m.statusErr = true
				return m, nil
			}
			mgr, ok := m.currentManager()
			if !ok {
				return m, nil
			}
			if handled, cmd := m.safeUpgrade(mgr, pkg); handled {
				return m, cmd
			}
			if len(mgr.Upgrade) == 0 {
				m.status = "upgrade is not supported"
				m.statusErr = true
				return m, nil
			}
			m.confirmVersion = ""
			m.confirm = confirmUpgrade
			m.confirmAt = pkg.Name
			return m, nil
		}
		pkg, ok := m.currentPackage()
		if !ok {
			m.status = "no package selected"
			m.statusErr = true
			return m, nil
		}
		mgr, ok := m.currentManager()
		if !ok {
			return m, nil
		}
		if handled, cmd := m.safeUpgrade(mgr, pkg); handled {
			return m, cmd
		}
		if len(mgr.Upgrade) == 0 {
			m.status = "upgrade is not supported"
			m.statusErr = true
			return m, nil
		}
		m.confirmVersion = ""
		m.confirm = confirmUpgrade
		m.confirmAt = pkg.Name
		return m, nil
	case actUpgradeAll:
		mgr, ok := m.currentManager()
		if ok && mgr.UpgradeOutdated && len(m.updatesCache[mgr.Key()]) == 0 {
			m.status = "no pending updates to upgrade"
			m.statusErr = false
			return m, nil
		}
		if !ok || len(mgr.UpgradeAllArgv(m.updatesCache[mgr.Key()])) == 0 {
			m.status = "upgrade all is not supported"
			m.statusErr = true
			return m, nil
		}
		if cmd, ok := mgr.PreviewCmd(mgr.UpgradeAll, nil); ok {
			return m, m.startPreview(confirmUpgradeAll, mgr, cmd, "")
		}
		m.confirm = confirmUpgradeAll
		return m, nil
	case actUpgradeEverything:
		targets, pending, skipped := upgradeTargets(m.systemManagers, m.updatesCache, m.updatesFailed)
		if len(pending) > 0 {
			m.status = "still checking updates for " + strings.Join(pending, ", ") + "…"
			return m, nil
		}
		if len(skipped) > 0 && !m.running {
			m.setDetails("Details: update check failed", failureReport(skipped, m.updatesFailed))
		}
		if len(targets) == 0 {
			if len(skipped) > 0 {
				m.status = "update check failed for " + strings.Join(skipped, ", ") + " — select it and press " + m.keys.label(actRefresh) + " to retry"
				m.statusErr = true
				return m, nil
			}
			m.status = everythingUpToDate
			return m, nil
		}
		m.confirm = confirmUpgradeEverything
		m.confirmTargets = targets
		m.confirmSkipped = skipped
		return m, nil
	case actUndo:
		return m.prepareUndo()
	case actCleanup:
		return m, m.startCleanup()
	case actRefresh:
		m.status = "refreshing…"
		m.statusErr = false
		m.statusWarn = false
		var sec tea.Cmd
		m.infoCache = nil
		if mgr, ok := m.currentManager(); ok {
			delete(m.pkgCache, mgr.Key())
			sec = m.securityScan(mgr, m.allUpdates)
		}
		return m, tea.Batch(m.startPackages(true), m.startUpdates(true), sec)
	case actInfo:
		switch m.focus {
		case focusManagers:
			m.focus = focusPackages
			if len(m.packages) == 0 {
				return m, m.startPackages(false)
			}
			return m, m.packageChanged()
		case focusPackages:
			return m, m.packageChanged()
		case focusUpdates:
			return m, m.updateInfo()
		}
	}
	return m, nil
}

// commandAction reports whether an action can run a manager command and thus
// needs a trusted project directory.
func commandAction(a action) bool {
	switch a {
	case actRefresh, actSearch, actInstall, actRemove, actUpgrade, actUpgradeAll, actUndo, actInfo:
		return true
	}
	return false
}

// safeUpgrade proposes the fixed version from an advisory, or removal for a
// malicious package without a fix. It returns false when the package is clean.
func (m *model) safeUpgrade(mgr manager.Manager, pkg manager.Package) (bool, tea.Cmd) {
	finding, ok := m.secReports[mgr.Key()].For(pkg.Name)
	if !ok {
		return false, nil
	}
	worst := finding.Advisories[0]
	fixed := finding.SafeVersion()
	m.confirmVersion = ""
	if fixed != "" {
		if _, ok := mgr.InstallVersionCmd(pkg.Name, fixed); ok {
			m.confirm = confirmUpgrade
			m.confirmAt = pkg.Name
			m.confirmVersion = fixed
			return true, nil
		}
	}
	if worst.Malicious || fixed == "" {
		if len(mgr.Remove) > 0 {
			m.confirm = confirmRemove
			m.confirmAt = pkg.Name
			return true, nil
		}
		if worst.Malicious {
			m.status = pkg.Name + " is malicious and has no fixed version — remove it manually"
		} else {
			m.status = pkg.Name + " has no fixed version — remove or replace it"
		}
		m.statusErr = false
		m.statusWarn = true
		return true, nil
	}
	return false, nil
}

func (m model) handleSudoKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.sudoChecking {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.closeSudo()
		m.status = "cancelled"
		m.statusErr = false
		m.statusWarn = false
		return m, nil
	case "enter":
		return m.submitSudo()
	}
	var cmd tea.Cmd
	m.sudoInput, cmd = m.sudoInput.Update(msg)
	return m, cmd
}

func (m model) handleConfirm(key string) (tea.Model, tea.Cmd) {
	kind := m.confirm
	if kind == confirmCleanup || kind == confirmCustom || len(m.confirmNames) > 0 || m.preview != previewNone {
		// The preview or package list can be longer than the panel.
		switch m.keys.action(key) {
		case actUp:
			m.details.ScrollUp(1)
		case actDown:
			m.details.ScrollDown(1)
		case actPageUp:
			m.details.PageUp()
		case actPageDown:
			m.details.PageDown()
		}
	}
	if key != "y" && key != "Y" {
		if key == "n" || key == "N" || key == "esc" {
			m.confirm = confirmNone
			m.confirmVersion = ""
			m.confirmDeps = nil
			m.confirmTargets = nil
			m.confirmInstall = nil
			m.confirmSnapshot = nil
			m.confirmUndo = nil
			m.confirmChanged = nil
			m.confirmCleanup = nil
			m.confirmNames = nil
			m.custom = nil
			m.endPreview()
			m.status = "cancelled"
		}
		return m, nil
	}
	if m.preview == previewRunning {
		return m, nil // nothing runs before the simulation is shown
	}
	m.endPreview()
	m.confirm = confirmNone
	if kind == confirmTrust {
		dir := m.confirmAt
		m.confirmAt = ""
		if err := manager.Trust(dir); err != nil {
			m.status = "could not save trust: " + err.Error()
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		m.status = "trusted " + dir
		m.statusErr = false
		m.statusWarn = false
		return m, m.managerChanged()
	}
	if kind == confirmCustom {
		run := m.custom
		m.custom = nil
		if run == nil {
			return m, nil
		}
		return m, m.runCustom(*run)
	}
	if kind == confirmCleanup {
		steps := m.confirmCleanup
		m.confirmCleanup = nil
		return m, m.startMutation("cleanup", steps)
	}
	if kind == confirmUndo {
		snap := m.confirmSnapshot
		steps := m.confirmUndo
		m.confirmSnapshot = nil
		m.confirmUndo = nil
		m.confirmChanged = nil
		if snap == nil {
			return m, nil
		}
		if m.running || m.checkingSudo {
			m.status = "busy: a command is still running"
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		if err := snap.Restore(); err != nil {
			m.status = "undo: " + err.Error()
			m.statusErr = true
			m.statusWarn = false
			return m, nil
		}
		if len(steps) == 0 {
			m.status = "undo " + snap.Operation + ": files restored"
			m.statusErr = false
			m.statusWarn = false
			m.setDetails("Details: undo "+manager.Sanitize(snap.Operation),
				"Restored files from the snapshot.\n\nInstall scripts already executed are not undone.")
			return m, nil
		}
		cmd := m.startUndo("undo "+snap.Operation, steps)
		if m.running {
			m.runLines = append(m.runLines, "", m.styles.warn.Render("note: install scripts already executed are not undone."))
			m.renderRun()
		}
		return m, cmd
	}
	version := m.confirmVersion
	m.confirmVersion = ""
	deps := m.confirmDeps
	m.confirmDeps = nil
	targets := m.confirmTargets
	m.confirmTargets = nil
	if kind == confirmUpgradeEverything {
		steps := make([]step, 0, len(targets))
		for _, mgr := range targets {
			steps = append(steps, step{mgr: mgr, cmd: mgr.Cmd(true, mgr.UpgradeAll)})
		}
		return m, m.startMutation("upgrade everything", steps)
	}
	if kind == confirmInstall {
		steps := m.confirmInstall
		m.confirmInstall = nil
		return m, m.startMutation("install "+m.confirmAt, steps)
	}
	mgr, ok := m.currentManager()
	if !ok {
		return m, nil
	}
	if names := m.confirmNames; len(names) > 0 {
		m.confirmNames = nil
		verb, action := "upgrade", mgr.Upgrade
		if kind == confirmRemove {
			verb, action = "remove", mgr.Remove
		}
		label := verb + " " + strings.Join(names, ", ")
		cmd := mgr.MultiCmd(action, names)
		if kind == confirmUpgrade {
			cmd = mgr.UpgradeCmd(names, m.updatesCache[mgr.Key()])
		}
		return m, m.startMutation(label, []step{{mgr: mgr, cmd: cmd}})
	}
	switch kind {
	case confirmRemove:
		label := "remove " + m.confirmAt
		return m, m.startMutation(label, []step{{mgr: mgr, cmd: mgr.Cmd(true, mgr.Remove, m.confirmAt)}})
	case confirmUpgrade:
		if version != "" {
			if cmd, ok := mgr.InstallVersionCmd(m.confirmAt, version); ok {
				label := "upgrade " + m.confirmAt + " to " + version
				return m, m.startMutation(label, []step{{mgr: mgr, cmd: cmd}})
			}
		}
		label := "upgrade " + m.confirmAt
		return m, m.startMutation(label, []step{{mgr: mgr, cmd: mgr.UpgradeCmd([]string{m.confirmAt}, m.updatesCache[mgr.Key()])}})
	case confirmUpgradeAll:
		argv := mgr.UpgradeAllArgv(m.updatesCache[mgr.Key()])
		if len(argv) == 0 {
			return m, nil
		}
		return m, m.startMutation("upgrade all", []step{{mgr: mgr, cmd: mgr.Cmd(true, argv)}})
	case confirmInstallDeps:
		return m, m.startMutation("install dependencies", []step{{mgr: mgr, cmd: mgr.Cmd(true, mgr.Install, deps...)}})
	case confirmBuild:
		return m, m.startMutation("build and install", []step{{mgr: mgr, cmd: mgr.BuildCmd()}})
	}
	return m, nil
}

// clearFilter removes the filter of one panel and leaves the other alone.
func (m *model) clearFilter(panel int) tea.Cmd {
	switch panel {
	case focusPackages:
		old, _ := m.currentPackage()
		m.filter = ""
		m.input.SetValue("")
		m.applyFilter()
		return m.infoIfChanged(old.Name)
	case focusUpdates:
		sel, ok := m.currentUpdate()
		m.updFilter = ""
		m.input.SetValue("")
		m.applyUpdateFilter()
		for i, p := range m.updates {
			if ok && p.Name == sel.Name {
				m.updCursor = i
				break
			}
		}
	}
	return nil
}

func (m model) commitPrompt() (tea.Model, tea.Cmd) {
	kind := m.prompt
	value := strings.TrimSpace(m.input.Value())
	m.prompt = promptNone
	m.input.Blur()

	switch kind {
	case promptFilter:
		m.filter = m.input.Value()
		m.applyFilter()
		m.status = fmt.Sprintf("%d matching packages", len(m.filtered))
		return m, nil

	case promptFilterUpdates:
		m.updFilter = m.input.Value()
		m.applyUpdateFilter()
		m.status = fmt.Sprintf("%d matching updates", len(m.updates))
		return m, nil

	case promptSearch:
		mgr, ok := m.currentManager()
		if !ok || value == "" {
			return m, nil
		}
		m.searchQuery = value
		m.infoPkg = ""
		m.loadInfo = true
		m.setDetails("Details: search "+value, "searching…")
		return m, tea.Batch(m.ensureSpin(), searchCmd(mgr, value))

	case promptInstall:
		mgr, ok := m.currentManager()
		if !ok || value == "" {
			m.status = "nothing to install"
			return m, nil
		}
		pkgs := strings.Fields(value)
		label := "install " + strings.Join(pkgs, ", ")
		return m, m.startMutation(label, []step{{mgr: mgr, cmd: mgr.Cmd(true, mgr.Install, pkgs...)}})
	}
	return m, nil
}

func (m model) moveBy(dir, n int) (tea.Model, tea.Cmd) {
	if n < 1 {
		n = 1
	}
	switch m.focus {
	case focusManagers:
		if len(m.managers) == 0 {
			return m, nil
		}
		old := m.mCursor
		m.mCursor = clamp(m.mCursor+dir*n, 0, len(m.managers)-1)
		if m.mCursor != old {
			return m, m.managerChanged()
		}
	case focusPackages:
		if len(m.filtered) == 0 {
			return m, nil
		}
		old := m.pCursor
		m.pCursor = clamp(m.pCursor+dir*n, 0, len(m.filtered)-1)
		if m.pCursor != old {
			return m, m.packageChanged()
		}
	case focusUpdates:
		if len(m.updates) == 0 {
			return m, nil
		}
		m.updCursor = clamp(m.updCursor+dir*n, 0, len(m.updates)-1)
	case focusDetails:
		if dir < 0 {
			m.details.ScrollUp(n)
			if m.running {
				m.runFollow = false
			}
		} else {
			m.details.ScrollDown(n)
		}
	}
	return m, nil
}

func (m model) jump(dir int) (tea.Model, tea.Cmd) {
	switch m.focus {
	case focusManagers:
		if len(m.managers) == 0 {
			return m, nil
		}
		old := m.mCursor
		if dir < 0 {
			m.mCursor = 0
		} else {
			m.mCursor = len(m.managers) - 1
		}
		if m.mCursor != old {
			return m, m.managerChanged()
		}
	case focusPackages:
		if len(m.filtered) == 0 {
			return m, nil
		}
		old := m.pCursor
		if dir < 0 {
			m.pCursor = 0
		} else {
			m.pCursor = len(m.filtered) - 1
		}
		if m.pCursor != old {
			return m, m.packageChanged()
		}
	case focusUpdates:
		if len(m.updates) == 0 {
			return m, nil
		}
		if dir < 0 {
			m.updCursor = 0
		} else {
			m.updCursor = len(m.updates) - 1
		}
	case focusDetails:
		if dir < 0 {
			m.details.GotoTop()
			if m.running {
				m.runFollow = false
			}
		} else {
			m.details.GotoBottom()
			m.runFollow = true
		}
	}
	return m, nil
}

func (m model) pageSize() int {
	l := m.layout()
	switch m.focus {
	case focusManagers:
		return maxInt(1, l.mgrH-3)
	case focusPackages:
		return maxInt(1, l.pkgH-3)
	case focusUpdates:
		return maxInt(1, l.updH-3)
	}
	if m.details.Height > 0 {
		return m.details.Height
	}
	return 1
}
