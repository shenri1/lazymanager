package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/shenri1/lazymanager/internal/manager"
)

func perfModel() model {
	mgrs := []manager.Manager{
		{Name: "brew", Kind: "system", List: []string{"brew", "list"}, Info: []string{"brew", "info"}},
		{Name: "apk", Kind: "system", List: []string{"apk", "info"}},
	}
	m := New("/tmp", mgrs)
	m.width, m.height = 120, 30
	m.resize()
	m.packages = []manager.Package{{Name: "a"}, {Name: "b"}}
	m.applyFilter()
	return m
}

func update(m model, msg any) model {
	next, _ := m.Update(msg)
	return next.(model)
}

func TestInfoDebounceAndCache(t *testing.T) {
	m := perfModel()
	m.packageChanged()
	first := m.infoSeq
	m.pCursor = 1
	m.packageChanged()
	if _, cmd := m.Update(infoDueMsg{seq: first, mgr: m.managers[0], pkg: "a"}); cmd != nil {
		t.Error("a superseded selection must not run a command")
	}
	if _, cmd := m.Update(infoDueMsg{seq: m.infoSeq, mgr: m.managers[0], pkg: "b"}); cmd == nil {
		t.Error("the resting selection must load its info")
	}
	m = update(m, infoMsg{key: "brew", pkg: "b", text: "about b"})
	m.setDetails("Details", "")
	if cmd := m.packageChanged(); cmd != nil || m.detailsRaw != "about b" {
		t.Errorf("cached info must show without a command: %q", m.detailsRaw)
	}
}

func TestInfoErrorIsNotCached(t *testing.T) {
	m := perfModel()
	m.packageChanged()
	m = update(m, infoMsg{key: "brew", pkg: "a", err: errors.New("boom")})
	if len(m.infoCache) != 0 {
		t.Error("errors must not be cached")
	}
}

func TestPackageListCache(t *testing.T) {
	m := perfModel()
	m = update(m, packagesMsg{manager: "brew", key: "brew", seq: m.pkgSeq, pkgs: []manager.Package{{Name: "a"}, {Name: "b"}}})
	m.mCursor = 1
	m.managerChanged()
	m.mCursor = 0
	m.managerChanged()
	if len(m.filtered) != 2 || !m.pkgCached || !m.loadPkgs {
		t.Fatalf("revisit must show the cache and reload: %v %v %v", m.filtered, m.pkgCached, m.loadPkgs)
	}
	m.pCursor = 1
	m = update(m, packagesMsg{manager: "brew", key: "brew", seq: m.pkgSeq, pkgs: []manager.Package{{Name: "0"}, {Name: "a"}, {Name: "b"}}})
	if p, _ := m.currentPackage(); p.Name != "b" || m.pkgCached {
		t.Errorf("background reload must keep the selection: %q", p.Name)
	}

	m.startPackages(true)
	m = update(m, packagesMsg{manager: "brew", key: "brew", seq: m.pkgSeq, err: errors.New("boom")})
	if len(m.filtered) != 3 {
		t.Error("a failed reload must keep the cached list")
	}

	m.running = true
	m.finishRun(nil)
	if len(m.infoCache) != 0 || m.pkgCached {
		t.Error("a mutation must discard the caches")
	}
}

func TestRunOutputBatch(t *testing.T) {
	ch := make(chan runMsg, 8)
	ch <- runMsg{text: "one"}
	ch <- runMsg{text: "two"}
	ch <- runMsg{done: true}
	batch, ok := waitRun(ch)().(runBatchMsg)
	if !ok || len(batch) != 3 {
		t.Fatalf("batch = %#v", batch)
	}
	m := perfModel()
	m.running = true
	m = update(m, batch)
	if m.running || !strings.Contains(strings.Join(m.runLines, "\n"), "one\ntwo") {
		t.Errorf("running = %v, lines = %q", m.running, m.runLines)
	}
}

// One iteration is one frame of output on top of a full buffer.
func BenchmarkRunOutput(b *testing.B) {
	for _, bench := range []struct {
		name string
		n    int
	}{{"1line", 1}, {"100lines", 100}} {
		b.Run(bench.name, func(b *testing.B) {
			m := perfModel()
			m.running = true
			for range maxRunLines {
				m.runLines = append(m.runLines, "Unpacking some-package (1.2.3) over (1.2.2) ...")
			}
			batch := make(runBatchMsg, bench.n)
			for i := range batch {
				batch[i] = runMsg{text: "Setting up some-package (1.2.3) ..."}
			}
			for b.Loop() {
				m = update(m, batch)
			}
		})
	}
}
