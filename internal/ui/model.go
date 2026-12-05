package ui

import (
	"context"
	"fmt"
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

type promptKind int

const (
	promptNone promptKind = iota
	promptFilter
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
)

const everythingUpToDate = "everything is up to date"

type model struct {
	cfg    config.Config
	styles styles
	keys   keymap

	cwd      string
	managers []manager.Manager
	mCursor  int

	packages []manager.Package
	filtered []manager.Package
	pCursor  int
	filter   string

	updates      []manager.Package
	updCursor    int
	updatesCache map[string][]manager.Package
	updatesErr   string
	updateWarned map[string]bool
	loadUpdates  bool
	installed    map[string]map[string]bool // manager -> installed names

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

	input          textinput.Model
	prompt         promptKind
	confirm        confirmKind
	confirmAt      string
	confirmVersion string // safe version chosen from an advisory
	confirmDeps    []string
	confirmTargets []manager.Manager
	confirmSkipped []string // managers left out of A because their update listing failed
	confirmInstall []step   // install waiting for confirmation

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
	seq     int // request id; stale responses are dropped
	pkgs    []manager.Package
	err     error
}

type updatesMsg struct {
	manager string
	seq     int // request id (per manager); stale responses are dropped
	pkgs    []manager.Package
	err     error
}

type securityMsg struct {
	manager string
	seq     int
	report  security.Report
	recent  map[string]string
	err     error
}

type missingDepsMsg struct {
	manager string
	seq     int // request id; stale responses are dropped
	deps    []string
	err     error
}

type infoMsg struct {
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
	Theme    theme.Theme
	Config   config.Config
	Warnings []string
	NoColor  bool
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

	m := model{
		cfg:          o.Config,
		styles:       newStyles(o.Theme, o.Config.GUI.SelectionStyle, o.Config.GUI.NerdFonts, o.NoColor, o.Config.Theme.PaintBackground),
		keys:         newKeymap(o.Config.Keybinding),
		cwd:          cwd,
		managers:     managers,
		details:      viewport.New(0, 0),
		detailsTitle: "Details",
		sudoInput:    sudoIn,
		spin:         sp,
		input:        in,
		updatesCache: make(map[string][]manager.Package),
		updateWarned: make(map[string]bool),
		installed:    make(map[string]map[string]bool),
		secReports:   make(map[string]security.Report),
		secRecent:    make(map[string]map[string]string),
		secSeq:       make(map[string]int),
		search:       newSearchState(),
	}
	if len(o.Warnings) > 0 {
		m.status = strings.Join(o.Warnings, " · ")
		m.statusWarn = true
	}
	if len(managers) == 0 {
		m.setDetails("Details", "no package managers detected")
		return m
	}
	m.loadPkgs = true
	mgr, ok := m.currentManager()
	if ok && len(mgr.Outdated) > 0 {
		m.loadUpdates = true
	}
	m.spinning = m.loadPkgs || m.loadUpdates
	return m
}

func (m model) Init() tea.Cmd {
	var cmds []tea.Cmd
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
	for _, mgr := range m.managers {
		if mgr.Kind != "system" || len(mgr.Outdated) == 0 {
			continue
		}
		if hasCur && mgr.Name == cur.Name {
			continue
		}
		cmds = append(cmds, updatesCmd(mgr, 0))
	}
	// Security checks run in the background for every ecosystem manager.
	for _, mgr := range m.managers {
		if _, ok := security.EcosystemFor(mgr.Name); ok {
			cmds = append(cmds, m.securityScan(mgr, nil))
		}
	}
	return tea.Batch(cmds...)
}

func listCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		pkgs, err := mgr.Installed()
		return packagesMsg{manager: mgr.Name, seq: seq, pkgs: pkgs, err: err}
	}
}

func updatesCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		pkgs, err := mgr.Updates()
		return updatesMsg{manager: mgr.Name, seq: seq, pkgs: pkgs, err: err}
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
			return securityMsg{manager: mgr.Name, seq: seq, err: listErr}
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
		return securityMsg{manager: mgr.Name, seq: seq, report: report, recent: recent, err: err}
	}
}

// securityScan starts a background check for a manager and returns its request
// id command. A disabled security check returns nil.
func (m model) securityScan(mgr manager.Manager, updates []manager.Package) tea.Cmd {
	if !m.cfg.Security.Enabled {
		return nil
	}
	if _, ok := security.EcosystemFor(mgr.Name); !ok {
		return nil
	}
	m.secSeq[mgr.Name]++
	return securityScanCmd(mgr, updates, m.cfg.Security.MinReleaseAgeDays, m.secSeq[mgr.Name])
}

func missingDepsCmd(mgr manager.Manager, seq int) tea.Cmd {
	return func() tea.Msg {
		deps, err := mgr.MissingDeps(mgr)
		return missingDepsMsg{manager: mgr.Name, seq: seq, deps: deps, err: err}
	}
}

func (m *model) nextUpdSeq(name string) int {
	if m.updSeq == nil {
		m.updSeq = make(map[string]int)
	}
	m.updSeq[name]++
	return m.updSeq[name]
}

func infoCmd(mgr manager.Manager, pkg string) tea.Cmd {
	if len(mgr.Info) == 0 {
		return func() tea.Msg {
			return infoMsg{pkg: pkg, err: fmt.Errorf("%s does not support info", mgr.Name)}
		}
	}
	return func() tea.Msg {
		out, err := manager.Run(mgr.Cmd(false, mgr.Info, pkg))
		return infoMsg{pkg: pkg, text: out, err: err}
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
func (m model) updateRank(managerName string, p manager.Package) int {
	if advisory, ok := m.secReports[managerName].Worst(p.Name); ok {
		return advisory.Rank()
	}
	if m.secRecent[managerName][p.Name] == p.Version {
		return 4
	}
	return 3
}

func (m model) sortUpdates(managerName string, pkgs []manager.Package) []manager.Package {
	out := append([]manager.Package(nil), pkgs...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := m.updateRank(managerName, out[i]), m.updateRank(managerName, out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (m model) hasUpdate(managerName, name string) bool {
	if mgr, ok := m.currentManager(); ok && mgr.Name == managerName {
		for _, u := range m.updates {
			if u.Name == name {
				return true
			}
		}
	}
	for _, u := range m.updatesCache[managerName] {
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
		if _, bad := failed[mgr.Name]; bad {
			skipped = append(skipped, mgr.Name)
			continue
		}
		pkgs, known := cache[mgr.Name]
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
		parts = append(parts, fmt.Sprintf("%s (%d)", mgr.Name, len(cache[mgr.Name])))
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

func (m *model) applyFilter() {
	base := m.packages
	if mgr, ok := m.currentManager(); ok {
		if extra := m.extraSecurityPackages(mgr.Name); len(extra) > 0 {
			base = append(append([]manager.Package(nil), m.packages...), extra...)
			sort.SliceStable(base, func(i, j int) bool { return base[i].Name < base[j].Name })
		}
	}
	m.filtered = filterPackages(base, m.filter)
	if m.pCursor >= len(m.filtered) {
		m.pCursor = len(m.filtered) - 1
	}
	if m.pCursor < 0 {
		m.pCursor = 0
	}
}

// extraSecurityPackages returns affected lockfile dependencies that the
// manager's direct listing does not include, so they are selectable in
// Packages and their Details can show the dependency path.
func (m model) extraSecurityPackages(managerName string) []manager.Package {
	if len(m.secReports[managerName].Findings) == 0 {
		return nil
	}
	installed := make(map[string]bool, len(m.packages))
	for _, p := range m.packages {
		installed[p.Name] = true
	}
	seen := make(map[string]bool)
	var out []manager.Package
	for _, f := range m.secReports[managerName].Findings {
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
	if !ok {
		return nil
	}
	m.packages = nil
	m.filtered = nil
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
	if !ok {
		return nil
	}
	m.updatesErr = ""
	if len(mgr.Outdated) == 0 {
		m.updates = nil
		m.updCursor = 0
		m.loadUpdates = false
		return nil
	}
	m.updSel = ""
	if force {
		if u, ok := m.currentUpdate(); ok {
			m.updSel, m.updIdx = u.Name, m.updCursor // keep the selection across the refresh
		}
		delete(m.updatesCache, mgr.Name)
		delete(m.updatesFailed, mgr.Name)
	} else if cached, ok := m.updatesCache[mgr.Name]; ok {
		m.updates = cached
		m.updCursor = 0
		m.loadUpdates = false
		return nil
	}
	delete(m.updatesFailed, mgr.Name) // retrying: back to "pending"
	m.updates = nil
	m.updCursor = 0
	m.loadUpdates = true
	return tea.Batch(m.ensureSpin(), updatesCmd(mgr, m.nextUpdSeq(mgr.Name)))
}

func (m *model) managerChanged() tea.Cmd {
	m.infoPkg = ""
	m.loadInfo = false
	m.loadDeps = false
	m.depsSeq++
	m.holdRunOutput = false
	if m.filter != "" {
		m.filter = ""
		m.input.SetValue("")
	}
	if !m.running {
		m.setDetails("Details", "")
	}
	pkgs := m.startPackages(false)
	updates := m.startUpdates(false)
	var sec tea.Cmd
	if mgr, ok := m.currentManager(); ok {
		sec = m.securityScan(mgr, m.updates)
	}
	return tea.Batch(pkgs, updates, sec)
}

// packageChanged loads information for the newly selected package. While a
// mutation is running the Details panel keeps the live output.
func (m *model) packageChanged() tea.Cmd {
	pkg, ok := m.currentPackage()
	if !ok {
		return nil
	}
	if m.running {
		m.status = "running…"
		m.statusErr = false
		m.statusWarn = false
		return nil
	}
	m.holdRunOutput = false
	m.infoPkg = pkg.Name
	m.loadInfo = true
	m.setDetails("Details", "loading info…")
	return tea.Batch(m.ensureSpin(), infoCmd(m.managers[m.mCursor], pkg.Name))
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
	m.holdRunOutput = false
	m.infoPkg = pkg.Name
	m.loadInfo = true
	m.setDetails("Details: "+pkg.Name, "loading info…")
	return tea.Batch(m.ensureSpin(), infoCmd(mgr, pkg.Name))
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

// firstLine returns the first non-empty line of s, or "error" when there is none.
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
