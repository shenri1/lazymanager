package ui

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/config"
	"github.com/shenri1/lazymanager/internal/history"
	"github.com/shenri1/lazymanager/internal/manager"
	"github.com/shenri1/lazymanager/internal/security"
	"github.com/shenri1/lazymanager/internal/theme"
)

const (
	focusManagers = iota
	focusPackages
	focusUpdates
	focusDetails
)

type managerTab int

const (
	tabSystem managerTab = iota
	tabProject
)

type promptKind int

const (
	promptNone promptKind = iota
	promptFilter
	promptFilterUpdates
	promptSearch
	promptInstall
)

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmRemove
	confirmUpgrade
	confirmUpgradeAll
	confirmUpgradeEverything
	confirmInstallDeps
	confirmBuild
	confirmInstall
	confirmTrust
	confirmUndo
	confirmCustom
	confirmCleanup
)

const everythingUpToDate = "everything is up to date"

type model struct {
	cfg    config.Config
	styles styles
	keys   keymap

	cwd             string
	managers        []manager.Manager // active tab
	systemManagers  []manager.Manager
	projectManagers []manager.Manager
	mgrTab          managerTab
	sysCursor       int
	projCursor      int
	mCursor         int
	scanning        bool
	scanDone        bool
	projectNotices  []string
	tabChosen       bool
	startAuto       bool
	autoProject     bool // cwd is inside a project
	scanDeferred    bool // broad directory: scan when the Project tab is opened

	packages []manager.Package
	filtered []manager.Package
	pCursor  int
	filter   string

	updates      []manager.Package // allUpdates narrowed by updFilter
	allUpdates   []manager.Package
	updFilter    string
	updCursor    int
	updatesCache map[string][]manager.Package
	updatesErr   string
	updateWarned map[string]bool
	loadUpdates  bool
	installed    map[string]map[string]bool // manager -> installed names

	// Marked package names and the range being selected (see marks.go).
	pkgMarks     map[string]bool
	updMarks     map[string]bool
	rangeOn      bool
	rangePanel   int
	rangeAnchor  string
	confirmNames []string // packages of a remove or upgrade of marked items

	// Simulation of the upgrade being confirmed (see preview.go).
	preview        previewState
	previewSeq     int
	previewHead    string
	pendingPreview *exec.Cmd // waiting for sudo credentials

	custom *customRun // custom command waiting for confirmation

	// Shown until the first key, so that background results cannot hide it.
	startWarning string

	// Managers whose last update listing failed; distinct from "still pending".
	updatesFailed map[string]string // manager -> first line of the error

	// OSV results per manager, recently published updates, and scan requests.
	secReports map[string]security.Report
	secRecent  map[string]map[string]string // manager -> update name -> version
	secSeq     map[string]int

	// Request ids: only the latest response of each request is applied.
	pkgSeq  int
	depsSeq int
	updSeq  map[string]int
	// Selection to restore when a forced refresh of the Updates list returns.
	updSel string
	updIdx int

	focus  int
	width  int
	height int

	details      viewport.Model
	detailsTitle string
	detailsRaw   string

	// A mutating command currently streaming into Details.
	running       bool
	runLabel      string
	runSteps      []step
	runLines      []string
	runCh         <-chan runMsg
	runErr        error
	runDone       bool
	runFollow     bool
	quitWarned    bool
	quitWaiting   bool // quit requested; exit once the running command ends
	holdRunOutput bool

	// Inactivity watchdog for the running command.
	runGen         int
	runIdlePending bool
	runIdleWarned  bool
	runLastOutput  time.Time

	// A mutation waiting for sudo credentials, or the async cache check.
	pendingLabel string
	pendingSteps []step
	checkingSudo bool

	sudoOpen     bool
	sudoInput    textinput.Model
	sudoErr      string
	sudoChecking bool
	sudoAttempts int

	spin     spinner.Model
	spinning bool
	loadPkgs bool
	loadInfo bool
	loadDeps bool

	input           textinput.Model
	prompt          promptKind
	confirm         confirmKind
	confirmAt       string
	confirmVersion  string // safe version chosen from an advisory
	confirmDeps     []string
	confirmTargets  []manager.Manager
	confirmSkipped  []string // managers left out of A because their update listing failed
	confirmInstall  []step   // install waiting for confirmation
	confirmSnapshot *manager.Snapshot
	confirmUndo     []step
	confirmChanged  []string
	confirmCleanup  []step

	// In-memory caches, discarded after every mutation.
	pkgCache  map[string][]manager.Package // manager key -> installed packages
	infoCache map[string]string            // infoKey -> package details
	pkgCached bool                         // the list shown is cached, a reload is pending
	infoSeq   int                          // latest debounced info request

	cleanSeq  int
	loadClean bool

	searchQuery string
	search      searchState
	infoPkg     string

	status     string
	statusErr  bool
	statusWarn bool
	showHelp   bool
	helpScroll int

	// Mutation commands completed in this session.
	cmdLog    []history.Entry
	showLog   bool
	logScroll int
}

type packagesMsg struct {
	manager string
	key     string
	seq     int // request id; stale responses are dropped
	pkgs    []manager.Package
	err     error
}

type updatesMsg struct {
	manager string
	key     string
	seq     int // request id (per manager); stale responses are dropped
	pkgs    []manager.Package
	err     error
}

type securityMsg struct {
	manager string
	key     string
	seq     int
	report  security.Report
	recent  map[string]string
	err     error
}

type missingDepsMsg struct {
	manager string
	key     string
	seq     int // request id; stale responses are dropped
	deps    []string
	err     error
}

type projectScanMsg struct {
	managers  []manager.Manager
	notices   []string
	truncated bool
	err       error
}

type infoMsg struct {
	key  string // manager key
	pkg  string
	text string
	err  error
}

type searchMsg struct {
	query string
	text  string
	err   error
}

// Options carries the loaded configuration and theme into the TUI. The zero
// value is valid: it uses the built-in defaults.
type Options struct {
	Theme     theme.Theme
	Config    config.Config
	Warnings  []string
	NoColor   bool
	StartTab  string // "auto", "system" or "project"
	NoProject bool
}

func New(cwd string, managers []manager.Manager, opts ...Options) model {
	var o Options
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Config.Keybinding == nil {
		o.Config = config.Default()
	}
	if o.Theme.Name == "" {
		o.Theme = theme.Default()
	}

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	in := textinput.New()
	in.Prompt = "> "
	in.CharLimit = 256

	sudoIn := textinput.New()
	sudoIn.Prompt = "> "
	sudoIn.Placeholder = "password"
	sudoIn.EchoMode = textinput.EchoPassword
	sudoIn.EchoCharacter = '•'
	sudoIn.CharLimit = 256
	sudoIn.Width = 42

	keys := newKeymap(o.Config.Keybinding)
	keys.custom = o.Config.CustomCommands

	system, project := splitManagers(managers)
	start := strings.ToLower(strings.TrimSpace(o.StartTab))
	m := model{
		cfg:             o.Config,
		styles:          newStyles(o.Theme, o.Config.GUI.SelectionStyle, o.Config.GUI.NerdFonts, o.NoColor, o.Config.Theme.PaintBackground),
		keys:            keys,
		cwd:             cwd,
		systemManagers:  system,
		projectManagers: project,
		mgrTab:          tabSystem,
		startAuto:       start == "" || start == "auto",
		details:         viewport.New(0, 0),
		detailsTitle:    "Details",
		sudoInput:       sudoIn,
		spin:            sp,
		input:           in,
		updatesCache:    make(map[string][]manager.Package),
		updateWarned:    make(map[string]bool),
		installed:       make(map[string]map[string]bool),
		secReports:      make(map[string]security.Report),
		secRecent:       make(map[string]map[string]string),
		secSeq:          make(map[string]int),
		search:          newSearchState(),
	}
	m.autoProject = manager.InProject(cwd)
	if start == "project" || (m.startAuto && m.autoProject && len(project) > 0) {
		m.mgrTab = tabProject
	}
	m.managers = m.tabManagers()
	if len(o.Warnings) > 0 {
		m.status = strings.Join(o.Warnings, " · ")
		m.statusWarn = true
		m.startWarning = m.status
	}
	m.scanDeferred = !o.NoProject && start != "project" && manager.BroadDir(cwd)
	m.scanning = !o.NoProject && !m.scanDeferred
	m.spinning = m.scanning
	if len(m.managers) == 0 {
		if m.scanning {
			m.setDetails("Details", "scanning project…")
		} else {
			m.setDetails("Details", m.emptyManagersText())
		}
		return m
	}
	if mgr, ok := m.currentManager(); ok && m.blockManager(mgr) {
		return m
	}
	m.loadPkgs = true
	if mgr, ok := m.currentManager(); ok && len(mgr.Outdated) > 0 {
		m.loadUpdates = true
	}
	m.spinning = m.spinning || m.loadPkgs || m.loadUpdates
	return m
}

func splitManagers(managers []manager.Manager) (system, project []manager.Manager) {
	for _, mgr := range managers {
		if mgr.Kind == "project" {
			project = append(project, mgr)
		} else {
			system = append(system, mgr)
		}
	}
	return system, project
}

func (m model) tabManagers() []manager.Manager {
	if m.mgrTab == tabProject {
		return m.projectManagers
	}
	return m.systemManagers
}

func (m model) emptyManagersText() string {
	if m.mgrTab == tabProject {
		return "no project managers detected"
	}
	return "no package managers detected"
}

func (m model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.scanning {
		cmds = append(cmds, scanProjectsCmd(m.cwd))
	}
	if m.spinning {
		cmds = append(cmds, m.spin.Tick)
	}
	if m.loadPkgs {
		if mgr, ok := m.currentManager(); ok {
			cmds = append(cmds, listCmd(mgr, 0))
		}
	}
	if m.loadUpdates {
		if mgr, ok := m.currentManager(); ok {
			cmds = append(cmds, updatesCmd(mgr, 0))
		}
	}
	// Prefetch the pending updates of every other system manager so the
	// Managers panel can show their badges and A knows what is pending. The
	// current manager is already loaded above.
	cur, hasCur := m.currentManager()
	for _, mgr := range m.systemManagers {
		if len(mgr.Outdated) == 0 {
			continue
		}
		if hasCur && mgr.Key() == cur.Key() {
			continue
		}
		cmds = append(cmds, background(updatesCmd(mgr, 0)))
	}
	// Security checks run in the background for system managers and for the
	// selected project manager only; project commands need trust first.
	for _, mgr := range m.systemManagers {
		if _, ok := security.EcosystemFor(mgr.Name); ok {
			cmds = append(cmds, m.securityScan(mgr, nil))
		}
	}
	if hasCur && cur.Kind == "project" && m.canRun(cur) {
		cmds = append(cmds, m.securityScan(cur, nil))
	}
	return tea.Batch(cmds...)
}

func scanProjectsCmd(cwd string) tea.Cmd {
	return func() tea.Msg {
		result := manager.ScanProjects(cwd, manager.DefaultScanOptions())
		return projectScanMsg{
			managers:  result.Managers,
			notices:   result.Notices,
			truncated: result.Truncated,
			err:       result.Err,
		}
	}
}

func listCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		pkgs, err := mgr.Installed()
		return packagesMsg{manager: mgr.Name, key: mgr.Key(), seq: seq, pkgs: pkgs, err: err}
	}
}

func updatesCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		pkgs, err := mgr.Updates()
		return updatesMsg{manager: mgr.Name, key: mgr.Key(), seq: seq, pkgs: pkgs, err: err}
	}
}

// securityScanCmd checks installed packages, lockfile dependencies and (when
// configured) the release age of pending updates without blocking the UI.
func securityScanCmd(mgr manager.Manager, updates []manager.Package, minAge, seq int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		direct, listErr := mgr.Installed()
		pkgs := make([]security.Package, 0, len(direct))
		for _, p := range direct {
			if p.Version != "" {
				pkgs = append(pkgs, security.Package{Name: p.Name, Version: p.Version})
			}
		}
		deps := security.Dependencies(mgr.Name, mgr.Dir, pkgs)
		if listErr != nil && len(deps) == 0 {
			return securityMsg{manager: mgr.Name, key: mgr.Key(), seq: seq, err: listErr}
		}

		report, err := security.Check(ctx, mgr.Name, deps)
		var recent map[string]string
		if err == nil && minAge > 0 {
			ups := make([]security.Package, 0, len(updates))
			for _, p := range updates {
				ups = append(ups, security.Package{Name: p.Name, Version: p.Version})
			}
			recent, _ = security.RecentVersions(ctx, mgr.Name, ups, minAge)
		}
		return securityMsg{manager: mgr.Name, key: mgr.Key(), seq: seq, report: report, recent: recent, err: err}
	}
}

// securityScan starts a background check for a manager and returns its request
// id command. A disabled security check returns nil.
func (m model) securityScan(mgr manager.Manager, updates []manager.Package) tea.Cmd {
	if !m.cfg.Security.Enabled || !m.canRun(mgr) {
		return nil
	}
	if _, ok := security.EcosystemFor(mgr.Name); !ok {
		return nil
	}
	key := mgr.Key()
	m.secSeq[key]++
	return securityScanCmd(mgr, updates, m.cfg.Security.MinReleaseAgeDays, m.secSeq[key])
}

func missingDepsCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		deps, err := mgr.MissingDeps(mgr)
		return missingDepsMsg{manager: mgr.Name, key: mgr.Key(), seq: seq, deps: deps, err: err}
	}
}

func (m *model) nextUpdSeq(name string) int {
	if m.updSeq == nil {
		m.updSeq = make(map[string]int)
	}
	m.updSeq[name]++
	return m.updSeq[name]
}

// backgroundSlot lets one prefetch listing run at a time, besides the two
// listings of the selected manager.
var backgroundSlot = make(chan struct{}, 1)

func background(cmd tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		backgroundSlot <- struct{}{}
		defer func() { <-backgroundSlot }()
		return cmd()
	}
}

// infoDelay is how long the cursor must rest before details are loaded.
const infoDelay = 150 * time.Millisecond

type infoDueMsg struct {
	seq int
	mgr manager.Manager
	pkg string
}

func infoKey(managerKey, pkg string) string { return managerKey + "\x00" + pkg }

// loadInfoFor shows the details of pkg: at once when cached, otherwise after
// infoDelay, so that moving the cursor does not start one process per row.
func (m *model) loadInfoFor(mgr manager.Manager, pkg, title string) tea.Cmd {
	m.holdRunOutput = false
	m.infoPkg = pkg
	m.infoSeq++
	if text, ok := m.infoCache[infoKey(mgr.Key(), pkg)]; ok {
		m.loadInfo = false
		m.showInfo(pkg, text)
		return nil
	}
	m.loadInfo = true
	m.setDetails(title, "loading info…")
	due := infoDueMsg{seq: m.infoSeq, mgr: mgr, pkg: pkg}
	return tea.Batch(m.ensureSpin(), tea.Tick(infoDelay, func(time.Time) tea.Msg { return due }))
}

// showInfo puts the details of pkg, preceded by its security advisory.
func (m *model) showInfo(pkg, text string) {
	if advisory := m.securityDetails(pkg); advisory != "" {
		if strings.TrimSpace(text) == "" {
			text = advisory
		} else {
			text = advisory + "\n\n" + text
		}
	}
	m.setDetails("Details: "+pkg, text)
}

func infoCmd(mgr manager.Manager, pkg string) tea.Cmd {
	if len(mgr.Info) == 0 {
		return func() tea.Msg {
			return infoMsg{key: mgr.Key(), pkg: pkg, err: fmt.Errorf("%s does not support info", mgr.Name)}
		}
	}
	return func() tea.Msg {
		out, err := manager.Run(mgr.Cmd(false, mgr.Info, pkg))
		return infoMsg{key: mgr.Key(), pkg: pkg, text: out, err: err}
	}
}

func searchCmd(mgr manager.Manager, query string) tea.Cmd {
	if len(mgr.Search) == 0 {
		return func() tea.Msg {
			return searchMsg{query: query, err: fmt.Errorf("%s does not support search", mgr.Name)}
		}
	}
	return func() tea.Msg {
		out, err := manager.Run(mgr.Cmd(false, mgr.Search, query))
		return searchMsg{query: query, text: out, err: err}
	}
}

func filterPackages(pkgs []manager.Package, query string) []manager.Package {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return pkgs
	}
	var out []manager.Package
	for _, p := range pkgs {
		if strings.Contains(strings.ToLower(p.Name), q) {
			out = append(out, p)
		}
	}
	return out
}

// updateRank orders the Updates panel: malicious, high/critical,
// medium/low/unknown, ordinary updates, then too-new releases.
func (m model) updateRank(managerKey string, p manager.Package) int {
	if advisory, ok := m.secReports[managerKey].Worst(p.Name); ok {
		return advisory.Rank()
	}
	if m.secRecent[managerKey][p.Name] == p.Version {
		return 4
	}
	return 3
}

func (m model) sortUpdates(managerKey string, pkgs []manager.Package) []manager.Package {
	out := append([]manager.Package(nil), pkgs...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := m.updateRank(managerKey, out[i]), m.updateRank(managerKey, out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (m model) hasUpdate(managerKey, name string) bool {
	if mgr, ok := m.currentManager(); ok && mgr.Key() == managerKey {
		for _, u := range m.updates {
			if u.Name == name {
				return true
			}
		}
	}
	for _, u := range m.updatesCache[managerKey] {
		if u.Name == name {
			return true
		}
	}
	return false
}

func securitySummary(managerName string, malicious, vulnerable int) string {
	var parts []string
	if malicious > 0 {
		word := "packages"
		if malicious == 1 {
			word = "package"
		}
		parts = append(parts, fmt.Sprintf("%d malicious %s", malicious, word))
	}
	if vulnerable > 0 {
		word := "packages"
		if vulnerable == 1 {
			word = "package"
		}
		parts = append(parts, fmt.Sprintf("%d vulnerable %s", vulnerable, word))
	}
	return managerName + ": " + strings.Join(parts, " and ") + " — see Updates"
}

// upgradeTargets selects the system managers that A should upgrade. A manager
// is a target when it supports listing updates, its cached update count is
// positive and it has an UpgradeAll action. Systems whose manager supports
// updates but is not in the cache yet are returned as pending; those whose
// listing failed are returned as skipped instead of blocking A forever.
func upgradeTargets(mgrs []manager.Manager, cache map[string][]manager.Package, failed map[string]string) (targets []manager.Manager, pending, skipped []string) {
	for _, mgr := range mgrs {
		if mgr.Kind != "system" || len(mgr.Outdated) == 0 {
			continue
		}
		key := mgr.Key()
		if _, bad := failed[key]; bad {
			skipped = append(skipped, mgr.Name)
			continue
		}
		pkgs, known := cache[key]
		if !known {
			pending = append(pending, mgr.Name)
			continue
		}
		if len(pkgs) > 0 && len(mgr.UpgradeAll) > 0 {
			targets = append(targets, mgr)
		}
	}
	return targets, pending, skipped
}

// upgradeSummary renders the confirmation detail, e.g.
// "dnf (5), flatpak (1) — brew skipped (error)".
func upgradeSummary(targets []manager.Manager, cache map[string][]manager.Package, skipped []string) string {
	parts := make([]string, 0, len(targets))
	for _, mgr := range targets {
		parts = append(parts, fmt.Sprintf("%s (%d)", mgr.Name, len(cache[mgr.Key()])))
	}
	s := strings.Join(parts, ", ")
	if len(skipped) > 0 {
		s += " — " + strings.Join(skipped, ", ") + " skipped (error)"
	}
	return s
}

func (m model) currentManager() (manager.Manager, bool) {
	if m.mCursor < 0 || m.mCursor >= len(m.managers) {
		return manager.Manager{}, false
	}
	return m.managers[m.mCursor], true
}

// canRun reports whether commands may run for mgr. Project directories must be
// trusted first, and missing binaries have no actions.
func (m model) canRun(mgr manager.Manager) bool {
	if mgr.Missing {
		return false
	}
	return mgr.Kind != "project" || mgr.Dir == "" || manager.IsTrusted(mgr.Dir)
}

// blockManager explains why the selected manager cannot be used. An untrusted
// project asks for trust; a missing binary is reported without running it.
func (m *model) blockManager(mgr manager.Manager) bool {
	if mgr.Missing {
		m.packages = nil
		m.filtered = nil
		m.setUpdates(nil)
		m.loadPkgs = false
		m.loadUpdates = false
		m.status = mgr.Name + " is not installed"
		m.statusErr = false
		m.statusWarn = true
		m.setDetails("Details: "+m.managerLabel(mgr), mgr.Name+" is not installed.\nInstall it to manage this project.")
		return true
	}
	if mgr.Kind == "project" && mgr.Dir != "" && !manager.IsTrusted(mgr.Dir) {
		m.packages = nil
		m.filtered = nil
		m.setUpdates(nil)
		m.loadPkgs = false
		m.loadUpdates = false
		m.confirm = confirmTrust
		m.confirmAt = mgr.Dir
		m.setDetails("Details: "+m.managerLabel(mgr), "Project directory is not trusted.\n\nProject commands may run code from this directory.\nTrust "+mgr.Dir+"?")
		return true
	}
	return false
}

func (m model) managerDirLabel(mgr manager.Manager) string {
	if mgr.Kind != "project" {
		return ""
	}
	note := strings.TrimSuffix(mgr.Note, ", system python")
	if note == "system python" {
		note = ""
	}
	if note != "" {
		return formatDirLabel(note)
	}
	if mgr.Dir != "" {
		if rel, err := filepath.Rel(m.cwd, mgr.Dir); err == nil {
			return formatDirLabel(filepath.ToSlash(rel))
		}
	}
	return ""
}

func formatDirLabel(dir string) string {
	if dir == "." || dir == ".." || strings.HasPrefix(dir, "../") || strings.HasSuffix(dir, "/") {
		return dir
	}
	return dir + "/"
}

func (m model) managerNote(mgr manager.Manager) string {
	dir := strings.TrimSuffix(m.managerDirLabel(mgr), "/")
	note := mgr.Note
	if dir != "" {
		note = strings.TrimPrefix(note, dir+", ")
	}
	if note == dir || strings.TrimSuffix(note, "/") == dir || note == "." || note == "" {
		return ""
	}
	return note
}

func (m model) managerLabel(mgr manager.Manager) string {
	if dir := m.managerDirLabel(mgr); dir != "" {
		return mgr.Name + " (" + dir + ")"
	}
	return mgr.Name
}

func (m model) projectTabVisible() bool {
	return len(m.projectManagers) > 0 || m.mgrTab == tabProject || m.scanDeferred
}

func (m model) visibleTabs() []managerTab {
	tabs := []managerTab{tabSystem}
	if m.projectTabVisible() {
		tabs = append(tabs, tabProject)
	}
	return tabs
}

// setTab preserves each tab's own cursor and reloads the selected manager.
func (m *model) setTab(tab managerTab) tea.Cmd {
	if m.mgrTab == tab {
		m.focus = focusManagers
		return nil
	}
	if m.mgrTab == tabProject {
		m.projCursor = m.mCursor
	} else {
		m.sysCursor = m.mCursor
	}
	m.mgrTab = tab
	if tab == tabProject {
		m.mCursor = m.projCursor
	} else {
		m.mCursor = m.sysCursor
	}
	m.managers = m.tabManagers()
	if len(m.managers) == 0 {
		m.mCursor = 0
	} else {
		m.mCursor = clamp(m.mCursor, 0, len(m.managers)-1)
	}
	m.focus = focusManagers
	cmd := m.managerChanged()
	if tab != tabProject || !m.scanDeferred {
		return cmd
	}
	m.scanDeferred, m.scanning = false, true
	if len(m.managers) == 0 && !m.running {
		m.setDetails("Details", "scanning project…")
	}
	return tea.Batch(cmd, scanProjectsCmd(m.cwd), m.ensureSpin())
}

func (m *model) switchTab(dir int) tea.Cmd {
	tabs := m.visibleTabs()
	if len(tabs) < 2 {
		m.focus = focusManagers
		return nil
	}
	idx := 0
	for i, tab := range tabs {
		if tab == m.mgrTab {
			idx = (i + dir + len(tabs)) % len(tabs)
			break
		}
	}
	m.tabChosen = true
	return m.setTab(tabs[idx])
}

func mergeProjectManagers(old, scanned []manager.Manager) []manager.Manager {
	byKey := make(map[string]manager.Manager, len(old)+len(scanned))
	order := make([]string, 0, len(old)+len(scanned))
	for _, mgr := range old {
		key := mgr.Key()
		if _, seen := byKey[key]; !seen {
			order = append(order, key)
		}
		byKey[key] = mgr
	}
	for _, mgr := range scanned {
		key := mgr.Key()
		if _, seen := byKey[key]; !seen {
			order = append(order, key)
		}
		byKey[key] = mgr
	}
	out := make([]manager.Manager, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

func (m model) currentPackage() (manager.Package, bool) {
	if m.pCursor < 0 || m.pCursor >= len(m.filtered) {
		return manager.Package{}, false
	}
	return m.filtered[m.pCursor], true
}

func (m model) currentUpdate() (manager.Package, bool) {
	if m.updCursor < 0 || m.updCursor >= len(m.updates) {
		return manager.Package{}, false
	}
	return m.updates[m.updCursor], true
}

func (m model) allPackages() []manager.Package {
	base := m.packages
	if mgr, ok := m.currentManager(); ok {
		if extra := m.extraSecurityPackages(mgr.Key()); len(extra) > 0 {
			base = append(append([]manager.Package(nil), m.packages...), extra...)
			sort.SliceStable(base, func(i, j int) bool { return base[i].Name < base[j].Name })
		}
	}
	return base
}

func (m *model) applyFilter() {
	m.filtered = filterPackages(m.allPackages(), m.filter)
	if m.pCursor >= len(m.filtered) {
		m.pCursor = len(m.filtered) - 1
	}
	if m.pCursor < 0 {
		m.pCursor = 0
	}
}

func (m *model) setUpdates(pkgs []manager.Package) {
	m.allUpdates = pkgs
	m.applyUpdateFilter()
}

// applyUpdateFilter keeps the order of allUpdates, which is sorted by security.
func (m *model) applyUpdateFilter() {
	m.updates = filterPackages(m.allUpdates, m.updFilter)
	m.updCursor = clamp(m.updCursor, 0, maxInt(0, len(m.updates)-1))
}

// extraSecurityPackages returns affected lockfile dependencies that the
// manager's direct listing does not include, so they are selectable in
// Packages and their Details can show the dependency path.
func (m model) extraSecurityPackages(managerKey string) []manager.Package {
	if len(m.secReports[managerKey].Findings) == 0 {
		return nil
	}
	installed := make(map[string]bool, len(m.packages))
	for _, p := range m.packages {
		installed[p.Name] = true
	}
	seen := make(map[string]bool)
	var out []manager.Package
	for _, f := range m.secReports[managerKey].Findings {
		if installed[f.Package] || seen[f.Package] {
			continue
		}
		seen[f.Package] = true
		out = append(out, manager.Package{Name: f.Package, Version: f.Version})
	}
	return out
}

func (m *model) setDetails(title, text string) {
	if title == "" {
		title = "Details"
	}
	m.runDone = false
	m.detailsTitle = title
	m.detailsRaw = strings.ReplaceAll(stripANSI(text), "\t", "    ")
	m.refreshDetails()
	m.details.GotoTop()
}

func (m *model) refreshDetails() {
	m.details.SetContent(wrapDetails(m.detailsRaw, m.details.Width))
}

func (m *model) ensureSpin() tea.Cmd {
	if m.spinning {
		return nil
	}
	m.spinning = true
	return m.spin.Tick
}

// startPackages reloads the package list of the current manager. When quiet is
// false the status bar announces the refresh.
func (m *model) startPackages(quiet bool) tea.Cmd {
	mgr, ok := m.currentManager()
	if !ok || !m.canRun(mgr) {
		return nil
	}
	cached, hit := m.pkgCache[mgr.Key()]
	m.packages = cached
	m.pkgCached = hit
	m.applyFilter()
	m.pCursor = 0
	m.loadPkgs = true
	if !quiet {
		m.status = "refreshing packages…"
		m.statusErr = false
		m.statusWarn = false
	}
	m.pkgSeq++
	return tea.Batch(m.ensureSpin(), listCmd(mgr, m.pkgSeq))
}

// startUpdates loads the current manager's updates. With force the cache entry
// is discarded; otherwise a cached list is used immediately.
func (m *model) startUpdates(force bool) tea.Cmd {
	mgr, ok := m.currentManager()
	if !ok || !m.canRun(mgr) {
		return nil
	}
	key := mgr.Key()
	m.updatesErr = ""
	if len(mgr.Outdated) == 0 {
		m.setUpdates(nil)
		m.updCursor = 0
		m.loadUpdates = false
		return nil
	}
	m.updSel = ""
	if force {
		if u, ok := m.currentUpdate(); ok {
			m.updSel, m.updIdx = u.Name, m.updCursor // keep the selection across the refresh
		}
		delete(m.updatesCache, key)
		delete(m.updatesFailed, key)
	} else if cached, ok := m.updatesCache[key]; ok {
		m.setUpdates(cached)
		m.updCursor = 0
		m.loadUpdates = false
		return nil
	}
	delete(m.updatesFailed, key) // retrying: back to "pending"
	m.setUpdates(nil)
	m.updCursor = 0
	m.loadUpdates = true
	return tea.Batch(m.ensureSpin(), updatesCmd(mgr, m.nextUpdSeq(key)))
}

func (m *model) managerChanged() tea.Cmd {
	m.infoPkg = ""
	m.loadInfo = false
	m.loadDeps = false
	m.depsSeq++
	m.loadClean = false
	m.pkgCached = false
	m.cleanSeq++
	m.holdRunOutput = false
	if m.filter != "" {
		m.filter = ""
		m.input.SetValue("")
	}
	m.updFilter = ""
	m.clearMarks()
	if m.preview != previewNone { // it belongs to the previous manager
		m.endPreview()
		m.confirm = confirmNone
	}
	if m.confirm == confirmCustom {
		m.custom, m.confirm = nil, confirmNone
	}
	if !m.running {
		m.setDetails("Details", "")
	}
	mgr, ok := m.currentManager()
	if !ok {
		m.packages = nil
		m.filtered = nil
		m.setUpdates(nil)
		m.loadPkgs = false
		m.loadUpdates = false
		if !m.running {
			m.setDetails("Details", m.emptyManagersText())
		}
		return nil
	}
	if m.blockManager(mgr) {
		return nil
	}
	pkgs := m.startPackages(false)
	if m.pkgCached {
		pkgs = tea.Batch(pkgs, m.packageChanged())
	}
	updates := m.startUpdates(false)
	sec := m.securityScan(mgr, m.allUpdates)
	return tea.Batch(pkgs, updates, sec)
}

// packageChanged loads information for the newly selected package. While a
// mutation is running the Details panel keeps the live output.
func (m *model) packageChanged() tea.Cmd {
	pkg, ok := m.currentPackage()
	if !ok || (m.confirm != confirmNone && (len(m.confirmNames) > 0 || m.preview != previewNone || m.confirm == confirmCustom)) {
		return nil // Details shows what is being confirmed
	}
	if m.running {
		m.status = "running…"
		m.statusErr = false
		m.statusWarn = false
		return nil
	}
	mgr, ok := m.currentManager()
	if !ok || !m.canRun(mgr) {
		return nil
	}
	return m.loadInfoFor(mgr, pkg.Name, "Details")
}

// updateInfo loads information for the selected update. While a mutation is
// running the Details panel keeps the live output.
func (m *model) updateInfo() tea.Cmd {
	if m.running {
		m.status = "running…"
		m.statusErr = false
		m.statusWarn = false
		return nil
	}
	pkg, ok := m.currentUpdate()
	if !ok {
		m.status = "no update selected"
		m.statusErr = true
		m.statusWarn = false
		return nil
	}
	mgr, ok := m.currentManager()
	if !ok {
		return nil
	}
	return m.loadInfoFor(mgr, pkg.Name, "Details: "+pkg.Name)
}

// infoIfChanged loads info when filtering moved the selection to another
// package. old is the name selected before the filter was applied.
func (m *model) infoIfChanged(old string) tea.Cmd {
	pkg, ok := m.currentPackage()
	if !ok || pkg.Name == old {
		return nil
	}
	return m.packageChanged()
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "error"
}

func failureReport(skipped []string, failed map[string]string) string {
	lines := make([]string, 0, len(skipped))
	for _, name := range skipped {
		lines = append(lines, name+": "+failed[name])
	}
	return strings.Join(lines, "\n")
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
