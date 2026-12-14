// Package worker runs the API's periodic background jobs.
//
// Every job is tied to a context: it stops when the context is cancelled
// (server shutdown), and it never outlives the server that started it.
// Jobs used to start inside the server constructor with no way to stop
// them, so every server ever built, tests included, kept ticking forever.
package worker

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Job is one periodic task.
type Job struct {
	Name     string
	Interval time.Duration
	// Run does one pass. Its context is cancelled on shutdown and carries a
	// deadline of one interval, so a pass that hangs can't stack up behind
	// the next one.
	Run func(ctx context.Context) error
}

// Group runs jobs until its context ends and lets the caller wait for the
// passes in flight to finish.
type Group struct {
	jobs []Job
	wg   sync.WaitGroup
}

func NewGroup(jobs ...Job) *Group {
	return &Group{jobs: jobs}
}

// Start launches every job. It returns at once; the jobs stop when ctx is
// cancelled. Call Wait to block until they have.
func (g *Group) Start(ctx context.Context) {
	for _, job := range g.jobs {
		g.wg.Add(1)
		go func(job Job) {
			defer g.wg.Done()
			run(ctx, job)
		}(job)
	}
}

// Wait blocks until every job has returned.
func (g *Group) Wait() {
	g.wg.Wait()
}

func run(ctx context.Context, job Job) {
	ticker := time.NewTicker(job.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pass(ctx, job)
		}
	}
}

// pass runs the job once. A panic is logged and the job keeps its
// schedule: one bad pass must not end irrigation timeouts for good.
func pass(ctx context.Context, job Job) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("background job panicked", slog.String("job", job.Name), slog.Any("panic", r))
		}
	}()

	passCtx, cancel := context.WithTimeout(ctx, job.Interval)
	defer cancel()

	if err := job.Run(passCtx); err != nil && ctx.Err() == nil {
		slog.Error("background job failed", slog.String("job", job.Name), slog.String("error", err.Error()))
	}
}
