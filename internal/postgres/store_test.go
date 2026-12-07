package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
)

// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestStoreAgainstPostgres(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil { // idempotent
		t.Fatalf("second migrate: %v", err)
	}
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}

	in := applications.NewApplication{Company: "Acme_Corp", Role: "SWE", JobURL: "https://acme.example/1", Status: applications.StatusApplied}
	a, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, in); !errors.Is(err, applications.ErrDuplicate) {
		t.Fatalf("duplicate create err = %v, want ErrDuplicate", err)
	}

	st := applications.StatusOffer
	got, err := s.Update(ctx, a.ID, applications.Patch{Status: &st})
	if err != nil || got.Status != applications.StatusOffer {
		t.Fatalf("update = %+v, %v", got, err)
	}

	// "_" must match literally, not as a wildcard.
	items, err := s.List(ctx, applications.ListFilter{Company: "e_c"})
	if err != nil || len(items) != 1 {
		t.Fatalf("list literal = %d items, %v", len(items), err)
	}
	items, err = s.List(ctx, applications.ListFilter{Company: "a_m"})
	if err != nil || len(items) != 0 {
		t.Fatalf("list wildcard = %d items, %v (want 0)", len(items), err)
	}

	stats, err := s.Stats(ctx)
	if err != nil || stats.Total != 1 || stats.ByStatus[applications.StatusOffer] != 1 || len(stats.Weekly) != 1 {
		t.Fatalf("stats = %+v, %v", stats, err)
	}

	// Attention items: open + pending action, soonest due first.
	past := time.Now().Add(-time.Hour)
	act := applications.ActionAssessment
	note := "HackerRank"
	if _, err := s.Update(ctx, a.ID, applications.Patch{Action: &act, ActionNote: &note, ActionDue: &past}); err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(ctx, applications.NewApplication{Company: "Beta", Role: "SWE", Status: applications.StatusApplied, Action: applications.ActionReply})
	if err != nil {
		t.Fatal(err)
	}
	att, err := s.List(ctx, applications.ListFilter{Attention: true})
	if err != nil || len(att) != 2 || att[0].ID != a.ID || att[0].ActionNote != "HackerRank" {
		t.Fatalf("attention list = %+v, %v", att, err)
	}
	stats, err = s.Stats(ctx)
	if err != nil || stats.Attention != 2 || stats.Overdue != 1 {
		t.Fatalf("attention stats = %+v, %v", stats, err)
	}
	none := applications.ActionNone
	got, err = s.Update(ctx, a.ID, applications.Patch{Action: &none})
	if err != nil || got.Action != "" || got.ActionNote != "" || got.ActionDue != nil {
		t.Fatalf("clear action = %+v, %v", got, err)
	}
	if err := s.Delete(ctx, b.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, applications.ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
}
