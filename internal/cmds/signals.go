package cmds

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

// StopGrace is how long a command may keep running after an interrupt or
// SIGTERM before the process exits without it.
const StopGrace = 10 * time.Second

// ErrReported marks a failure the command has already shown, so the exit
// path sets the status without printing it again.
var ErrReported = errors.New("already reported")

// ExitInterrupted is the exit status after an interrupt or SIGTERM.
const ExitInterrupted = 130

// ExitError is the process status a command asks for when the difference
// between its failures matters to whatever called it. With no Err the
// command has already said what happened and nothing more is printed.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

// Unwrap is the failure to print, or the mark that it was already reported.
func (e *ExitError) Unwrap() error {
	if e.Err != nil {
		return e.Err
	}
	return ErrReported
}

// Execute runs root with a context that an interrupt or SIGTERM cancels. A
// second signal, or the command still running grace after the first, ends
// the process with ExitInterrupted.
func Execute(root *cobra.Command, grace time.Duration) error {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	return executeWith(root, grace, os.Exit, signals, func() {})
}

func executeWith(root *cobra.Command, grace time.Duration, exit func(int), signals chan os.Signal, watcherStopped func()) error {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	done, watched := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(watched)
		select {
		case <-done:
			return
		case s := <-signals:
			cancel(fmt.Errorf("stopped by %v", s))
		}
		select {
		case <-done:
		case <-signals:
			exit(ExitInterrupted)
		case <-time.After(grace):
			fmt.Fprintln(os.Stderr, "Error: stopped; the current step did not finish in time")
			exit(ExitInterrupted)
		}
	}()
	err := root.ExecuteContext(ctx)
	close(done)
	<-watched
	watcherStopped()
	select {
	case s := <-signals:
		cancel(fmt.Errorf("stopped by %v", s))
	default:
	}
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		if err == nil {
			err = cause
		}
		return &InterruptedError{Err: err}
	}
	return err
}

// InterruptedError is a command stopped by an interrupt or SIGTERM.
type InterruptedError struct{ Err error }

func (e *InterruptedError) Error() string { return e.Err.Error() }
func (e *InterruptedError) Unwrap() error { return e.Err }
