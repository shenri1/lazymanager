package manager

import (
	"bufio"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	DefaultScanDepth   = 8
	DefaultScanFiles   = 20000
	DefaultScanTimeout = 5 * time.Second
)

// ScanOptions limits a repository scan so large monorepos cannot stall the UI.
type ScanOptions struct {
	MaxDepth int
	MaxFiles int
	Timeout  time.Duration
}

func DefaultScanOptions() ScanOptions {
	return ScanOptions{
		MaxDepth: DefaultScanDepth,
		MaxFiles: DefaultScanFiles,
		Timeout:  DefaultScanTimeout,
	}
}

func (o ScanOptions) withDefaults() ScanOptions {
	if o.MaxDepth <= 0 {
		o.MaxDepth = DefaultScanDepth
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = DefaultScanFiles
	}
	if o.Timeout <= 0 {
		o.Timeout = DefaultScanTimeout
	}
	return o
}

// ScanResult is the project manager list found in a repository. Notices are
// non-actionable hints, for example source files without a manifest.
type ScanResult struct {
	Managers  []Manager
	Notices   []string
	Truncated bool
	Err       error
}

// ignoredScanDirs is the fixed ignore list used outside git repositories.
var ignoredScanDirs = map[string]bool{
	".git":             true,
	".hg":              true,
	".svn":             true,
	".gradle":          true,
	".idea":            true,
	".vscode":          true,
	".cache":           true,
	".tox":             true,
	".mypy_cache":      true,
	".pytest_cache":    true,
	".ruff_cache":      true,
	".next":            true,
	".nuxt":            true,
	".svelte-kit":      true,
	"__pycache__":      true,
	"node_modules":     true,
	"bower_components": true,
	"vendor":           true,
	"target":           true,
	"dist":             true,
	"build":            true,
	"out":              true,
	".venv":            true,
	"venv":             true,
	"env":              true,
	"bin":              true,
	"obj":              true,
	"Pods":             true,
}

type languageHint struct {
	Language string
	Manifest string
	Managers []string
	Exts     []string
}

var languageHints = []languageHint{
	{"python", "requirements.txt/pyproject.toml", []string{"pip", "uv", "poetry"}, []string{".py"}},
	{"rust", "Cargo.toml", []string{"cargo"}, []string{".rs"}},
	{"go", "go.mod", []string{"go"}, []string{".go"}},
	{"ruby", "Gemfile", []string{"bundle"}, []string{".rb"}},
	{"php", "composer.json", []string{"composer"}, []string{".php"}},
	{"node", "package.json", []string{"npm", "pnpm", "yarn", "bun"}, []string{".js", ".jsx", ".ts", ".tsx"}},
}

// RepoRoot walks up from cwd to the nearest directory containing .git, like
// searchDirs, but reports where the repository starts.
func RepoRoot(cwd string) (string, bool) {
	home, _ := os.UserHomeDir()
	for d := filepath.Clean(cwd); ; d = filepath.Dir(d) {
		if fileExists(filepath.Join(d, ".git")) {
			return d, true
		}
		if d == home || filepath.Dir(d) == d {
			return "", false
		}
	}
}

// BroadDir reports whether cwd is the home, a filesystem root or a system
// directory: too large to scan unless the user asks for it.
func BroadDir(cwd string) bool {
	d := filepath.Clean(cwd)
	if filepath.Dir(d) == d {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && (d == filepath.Clean(home) || d == filepath.Dir(home)) {
		return true
	}
	switch filepath.ToSlash(d) {
	case "/etc", "/home", "/opt", "/usr", "/var":
		return true
	}
	return false
}

// InProject reports whether cwd is inside a project: in a git repository, or
// with a manifest in cwd or above it. The home directory never counts, neither
// for its own manifests nor as a dotfiles repository.
func InProject(cwd string) bool {
	if BroadDir(cwd) {
		return false
	}
	home, _ := os.UserHomeDir()
	home = filepath.Clean(home)
	if root, ok := RepoRoot(cwd); ok && root != home {
		return true
	}
	return slices.ContainsFunc(searchDirs(cwd), func(d string) bool {
		return d != home && slices.ContainsFunc(Table, func(m Manager) bool {
			return m.Kind == "project" && anyFileExists(d, m.Detect)
		})
	})
}

// ScanProjects finds project managers in every directory of the repository
// below cwd. It only reads file names; no package manager command is run.
func ScanProjects(cwd string, opts ScanOptions) ScanResult {
	opts = opts.withDefaults()
	root, inGit := RepoRoot(cwd)
	if home, err := os.UserHomeDir(); err == nil && root == filepath.Clean(home) {
		inGit = false // a dotfiles repository does not make ~ one project
	}
	if !inGit {
		root = filepath.Clean(cwd)
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()

	files, truncated, err := listFiles(ctx, root, inGit, opts)
	if ctx.Err() != nil {
		truncated = true
		err = nil
	}
	result := scanManifestFiles(root, files, opts)
	result.Truncated = result.Truncated || truncated
	result.Err = err
	return result
}

func listFiles(ctx context.Context, root string, inGit bool, opts ScanOptions) ([]string, bool, error) {
	if inGit {
		files, truncated, err := gitFiles(ctx, root, opts.MaxFiles)
		if err == nil || len(files) > 0 {
			return files, truncated, err
		}
		// git may be missing; fall back to a filesystem walk.
	}
	return walkFiles(ctx, root, opts)
}

// gitFiles uses git's own index and ignore rules, so node_modules, target,
// .venv and other ignored trees are never visited.
func gitFiles(ctx context.Context, root string, limit int) ([]string, bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", root, "ls-files", "--cached", "--others", "--exclude-standard")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	files := make([]string, 0, 1024)
	truncated := false
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		if len(files) >= limit {
			truncated = true
			_ = cmd.Process.Kill()
			break
		}
		files = append(files, scanner.Text())
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if truncated {
		return files, true, nil
	}
	if scanErr != nil {
		return files, false, scanErr
	}
	if ctx.Err() != nil {
		return files, true, nil
	}
	return files, false, waitErr
}

func walkFiles(ctx context.Context, root string, opts ScanOptions) ([]string, bool, error) {
	files := make([]string, 0, 1024)
	truncated := false
	home, _ := os.UserHomeDir()
	home = filepath.Clean(home)
	modCache := goModCache(ctx, home)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			truncated = true
			return fs.SkipAll
		}
		if walkErr != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		depth := strings.Count(rel, "/")
		if d.IsDir() {
			toolDir := filepath.Dir(p) == home && strings.HasPrefix(d.Name(), ".")
			if ignoredScanDirs[d.Name()] || depth >= opts.MaxDepth || toolDir || p == modCache {
				return fs.SkipDir
			}
			return nil
		}
		if depth > opts.MaxDepth {
			return nil
		}
		if len(files) >= opts.MaxFiles {
			truncated = true
			return fs.SkipAll
		}
		files = append(files, rel)
		return nil
	})
	if ctx.Err() != nil {
		truncated = true
		err = nil
	}
	return files, truncated, err
}

// goModCache is where Go keeps downloaded modules, each with its own go.mod.
func goModCache(ctx context.Context, home string) string {
	cmd := exec.CommandContext(ctx, "go", "env", "GOMODCACHE")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.Output(); err == nil {
		if dir := strings.TrimSpace(string(out)); dir != "" {
			return filepath.Clean(dir)
		}
	}
	return filepath.Join(home, "go", "pkg", "mod")
}

func scanManifestFiles(root string, files []string, opts ScanOptions) ScanResult {
	detect := make(map[string]int)
	for i, m := range Table {
		if m.Kind != "project" {
			continue
		}
		for _, name := range m.Detect {
			detect[name] = i
		}
	}

	present := make(map[string]map[string]bool) // manager -> relative dirs
	jsLocks := make(map[string]bool)
	pyLocks := make(map[string]bool)
	extensions := make(map[string]map[string]bool) // relative dir -> language

	for _, rel := range files {
		rel = path.Clean(filepath.ToSlash(rel))
		if ignoredPath(rel) {
			continue
		}
		base := path.Base(rel)
		dir := path.Dir(rel)
		if dir == "" {
			dir = "."
		}
		switch base {
		case "pnpm-lock.yaml", "yarn.lock", "bun.lockb", "bun.lock":
			jsLocks[dir] = true
		case "uv.lock", "poetry.lock":
			pyLocks[dir] = true
		}
		if idx, ok := detect[base]; ok {
			m := Table[idx]
			if present[m.Name] == nil {
				present[m.Name] = make(map[string]bool)
			}
			present[m.Name][dir] = true
		}
		if lang := languageForExt(path.Ext(base)); lang != "" {
			if extensions[dir] == nil {
				extensions[dir] = make(map[string]bool)
			}
			extensions[dir][lang] = true
		}
	}

	// A JavaScript lockfile anywhere in the chain means npm is not the right
	// tool, mirroring Detect's inChain rule. The same applies to pip and
	// uv/poetry lockfiles.
	for dir := range present["npm"] {
		if ancestorHas(dir, jsLocks) {
			delete(present["npm"], dir)
		}
	}
	for dir := range present["pip"] {
		if ancestorHas(dir, pyLocks) {
			delete(present["pip"], dir)
		}
	}

	var result ScanResult
	for _, t := range Table {
		if t.Kind != "project" {
			continue
		}
		dirs := present[t.Name]
		list := make([]string, 0, len(dirs))
		for dir := range dirs {
			list = append(list, dir)
		}
		sort.Strings(list)
		for _, dir := range list {
			m := t
			m.Dir = root
			if dir != "." {
				m.Dir = filepath.Join(root, filepath.FromSlash(dir))
			}
			note := dir
			if m.Name == "pip" {
				if py, ok := withPython(m); ok {
					m = py
					if !filepath.IsAbs(m.Bin) {
						note = strings.TrimPrefix(note+", system python", ", ")
					}
				} else {
					m.Missing = true
				}
			} else if !binsAvailable(m) {
				m.Missing = true
			}
			m.Note = note
			result.Managers = append(result.Managers, m)
		}
	}

	result.Notices = languageNotices(extensions, present)
	return result
}

func languageForExt(ext string) string {
	ext = strings.ToLower(ext)
	for _, hint := range languageHints {
		for _, candidate := range hint.Exts {
			if ext == candidate {
				return hint.Language
			}
		}
	}
	return ""
}

func ignoredPath(rel string) bool {
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		if ignoredScanDirs[part] {
			return true
		}
	}
	return false
}

func ancestorHas(dir string, set map[string]bool) bool {
	for {
		if set[dir] {
			return true
		}
		if dir == "." || dir == "" || dir == "/" {
			return false
		}
		dir = path.Dir(dir)
	}
}

// languageNotices names languages whose source files exist somewhere in the
// repository while none of their managers was detected anywhere.
func languageNotices(extensions map[string]map[string]bool, present map[string]map[string]bool) []string {
	var notices []string
	for _, hint := range languageHints {
		covered := false
		for _, name := range hint.Managers {
			if len(present[name]) > 0 {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		for _, langs := range extensions {
			if langs[hint.Language] {
				notices = append(notices, hint.Language+": no manifest ("+hint.Manifest+") found")
				break
			}
		}
	}
	return notices
}
