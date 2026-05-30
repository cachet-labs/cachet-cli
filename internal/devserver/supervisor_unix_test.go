//go:build !windows

package devserver

import (
	"bufio"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestSetProcessGroupSetsSetpgid verifies the deterministic core of the fix:
// setProcessGroup must request a new process group (Setpgid) so the dev command
// becomes its own group leader and the whole tree can later be signalled.
func TestSetProcessGroupSetsSetpgid(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	setProcessGroup(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("setProcessGroup did not initialize SysProcAttr")
	}
	if !cmd.SysProcAttr.Setpgid {
		t.Fatal("setProcessGroup did not set Setpgid = true")
	}
}

// TestSignalHelpersTolerateNilProcess ensures terminateGroup/killGroup are safe
// to call when the command never started (cmd.Process == nil), which can happen
// on a failed Start. They must not panic and must return nil.
func TestSignalHelpersTolerateNilProcess(t *testing.T) {
	cmd := exec.Command("sh", "-c", "true")
	if err := terminateGroup(cmd); err != nil {
		t.Fatalf("terminateGroup on unstarted cmd: %v", err)
	}
	if err := killGroup(cmd); err != nil {
		t.Fatalf("killGroup on unstarted cmd: %v", err)
	}
}

// TestTerminateGroupKillsGrandchild is the behavioral proof of the bug fix: a
// shell (the "sh -c" stand-in) forks a long-lived grandchild (sleep), prints
// the grandchild PID, then waits. Without process-group teardown, killing only
// the shell would orphan the grandchild. terminateGroup must reap the entire
// group, leaving the grandchild gone.
func TestTerminateGroupKillsGrandchild(t *testing.T) {
	// Spawn a grandchild that long-outlives the test, print its PID, then keep
	// the shell alive so the group stays intact until we tear it down.
	script := "sleep 300 & echo $!; wait"
	cmd := exec.Command("sh", "-c", script)
	setProcessGroup(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	devDone := make(chan error, 1)
	go func() { devDone <- cmd.Wait() }()

	// Read the grandchild PID the shell printed.
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		_ = killGroup(cmd)
		<-devDone
		t.Fatalf("read grandchild pid: %v", err)
	}
	grandPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		_ = killGroup(cmd)
		<-devDone
		t.Fatalf("parse grandchild pid %q: %v", line, err)
	}

	// Sanity: grandchild is alive before teardown.
	if err := syscall.Kill(grandPID, 0); err != nil {
		_ = killGroup(cmd)
		<-devDone
		t.Fatalf("grandchild %d not alive before teardown: %v", grandPID, err)
	}

	if err := terminateGroup(cmd); err != nil {
		t.Fatalf("terminateGroup: %v", err)
	}

	// Reap the shell so the kernel releases the grandchild's slot promptly.
	select {
	case <-devDone:
	case <-time.After(5 * time.Second):
		_ = killGroup(cmd)
		<-devDone
		t.Fatal("dev command did not exit after terminateGroup")
	}

	// The grandchild must be gone. Poll briefly to avoid races with kernel
	// reaping. signal 0 returning ESRCH means no such process.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := syscall.Kill(grandPID, 0)
		if err == syscall.ESRCH {
			return // success: grandchild reaped
		}
		if time.Now().After(deadline) {
			// Best-effort cleanup so we never leak a real sleep.
			_ = syscall.Kill(grandPID, syscall.SIGKILL)
			t.Fatalf("grandchild %d still alive after group teardown (err=%v)", grandPID, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
