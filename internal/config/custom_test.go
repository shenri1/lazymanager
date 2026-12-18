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
