package applications

import (
	"context"
	"testing"
	"time"
)

func TestFlagFollowUps(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	m := NewMemoryStore()
	m.SetClock(func() time.Time { return now })
	p := FollowUpPolicy{After: 10 * 24 * time.Hour, MaxNudges: 2, DueIn: 48 * time.Hour}

	at := func(daysAgo int) *time.Time { t := now.AddDate(0, 0, -daysAgo); return &t }
	add := func(company string, daysAgo int, status Status, action Action) Application {
		a, err := m.Create(ctx, NewApplication{Company: company, Role: "SWE", Status: status, Action: action, AppliedAt: at(daysAgo)})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	amazonOld := add("Amazon", 20, StatusApplied, "")
	add("Amazon", 15, StatusApplied, "")         // same company: only the oldest is flagged
	add("Fresh", 3, StatusApplied, "")           // too recent
	add("Busy", 30, StatusApplied, "")           // company already has an open action...
	add("Busy", 1, StatusScreening, ActionReply) // ...here
	add("Gone", 30, StatusRejected, "")          // closed
	add("Unknown employer (via Indeed)", 30, StatusApplied, "")
	recruiter, _ := m.Create(ctx, NewApplication{Company: "Agency", Role: "SWE", Status: StatusScreening, Source: "recruiter-email", AppliedAt: at(12)})

	flagged, err := m.FlagFollowUps(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(flagged) != 2 || flagged[0].ID != amazonOld.ID || flagged[1].ID != recruiter.ID {
		t.Fatalf("flagged = %+v, want oldest Amazon and Agency", flagged)
	}
	if flagged[1].ActionNote != "No reply in 10+ days: send the recruiter a short follow-up" || !flagged[0].ActionDue.Equal(now.Add(48*time.Hour)) {
		t.Fatalf("note/due wrong: %+v", flagged)
	}

	// Idempotent: a second run flags nothing new.
	if again, _ := m.FlagFollowUps(ctx, p); len(again) != 0 {
		t.Fatalf("second run flagged %d", len(again))
	}

	// User marks Amazon done; it is nudged again only after another 10 days, and at most twice.
	none := ActionNone
	if _, err := m.Update(ctx, amazonOld.ID, Patch{Action: &none}); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.FlagFollowUps(ctx, p); len(got) != 1 || got[0].ID == amazonOld.ID {
		t.Fatalf("after done, same day = %+v, want only the other Amazon application", got)
	}
}
