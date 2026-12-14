//go:build !windows

package cmds

import (
	"os/exec"
	"syscall"
)

// detach puts cmd in its own session, so closing the terminal setup ran in
// doesn't end the review it started.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
