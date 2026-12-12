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

	// Recruiter contact: set on create, patch one field, clear.
	c, err := s.Create(ctx, applications.NewApplication{Company: "Gamma", Role: "SWE", Status: applications.StatusApplied,
		ContactName: "Kanchan", ContactEmail: "k@example.com"})
	if err != nil || c.ContactName != "Kanchan" || c.ContactEmail != "k@example.com" {
		t.Fatalf("create with contact = %+v, %v", c, err)
	}
	email := "new@example.com"
	got, err = s.Update(ctx, c.ID, applications.Patch{ContactEmail: &email})
	if err != nil || got.ContactEmail != email || got.ContactName != "Kanchan" {
		t.Fatalf("patch contact = %+v, %v", got, err)
	}
	empty := ""
	got, err = s.Update(ctx, c.ID, applications.Patch{ContactName: &empty, ContactEmail: &empty})
	if err != nil || got.ContactName != "" || got.ContactEmail != "" || got.Company != "Gamma" {
		t.Fatalf("clear contact = %+v, %v", got, err)
	}
	if err := s.Delete(ctx, c.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a.ID); !errors.Is(err, applications.ErrNotFound) {
		t.Fatalf("get after delete err = %v", err)
	}
}

func TestFlagFollowUpsAgainstPostgres(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	daysAgo := func(d int) *time.Time { t := time.Now().AddDate(0, 0, -d); return &t }
	mk := func(company, source string, d int, action applications.Action) applications.Application {
		a, err := s.Create(ctx, applications.NewApplication{Company: company, Role: "SWE", Source: source,
			Status: applications.StatusApplied, Action: action, AppliedAt: daysAgo(d)})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	oldest := mk("Amazon", "", 20, "")
	mk("Amazon", "", 15, "")
	mk("Fresh", "", 2, "")
	mk("Busy", "", 30, "")
	mk("Busy", "", 1, applications.ActionReply)
	mk("Unknown employer (via Indeed)", "", 30, "")
	agency := mk("Agency", "recruiter-email", 12, "")

	p := applications.FollowUpPolicy{After: 10 * 24 * time.Hour, MaxNudges: 2, DueIn: 48 * time.Hour}
	flagged, err := s.FlagFollowUps(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[int64]applications.Application{}
	for _, a := range flagged {
		ids[a.ID] = a
	}
	if len(flagged) != 2 || ids[oldest.ID].Action != applications.ActionFollowUp || ids[agency.ID].ActionDue == nil {
		t.Fatalf("flagged = %+v", flagged)
	}
	if ids[agency.ID].ActionNote != applications.FollowUpNote("recruiter-email", p.After) {
		t.Fatalf("agency note = %q", ids[agency.ID].ActionNote)
	}
	if again, err := s.FlagFollowUps(ctx, p); err != nil || len(again) != 0 {
		t.Fatalf("second run = %d, %v", len(again), err)
	}

	// Done, then 11 days pass: nudged a second time; after that, never again.
	none := applications.ActionNone
	for nudge := 2; nudge <= 3; nudge++ {
		if _, err := s.Update(ctx, agency.ID, applications.Patch{Action: &none}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE applications SET nudged_at = now() - interval '11 days' WHERE id = $1`, agency.ID); err != nil {
			t.Fatal(err)
		}
		got, err := s.FlagFollowUps(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		hit := false
		for _, a := range got {
			hit = hit || a.ID == agency.ID
		}
		if want := nudge == 2; hit != want {
			t.Fatalf("nudge %d: flagged agency = %v, want %v", nudge, hit, want)
		}
	}
}

// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestMigrateCanonicalizesSavedJobURLs(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	// Rows saved before canonical links existed: two of them are the same LinkedIn posting.
	if _, err := s.pool.Exec(ctx, `INSERT INTO applications (company, role, job_url) VALUES
		('Acme', 'SWE', 'https://www.linkedin.com/jobs/view/111/?trk=a'),
		('Acme', 'SWE', 'https://linkedin.com/jobs/view/go-at-acme-111?refId=b'),
		('Beta', 'SWE', 'http://beta.example/jobs/2/?utm_source=x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = $1`, canonicalJobURLsMigration); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	want := map[int64]string{
		1: "https://linkedin.com/jobs/view/111",
		2: "https://linkedin.com/jobs/view/go-at-acme-111?refId=b", // duplicate keeps its original link
		3: "https://beta.example/jobs/2",
	}
	for id, url := range want {
		a, err := s.Get(ctx, id)
		if err != nil || a.JobURL != url {
			t.Errorf("row %d job_url = %q, %v; want %q", id, a.JobURL, err, url)
		}
	}
}
