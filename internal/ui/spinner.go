package ui

import (
	"context"
	"os"
	"sync"

	"github.com/infracost/cliux/spinner"
)

// spinning is the ctx of the running spinner, for SetSpinnerTitle.
var (
	spinningMu sync.Mutex
	spinning   []context.Context
)

// SetSpinnerTitle changes the text beside the active spinner, for progress
// that should update in place. It reports false when no spinner is running,
// so callers can print the progress some other way.
func SetSpinnerTitle(title string) bool {
	spinningMu.Lock()
	defer spinningMu.Unlock()
	if len(spinning) == 0 || !isTerminal(os.Stderr) {
		return false
	}
	spinner.SetTitle(spinning[len(spinning)-1], title)
	return true
}

// RunWithSpinnerErr runs action with a spinner and title on stderr, and
// returns its error. Without a terminal it runs action with no spinner. A
// call inside another shows its title on the running spinner.
func RunWithSpinnerErr(ctx context.Context, title string, action func(context.Context) error) error {
	var err error
	finished := make(chan struct{})
	// action's error goes back to the caller, which reports it, so the
	// spinner leaves no line of its own.
	runErr := spinner.Spinner{Title: title}.Run(ctx, func(ctx context.Context) error {
		defer close(finished)
		spinningMu.Lock()
		spinning = append(spinning, ctx)
		spinningMu.Unlock()
		defer func() {
			spinningMu.Lock()
			spinning = spinning[:len(spinning)-1]
			spinningMu.Unlock()
		}()
		err = action(ctx)
		return nil
	})
	if runErr != nil {
		// Ctrl+C cancels action's ctx; wait so its cleanup runs.
		<-finished
		if err == nil {
			err = runErr
		}
	}
	return err
}
