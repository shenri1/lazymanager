package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCustomCommands(t *testing.T) {
	body := `
[[custom_commands]]
key = "ctrl+o"
context = "packages"
managers = ["npm", "pnpm"]
command = ["xdg-open", "https://www.npmjs.com/package/{{.Package}}"]

[[custom_commands]]
key = "ctrl+o"
context = "packages"
managers = ["pip"]
command = ["echo a | cat"]
shell = true

[[custom_commands]]
key = "u"
context = "packages"
command = ["true"]

[[custom_commands]]
key = "ctrl+b"
context = "panel"
command = ["true"]

[[custom_commands]]
key = "ctrl+d"
context = "managers"
command = ["echo", "{{.Package}}"]

[[custom_commands]]
key = "ctrl+e"
context = "packages"
command = ["echo", "{{Package}}"]

[[custom_commands]]
key = "ctrl+f"
context = "packages"
command = ["sh", "-c", "echo {{.Package}}"]

[[custom_commands]]
key = "ctrl+o"
context = "packages"
managers = ["npm"]
command = ["true"]
`
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, warnings := LoadFile(path)

	if len(cfg.CustomCommands) != 2 {
		t.Fatalf("kept %d commands, want 2: %v", len(cfg.CustomCommands), warnings)
	}
	first, shell := cfg.CustomCommands[0], cfg.CustomCommands[1]
	if first.Output != "details" || first.Confirm || !first.For("pnpm") || first.For("pip") {
		t.Errorf("first = %+v", first)
	}
	if !shell.Confirm {
		t.Error("shell = true must force confirmation")
	}

	joined := strings.Join(warnings, "\n")
	for _, want := range []string{
		"#2: shell = true requires confirm",
		"#3: key \"u\" is already bound to upgrade",
		"#4: context must be",
		"#5: {{.Package}} is not available in context managers",
		"#6: invalid placeholder",
		"#7: placeholders inside a shell script",
		"#8: key \"ctrl+o\" is already used",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q:\n%s", want, joined)
		}
	}
}

func TestExpandCustomCommand(t *testing.T) {
	values := map[string]string{"Package": "a; rm -rf ~", "Version": "1.0"}

	cc := CustomCommand{Command: []string{"open", "https://x/{{.Package}}", "{{ .Version }}"}}
	argv, env, err := cc.Expand(values)
	if want := []string{"open", "https://x/a; rm -rf ~", "1.0"}; err != nil || !slices.Equal(argv, want) || env != nil {
		t.Errorf("argv = %q, env = %q, err = %v", argv, env, err)
	}

	cc = CustomCommand{Shell: true, Command: []string{"echo {{.Package}} {{.Package}} | cat"}}
	argv, env, err = cc.Expand(values)
	wantArgv := []string{"sh", "-c", "echo ${LAZYMANAGER_PACKAGE} ${LAZYMANAGER_PACKAGE} | cat"}
	wantEnv := []string{"LAZYMANAGER_PACKAGE=a; rm -rf ~"}
	if err != nil || !slices.Equal(argv, wantArgv) || !slices.Equal(env, wantEnv) {
		t.Errorf("argv = %q, env = %q, err = %v", argv, env, err)
	}

	cc = CustomCommand{Command: []string{"echo", "{{.NewVersion}}"}}
	if _, _, err := cc.Expand(values); err == nil {
		t.Error("a missing value must be an error")
	}
	cc = CustomCommand{Command: []string{"echo", "{{.Package}}"}}
	if _, _, err := cc.Expand(map[string]string{"Package": "--force"}); err == nil {
		t.Error("a value must not become an option")
	}
}

func TestCustomCommandValidation(t *testing.T) {
	valid := CustomCommand{Key: "ctrl+o", Context: "updates", Command: []string{"echo", "{{.NewVersion}}"}}
	tests := []struct {
		name    string
		change  func(*CustomCommand)
		kept    bool
		warning string // empty = none
	}{
		{"valid", func(*CustomCommand) {}, true, ""},
		{"case and spaces", func(c *CustomCommand) { c.Context, c.Output = " Updates ", "NONE" }, true, ""},
		{"no key", func(c *CustomCommand) { c.Key = " " }, false, "missing key"},
		{"reserved key", func(c *CustomCommand) { c.Key = "esc" }, false, "already bound"},
		{"no command", func(c *CustomCommand) { c.Command = nil }, false, "missing command"},
		{"empty program", func(c *CustomCommand) { c.Command = []string{""} }, false, "missing command"},
		{"output", func(c *CustomCommand) { c.Output = "popup" }, false, "output must be"},
		{"unknown variable", func(c *CustomCommand) { c.Command = []string{"echo", "{{.Name}}"} }, false, "not available"},
		{"wrong context", func(c *CustomCommand) { c.Context = "packages" }, false, "not available"},
		{"unclosed", func(c *CustomCommand) { c.Command = []string{"echo", "{{.Package"} }, false, "invalid placeholder"},
		{"program", func(c *CustomCommand) { c.Command = []string{"{{.Package}}"} }, false, "program name"},
		{"unknown manager", func(c *CustomCommand) { c.Managers = []string{"nmp"} }, true, "unknown manager"},
		{"scoped manager", func(c *CustomCommand) { c.Managers = []string{"flatpak"} }, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cc := valid
			tt.change(&cc)
			cfg := Default()
			cfg.CustomCommands = []CustomCommand{cc}
			warnings := strings.Join(cfg.normalizeCustomCommands(), "\n")
			if kept := len(cfg.CustomCommands) == 1; kept != tt.kept {
				t.Errorf("kept = %v, want %v: %s", kept, tt.kept, warnings)
			}
			if (tt.warning == "") != (warnings == "") || !strings.Contains(warnings, tt.warning) {
				t.Errorf("warnings = %q, want %q", warnings, tt.warning)
			}
		})
	}
}
