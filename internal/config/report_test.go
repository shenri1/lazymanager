package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{"valid", "[gui]\nnerd_fonts = true\n", "Config file OK: "},
		{"syntax", "[gui]\nnerd_fonts = @\n", "Failed to load config file. error line: 2"},
		{"values", "[gui]\nselection_style = \"x\"\n[managers]\nstart_tab = \"y\"\n", "error line: 2, 4"},
		{"conflict", "[keybinding]\nremove = \"u\"\n", "error line: 2"},
		{"custom", "[[custom_commands]]\nkey = \"ctrl+o\"\ncontext = \"managers\"\ncommand = [\"true\"]\n\n[[custom_commands]]\n", "error line: 6"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(tt.body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, warnings := LoadFile(path)
			if got := Report(path, []byte(tt.body), warnings); !strings.Contains(got, tt.want) {
				t.Errorf("report = %q, want %q", got, tt.want)
			}
		})
	}
}
