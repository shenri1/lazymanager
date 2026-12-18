package manager

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Manager describes one package manager. Every supported manager is a value in
// Table; behaviour comes from the fields, not from a per-manager type.
type Manager struct {
	Name        string
	Kind        string
	Bin         string
	Sudo        bool
	Env         []string // extra environment; preserved through sudo
	Scope       string   // installation scope ("user", "system"); empty = single installation
	List        []string
	Search      []string
	Install     []string
	Remove      []string
	Upgrade     []string
	UpgradeAll  []string
	Info        []string
	Detect      []string
	Outdated    []string
	OutdatedCol int
	OutdatedOK  []int

	// ParseUpdates reads Outdated's stdout; nil = ParseOutdated with OutdatedCol.
	ParseUpdates func(string) ([]Package, error)
	// UpgradeLatest replaces Upgrade for pending updates when Upgrade stays
	// within the manifest range. LatestSuffix is appended to each name.
	UpgradeLatest []string
	LatestSuffix  string

	// UpgradeOutdated: no native upgrade-all; Upgrade gets the outdated names.
	UpgradeOutdated bool
	// ListPackages overrides List when packages come from project files
	// instead of an installed-package listing (makepkg).
	ListPackages func(Manager) ([]Package, error)
	// MissingDeps returns required project dependencies that are not installed.
	MissingDeps func(Manager) ([]string, error)
	// Build builds and installs the project package. It must run without a sudo
	// prefix (makepkg calls sudo itself), but its manager may still ask for sudo
	// credentials beforehand.
	Build []string
	// Requires lists extra binaries that must be available in addition to Bin.
	Requires []string
	// Simulate takes the place of "-y" in an upgrade command to preview it
	// without changing the system. Empty = no preview.
	Simulate     string
	SimulateRoot bool // the simulation needs root

	Dir     string // project kind: directory the commands run in
	Note    string // shown next to the name, e.g. "system python"
	Missing bool   // project manager detected but its binary is not installed
}

type Package struct {
	Name    string
	Version string
}

// Key identifies one manager instance. Project managers are unique per
// directory, so the same manager can appear more than once in a monorepo.
func (m Manager) Key() string {
	if m.Dir == "" {
		return m.Name
	}
	return m.Name + "\x00" + m.Dir
}

// lookPath is a variable so tests can stub executable discovery.
var lookPath = exec.LookPath

// jsLockfiles are the lockfiles that mean npm should not also be offered.
var jsLockfiles = []string{"pnpm-lock.yaml", "yarn.lock", "bun.lockb", "bun.lock"}

// Detect returns available system managers followed by applicable project
// managers. A project manager applies when one of its Detect files exists in
// cwd or a parent of it (see searchDirs) and its binary is available. Dir is
// the nearest such directory.
func Detect(cwd string) []Manager {
	var found []Manager
	dirs := searchDirs(cwd)
	// Chain-wide: in workspaces the lockfile sits above the member's manifest.
	inChain := func(names []string) bool {
		return slices.ContainsFunc(dirs, func(d string) bool { return anyFileExists(d, names) })
	}
	for _, m := range Table {
		if m.Kind == "project" {
			if m.Name == "npm" && inChain(jsLockfiles) {
				continue
			}
			if m.Name == "pip" && inChain([]string{"uv.lock", "poetry.lock"}) {
				continue
			}
			i := slices.IndexFunc(dirs, func(d string) bool { return anyFileExists(d, m.Detect) })
			if i < 0 {
				continue
			}
			m.Dir = dirs[i]
			if rel, err := filepath.Rel(cwd, m.Dir); err == nil && rel != "." {
				m.Note = rel
			}
		}
		if m.Scope != "" && !scopeAvailable(m.Scope) {
			continue
		}
		if m.Name == "pip" {
			var ok bool
			if m, ok = withPython(m); !ok {
				continue
			}
		} else if !binsAvailable(m) {
			continue
		}
		found = append(found, m)
	}
	return found
}

// searchDirs lists cwd and its parents up to the git repository root or $HOME.
// Outside both, only cwd is searched, so a stray manifest in /tmp or / is
// never picked up.
func searchDirs(cwd string) []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	for d := filepath.Clean(cwd); ; d = filepath.Dir(d) {
		dirs = append(dirs, d)
		if d == home || fileExists(filepath.Join(d, ".git")) {
			return dirs
		}
		if filepath.Dir(d) == d {
			return dirs[:1]
		}
	}
}

// withPython points pip's commands at the project's .venv when there is one,
// otherwise at the system python3 or python. "-m pip" works where no "pip"
// executable exists.
func withPython(m Manager) (Manager, bool) {
	py := filepath.Join(m.Dir, ".venv", "bin", "python")
	if !fileExists(py) {
		py = ""
		for _, name := range []string{"python3", "python"} {
			if _, err := lookPath(name); err == nil {
				py = name
				break
			}
		}
		if py == "" {
			return m, false
		}
		m.Note = strings.TrimPrefix(m.Note+", system python", ", ")
	}
	m.Bin = py
	// Clone: the slices are shared with Table.
	for _, argv := range []*[]string{&m.List, &m.Search, &m.Install, &m.Remove, &m.Upgrade, &m.Info, &m.Outdated} {
		*argv = slices.Clone(*argv)
		(*argv)[0] = py
	}
	return m, true
}

// latestAction returns the action and names that upgrade to the listed
// version, even outside the manifest range. It applies only when every name has
// a pending update: this form would add any other name as a direct dependency.
func (m Manager) latestAction(names []string, pending []Package) ([]string, []string, bool) {
	if len(m.UpgradeLatest) == 0 || len(names) == 0 {
		return nil, nil, false
	}
	targets := make([]string, 0, len(names))
	for _, name := range names {
		if !slices.ContainsFunc(pending, func(p Package) bool { return p.Name == name }) {
			return nil, nil, false
		}
		targets = append(targets, name+m.LatestSuffix)
	}
	return m.UpgradeLatest, targets, true
}

// UpgradeCmd upgrades names, given the pending updates.
func (m Manager) UpgradeCmd(names []string, pending []Package) *exec.Cmd {
	if action, targets, ok := m.latestAction(names, pending); ok {
		return m.MultiCmd(action, targets)
	}
	return m.MultiCmd(m.Upgrade, names)
}

// UpgradeAllArgv is the command that upgrades everything, given the pending
// updates. nil = nothing to run.
func (m Manager) UpgradeAllArgv(outdated []Package) []string {
	if !m.UpgradeOutdated {
		names := make([]string, 0, len(outdated))
		for _, p := range outdated {
			if !strings.HasPrefix(p.Name, "-") {
				names = append(names, p.Name)
			}
		}
		if action, targets, ok := m.latestAction(names, outdated); ok {
			return append(slices.Clone(action), targets...)
		}
		return m.UpgradeAll
	}
	if len(outdated) == 0 {
		return nil
	}
	argv := slices.Clone(m.Upgrade)
	for _, p := range outdated {
		if !strings.HasPrefix(p.Name, "-") { // names come from command output
			argv = append(argv, p.Name)
		}
	}
	return argv
}

func binsAvailable(m Manager) bool {
	for _, bin := range append([]string{m.Bin}, m.Requires...) {
		if _, err := lookPath(bin); err != nil {
			return false
		}
	}
	return true
}

func anyFileExists(dir string, names []string) bool {
	for _, name := range names {
		if fileExists(filepath.Join(dir, name)) {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// scopeAvailable reports whether a manager's installation scope exists. Only
// flatpak has an optional scope: its user installation may never have been set
// up, while the system installation exists wherever flatpak itself does.
func scopeAvailable(scope string) bool {
	if scope != "user" {
		return true
	}
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return fileExists(filepath.Join(dir, "flatpak"))
}

func NeedsSudo(m Manager) bool {
	return m.Sudo && os.Geteuid() != 0
}

// Cmd builds the command for an action. action[0] is the program (it may
// differ from Bin, e.g. apt lists via dpkg-query). Mutating actions are
// prefixed with sudo when the manager asks for it and we are not root. The
// prefix is non-interactive (-n); the password, when needed, is obtained by
// the TUI beforehand through SudoAuth.
func (m Manager) Cmd(mutate bool, action []string, args ...string) *exec.Cmd {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			c := exec.Command("false")
			c.Err = fmt.Errorf("refusing argument starting with '-': %q", a)
			return c
		}
	}
	argv := append(append([]string{}, action...), args...)
	return m.command(mutate, argv)
}

// repeatedFlags take one value each, so they are repeated for every package.
var repeatedFlags = []string{"-p", "--upgrade-package", "-droprequire"}

func (m Manager) MultiCmd(action, names []string) *exec.Cmd {
	n := len(action)
	if n == 0 || !slices.Contains(repeatedFlags, action[n-1]) {
		return m.Cmd(true, action, names...)
	}
	argv := slices.Clone(action[:n-1])
	for _, name := range names {
		if strings.HasPrefix(name, "-") {
			return m.Cmd(true, action, name) // carries the refusal
		}
		argv = append(argv, action[n-1], name)
	}
	return m.command(true, argv)
}

// InstallVersionCmd pins an install to a specific version. The version comes
// from an advisory and is validated before use; ok is false when the manager
// cannot install a package at a chosen version.
func (m Manager) InstallVersionCmd(name, version string) (*exec.Cmd, bool) {
	if len(m.Install) == 0 || !ValidPackageName(name) || !ValidPackageName(version) {
		return nil, false
	}
	switch m.Name {
	case "pip", "uv":
		return m.Cmd(true, m.Install, name+"=="+version), true
	case "composer":
		return m.Cmd(true, m.Install, name+":"+version), true
	case "bundle":
		// bundle add only accepts the version through an option.
		argv := append(append([]string{}, m.Install...), name, "--version", version)
		return m.command(true, argv), true
	default:
		return m.Cmd(true, m.Install, name+"@"+version), true
	}
}

func (m Manager) command(mutate bool, argv []string) *exec.Cmd {
	sudo := mutate && NeedsSudo(m)
	if sudo {
		prefix := []string{"sudo", "-n"}
		if len(m.Env) > 0 {
			// sudo resets the environment, so pass the variables through env(1).
			prefix = append(prefix, "env")
			prefix = append(prefix, m.Env...)
		}
		argv = append(prefix, argv...)
	}
	c := exec.Command(argv[0], argv[1:]...)
	if len(m.Env) > 0 && !sudo {
		c.Env = append(os.Environ(), m.Env...)
	}
	c.Dir = m.Dir
	return c
}

// BuildCmd returns the project build command. It never gets a sudo prefix:
// makepkg calls sudo itself when installing the built package.
func (m Manager) BuildCmd() *exec.Cmd {
	return m.Cmd(false, m.Build)
}

func HaveSudo() bool {
	_, err := lookPath("sudo")
	return err == nil
}

func SudoCached() bool {
	return exec.Command("sudo", "-n", "true").Run() == nil
}

// SudoAuth validates password and caches the sudo credentials. The password goes
// through stdin, never argv. The error carries sudo's own message.
func SudoAuth(password string) error {
	c := exec.Command("sudo", "-S", "-v", "-p", "")
	c.Stdin = strings.NewReader(password + "\n")
	var stderr strings.Builder
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("sudo: %s", msg)
	}
	return nil
}

func (m Manager) Installed() ([]Package, error) {
	if m.ListPackages != nil {
		pkgs, err := m.ListPackages(m)
		if err != nil {
			return nil, err
		}
		sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Name < pkgs[j].Name })
		return pkgs, nil
	}
	out, err := Run(m.Cmd(false, m.List))
	if err != nil {
		return nil, fmt.Errorf("%w\n%s", err, out)
	}
	pkgs := ParseList(out)
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Name < pkgs[j].Name })
	return pkgs, nil
}

func (m Manager) Updates() ([]Package, error) {
	if len(m.Outdated) == 0 {
		return nil, fmt.Errorf("%s does not support updates", m.Name)
	}
	// stdout only: warnings on stderr would break the JSON parsers.
	raw, err := m.Cmd(false, m.Outdated).Output()
	out := Sanitize(string(raw))
	var stderr string
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		stderr = Sanitize(string(ee.Stderr))
		if slices.Contains(m.OutdatedOK, ee.ExitCode()) && strings.TrimSpace(out) == "" {
			return nil, nil
		}
	} else if err != nil {
		return nil, err
	}
	parse := m.ParseUpdates
	if parse == nil {
		parse = func(s string) ([]Package, error) { return ParseOutdated(s, m.OutdatedCol), nil }
	}
	if err != nil && m.Name == "cargo" && strings.Contains(stderr, "no such") {
		return nil, errors.New("cargo-outdated is not installed: cargo install cargo-outdated")
	}
	pkgs, perr := parse(out)
	// Some commands (notably "npm outdated") exit non-zero when updates exist,
	// so a failure is only real when nothing could be parsed.
	if err != nil && (perr != nil || len(pkgs) == 0) {
		return nil, fmt.Errorf("%w\n%s%s", err, stderr, out)
	}
	if perr != nil {
		return nil, perr
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Name < pkgs[j].Name })
	return pkgs, nil
}

// ansiEscape matches ANSI escape sequences: CSI, OSC (BEL or ST terminated),
// and two-byte escapes.
var ansiEscape = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-_])`)

// Sanitize strips escape sequences and control characters (except \n and \t)
// from untrusted program output so it cannot drive the terminal.
func Sanitize(s string) string {
	s = ansiEscape.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		// RuneError: invalid byte (e.g. a lone 0x9b, a C1 CSI some terminals honor).
		if r == utf8.RuneError || (r != '\n' && r != '\t' && unicode.IsControl(r)) {
			return -1
		}
		return r
	}, s)
}

// Run returns sanitized stdout, plus stderr when the command fails, so errors
// say why. Output is untrusted (package descriptions come from the internet).
func Run(c *exec.Cmd) (string, error) {
	out, err := c.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		out = append(out, ee.Stderr...)
	}
	return Sanitize(string(out)), err
}
