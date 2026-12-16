package daemon

import (
	"context"
	"net/http"
	"sync"
	"time"

	"go.uber.org/zap"
)

// Discord bans an IP after 10,000 invalid requests in 10 minutes.
const (
	invalidBudgetLimit  = 5000
	invalidBudgetWindow = 10 * time.Minute
)

func isInvalidStatus(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

// Callers passing wait at the same moment can each overshoot the limit by one response.
type invalidBudget struct {
	logger *zap.Logger
	limit  int
	window time.Duration

	mu     sync.Mutex
	events []time.Time
}

func newInvalidBudget(logger *zap.Logger, limit int, window time.Duration) *invalidBudget {
	return &invalidBudget{logger: logger, limit: limit, window: window}
}

func (b *invalidBudget) prune(now time.Time) {
	cutoff := now.Add(-b.window)
	i := 0
	for i < len(b.events) && !b.events[i].After(cutoff) {
		i++
	}
	b.events = b.events[i:]
}

func (b *invalidBudget) delay(now time.Time) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.prune(now)
	if len(b.events) < b.limit {
		return 0
	}

	return b.events[len(b.events)-b.limit].Add(b.window).Sub(now)
}

func (b *invalidBudget) record(now time.Time, status int) {
	if !isInvalidStatus(status) {
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.prune(now)
	b.events = append(b.events, now)
}

func (b *invalidBudget) wait(ctx context.Context) {
	for {
		d := b.delay(time.Now())
		if d <= 0 || ctx.Err() != nil {
			return
		}

		b.logger.Warn("Invalid request budget reached, pausing Discord requests", zap.Duration("pause", d))
		sleepCtx(ctx, d)
	}
}
