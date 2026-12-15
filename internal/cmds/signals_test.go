package cmds

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestASignalPendingAsTheCommandReturnsExits130(t *testing.T) {
	signals := make(chan os.Signal, 2)
	root := &cobra.Command{Use: "returns", SilenceUsage: true, SilenceErrors: true, RunE: func(*cobra.Command, []string) error { return nil }}
	root.SetArgs([]string{})
	err := executeWith(root, time.Minute, func(int) { t.Error("exited") }, signals, func() { signals <- syscall.SIGTERM })
	var interrupted *InterruptedError
	if !errors.As(err, &interrupted) {
		t.Fatalf("a signal pending at return gave %v", err)
	}
}

func TestASecondSignalExitsAtOnce(t *testing.T) {
	signals := make(chan os.Signal, 2)
	exited := make(chan int, 1)
	root := &cobra.Command{Use: "stuck", SilenceUsage: true, SilenceErrors: true, RunE: func(cmd *cobra.Command, _ []string) error {
		signals <- syscall.SIGTERM
		<-cmd.Context().Done()
		signals <- os.Interrupt
		select {
		case code := <-exited:
			exited <- code
		case <-time.After(5 * time.Second):
		}
		return nil
	}}
	root.SetArgs([]string{})
	start := time.Now()
	_ = executeWith(root, time.Minute, func(code int) { exited <- code }, signals, func() {})
	select {
	case code := <-exited:
		if code != ExitInterrupted || time.Since(start) > 2*time.Second {
			t.Fatalf("exit %d after %v", code, time.Since(start))
		}
	default:
		t.Fatal("a second signal did not exit")
	}
}
