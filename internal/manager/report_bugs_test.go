package manager

import (
	"os"
	"slices"
	"testing"
)

func TestParseListASCIITree(t *testing.T) {
	out := "app@1.0.0 /tmp/app\n+-- is-odd@2.0.0\n| `-- is-number@4.0.0\n`-- @types/node@1.0.0\n"
	want := []Package{{Name: "is-odd", Version: "2.0.0"}, {Name: "is-number", Version: "4.0.0"}, {Name: "@types/node", Version: "1.0.0"}}
	if got := ParseList(out); !slices.Equal(got, want) {
		t.Errorf("got %#v", got)
	}
}

func TestParseListEmptyGemfile(t *testing.T) {
	if got := ParseList("No gems in the Gemfile\n"); len(got) != 0 {
		t.Errorf("got %#v", got)
	}
}

func TestUpgradeReachesListedVersion(t *testing.T) {
	var npm Manager
	for _, m := range Table {
		if m.Name == "npm" {
			npm = m
		}
	}
	pending := []Package{{Name: "is-odd", Version: "3.0.1"}}
	got := npm.UpgradeCmd([]string{"is-odd"}, pending).Args[1:]
	if want := []string{"install", "is-odd@latest"}; !slices.Equal(got, want) {
		t.Errorf("pending: %q", got)
	}
	got = npm.UpgradeCmd([]string{"is-odd", "transitive"}, pending).Args[1:]
	if want := []string{"update", "is-odd", "transitive"}; !slices.Equal(got, want) {
		t.Errorf("not pending: %q", got)
	}
	if want := []string{"npm", "install", "is-odd@latest"}; !slices.Equal(npm.UpgradeAllArgv(pending), want) {
		t.Errorf("all: %q", npm.UpgradeAllArgv(pending))
	}
	if !slices.Equal(npm.UpgradeAllArgv(nil), npm.UpgradeAll) {
		t.Errorf("nothing pending: %q", npm.UpgradeAllArgv(nil))
	}
}

func TestDiscardSnapshot(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("LocalAppData", cache)
	project := t.TempDir()
	dir, err := rollbackDir(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(dir, &Snapshot{Dir: project, Manager: "npm"}); err != nil {
		t.Fatal(err)
	}
	if err := DiscardSnapshot(project); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadSnapshot(project); ok {
		t.Error("the snapshot is still there")
	}
	if err := DiscardSnapshot(project); err != nil {
		t.Errorf("discarding twice: %v", err)
	}
}
