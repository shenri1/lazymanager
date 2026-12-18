package manager

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
)

// PreviewCmd simulates the upgrade command action applied to names. It is the
// real command with Simulate in place of "-y", so both resolve the same way.
// ok is false when the manager has no simulation for it.
func (m Manager) PreviewCmd(action, names []string) (*exec.Cmd, bool) {
	i := slices.Index(action, "-y")
	if m.Simulate == "" || i < 0 {
		return nil, false
	}
	for _, name := range names {
		if strings.HasPrefix(name, "-") {
			return nil, false
		}
	}
	argv := append(slices.Clone(action), names...)
	argv[i] = m.Simulate
	// The C locale keeps the message PreviewError looks for in English.
	m.Env = append(slices.Clone(m.Env), "LC_ALL=C")
	return m.command(m.SimulateRoot, argv), true
}

// PreviewError returns the real failure of a simulation. dnf exits non-zero
// after answering "no" to itself, which is a success here.
func PreviewError(out string, err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) && strings.Contains(out, "Operation aborted") {
		return nil
	}
	return err
}
