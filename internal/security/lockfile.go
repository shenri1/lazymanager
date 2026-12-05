package security

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// lockfiles lists the files read for each manager, in order.
var lockfiles = map[string][]string{
	"npm":      {"package-lock.json", "npm-shrinkwrap.json"},
	"pnpm":     {"pnpm-lock.yaml"},
	"yarn":     {"yarn.lock"},
	"bun":      {"bun.lock", "bun.lockb"},
	"poetry":   {"poetry.lock"},
	"uv":       {"uv.lock"},
	"cargo":    {"Cargo.lock"},
	"composer": {"composer.lock"},
	"bundle":   {"Gemfile.lock"},
	"go":       {"go.sum", "go.mod"},
}

// Dependencies returns the direct packages plus everything installed through
// the manager's lockfile, so indirect dependencies are checked too.
func Dependencies(managerName, dir string, direct []Package) []Package {
	out := make([]Package, 0, len(direct)+64)
	seen := make(map[string]bool)
	add := func(list []Package) {
		for _, p := range list {
			name := strings.TrimSpace(p.Name)
			version := strings.TrimSpace(p.Version)
			if name == "" || version == "" {
				continue
			}
			key := name + "\x00" + version
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Package{Name: name, Version: version, Via: p.Via})
		}
	}
	add(direct)

	for _, name := range lockfiles[managerName] {
		path := filepath.Join(dir, name)
		if !fileExists(path) {
			continue
		}
		if strings.HasSuffix(name, ".lockb") {
			continue // bun's binary lockfile is not readable as text
		}
		add(parseLockfile(path))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Version < out[j].Version
	})
	return out
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func parseLockfile(path string) []Package {
	switch filepath.Base(path) {
	case "package-lock.json", "npm-shrinkwrap.json":
		return parsePackageLock(path)
	case "pnpm-lock.yaml":
		return parsePnpmLock(path)
	case "yarn.lock":
		return parseYarnLock(path)
	case "bun.lock":
		return parseBunLock(path)
	case "poetry.lock", "uv.lock", "Cargo.lock":
		return parseTOMLPackages(path)
	case "composer.lock":
		return parseComposerLock(path)
	case "Gemfile.lock":
		return parseGemfileLock(path)
	case "go.sum":
		return parseGoSum(path)
	case "go.mod":
		return parseGoMod(path)
	}
	return nil
}

type npmLockDependency struct {
	Version      string                       `json:"version"`
	Dependencies map[string]npmLockDependency `json:"dependencies"`
}

type npmLock struct {
	Packages map[string]struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Link    bool   `json:"link"`
	} `json:"packages"`
	Dependencies map[string]npmLockDependency `json:"dependencies"`
}

func parsePackageLock(path string) []Package {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var lock npmLock
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil
	}
	var out []Package
	keys := make([]string, 0, len(lock.Packages))
	for key := range lock.Packages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		p := lock.Packages[key]
		if key == "" || p.Link || p.Version == "" {
			continue
		}
		name := packageLockName(key)
		if name == "" {
			continue
		}
		out = append(out, Package{Name: name, Version: p.Version, Via: packageLockVia(key)})
	}
	if len(lock.Packages) == 0 {
		walkNPMDependencies(lock.Dependencies, nil, &out)
	}
	return out
}

func packageLockName(key string) string {
	const marker = "node_modules/"
	i := strings.LastIndex(key, marker)
	if i < 0 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(key[i+len(marker):]), "/")
}

func packageLockVia(key string) string {
	parts := strings.Split(key, "node_modules/")
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.Trim(part, "/")
		if part != "" {
			names = append(names, part)
		}
	}
	if len(names) <= 1 {
		return ""
	}
	return strings.Join(names[:len(names)-1], " → ")
}

func walkNPMDependencies(deps map[string]npmLockDependency, parents []string, out *[]Package) {
	for name, dep := range deps {
		if dep.Version == "" {
			continue
		}
		via := strings.Join(parents, " → ")
		*out = append(*out, Package{Name: name, Version: dep.Version, Via: via})
		if len(dep.Dependencies) > 0 {
			walkNPMDependencies(dep.Dependencies, append(append([]string{}, parents...), name), out)
		}
	}
}

func parsePnpmLock(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Package
	section := ""
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			if strings.HasSuffix(trimmed, ":") {
				section = strings.TrimSuffix(trimmed, ":")
			}
			continue
		}
		if indent != 2 || !strings.HasSuffix(trimmed, ":") || (section != "packages" && section != "snapshots") {
			continue
		}
		key := strings.TrimSuffix(trimmed, ":")
		if i := strings.Index(key, " #"); i >= 0 {
			key = key[:i]
		}
		if name, version, ok := parsePnpmKey(key); ok {
			out = append(out, Package{Name: name, Version: version})
		}
	}
	return out
}

func parsePnpmKey(key string) (string, string, bool) {
	key = strings.Trim(strings.TrimSpace(key), `'"`)
	key = strings.TrimPrefix(key, "/")
	if i := strings.Index(key, "("); i >= 0 { // peer-dependency suffix
		key = key[:i]
	}
	if i := strings.LastIndex(key, "/"); i >= 0 {
		if version := key[i+1:]; looksVersion(version) {
			return strings.Trim(key[:i], "/"), version, true
		}
	}
	if i := strings.LastIndex(key, "@"); i > 0 {
		if version := key[i+1:]; looksVersion(version) {
			return key[:i], version, true
		}
	}
	return "", "", false
}

func parseYarnLock(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var (
		out     []Package
		name    string
		version string
	)
	flush := func() {
		if name != "" && version != "" && !strings.HasPrefix(name, "__") {
			out = append(out, Package{Name: name, Version: version})
		}
		name, version = "", ""
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			flush()
			if strings.HasSuffix(trimmed, ":") {
				name = yarnHeaderName(trimmed)
			}
			continue
		}
		if indent == 2 && name != "" {
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "version ") || strings.HasPrefix(lower, "version:") {
				version = yarnVersion(trimmed)
			}
		}
	}
	flush()
	return out
}

func yarnHeaderName(header string) string {
	header = strings.TrimSuffix(strings.TrimSpace(header), ":")
	first := strings.Split(header, ",")[0]
	first = strings.Trim(strings.TrimSpace(first), `"'`)
	if strings.HasPrefix(first, "@") {
		if i := strings.Index(first[1:], "@"); i >= 0 {
			return first[:i+1]
		}
		return first
	}
	if i := strings.Index(first, "@"); i > 0 {
		return first[:i]
	}
	return first
}

func yarnVersion(line string) string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "version")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, ":")
	return strings.Trim(strings.TrimSpace(s), `"'`)
}

var bunPackageLine = regexp.MustCompile(`^\s*"([^"]+)"\s*:\s*\[\s*"([^"]+)"`)

func parseBunLock(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Package
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		m := bunPackageLine.FindStringSubmatch(scanner.Text())
		if m == nil {
			continue
		}
		name, version, ok := parseNameVersionSpec(m[2])
		if !ok {
			name, version, ok = parseNameVersionSpec(m[1])
		}
		if ok {
			out = append(out, Package{Name: name, Version: version})
		}
	}
	return out
}

func parseNameVersionSpec(spec string) (string, string, bool) {
	spec = strings.Trim(strings.TrimSpace(spec), `"'`)
	if i := strings.LastIndex(spec, "@"); i > 0 {
		if version := spec[i+1:]; looksVersion(version) {
			return spec[:i], version, true
		}
	}
	return "", "", false
}

func parseTOMLPackages(path string) []Package {
	var lock struct {
		Package []struct {
			Name    string `toml:"name"`
			Version string `toml:"version"`
		} `toml:"package"`
	}
	if _, err := toml.DecodeFile(path, &lock); err != nil {
		return nil
	}
	out := make([]Package, 0, len(lock.Package))
	for _, p := range lock.Package {
		if p.Name != "" && p.Version != "" {
			out = append(out, Package{Name: p.Name, Version: p.Version})
		}
	}
	return out
}

func parseComposerLock(path string) []Package {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var lock struct {
		Packages    []struct{ Name, Version string }
		PackagesDev []struct{ Name, Version string } `json:"packages-dev"`
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil
	}
	out := make([]Package, 0, len(lock.Packages)+len(lock.PackagesDev))
	for _, list := range [][]struct{ Name, Version string }{lock.Packages, lock.PackagesDev} {
		for _, p := range list {
			if p.Name != "" && p.Version != "" {
				out = append(out, Package{Name: p.Name, Version: p.Version})
			}
		}
	}
	return out
}

var gemSpec = regexp.MustCompile(`^ {4}([^\s(]+) \(([^)]+)\)`)

func parseGemfileLock(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Package
	inSpecs := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			inSpecs = false
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "specs:") {
			inSpecs = true
			continue
		}
		if !inSpecs {
			continue
		}
		if m := gemSpec.FindStringSubmatch(line); m != nil {
			out = append(out, Package{Name: m[1], Version: m[2]})
		}
	}
	return out
}

func parseGoSum(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Package
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		version := strings.TrimSuffix(fields[1], "/go.mod")
		if name != "" && version != "" {
			out = append(out, Package{Name: name, Version: version})
		}
	}
	return out
}

func parseGoMod(path string) []Package {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Package
	inBlock := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "require (") {
			inBlock = true
			continue
		}
		if inBlock && line == ")" {
			inBlock = false
			continue
		}
		if inBlock {
			if name, version, ok := goRequire(line); ok {
				out = append(out, Package{Name: name, Version: version})
			}
			continue
		}
		if strings.HasPrefix(line, "require ") {
			if name, version, ok := goRequire(strings.TrimPrefix(line, "require ")); ok {
				out = append(out, Package{Name: name, Version: version})
			}
		}
	}
	return out
}

func goRequire(line string) (string, string, bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", "", false
	}
	name := strings.Trim(fields[0], `"`)
	version := fields[1]
	return name, version, name != "" && version != ""
}

func looksVersion(version string) bool {
	version = strings.TrimSpace(version)
	if version == "" {
		return false
	}
	if version[0] >= '0' && version[0] <= '9' {
		return true
	}
	return len(version) > 1 && (version[0] == 'v' || version[0] == 'V') && version[1] >= '0' && version[1] <= '9'
}
