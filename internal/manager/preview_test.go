package manager

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestPreviewCmd(t *testing.T) {
	m := Manager{Simulate: "-s"}
	action := []string{"apt-get", "-y", "install", "--only-upgrade"}
	c, ok := m.PreviewCmd(action, []string{"a", "b"})
	if !ok || strings.Join(c.Args, " ") != "apt-get -s install --only-upgrade a b" {
		t.Fatalf("preview = %v, %v", c, ok)
	}
	if action[1] != "-y" {
		t.Error("the real command must not change")
	}
	if _, ok := m.PreviewCmd(action, []string{"--purge"}); ok {
		t.Error("a name starting with '-' must be refused")
	}
	if _, ok := (Manager{}).PreviewCmd(action, nil); ok {
		t.Error("no simulation means no preview")
	}
}

func TestPreviewError(t *testing.T) {
	exit := exec.Command("false").Run()
	if PreviewError("Is this ok [y/N]: N\nOperation aborted.\n", exit) != nil {
		t.Error("an aborted simulation is a success")
	}
	if PreviewError("no such repository", exit) == nil {
		t.Error("a failed simulation must be reported")
	}
	if PreviewError("", errors.New("not found")) == nil {
		t.Error("a command that did not run must be reported")
	}
}
