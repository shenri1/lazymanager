package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/shenri1/lazymanager/internal/manager"
)

// CustomCommand is one [[custom_commands]] entry.
type CustomCommand struct {
	Key         string   `toml:"key"`
	Context     string   `toml:"context"`  // managers, packages or updates
	Managers    []string `toml:"managers"` // empty = all
	Description string   `toml:"description"`
	Command     []string `toml:"command"` // argv, or a shell line when Shell is set
	Confirm     bool     `toml:"confirm"`
	Output      string   `toml:"output"` // details or none
	Shell       bool     `toml:"shell"`
}

var (
	placeholder = regexp.MustCompile(`\{\{\s*\.(\w+)\s*\}\}`)
	shells      = []string{"sh", "bash", "zsh", "dash", "fish", "ksh"}

	// contextPlaceholders are the variables that have a value in each context.
	contextPlaceholders = map[string][]string{
		"managers": {"Manager", "Dir"},
		"packages": {"Manager", "Dir", "Package", "Version"},
		"updates":  {"Manager", "Dir", "Package", "Version", "NewVersion"},
	}
)

// normalizeCustomCommands drops the invalid entries. It runs after the
// keybindings are normalized, because built-in keys win over custom ones.
func (c *Config) normalizeCustomCommands() []string {
	var warnings []string
	taken := map[string]string{"esc": "cancel", "ctrl+c": "quit"}
	for name, keys := range c.Keybinding {
		for _, key := range keys {
			taken[key] = name
		}
	}

	var kept []CustomCommand
	for i, cc := range c.CustomCommands {
		warn := func(format string, args ...any) {
			warnings = append(warnings, fmt.Sprintf("config: custom_commands #%d: ", i+1)+fmt.Sprintf(format, args...))
		}
		cc.Key = strings.TrimSpace(cc.Key)
		cc.Context = strings.ToLower(strings.TrimSpace(cc.Context))
		cc.Output = strings.ToLower(strings.TrimSpace(cc.Output))
		if cc.Output == "" {
			cc.Output = "details"
		}

		allowed, known := contextPlaceholders[cc.Context]
		switch {
		case cc.Key == "":
			warn("missing key; ignored")
			continue
		case taken[cc.Key] != "":
			warn("key %q is already bound to %s; ignored", cc.Key, taken[cc.Key])
			continue
		case !known:
			warn("context must be managers, packages or updates, not %q; ignored", cc.Context)
			continue
		case len(cc.Command) == 0 || strings.TrimSpace(cc.Command[0]) == "":
			warn("missing command; ignored")
			continue
		case cc.Output != "details" && cc.Output != "none":
			warn("output must be details or none, not %q; ignored", cc.Output)
			continue
		}
		if problem := commandProblem(cc, allowed); problem != "" {
			warn("%s; ignored", problem)
			continue
		}
		if other := overlapping(kept, cc); other > 0 {
			warn("key %q is already used by another command for the same context; ignored", cc.Key)
			continue
		}
		for _, name := range cc.Managers {
			if !knownManager(name) {
				warn("unknown manager %q", name)
			}
		}
		if cc.Shell && !cc.Confirm {
			warn("shell = true requires confirm = true; confirmation enabled")
			cc.Confirm = true
		}
		kept = append(kept, cc)
	}
	c.CustomCommands = kept
	return warnings
}

func commandProblem(cc CustomCommand, allowed []string) string {
	usesPlaceholder := false
	for i, arg := range cc.Command {
		for _, match := range placeholder.FindAllStringSubmatch(arg, -1) {
			if !slices.Contains(allowed, match[1]) {
				return fmt.Sprintf("{{.%s}} is not available in context %s", match[1], cc.Context)
			}
			if i == 0 && !cc.Shell {
				return "the program name cannot be a placeholder"
			}
			usesPlaceholder = true
		}
		if strings.Contains(placeholder.ReplaceAllString(arg, ""), "{{") {
			return fmt.Sprintf("invalid placeholder in %q", arg)
		}
	}
	// ["sh", "-c", "... {{.Package}}"] would let a package name run commands.
	if !cc.Shell && usesPlaceholder && slices.Contains(shells, filepath.Base(cc.Command[0])) && slices.Contains(cc.Command, "-c") {
		return "placeholders inside a shell script need shell = true"
	}
	return ""
}

// Expand fills the placeholders with values and returns the argv to run. Each
// value stays inside one argument. A shell command receives the values as
// environment variables instead, so that they are never parsed as shell code.
func (cc CustomCommand) Expand(values map[string]string) (argv, env []string, err error) {
	expand := func(arg string) string {
		return placeholder.ReplaceAllStringFunc(arg, func(match string) string {
			name := placeholder.FindStringSubmatch(match)[1]
			value := values[name]
			if value == "" {
				err = fmt.Errorf("%s has no value for the current selection", match)
				return ""
			}
			if !cc.Shell {
				return value
			}
			variable := "LAZYMANAGER_" + strings.ToUpper(name)
			if pair := variable + "=" + value; !slices.Contains(env, pair) {
				env = append(env, pair)
			}
			return "${" + variable + "}"
		})
	}
	for _, arg := range cc.Command {
		out := expand(arg)
		// Package names come from command output: one must not become an option.
		if !cc.Shell && strings.HasPrefix(arg, "{{") && strings.HasPrefix(out, "-") {
			return nil, nil, fmt.Errorf("refusing argument starting with '-': %q", out)
		}
		argv = append(argv, out)
	}
	if err != nil {
		return nil, nil, err
	}
	if cc.Shell {
		argv = []string{"sh", "-c", strings.Join(argv, " ")}
	}
	return argv, env, nil
}

// overlapping returns the 1-based position of a command that would answer the
// same key press as cc, or 0.
func overlapping(list []CustomCommand, cc CustomCommand) int {
	for i, other := range list {
		if other.Key != cc.Key || other.Context != cc.Context {
			continue
		}
		if len(other.Managers) == 0 || len(cc.Managers) == 0 ||
			slices.ContainsFunc(cc.Managers, other.For) {
			return i + 1
		}
	}
	return 0
}

// For reports whether the command applies to the manager. As in
// IsManagerDisabled, "flatpak" also matches "flatpak (user)".
func (cc CustomCommand) For(managerName string) bool {
	if len(cc.Managers) == 0 {
		return true
	}
	return Config{Managers: ManagersConfig{Disabled: cc.Managers}}.IsManagerDisabled(managerName)
}

func knownManager(name string) bool {
	probe := CustomCommand{Managers: []string{name}}
	return slices.ContainsFunc(manager.Table, func(m manager.Manager) bool { return probe.For(m.Name) })
}
