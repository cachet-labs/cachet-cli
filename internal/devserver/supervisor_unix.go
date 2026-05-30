//go:build !windows

package devserver

import (
	"os/exec"
	"syscall"
)

// setProcessGroup makes cmd the leader of a new process group before it is
// started. With Setpgid the started child becomes its own group leader, so the
// resulting pgid equals the child's pid. This lets terminateGroup/killGroup
// signal the entire tree the dev command forks (sh -> node/vite/...), instead
// of only the sh wrapper, which would otherwise orphan the real server and keep
// the port held (EADDRINUSE on the next run).
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// terminateGroup sends SIGTERM to the whole process group of cmd, asking it to
// shut down gracefully. It is a no-op if the process has not started or has
// already exited.
func terminateGroup(cmd *exec.Cmd) error {
	return signalGroup(cmd, syscall.SIGTERM)
}

// killGroup sends SIGKILL to the whole process group of cmd, forcing it down.
// It is used as an escalation after terminateGroup's grace period elapses.
func killGroup(cmd *exec.Cmd) error {
	return signalGroup(cmd, syscall.SIGKILL)
}

// signalGroup delivers sig to the entire process group led by cmd. Because
// setProcessGroup made the child its own group leader, the group id equals the
// child's pid; signalling the negative pid (-pgid) reaches every member of the
// group. It resolves the pgid from the kernel rather than assuming it; if that
// lookup fails (group already gone, or the child was never grouped) it falls
// back to signalling the leader process directly so we never silently no-op.
func signalGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	pgid, err := syscall.Getpgid(pid)
	if err != nil {
		return syscall.Kill(pid, sig)
	}
	return syscall.Kill(-pgid, sig)
}
