package manager

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// CleanupPlan is the preview of a cleanup and the commands that carry it out.
type CleanupPlan struct {
	Preview string
	Cmds    []*exec.Cmd // empty: nothing to clean
}

// CanClean reports whether a cleanup with preview exists for the manager.
func (m Manager) CanClean() bool {
	switch m.Name {
	case "apt", "dnf", "pacman", "brew":
		return true
	}
	return false
}

// cleanupOutput is a variable so tests can fake the preview commands.
var cleanupOutput = Run

// preview runs a read-only command, without sudo and in the C locale so the
// output can be parsed.
func (m Manager) preview(argv ...string) (string, error) {
	c := m.Cmd(false, argv)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cleanupOutput(c)
	if err != nil {
		return out, fmt.Errorf("%s: %w\n%s", strings.Join(argv, " "), err, out)
	}
	return out, nil
}

// PlanCleanup finds what a cleanup would remove. Packages are only removed when
// the preview listed them.
func (m Manager) PlanCleanup() (CleanupPlan, error) {
	var plan CleanupPlan
	var b strings.Builder
	add := func(argv []string, args ...string) {
		plan.Cmds = append(plan.Cmds, m.Cmd(true, argv, args...))
	}
	list := func(names []string) {
		if len(names) == 0 {
			b.WriteString("No orphan packages.\n")
			return
		}
		fmt.Fprintf(&b, "Packages to remove (%d):\n  %s\n", len(names), strings.Join(names, "\n  "))
		b.WriteString("Check the list: it may include something you use but did not install explicitly.\n")
	}

	switch m.Name {
	case "apt":
		out, err := m.preview("apt-get", "-s", "autoremove")
		if err != nil {
			return CleanupPlan{}, err
		}
		var names []string
		for _, line := range strings.Split(out, "\n") {
			if f := strings.Fields(line); len(f) > 1 && (f[0] == "Remv" || f[0] == "Purg") {
				names = append(names, f[1])
			}
		}
		list(names)
		if len(names) > 0 {
			add([]string{"apt-get", "-y", "-o", dpkgConfdef, "-o", dpkgConfold, "autoremove"})
		}
		add([]string{"apt-get", "clean"})
		b.WriteString("\nThe downloaded package cache is deleted. Freed space: not reported.\n")
	case "dnf":
		out, err := m.preview("dnf", "repoquery", "--unneeded", "-q", "--qf", "%{name}\n")
		if err != nil {
			return CleanupPlan{}, err
		}
		names := strings.Fields(out)
		list(names)
		if len(names) > 0 {
			add([]string{"dnf", "autoremove", "-y"})
		}
		add([]string{"dnf", "clean", "packages"})
		b.WriteString("\nThe downloaded package cache is deleted. Freed space: not reported.\n")
	case "pacman":
		out, err := m.preview("pacman", "-Qdtq")
		// Exit status 1 with no output means there are no orphans.
		var ee *exec.ExitError
		if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1 && strings.TrimSpace(out) == "") {
			return CleanupPlan{}, err
		}
		orphans := strings.Fields(out)
		var names []string
		if len(orphans) > 0 {
			// -Rns also takes dependencies of the orphans: list the real set.
			all, err := m.preview(append([]string{"pacman", "-Rns", "--print", "--print-format", "%n"}, orphans...)...)
			if err != nil {
				return CleanupPlan{}, err
			}
			names = strings.Fields(all)
			add([]string{"pacman", "-Rns", "--noconfirm"}, orphans...)
		}
		list(names)
		if _, err := lookPath("paccache"); err == nil {
			cache, err := m.preview("paccache", "-d")
			if err != nil {
				return CleanupPlan{}, err
			}
			add([]string{"paccache", "-r"})
			b.WriteString("\nPackage cache (paccache keeps the last 3 versions):\n" + strings.TrimSpace(cache) + "\n")
			b.WriteString("Deleted versions can no longer be used to downgrade.\n")
		} else {
			b.WriteString("\nCache not cleaned: paccache (pacman-contrib) is not installed.\n")
		}
	case "brew":
		orphans, err := m.preview("brew", "autoremove", "-n")
		if err != nil {
			return CleanupPlan{}, err
		}
		cache, err := m.preview("brew", "cleanup", "-n")
		if err != nil {
			return CleanupPlan{}, err
		}
		if s := strings.TrimSpace(orphans); s != "" {
			add([]string{"brew", "autoremove"})
			b.WriteString(s + "\n\n")
		}
		if s := strings.TrimSpace(cache); s != "" {
			add([]string{"brew", "cleanup"})
			b.WriteString(s + "\n")
		}
	default:
		return CleanupPlan{}, fmt.Errorf("cleanup not supported for %s", m.Name)
	}

	if len(plan.Cmds) == 0 {
		b.WriteString("\nNothing to clean.\n")
	}
	plan.Preview = strings.TrimSpace(b.String())
	return plan, nil
}
