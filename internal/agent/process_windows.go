//go:build windows

package agent

import (
	"os/exec"
	"strconv"
	"time"
)

func ConfigureProcess(c *exec.Cmd) {
	c.WaitDelay = 2 * time.Second
	c.Cancel = func() error {
		if c.Process == nil {
			return nil
		}
		// Terminate descendants too, including an explicitly configured wrapper.
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)) // #nosec G204 -- fixed taskkill binary given the child process id
		if err := kill.Run(); err != nil {
			return c.Process.Kill()
		}
		return nil
	}
}
