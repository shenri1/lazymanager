package manager

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	// depMissing marks a dependency that still has to be installed.
	depMissing = "missing"
	// depOptional marks an optional dependency that is not installed.
	depOptional = "optional"
	// depInstalled marks a required dependency satisfied without a matching
	// installed package name, e.g. a virtual dependency or one of its provides.
	depInstalled = "installed"
)

type srcDep struct {
	name     string
	dep      string // full dependency string, including any version constraint
	optional bool
}

// makepkgPackages lists the dependencies from the PKGBUILD. A trusted project
// is read with makepkg --printsrcinfo; an untrusted one only uses .SRCINFO.
func makepkgPackages(m Manager) ([]Package, error) {
	deps, err := makepkgDeps(m)
	if err != nil {
		return nil, err
	}
	installed, err := makepkgInstalled(m)
	if err != nil {
		return nil, err
	}
	missing, err := makepkgMissing(m, deps)
	if err != nil {
		return nil, err
	}
	pkgs := make([]Package, 0, len(deps))
	for _, d := range deps {
		version, ok := installed[d.name]
		switch {
		case d.optional:
			if !ok {
				version = depOptional
			}
		case missing[d.dep]:
			version = depMissing
		case !ok:
			version = depInstalled
		}
		pkgs = append(pkgs, Package{Name: d.name, Version: version})
	}
	return pkgs, nil
}

// makepkgMissingDeps returns the required dependencies that pacman cannot
// satisfy. Full dependency strings keep version constraints intact.
func makepkgMissingDeps(m Manager) ([]string, error) {
	deps, err := makepkgDeps(m)
	if err != nil {
		return nil, err
	}
	missing, err := makepkgMissing(m, deps)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range deps {
		if !d.optional && missing[d.dep] {
			out = append(out, d.dep)
		}
	}
	sort.Strings(out)
	return out, nil
}

// makepkgMissing asks pacman which required dependencies are unsatisfied.
// Unlike matching installed names, this understands virtual provides and
// version constraints.
func makepkgMissing(m Manager, deps []srcDep) (map[string]bool, error) {
	missing := make(map[string]bool)
	var required []string
	for _, d := range deps {
		if !d.optional {
			required = append(required, d.dep)
		}
	}
	if len(required) == 0 {
		return missing, nil
	}
	out, err := m.Cmd(false, []string{"pacman", "-T"}, required...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ee.ExitCode() != 127 {
			return nil, fmt.Errorf("pacman -T: %w\n%s", err, Sanitize(string(ee.Stderr)))
		}
	} else if err != nil {
		return nil, fmt.Errorf("pacman -T: %w", err)
	}
	for _, line := range strings.Split(Sanitize(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			missing[line] = true
		}
	}
	return missing, nil
}

func makepkgDeps(m Manager) ([]srcDep, error) {
	src, err := makepkgSrcInfo(m)
	if err != nil {
		return nil, err
	}
	return parseSrcInfo(src), nil
}

func makepkgSrcInfo(m Manager) (string, error) {
	if IsTrusted(m.Dir) {
		out, err := Run(m.Cmd(false, []string{m.Bin, "--printsrcinfo"}))
		if err == nil && strings.TrimSpace(out) != "" {
			return out, nil
		}
		if data, rerr := os.ReadFile(filepath.Join(m.Dir, ".SRCINFO")); rerr == nil {
			return Sanitize(string(data)), nil
		}
		if err != nil {
			return "", fmt.Errorf("makepkg --printsrcinfo: %w\n%s", err, out)
		}
		return "", fmt.Errorf("makepkg --printsrcinfo returned no output")
	}
	data, err := os.ReadFile(filepath.Join(m.Dir, ".SRCINFO"))
	if err != nil {
		return "", fmt.Errorf(".SRCINFO not found; trust this project to run makepkg --printsrcinfo")
	}
	return Sanitize(string(data)), nil
}

func makepkgInstalled(m Manager) (map[string]string, error) {
	out, err := Run(m.Cmd(false, []string{"pacman", "-Q"}))
	if err != nil {
		return nil, fmt.Errorf("pacman -Q: %w\n%s", err, out)
	}
	installed := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			installed[fields[0]] = fields[1]
		}
	}
	return installed, nil
}

// parseSrcInfo reads depends, makedepends, checkdepends and optdepends from a
// .SRCINFO document. Plain keys and the current architecture's variants are
// used; other architectures are ignored. The first occurrence of a name wins;
// a required occurrence overrides an optional one.
func parseSrcInfo(src string) []srcDep {
	arch := machineArch()
	var deps []srcDep
	index := make(map[string]int)
	for _, line := range strings.Split(src, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		key, ok = srcKey(strings.TrimSpace(key), arch)
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		optional := key == "optdepends"
		if optional {
			if i := strings.IndexByte(value, ':'); i >= 0 {
				value = value[:i]
			}
		}
		name := depName(value)
		if name == "" {
			continue
		}
		if i, ok := index[name]; ok {
			if !optional && deps[i].optional {
				deps[i].optional = false
				deps[i].dep = value
			}
			continue
		}
		index[name] = len(deps)
		deps = append(deps, srcDep{name: name, dep: value, optional: optional})
	}
	return deps
}

func srcKey(key, arch string) (string, bool) {
	for _, base := range []string{"depends", "makedepends", "checkdepends", "optdepends"} {
		if key == base || key == base+"_"+arch {
			return base, true
		}
	}
	return "", false
}

// machineArch maps the Go architecture to pacman's naming.
func machineArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	case "arm":
		return "armv7h"
	default:
		return runtime.GOARCH
	}
}

func depName(dep string) string {
	if i := strings.IndexAny(dep, "<>="); i >= 0 {
		dep = dep[:i]
	}
	return strings.TrimSpace(dep)
}
