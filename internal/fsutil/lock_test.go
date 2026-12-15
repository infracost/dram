package fsutil

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLockWaitsForTheHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "token.json.lock")
	release, err := Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Lock(short, path); err == nil {
		t.Fatal("a second lock was taken while the first was held")
	}
	go func() { time.Sleep(50 * time.Millisecond); release() }()
	wait, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	again, err := Lock(wait, path)
	if err != nil {
		t.Fatal("the lock was not handed over:", err)
	}
	again()
}

func TestLockStateFailsAtOnce(t *testing.T) {
	state := t.TempDir()
	release, err := LockState(state, "writer")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := LockState(state, "writer"); !errors.Is(err, ErrHeld) || !strings.Contains(err.Error(), "AI writer is running") {
		t.Fatalf("second LockState: %v", err)
	}
}
