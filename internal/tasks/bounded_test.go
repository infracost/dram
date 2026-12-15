package tasks

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEachBoundedStartsNothingAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls atomic.Int32
	eachBounded(ctx, 50, func(int) { calls.Add(1) })
	if calls.Load() != 0 {
		t.Fatalf("%d calls after cancel", calls.Load())
	}

	saved := gitWorkers
	gitWorkers = 2
	defer func() { gitWorkers = saved }()
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	var started sync.WaitGroup
	started.Add(2)
	var late atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		eachBounded(ctx, 10, func(i int) {
			if ctx.Err() != nil {
				late.Add(1)
			}
			if i < 2 {
				started.Done()
				<-release
			}
		})
	}()
	started.Wait()
	time.Sleep(20 * time.Millisecond)
	cancel()
	close(release)
	<-done
	if late.Load() != 0 {
		t.Fatalf("%d calls started after cancel", late.Load())
	}
}
