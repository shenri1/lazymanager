package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestAutoStartTab(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GOPATH", "")
	t.Setenv("GOMODCACHE", "")
	write := func(rel string) {
		p := filepath.Join(home, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go/pkg/mod/x/go.mod")
	write(".nvm/package.json")
	write("proj/package.json")
	write("proj/sub/a.js")
	write("package.json") // a stray manifest does not make ~ a project

	npm := []manager.Manager{{Name: "npm", Kind: "project", Dir: home}}
	check := func(dir string, want managerTab) {
		t.Helper()
		m := New(filepath.Join(home, dir), npm)
		if m.mgrTab != want {
			t.Errorf("%q: tab = %v, want %v", dir, m.mgrTab, want)
		}
	}
	check("", tabSystem)
	check("proj", tabProject)
	check("proj/sub", tabProject)

	m := New(home, nil)
	if m.scanning || !m.projectTabVisible() {
		t.Error("home must not be scanned at startup, but keeps the Project tab")
	}
	if m.setTab(tabProject) == nil || !m.scanning {
		t.Error("switching to Project must start the scan")
	}

	var dirs []string
	for _, mgr := range manager.ScanProjects(home, manager.DefaultScanOptions()).Managers {
		rel, _ := filepath.Rel(home, mgr.Dir)
		dirs = append(dirs, filepath.ToSlash(rel))
	}
	slices.Sort(dirs)
	if got := slices.Compact(dirs); !slices.Equal(got, []string{".", "proj"}) {
		t.Errorf("scanned dirs = %v", got)
	}

	// Dotfiles repository in ~.
	write(".git/HEAD")
	check("", tabSystem)
	check("proj/sub", tabProject)
}
