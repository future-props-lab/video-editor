package compositor

import (
	"context"
	"errors"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"testing"
	"time"
)

func TestPreviewWaitsForOwnedWorkerAndCancelledReplacementLeavesQueue(t *testing.T) {
	e := New("", "", "", "", nil)
	first, _ := e.acquireFrame(context.Background())
	defer first()
	second, _ := e.acquireFrame(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		release, err := e.acquireFrame(ctx)
		if release != nil {
			release()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatal("ordinary replacement was rejected instead of queued", err)
	case <-time.After(20 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("obsolete preview did not leave queue")
	}
	ready := make(chan func(), 1)
	go func() {
		release, err := e.acquireFrame(context.Background())
		if err != nil {
			t.Error(err)
		}
		ready <- release
	}()
	second()
	select {
	case release := <-ready:
		if release == nil {
			t.Fatal("worker slot lost")
		}
		release()
	case <-time.After(time.Second):
		t.Fatal("latest preview did not run after slot released")
	}
}

func TestPreviewQueueRemainsBoundedAndCancelledRequestDoesNotConsumeSlot(t *testing.T) {
	e := New("", "", "", "", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.acquireFrame(ctx); !errors.Is(err, context.Canceled) || len(e.slots) != 0 {
		t.Fatal("cancelled request took worker", err)
	}
	for range cap(e.slots) {
		e.slots <- struct{}{}
	}
	for range cap(e.waiters) {
		e.waiters <- struct{}{}
	}
	_, err := e.acquireFrame(context.Background())
	var problem *fault.Error
	if !errors.As(err, &problem) || problem.Status != 429 {
		t.Fatal("overload lost its explicit bound", err)
	}
}
