//go:build windows

package devserver

import (
	"os/exec"
	"strconv"
)

// setProcessGroup is a no-op on Windows. Process-group semantics differ from
// unix; group teardown is handled by terminateGroup via taskkill /T instead.
func setProcessGroup(cmd *exec.Cmd) {}

// terminateGroup tears down the dev command and its child process tree on
// Windows using `taskkill /T /F /PID <pid>`. If taskkill is unavailable it
// falls back to killing the top-level process directly.
func terminateGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	if err := exec.Command("taskkill", "/T", "/F", "/PID", pid).Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// killGroup forces the dev command tree down on Windows. It shares the same
// taskkill-based teardown as terminateGroup since Windows has no separate
// graceful/forceful group-signal distinction here.
func killGroup(cmd *exec.Cmd) error {
	return terminateGroup(cmd)
}
