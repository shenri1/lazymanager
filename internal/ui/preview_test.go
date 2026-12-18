package ui

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shenri1/lazymanager/internal/manager"
)

func TestUpgradePreview(t *testing.T) {
	m := New("/tmp", []manager.Manager{{Name: "apt", Kind: "system", Simulate: "-s", UpgradeAll: []string{"apt-get", "-y", "upgrade"}}})
	press := func(k string) {
		m = update(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
	}

	press("U")
	if m.confirm != confirmUpgradeAll || m.preview != previewRunning {
		t.Fatalf("confirm = %v, preview = %v", m.confirm, m.preview)
	}
	press("y") // nothing runs before the simulation is shown
	if m.running || m.confirm != confirmUpgradeAll {
		t.Fatal("y must wait for the preview")
	}
	m = update(m, previewMsg{seq: m.previewSeq, out: "Inst bash"})
	if m.preview != previewDone || !strings.Contains(m.detailsRaw, "Inst bash") {
		t.Fatalf("preview = %v, details = %q", m.preview, m.detailsRaw)
	}
	press("n")
	if m.running || m.confirm != confirmNone || m.preview != previewNone {
		t.Fatal("n must cancel")
	}

	press("U")
	old := m.previewSeq
	press("n")
	press("U")
	m = update(m, previewMsg{seq: old, out: "stale"})
	if m.preview != previewRunning {
		t.Fatal("a cancelled simulation must be ignored")
	}
	m = update(m, previewMsg{seq: m.previewSeq, err: errors.New("exit status 100")})
	if m.preview != previewFailed || !strings.Contains(m.detailsRaw, "exit status 100") {
		t.Fatalf("preview = %v, details = %q", m.preview, m.detailsRaw)
	}
}
