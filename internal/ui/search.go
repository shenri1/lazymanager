package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

const (
	searchDebounce = 250 * time.Millisecond
	searchTimeout  = 10 * time.Second
	searchMinChars = 2
)

type searchState struct {
	open       bool
	global     bool
	registry   string
	results    []manager.SearchResult
	cursor     int
	marked     map[string]bool
	loading    bool
	err        string
	seq        int
	gen        int
	inputFocus bool
	cancel     context.CancelFunc
	cache      map[string][]manager.SearchResult
}

type searchDebounceMsg struct {
	gen int
}

type registrySearchMsg struct {
	registry string
	query    string
	seq      int
	results  []manager.SearchResult
	text     string
	fallback bool
	apiErr   error
	err      error
}

type installedMsg struct {
	manager string
	key     string
	pkgs    []manager.Package
	err     error
}

func newSearchState() searchState {
	return searchState{
		cache:  make(map[string][]manager.SearchResult),
		marked: make(map[string]bool),
	}
}

func (s *searchState) cancelSearch() {
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
}

func installedCmd(mgr manager.Manager) tea.Cmd {
	return func() tea.Msg {
		pkgs, err := mgr.Installed()
		return installedMsg{manager: mgr.Name, key: mgr.Key(), pkgs: pkgs, err: err}
	}
}

func registrySearchCmd(mgr manager.Manager, hasMgr bool, reg manager.Registry, registry, query string, seq int, ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		results, err := reg.Search(ctx, query)
		if err != nil {
			// A cancelled request belongs to an old query; do not fall back to
			// the CLI for it.
			if ctx.Err() == context.Canceled {
				return registrySearchMsg{registry: registry, query: query, seq: seq, err: err}
			}
			if hasMgr && len(mgr.Search) > 0 {
				out, cliErr := manager.Run(mgr.Cmd(false, mgr.Search, query))
				return registrySearchMsg{
					registry: registry,
					query:    query,
					seq:      seq,
					text:     out,
					fallback: true,
					apiErr:   err,
					err:      cliErr,
				}
			}
			return registrySearchMsg{registry: registry, query: query, seq: seq, err: err}
		}
		return registrySearchMsg{registry: registry, query: query, seq: seq, results: results}
	}
}

func searchCacheKey(registry, query string) string {
	return registry + "\x00" + strings.TrimSpace(query)
}

func searchPlaceholder(registry string) string {
	if registry == manager.RegistryGo {
		return "module path (go install)"
	}
	return "search " + registry + " (2+ chars)"
}

func (m *model) setInstalled(managerKey string, pkgs []manager.Package) {
	if m.installed == nil {
		m.installed = make(map[string]map[string]bool)
	}
	names := make(map[string]bool, len(pkgs))
	for _, p := range pkgs {
		names[p.Name] = true
	}
	m.installed[managerKey] = names
}

func (m model) searchInstalled(name string) bool {
	mgr, ok := m.registryManager(m.search.registry)
	if !ok {
		return false
	}
	return m.installed[mgr.Key()][name]
}

// registryManager returns the project manager that installs packages for a
// registry, preferring the manager currently selected in the UI.
func (m model) registryManager(registry string) (manager.Manager, bool) {
	if cur, ok := m.currentManager(); ok && m.canRun(cur) {
		if name, has := manager.RegistryNameFor(cur.Name); has && name == registry {
			return cur, true
		}
	}
	for _, mgr := range append(append([]manager.Manager{}, m.systemManagers...), m.projectManagers...) {
		if !m.canRun(mgr) {
			continue
		}
		if name, has := manager.RegistryNameFor(mgr.Name); has && name == registry {
			return mgr, true
		}
	}
	return manager.Manager{}, false
}

func (m model) preferredRegistry() string {
	if mgr, ok := m.currentManager(); ok {
		if name, has := manager.RegistryNameFor(mgr.Name); has {
			return name
		}
	}
	return manager.RegistryNPM
}

func (m *model) openSearch(global bool) tea.Cmd {
	if m.running || m.checkingSudo {
		m.status = "busy: " + m.runLabel + " still running"
		m.statusErr = true
		m.statusWarn = false
		return nil
	}
	registry := m.preferredRegistry()
	if !global {
		mgr, ok := m.currentManager()
		if !ok {
			return nil
		}
		name, has := manager.RegistryNameFor(mgr.Name)
		if !has {
			return nil
		}
		registry = name
	}
	if m.search.cache == nil {
		m.search = newSearchState()
	}
	m.search.cancelSearch()
	m.search.open = true
	m.search.global = global
	m.search.registry = registry
	m.search.results = nil
	m.search.cursor = 0
	m.search.marked = make(map[string]bool)
	m.search.loading = false
	m.search.err = ""
	m.search.gen++
	m.search.seq++
	m.search.inputFocus = true
	m.input.SetValue("")
	m.input.Placeholder = searchPlaceholder(registry)
	cmds := []tea.Cmd{m.input.Focus()}
	if mgr, ok := m.registryManager(registry); ok && m.canRun(mgr) {
		if _, known := m.installed[mgr.Key()]; !known {
			cmds = append(cmds, installedCmd(mgr))
		}
	}
	return tea.Batch(cmds...)
}

func (m *model) closeSearch() {
	m.search.cancelSearch()
	m.search.open = false
	m.search.loading = false
	m.search.gen++
	m.search.seq++
	m.input.Blur()
}

func (m model) debounceSearch() tea.Cmd {
	gen := m.search.gen
	return tea.Tick(searchDebounce, func(time.Time) tea.Msg {
		return searchDebounceMsg{gen: gen}
	})
}

func (m *model) launchSearch() tea.Cmd {
	query := strings.TrimSpace(m.input.Value())
	m.search.err = ""
	if len(query) < searchMinChars {
		m.search.cancelSearch()
		m.search.seq++
		m.search.results = nil
		m.search.loading = false
		m.search.cursor = 0
		return nil
	}
	if m.search.registry == manager.RegistryGo {
		// No registry to query; the typed path is used by "i".
		m.search.cancelSearch()
		m.search.seq++
		m.search.results = nil
		m.search.loading = false
		m.search.cursor = 0
		return nil
	}
	reg, ok := manager.RegistryByName(m.search.registry)
	if !ok {
		m.search.err = "search is not supported for " + m.search.registry
		return nil
	}
	key := searchCacheKey(m.search.registry, query)
	if cached, ok := m.search.cache[key]; ok {
		m.search.cancelSearch()
		m.search.seq++
		m.search.results = cached
		m.search.loading = false
		m.search.cursor = 0
		return nil
	}
	m.search.cancelSearch()
	m.search.seq++
	seq := m.search.seq
	ctx, cancel := context.WithTimeout(context.Background(), searchTimeout)
	m.search.cancel = cancel
	m.search.loading = true
	m.search.results = nil
	m.search.cursor = 0
	mgr, hasMgr := m.registryManager(m.search.registry)
	return tea.Batch(m.ensureSpin(), registrySearchCmd(mgr, hasMgr, reg, m.search.registry, query, seq, ctx))
}

func (m *model) cycleRegistry(dir int) tea.Cmd {
	names := manager.RegistryNames()
	idx := 0
	for i, name := range names {
		if name == m.search.registry {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(names)) % len(names)
	m.search.registry = names[idx]
	m.search.cancelSearch()
	m.search.gen++
	m.search.seq++
	m.search.results = nil
	m.search.cursor = 0
	m.search.marked = make(map[string]bool)
	m.search.loading = false
	m.search.err = ""
	m.input.Placeholder = searchPlaceholder(m.search.registry)
	var cmds []tea.Cmd
	if mgr, ok := m.registryManager(m.search.registry); ok && m.canRun(mgr) {
		if _, known := m.installed[mgr.Key()]; !known {
			cmds = append(cmds, installedCmd(mgr))
		}
	}
	if len(strings.TrimSpace(m.input.Value())) >= searchMinChars {
		cmds = append(cmds, m.launchSearch())
	}
	return tea.Batch(cmds...)
}

func (m model) currentSearchResult() (manager.SearchResult, bool) {
	if m.search.cursor < 0 || m.search.cursor >= len(m.search.results) {
		return manager.SearchResult{}, false
	}
	return m.search.results[m.search.cursor], true
}

func (m model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "esc":
		m.closeSearch()
		return m, nil
	case "tab":
		m.search.inputFocus = !m.search.inputFocus
		if m.search.inputFocus {
			return m, m.input.Focus()
		}
		m.input.Blur()
		return m, nil
	case "enter":
		return m.showSearchDetails()
	case "left":
		if !m.search.inputFocus {
			return m, m.cycleRegistry(-1)
		}
	case "right":
		if !m.search.inputFocus {
			return m, m.cycleRegistry(1)
		}
	case "up":
		return m.moveSearch(-1)
	case "down":
		return m.moveSearch(1)
	case "pgup":
		return m.moveSearch(-m.searchPageSize())
	case "pgdown":
		return m.moveSearch(m.searchPageSize())
	case "j":
		if !m.search.inputFocus {
			return m.moveSearch(1)
		}
	case "k":
		if !m.search.inputFocus {
			return m.moveSearch(-1)
		}
	case "g":
		if !m.search.inputFocus {
			m.search.cursor = 0
			return m, nil
		}
	case "G":
		if !m.search.inputFocus {
			if len(m.search.results) > 0 {
				m.search.cursor = len(m.search.results) - 1
			}
			return m, nil
		}
	case "/":
		if !m.search.inputFocus {
			m.search.inputFocus = true
			return m, m.input.Focus()
		}
	case " ":
		if !m.search.inputFocus {
			return m.toggleSearchMark()
		}
	case "i":
		if !m.search.inputFocus {
			return m.installSearchResults()
		}
	}
	if !m.search.inputFocus {
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.search.gen++
	m.search.cancelSearch()
	m.search.seq++
	m.search.results = nil
	m.search.cursor = 0
	m.search.marked = make(map[string]bool)
	m.search.loading = false
	m.search.err = ""
	if len(strings.TrimSpace(m.input.Value())) < searchMinChars {
		return m, cmd
	}
	return m, tea.Batch(cmd, m.debounceSearch())
}

func (m model) moveSearch(n int) (tea.Model, tea.Cmd) {
	if len(m.search.results) == 0 {
		return m, nil
	}
	m.search.cursor = clamp(m.search.cursor+n, 0, len(m.search.results)-1)
	return m, nil
}

func (m model) searchPageSize() int {
	visible := m.searchVisible()
	if visible < 1 {
		return 1
	}
	return visible
}

func (m model) showSearchDetails() (tea.Model, tea.Cmd) {
	r, ok := m.currentSearchResult()
	if !ok {
		m.status = "no search result selected"
		m.statusErr = true
		return m, nil
	}
	m.searchQuery = r.Name
	m.closeSearch()
	m.focus = focusDetails
	m.setDetails("Details: "+r.Name, m.searchResultText(r))
	return m, nil
}

func (m model) searchResultText(r manager.SearchResult) string {
	installed := "no"
	if m.searchInstalled(r.Name) {
		installed = "yes"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Name: %s\n", r.Name)
	if r.Version != "" {
		fmt.Fprintf(&b, "Version: %s\n", r.Version)
	}
	fmt.Fprintf(&b, "Registry: %s\n", m.search.registry)
	fmt.Fprintf(&b, "Downloads: %d\n", r.Downloads)
	fmt.Fprintf(&b, "Installed: %s\n", installed)
	if r.Description != "" {
		b.WriteString("\n")
		b.WriteString(r.Description)
		b.WriteString("\n")
	}
	return b.String()
}

func (m model) toggleSearchMark() (tea.Model, tea.Cmd) {
	r, ok := m.currentSearchResult()
	if !ok {
		return m, nil
	}
	if m.search.marked == nil {
		m.search.marked = make(map[string]bool)
	}
	if m.search.marked[r.Name] {
		delete(m.search.marked, r.Name)
	} else {
		m.search.marked[r.Name] = true
	}
	return m, nil
}

func (m model) searchMarkedNames() []string {
	var names []string
	for _, r := range m.search.results {
		if m.search.marked[r.Name] {
			names = append(names, r.Name)
		}
	}
	return names
}

func (m model) installSearchResults() (tea.Model, tea.Cmd) {
	names := m.searchMarkedNames()
	if len(names) == 0 {
		if r, ok := m.currentSearchResult(); ok {
			names = []string{r.Name}
		} else if m.search.registry == manager.RegistryGo {
			if q := strings.TrimSpace(m.input.Value()); q != "" {
				names = []string{q}
			}
		}
	}
	if len(names) == 0 {
		m.status = "no search result selected"
		m.statusErr = true
		return m, nil
	}
	for _, name := range names {
		if !manager.ValidPackageName(name) {
			m.status = "invalid package name: " + name
			m.statusErr = true
			return m, nil
		}
	}
	var steps []step
	if !m.search.global {
		if mgr, ok := m.registryManager(m.search.registry); ok && mgr.Kind == "project" && len(mgr.Install) > 0 {
			steps = []step{{mgr: mgr, cmd: mgr.Cmd(true, mgr.Install, names...)}}
		}
	}
	if len(steps) == 0 {
		cmds, ok := manager.GlobalInstallCommands(m.search.registry, names...)
		if !ok {
			m.status = "cannot install " + strings.Join(names, ", ") + " globally: " + manager.GlobalInstallHint(m.search.registry) + " not found"
			m.statusErr = true
			return m, nil
		}
		for _, c := range cmds {
			steps = append(steps, step{mgr: manager.Manager{Name: c.Args[0], Bin: c.Args[0]}, cmd: c})
		}
	}
	m.confirm = confirmInstall
	m.confirmAt = strings.Join(names, ", ")
	m.confirmInstall = steps
	m.closeSearch()
	return m, nil
}

func (m model) searchVisible() int {
	bodyMax := maxInt(1, m.height-2)
	if bodyMax > 24 {
		bodyMax = 24
	}
	return maxInt(1, bodyMax-4)
}

func (m model) searchView() string {
	w := minInt(110, m.width-4)
	if w < 10 {
		w = maxInt(1, m.width-4)
	}
	bodyMax := maxInt(1, m.height-2)
	if bodyMax > 24 {
		bodyMax = 24
	}
	visible := maxInt(1, bodyMax-4)

	title := "Search " + m.search.registry
	if m.search.loading {
		title = m.spin.View() + " " + title
	}
	if len(m.search.results) > 0 {
		title = fmt.Sprintf("%s (%d)", title, len(m.search.results))
	}
	if marked := len(m.searchMarkedNames()); marked > 0 {
		title = fmt.Sprintf("%s · %d marked", title, marked)
	}
	if !m.search.inputFocus {
		title += " · results"
	}

	query := strings.TrimSpace(m.input.Value())
	status := ""
	switch {
	case m.search.err != "":
		status = m.styles.err.Render(fit(m.search.err, w))
	case m.search.loading:
		status = m.styles.dim.Render(fit("searching…", w))
	case len(query) < searchMinChars:
		status = m.styles.dim.Render(fit(fmt.Sprintf("type at least %d characters", searchMinChars), w))
	case m.search.registry == manager.RegistryGo:
		status = m.styles.dim.Render(fit("no Go search API — type a module path and press i", w))
	case len(m.search.results) == 0:
		status = m.styles.dim.Render(fit("no results", w))
	default:
		status = m.styles.dim.Render(fit(fmt.Sprintf("%d results", len(m.search.results)), w))
	}

	lines := []string{m.styles.title.Render(fit(title, w)), fit(m.input.View(), w), status}
	start := scrollStart(m.search.cursor, len(m.search.results), visible)
	end := minInt(start+visible, len(m.search.results))
	for i := start; i < end; i++ {
		r := m.search.results[i]
		text := r.Name
		if r.Version != "" {
			text += "  " + r.Version
		}
		if desc := strings.Join(strings.Fields(r.Description), " "); desc != "" {
			text += "  " + desc
		}
		if m.searchInstalled(r.Name) {
			text = m.styles.icons.check + " " + text
		}
		if m.search.marked[r.Name] {
			text = "● " + text
		}
		lines = append(lines, m.listItem(text, i == m.search.cursor, true, w))
	}

	var hint string
	if m.search.inputFocus {
		hint = "type to search · tab results · enter details · esc close"
	} else {
		hint = fmt.Sprintf("%s move · space mark · ←/→ registry · enter details · i install · / edit · esc close", m.keys.hint(actUp, actDown))
	}
	lines = append(lines, m.styles.dim.Render(fit(hint, w)))
	for len(lines) < bodyMax {
		lines = append(lines, "")
	}
	if len(lines) > bodyMax {
		lines = lines[:bodyMax]
	}
	for i := range lines {
		lines[i] = fit(lines[i], w)
	}
	return m.styles.panelDim.Padding(0, 1).Render(strings.Join(lines, "\n"))
}
