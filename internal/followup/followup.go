// Package followup periodically flags stale applications for a follow-up.
package followup

import (
	"context"
	"log/slog"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
)

// Run flags follow-ups once after delay, then every interval, until ctx is done.
// The store's update is idempotent, so overlapping runs (e.g. two instances) are harmless.
func Run(ctx context.Context, store applications.Store, p applications.FollowUpPolicy,
	delay, interval time.Duration, log *slog.Logger) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		runCtx, cancel := context.WithTimeout(ctx, time.Minute)
		flagged, err := store.FlagFollowUps(runCtx, p)
		cancel()
		if err != nil {
			log.Error("follow-up run failed", "err", err)
		} else if len(flagged) > 0 {
			companies := make([]string, len(flagged))
			for i, a := range flagged {
				companies[i] = a.Company
			}
			log.Info("follow-ups flagged", "count", len(flagged), "companies", companies)
		}
		timer.Reset(interval)
	}
}
