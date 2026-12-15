//go:build !windows

package cmds

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/infracost/dram/internal/fsutil"
	"github.com/spf13/cobra"
)

const signalHelperEnv = "DRAM_SIGNAL_HELPER"

func TestSignalHelper(t *testing.T) {
	mode := os.Getenv(signalHelperEnv)
	if mode == "" {
		t.Skip("subprocess helper")
	}
	root := &cobra.Command{Use: "helper", SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, _ []string) error {
		release, err := fsutil.LockState(os.Getenv("STATE"), "writer")
		if err != nil {
			return err
		}
		defer release()
		fmt.Println("ready")
		if mode == "ignore" {
			time.Sleep(time.Minute)
			return nil
		}
		<-cmd.Context().Done()
		return cmd.Context().Err()
	}}
	root.SetArgs([]string{})
	err := Execute(root, time.Second)
	var interrupted *InterruptedError
	if errors.As(err, &interrupted) {
		os.Exit(ExitInterrupted)
	}
	os.Exit(0)
}

func TestSignalsStopACommand(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode  string
		sig   syscall.Signal
		limit time.Duration
	}{
		{"honor", syscall.SIGTERM, 900 * time.Millisecond},
		{"honor", syscall.SIGINT, 900 * time.Millisecond},
		{"ignore", syscall.SIGTERM, 5 * time.Second},
	} {
		state := t.TempDir()
		c := exec.Command(exe, "-test.run=^TestSignalHelper$")
		c.Env = append(os.Environ(), signalHelperEnv+"="+tc.mode, "STATE="+state)
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
			t.Fatalf("%s: helper said %q, %v", tc.mode, line, err)
		}
		start := time.Now()
		if err := c.Process.Signal(tc.sig); err != nil {
			t.Fatal(err)
		}
		err = c.Wait()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != ExitInterrupted {
			t.Fatalf("%s %v: exit %v, want %d", tc.mode, tc.sig, err, ExitInterrupted)
		}
		if took := time.Since(start); took > tc.limit {
			t.Fatalf("%s %v: took %v to stop", tc.mode, tc.sig, took)
		}
		release, err := fsutil.LockState(filepath.Clean(state), "writer")
		if err != nil {
			t.Fatalf("%s: writer lock still held: %v", tc.mode, err)
		}
		release()
	}
}
