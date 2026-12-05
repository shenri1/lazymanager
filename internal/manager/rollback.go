package manager

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SnapshotFile is one manifest or lockfile saved before a project operation.
// SHA256 is filled after the operation succeeds so later edits can be noticed.
type SnapshotFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

// Snapshot is the saved state of the last operation in a project directory.
// Only one snapshot is kept per directory.
type Snapshot struct {
	Manager   string         `json:"manager"`
	Dir       string         `json:"dir"`
	Operation string         `json:"operation"`
	Time      time.Time      `json:"time"`
	Files     []SnapshotFile `json:"files"`
	PipFreeze []string       `json:"pip_freeze,omitempty"`
}

type rollbackSpec struct {
	files []string
	sync  []string
}

func rollbackSpecFor(name string) (rollbackSpec, bool) {
	switch name {
	case "npm":
		return rollbackSpec{
			files: []string{"package.json", "package-lock.json", "npm-shrinkwrap.json"},
			sync:  []string{"npm", "ci"},
		}, true
	case "pnpm":
		return rollbackSpec{
			files: []string{"package.json", "pnpm-lock.yaml"},
			sync:  []string{"pnpm", "install", "--frozen-lockfile"},
		}, true
	case "yarn":
		return rollbackSpec{
			files: []string{"package.json", "yarn.lock"},
			sync:  []string{"yarn", "install", "--frozen-lockfile"},
		}, true
	case "bun":
		return rollbackSpec{
			files: []string{"package.json", "bun.lock", "bun.lockb"},
			sync:  []string{"bun", "install", "--frozen-lockfile"},
		}, true
	case "uv":
		return rollbackSpec{
			files: []string{"pyproject.toml", "uv.lock"},
			sync:  []string{"uv", "sync"},
		}, true
	case "poetry":
		return rollbackSpec{
			files: []string{"pyproject.toml", "poetry.lock"},
			sync:  []string{"poetry", "install"},
		}, true
	case "cargo":
		return rollbackSpec{
			files: []string{"Cargo.toml", "Cargo.lock"},
			sync:  []string{"cargo", "fetch"},
		}, true
	case "go":
		return rollbackSpec{
			files: []string{"go.mod", "go.sum"},
			sync:  []string{"go", "mod", "download"},
		}, true
	case "composer":
		return rollbackSpec{
			files: []string{"composer.json", "composer.lock"},
			sync:  []string{"composer", "install"},
		}, true
	case "bundle":
		return rollbackSpec{
			files: []string{"Gemfile", "Gemfile.lock"},
			sync:  []string{"bundle", "install"},
		}, true
	case "pip":
		return rollbackSpec{
			files: []string{"requirements.txt", "pyproject.toml", "setup.py", "setup.cfg"},
		}, true
	}
	return rollbackSpec{}, false
}

// RollbackSupported reports whether a project manager has a known manifest and
// lockfile layout that can be restored.
func RollbackSupported(m Manager) bool {
	if m.Kind != "project" {
		return false
	}
	_, ok := rollbackSpecFor(m.Name)
	return ok
}

func rollbackRoot() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lazymanager", "rollback"), nil
}

func rollbackDir(dir string) (string, error) {
	root, err := rollbackRoot()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	return filepath.Join(root, hex.EncodeToString(sum[:])), nil
}

func snapshotPath(dir string) (string, error) {
	d, err := rollbackDir(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "snapshot.json"), nil
}

// SnapshotBefore saves the existing manifest and lockfiles of m.Dir before an
// operation, replacing the previous snapshot. pip has no lockfile, so its
// package list is saved as well.
func SnapshotBefore(m Manager, operation string) (*Snapshot, error) {
	if m.Kind != "project" {
		return nil, fmt.Errorf("%s is not a project manager", m.Name)
	}
	spec, ok := rollbackSpecFor(m.Name)
	if !ok {
		return nil, fmt.Errorf("rollback is not supported for %s", m.Name)
	}
	if m.Dir == "" {
		return nil, fmt.Errorf("%s has no project directory", m.Name)
	}
	if !IsTrusted(m.Dir) {
		return nil, fmt.Errorf("%s is not trusted", m.Dir)
	}
	dir, err := rollbackDir(m.Dir)
	if err != nil {
		return nil, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}

	snap := &Snapshot{
		Manager:   m.Name,
		Dir:       m.Dir,
		Operation: operation,
		Time:      time.Now(),
	}
	for _, name := range spec.files {
		path := filepath.Join(m.Dir, name)
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if info.IsDir() {
			continue
		}
		if err := copyFile(path, filepath.Join(dir, "files", name), 0o600); err != nil {
			return nil, err
		}
		snap.Files = append(snap.Files, SnapshotFile{Name: name, Mode: uint32(info.Mode().Perm())})
	}
	if m.Name == "pip" {
		freeze, err := pipFreeze(m)
		if err != nil {
			return nil, err
		}
		snap.PipFreeze = freeze
	}
	if err := writeSnapshot(dir, snap); err != nil {
		return nil, err
	}
	return snap, nil
}

// LoadSnapshot reads the last snapshot of a directory.
func LoadSnapshot(dir string) (*Snapshot, bool) {
	path, err := snapshotPath(dir)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var snap Snapshot
	if err := json.Unmarshal(data, &snap); err != nil || snap.Dir == "" || snap.Manager == "" {
		return nil, false
	}
	return &snap, true
}

// RecordSnapshot stores the hashes of the saved files after a successful
// operation, so later edits can be detected.
func RecordSnapshot(snap *Snapshot) error {
	if snap == nil {
		return nil
	}
	dir, err := rollbackDir(snap.Dir)
	if err != nil {
		return err
	}
	for i := range snap.Files {
		sum, err := fileSHA256(filepath.Join(snap.Dir, snap.Files[i].Name))
		if err != nil {
			if os.IsNotExist(err) {
				snap.Files[i].SHA256 = ""
				continue
			}
			return err
		}
		snap.Files[i].SHA256 = sum
	}
	return writeSnapshot(dir, snap)
}

func writeSnapshot(dir string, snap *Snapshot) error {
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "snapshot.json"), data, 0o600)
}

// ChangedFiles lists saved files whose contents differ from the state recorded
// after the operation.
func (s *Snapshot) ChangedFiles() []string {
	if s == nil {
		return nil
	}
	var changed []string
	for _, f := range s.Files {
		if f.SHA256 == "" {
			continue
		}
		sum, err := fileSHA256(filepath.Join(s.Dir, f.Name))
		if err != nil || sum != f.SHA256 {
			changed = append(changed, f.Name)
		}
	}
	return changed
}

// RemovedFiles lists files that exist now but were absent from the snapshot,
// so undoing removes them.
func (s *Snapshot) RemovedFiles() []string {
	if s == nil {
		return nil
	}
	spec, ok := rollbackSpecFor(s.Manager)
	if !ok {
		return nil
	}
	saved := make(map[string]bool, len(s.Files))
	for _, f := range s.Files {
		saved[f.Name] = true
	}
	var out []string
	for _, name := range spec.files {
		if saved[name] {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.Dir, name)); err == nil {
			out = append(out, name)
		}
	}
	return out
}

// Restore copies the saved files back. Files that did not exist before the
// operation are removed so the directory matches the snapshot.
func (s *Snapshot) Restore() error {
	if s == nil {
		return errors.New("no rollback snapshot")
	}
	spec, ok := rollbackSpecFor(s.Manager)
	if !ok {
		return fmt.Errorf("rollback is not supported for %s", s.Manager)
	}
	dir, err := rollbackDir(s.Dir)
	if err != nil {
		return err
	}
	// Copy saved files first: a failure must not leave the project without
	// its manifest.
	saved := make(map[string]bool, len(s.Files))
	for _, f := range s.Files {
		saved[f.Name] = true
		mode := os.FileMode(f.Mode)
		if mode == 0 {
			mode = 0o644
		}
		if err := copyFile(filepath.Join(dir, "files", f.Name), filepath.Join(s.Dir, f.Name), mode); err != nil {
			return err
		}
	}
	for _, name := range spec.files {
		if saved[name] {
			continue
		}
		if err := os.Remove(filepath.Join(s.Dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// UndoCommands returns the commands that reconcile the environment with the
// restored files. pip is handled separately because it has no lockfile.
func (s *Snapshot) UndoCommands(m Manager) ([]*exec.Cmd, error) {
	if s == nil {
		return nil, errors.New("no rollback snapshot")
	}
	if s.Manager != m.Name {
		return nil, fmt.Errorf("last operation was with %s", s.Manager)
	}
	if s.Manager == "pip" {
		return pipUndoCommands(s, m)
	}
	spec, ok := rollbackSpecFor(s.Manager)
	if !ok || len(spec.sync) == 0 {
		return nil, fmt.Errorf("no sync command for %s", s.Manager)
	}
	return []*exec.Cmd{m.command(false, append([]string{}, spec.sync...))}, nil
}

func pipUndoCommands(s *Snapshot, m Manager) ([]*exec.Cmd, error) {
	current, err := pipFreeze(m)
	if err != nil {
		return nil, err
	}
	previous := parsePins(s.PipFreeze)
	installed := parsePins(current)

	var added []string
	for name := range installed {
		if _, ok := previous[name]; !ok {
			added = append(added, name)
		}
	}
	sort.Strings(added)

	var cmds []*exec.Cmd
	if len(added) > 0 {
		argv := []string{m.Bin, "-m", "pip", "uninstall", "-y"}
		cmds = append(cmds, m.command(false, append(argv, added...)))
	}

	pins := make([]string, 0, len(previous))
	for name, version := range previous {
		if installed[name] != version {
			pins = append(pins, name+"=="+version)
		}
	}
	sort.Strings(pins)
	if len(pins) > 0 {
		argv := []string{m.Bin, "-m", "pip", "install"}
		cmds = append(cmds, m.command(false, append(argv, pins...)))
	}
	return cmds, nil
}

func pipFreeze(m Manager) ([]string, error) {
	cmd := m.PipFreezeCmd()
	if cmd == nil {
		return nil, errors.New("pip freeze is not available")
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("pip freeze: %w", err)
	}
	var lines []string
	for _, line := range strings.Split(Sanitize(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func parsePins(lines []string) map[string]string {
	out := make(map[string]string)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "#") {
			continue
		}
		name, version, ok := strings.Cut(line, "==")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		version = strings.TrimSpace(version)
		if ValidPackageName(name) && ValidPackageName(version) {
			out[name] = version
		}
	}
	return out
}

// PipFreezeCmd returns the command that lists installed pip packages.
func (m Manager) PipFreezeCmd() *exec.Cmd {
	if m.Name != "pip" || m.Bin == "" {
		return nil
	}
	return m.command(false, []string{m.Bin, "-m", "pip", "freeze"})
}

// PipCheckCmd returns the command that checks installed pip packages for
// dependency conflicts.
func (m Manager) PipCheckCmd() *exec.Cmd {
	if m.Name != "pip" || m.Bin == "" {
		return nil
	}
	return m.command(false, []string{m.Bin, "-m", "pip", "check"})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	// Write beside dst and rename, so a failed copy never truncates dst.
	tmp := dst + ".lazymanager-tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
