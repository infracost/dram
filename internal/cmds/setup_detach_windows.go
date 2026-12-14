package cmds

import (
	"os/exec"
	"syscall"
)

// detach starts cmd outside this console, so closing the window setup ran in
// doesn't end the review it started.
func detach(cmd *exec.Cmd) {
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP}
}
