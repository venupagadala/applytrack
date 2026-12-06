package postgres

import (
	"context"
	"errors"
	"os"
	"testing"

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

	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, applications.ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
}
