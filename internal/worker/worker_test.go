package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func waitStopped(t *testing.T, group *Group) {
	t.Helper()
	done := make(chan struct{})
	go func() { group.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("jobs did not stop after the context was cancelled")
	}
}

func TestJobsRunOnTheirIntervalAndStopWithTheContext(t *testing.T) {
	var passes atomic.Int64
	group := NewGroup(Job{Name: "tick", Interval: 10 * time.Millisecond, Run: func(context.Context) error {
		passes.Add(1)
		return nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	group.Start(ctx)
	require.Eventually(t, func() bool { return passes.Load() >= 3 }, 2*time.Second, 5*time.Millisecond)

	cancel()
	waitStopped(t, group)

	// The bug this replaces: jobs kept ticking after their server was gone.
	after := passes.Load()
	time.Sleep(60 * time.Millisecond)
	require.Equal(t, after, passes.Load(), "no pass may run after shutdown")
}

func TestAJobThatNeverStartedLeavesNothingRunning(t *testing.T) {
	var passes atomic.Int64
	NewGroup(Job{Name: "idle", Interval: 5 * time.Millisecond, Run: func(context.Context) error {
		passes.Add(1)
		return nil
	}})

	time.Sleep(40 * time.Millisecond)
	require.Zero(t, passes.Load(), "building a group must not start anything")
}

func TestAFailingOrPanickingPassDoesNotEndTheJob(t *testing.T) {
	var passes atomic.Int64
	group := NewGroup(Job{Name: "flaky", Interval: 5 * time.Millisecond, Run: func(context.Context) error {
		switch passes.Add(1) {
		case 1:
			return errors.New("database unavailable")
		case 2:
			panic("bug in one pass")
		}
		return nil
	}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	group.Start(ctx)

	require.Eventually(t, func() bool { return passes.Load() >= 4 }, 2*time.Second, 5*time.Millisecond)
	cancel()
	waitStopped(t, group)
}

func TestEachPassHasADeadlineAndSeesTheShutdown(t *testing.T) {
	sawDeadline := make(chan bool, 1)
	cancelled := make(chan struct{})
	group := NewGroup(Job{Name: "slow", Interval: 20 * time.Millisecond, Run: func(ctx context.Context) error {
		_, ok := ctx.Deadline()
		select {
		case sawDeadline <- ok:
		default:
		}
		<-ctx.Done() // a pass that would otherwise hang
		select {
		case <-cancelled:
		default:
			close(cancelled)
		}
		return ctx.Err()
	}})

	ctx, cancel := context.WithCancel(context.Background())
	group.Start(ctx)
	require.True(t, <-sawDeadline, "a pass can't run without a deadline")

	cancel()
	waitStopped(t, group)
}
