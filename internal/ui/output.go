package ui

import (
	"io"
	"sync"

	"github.com/infracost/cliux/out"
)

// output is where status lines go: stderr, above a running spinner.
var output = &outputRouter{target: out.Stderr}

type outputRouter struct {
	mu     sync.Mutex
	target io.Writer
}

func (w *outputRouter) Write(p []byte) (int, error) {
	w.mu.Lock()
	target := w.target
	w.mu.Unlock()
	return target.Write(p)
}

// CaptureOutput sends what Success, Warn, Hint and the like print to w until
// the returned function is called, for a program that draws the screen itself.
func CaptureOutput(w io.Writer) func() {
	output.mu.Lock()
	prev := output.target
	output.target = w
	output.mu.Unlock()
	return func() {
		output.mu.Lock()
		output.target = prev
		output.mu.Unlock()
	}
}
