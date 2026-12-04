package manager

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

// Parsers for the "outdated" commands whose output ParseOutdated cannot read.
// Each returns the NEW version of every package.

func parsePnpmOutdated(out string) ([]Package, error) {
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	var deps map[string]struct{ Latest string }
	if err := json.Unmarshal([]byte(out), &deps); err != nil {
		return nil, err
	}
	var pkgs []Package
	for name, d := range deps {
		pkgs = append(pkgs, Package{Name: name, Version: d.Latest})
	}
	return pkgs, nil
}

func parseComposerOutdated(out string) ([]Package, error) {
	// "[]" is what an empty project prints.
	if s := strings.TrimSpace(out); s == "" || s == "[]" {
		return nil, nil
	}
	var report struct {
		Installed []struct{ Name, Version, Latest string }
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		return nil, err
	}
	var pkgs []Package
	for _, p := range report.Installed {
		if p.Latest != "" && p.Latest != p.Version { // abandoned but current packages are listed too
			pkgs = append(pkgs, Package{Name: p.Name, Version: p.Latest})
		}
	}
	return pkgs, nil
}

// parseYarnOutdated reads Yarn 1's JSON lines; only the "table" one matters.
func parseYarnOutdated(out string) ([]Package, error) {
	var pkgs []Package
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		var msg struct {
			Type string
			Data json.RawMessage
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			return nil, errors.New("yarn outdated needs Yarn 1")
		}
		if msg.Type != "table" {
			continue
		}
		var table struct{ Body [][]string }
		if err := json.Unmarshal(msg.Data, &table); err != nil {
			return nil, err
		}
		for _, row := range table.Body { // Package, Current, Wanted, Latest, ...
			if len(row) > 3 {
				pkgs = append(pkgs, Package{Name: row[0], Version: row[3]})
			}
		}
	}
	return pkgs, nil
}

// parseCargoOutdated reads cargo-outdated JSON: one object per workspace member.
func parseCargoOutdated(out string) ([]Package, error) {
	var pkgs []Package
	seen := map[string]bool{}
	dec := json.NewDecoder(strings.NewReader(out))
	for {
		var member struct {
			Dependencies []struct{ Name, Latest string }
		}
		if err := dec.Decode(&member); errors.Is(err, io.EOF) {
			return pkgs, nil
		} else if err != nil {
			return nil, err
		}
		for _, d := range member.Dependencies {
			if d.Latest == "" || d.Latest == "---" || d.Latest == "Removed" || seen[d.Name] {
				continue
			}
			seen[d.Name] = true
			pkgs = append(pkgs, Package{Name: d.Name, Version: d.Latest})
		}
	}
}

// bundleLine matches "rails (newest 7.1.0, installed 7.0.0, requested ~> 7.0)".
var bundleLine = regexp.MustCompile(`(?m)^(\S+) \(newest ([^,\s)]+)`)

func parseBundleOutdated(out string) ([]Package, error) {
	var pkgs []Package
	for _, f := range bundleLine.FindAllStringSubmatch(out, -1) {
		pkgs = append(pkgs, Package{Name: f[1], Version: f[2]})
	}
	return pkgs, nil
}

// parseBunOutdated reads the table "| Package | Current | Update | Latest |",
// drawn with ASCII or box characters. bun has no JSON output for it.
func parseBunOutdated(out string) ([]Package, error) {
	var pkgs []Package
	for _, line := range strings.Split(strings.ReplaceAll(out, "│", "|"), "\n") {
		cells := strings.Split(strings.Trim(strings.TrimSpace(line), "|"), "|")
		if !strings.HasPrefix(strings.TrimSpace(line), "|") || len(cells) < 4 {
			continue
		}
		name := strings.Fields(cells[0]) // drops the " (dev)" suffix
		latest := strings.TrimSpace(cells[3])
		if len(name) == 0 || name[0] == "Package" || strings.Trim(name[0], "-") == "" {
			continue
		}
		pkgs = append(pkgs, Package{Name: name[0], Version: latest})
	}
	return pkgs, nil
}
