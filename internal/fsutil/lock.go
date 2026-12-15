package fsutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Lock takes an exclusive lock on path, creating it and its directory, and
// waits for another process to let go until ctx is done. With a ctx that is
// already done it tries once. The returned function releases the lock. Errors
// other than another holder, such as a filesystem without locks, return at once.
func Lock(ctx context.Context, path string) (release func(), err error) {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600) // #nosec G304 -- the caller names its own lock file
	if e != nil {
		return nil, e
	}
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	for {
		if e = tryLock(f); e == nil {
			return func() { unlock(f); _ = f.Close() }, nil
		}
		if !heldElsewhere(e) {
			_ = f.Close()
			return nil, fmt.Errorf("could not lock %s: %w", path, e)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("%s is held by another process: %w", path, e)
		case <-retry.C:
		}
	}
}

// ErrHeld is the error LockState wraps when another process holds the lock.
var ErrHeld = errors.New("held by another process")

// LockState takes the named lock in the state directory without waiting, so
// a second process fails at once with an error wrapping ErrHeld.
func LockState(state, name string) (func(), error) { return LockStateWait(state, name, 0) }

// LockStateWait is LockState waiting up to wait for another process to let
// go.
func LockStateWait(state, name string, wait time.Duration) (func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	release, err := Lock(ctx, filepath.Join(state, name+".lock"))
	if err != nil && heldElsewhere(err) {
		return nil, fmt.Errorf("another AI %s is running for this state directory: %w (%w)", name, errors.Unwrap(err), ErrHeld)
	}
	return release, err
}
