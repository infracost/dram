package ui

import "testing"

func forceInteractive(t *testing.T, v bool) {
	t.Helper()
	saved := interactive
	t.Cleanup(func() { interactive = saved })
	interactive = func() bool { return v }
}

func TestForcedInteractive(t *testing.T) {
	forceInteractive(t, false)
	if IsInteractive() {
		t.Fatal("forced non-interactive mode ignored")
	}
	forceInteractive(t, true)
	if !IsInteractive() {
		t.Fatal("forced interactive mode ignored")
	}
}
