package ui

import (
	"io"
	"os"
	"sync"
)

var output = &outputRouter{target: os.Stderr}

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

func setOutput(w io.Writer) func() {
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
