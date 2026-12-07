package manager

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// fakeCleanup answers preview commands by the substring of their command line.
func fakeCleanup(t *testing.T, replies map[string]string, fail string, havePaccache bool) {
	t.Helper()
	oldOut, oldLook := cleanupOutput, lookPath
	t.Cleanup(func() { cleanupOutput, lookPath = oldOut, oldLook })
	lookPath = func(name string) (string, error) {
		if name == "paccache" && !havePaccache {
			return "", errors.New("not found")
		}
		return name, nil
	}
	cleanupOutput = func(c *exec.Cmd) (string, error) {
		line := strings.Join(c.Args, " ")
		if fail != "" && strings.Contains(line, fail) {
			return "boom", errors.New("exit status 100")
		}
		for part, out := range replies {
			if strings.Contains(line, part) {
				return out, nil
			}
		}
		return "", nil
	}
}

func byName(t *testing.T, name string) Manager {
	t.Helper()
	for _, m := range Table {
		if m.Name == name {
			m.Sudo = false // keep command lines independent of who runs the test
			return m
		}
	}
	t.Fatalf("no manager %s", name)
	return Manager{}
}

func TestPlanCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, mgr string
		replies   map[string]string
		paccache  bool
		want      []string // substrings of the planned commands, in order
	}{
		{"apt orphans", "apt", map[string]string{"-s autoremove": "Reading...\nRemv libfoo [1.0]\n"}, false, []string{"autoremove", "apt-get clean"}},
		{"apt none", "apt", nil, false, []string{"apt-get clean"}},
		{"dnf orphans", "dnf", map[string]string{"--unneeded": "libfoo\n\n"}, false, []string{"dnf autoremove -y", "dnf clean packages"}},
		{"dnf none", "dnf", nil, false, []string{"dnf clean packages"}},
		{"pacman orphans", "pacman", map[string]string{"-Qdtq": "libfoo\n", "--print": "libfoo\nlibbar\n"}, true, []string{"-Rns --noconfirm libfoo", "paccache -r"}},
		{"pacman nothing", "pacman", nil, false, nil},
		{"brew", "brew", map[string]string{"cleanup -n": "Would remove: x\n"}, false, []string{"brew cleanup"}},
		{"brew nothing", "brew", nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCleanup(t, tc.replies, "", tc.paccache)
			plan, err := byName(t, tc.mgr).PlanCleanup()
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Cmds) != len(tc.want) {
				t.Fatalf("got %d commands %v, want %v", len(plan.Cmds), plan.Cmds, tc.want)
			}
			for i, w := range tc.want {
				if got := strings.Join(plan.Cmds[i].Args, " "); !strings.Contains(got, w) {
					t.Errorf("command %d = %q, want %q", i, got, w)
				}
			}
		})
	}
}

func TestPlanCleanupPreviewFailureOffersNothing(t *testing.T) {
	for mgr, fail := range map[string]string{"apt": "-s", "dnf": "repoquery", "pacman": "-Qdtq", "brew": "cleanup"} {
		fakeCleanup(t, nil, fail, true)
		if plan, err := byName(t, mgr).PlanCleanup(); err == nil || len(plan.Cmds) != 0 {
			t.Errorf("%s: plan %v, err %v", mgr, plan.Cmds, err)
		}
	}
}

func TestCanClean(t *testing.T) {
	if !byName(t, "apt").CanClean() || byName(t, "npm").CanClean() {
		t.Error("apt must support cleanup, npm must not")
	}
}
