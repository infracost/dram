package cmds

import (
	"os/exec"
	"syscall"
)

// detach starts cmd outside this console, so closing the window setup ran in
// doesn't end the review it started. The review gets a hidden console of its
// own, which the programs it starts share; with none, each would open a
// window.
func detach(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP}
}
