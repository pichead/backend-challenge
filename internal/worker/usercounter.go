// Package worker holds background jobs that run next to the HTTP server.
package worker

import (
	"context"
	"log"
	"time"
)

const (
	// DefaultInterval is how often the user count is logged (set by the brief).
	DefaultInterval = 10 * time.Second
	// DefaultTimeout bounds a single count, so a stuck database cannot hold up the loop.
	DefaultTimeout = 5 * time.Second
)

// Counter returns the total number of users (implemented by the MongoDB repository).
type Counter interface {
	Count(ctx context.Context) (int64, error)
}

// UserCounter logs the total number of users on a fixed interval.
type UserCounter struct {
	Counter  Counter
	Interval time.Duration // DefaultInterval when zero or negative
	Timeout  time.Duration // DefaultTimeout when zero or negative
	Logger   *log.Logger   // the standard logger when nil
}

// Run logs the user count every Interval until ctx is cancelled, then returns.
// A failed count is logged and the loop carries on: a short database outage
// must not stop the job for good.
func (u UserCounter) Run(ctx context.Context) {
	interval, timeout, logger := u.Interval, u.Timeout, u.Logger
	if interval <= 0 {
		interval = DefaultInterval
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if logger == nil {
		logger = log.Default()
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			u.logOnce(ctx, timeout, logger)
		}
	}
}

func (u UserCounter) logOnce(ctx context.Context, timeout time.Duration, logger *log.Logger) {
	countCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	n, err := u.Counter.Count(countCtx)
	switch {
	case ctx.Err() != nil:
		// Shutting down: a count cut short by cancellation is not worth reporting.
	case err != nil:
		logger.Printf("user counter: count failed: %v", err)
	default:
		logger.Printf("user counter: total users = %d", n)
	}
}
