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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	daysAgo := func(d int) *time.Time { t := time.Now().AddDate(0, 0, -d); return &t }
	// mk saves an application last updated d days ago.
	mk := func(company, source string, d int, status applications.Status, action applications.Action) applications.Application {
		a, err := s.Create(ctx, applications.NewApplication{Company: company, Role: "SWE", Source: source,
			Status: status, Action: action, AppliedAt: daysAgo(30)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE applications SET updated_at = $2 WHERE id = $1`, a.ID, daysAgo(d)); err != nil {
			t.Fatal(err)
		}
		return a
	}
	screening := applications.StatusScreening
	mk("Uber", "", 30, applications.StatusApplied, "") // no one has responded: nothing to do
	oldest := mk("Amazon", "", 20, screening, "")
	mk("Amazon", "", 15, screening, "")
	mk("Fresh", "", 2, screening, "")
	mk("Busy", "", 30, screening, "")
	mk("Busy", "", 1, screening, applications.ActionReply)
	mk("Unknown employer (via Indeed)", "", 30, screening, "")
	agency := mk("Agency", "recruiter-email", 12, screening, "")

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
		if _, err := s.pool.Exec(ctx, `UPDATE applications SET updated_at = now() - interval '11 days' WHERE id = $1`, agency.ID); err != nil {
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
func TestFlagFollowUpsAfterInterviewAgainstPostgres(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	daysAgo := func(d int) *time.Time { t := time.Now().AddDate(0, 0, -d); return &t }
	// age moves the last update, and an interview marked done in it, back d days.
	age := func(id int64, d int) {
		if _, err := s.pool.Exec(ctx, `UPDATE applications SET updated_at = $2,
			interview_at = CASE WHEN interview_at = updated_at THEN $2 ELSE interview_at END WHERE id = $1`, id, daysAgo(d)); err != nil {
			t.Fatal(err)
		}
	}
	p := applications.FollowUpPolicy{After: 10 * 24 * time.Hour, AfterInterview: 3 * 24 * time.Hour, MaxNudges: 2, DueIn: 48 * time.Hour}
	cases := []struct {
		company  string
		status   applications.Status
		action   applications.Action
		due      *time.Time
		done     bool
		updated  int // days ago
		reminded bool
	}{
		{"Undated", applications.StatusInterviewing, "", nil, false, 4, true},
		{"UndatedRecent", applications.StatusInterviewing, "", nil, false, 1, false},
		{"DoneNoReply", applications.StatusInterviewing, applications.ActionInterview, daysAgo(6), true, 4, true},
		{"DoneScreening", applications.StatusScreening, applications.ActionInterview, daysAgo(6), true, 4, true},
		{"DoneApplied", applications.StatusApplied, applications.ActionInterview, daysAgo(6), true, 4, true},
		{"DoneNoDate", applications.StatusScreening, applications.ActionInterview, nil, true, 4, true},
		{"DoneEarly", applications.StatusInterviewing, applications.ActionInterview, daysAgo(-2), true, 4, false},
		{"LeftOnList", applications.StatusScreening, applications.ActionInterview, daysAgo(4), false, 6, true},
		{"HeldYesterday", applications.StatusInterviewing, applications.ActionInterview, daysAgo(1), false, 6, false},
		{"Upcoming", applications.StatusInterviewing, applications.ActionInterview, daysAgo(-2), false, 6, false},
		{"PendingNoDate", applications.StatusInterviewing, applications.ActionInterview, nil, false, 6, false},
		{"HeardBack", applications.StatusInterviewing, applications.ActionInterview, daysAgo(4), false, 1, false},
		{"Offer", applications.StatusOffer, applications.ActionInterview, daysAgo(4), false, 6, false},
		{"Rejected", applications.StatusRejected, applications.ActionInterview, daysAgo(4), false, 6, false},
		{"ScreeningOnly", applications.StatusScreening, "", nil, false, 4, false},
		{"AppliedOnly", applications.StatusApplied, "", nil, false, 30, false},
	}
	none, interview := applications.ActionNone, applications.ActionInterview
	ids := map[string]int64{}
	for _, c := range cases {
		a, err := s.Create(ctx, applications.NewApplication{Company: c.company, Role: "SWE", Status: c.status, Action: c.action, ActionDue: c.due})
		if err != nil {
			t.Fatal(err)
		}
		if c.done {
			if _, err := s.Update(ctx, a.ID, applications.Patch{Action: &none}); err != nil {
				t.Fatal(err)
			}
		}
		age(a.ID, c.updated)
		ids[c.company] = a.ID
	}
	quiet, err := s.Create(ctx, applications.NewApplication{Company: "Undated", Role: "Other", Status: applications.StatusScreening})
	if err != nil {
		t.Fatal(err)
	}
	age(quiet.ID, 12)
	if _, err := s.FlagFollowUps(ctx, p); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Get(ctx, quiet.ID); err != nil || a.Action != applications.ActionNone {
		t.Errorf("screening action = %q, %v; want none while the company has an interview reminder", a.Action, err)
	}
	for _, c := range cases {
		a, err := s.Get(ctx, ids[c.company])
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Action == applications.ActionFollowUp && a.ActionNote == applications.InterviewFollowUpNote(p.AfterInterview); got != c.reminded {
			t.Errorf("%s: reminded = %v, want %v (%+v)", c.company, got, c.reminded, a)
		}
	}

	// run applies the patch, lets 4 days pass and reports whether the job reminded.
	run := func(id int64, patch applications.Patch) bool {
		t.Helper()
		if _, err := s.Update(ctx, id, patch); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE applications SET updated_at = updated_at - interval '4 days',
			interview_at = interview_at - interval '4 days', action_due = action_due - interval '4 days' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.FlagFollowUps(ctx, p); err != nil {
			t.Fatal(err)
		}
		a, err := s.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Action == applications.ActionFollowUp
	}

	screening, interviewing, assessment := applications.StatusScreening, applications.StatusInterviewing, applications.StatusAssessment
	done := applications.Patch{Action: &none}
	id := ids["DoneNoReply"]
	if !run(id, done) || run(id, done) {
		t.Error("want exactly two reminders per interview")
	}
	if !run(id, applications.Patch{Action: &interview, ActionDue: daysAgo(4)}) {
		t.Error("a new interview should start the count again")
	}
	if !run(id, done) || run(id, done) {
		t.Error("want exactly two reminders for the new interview")
	}
	if run(id, applications.Patch{Status: &screening}) {
		t.Error("a move to screening should end the interview's reminders")
	}
	if !run(id, applications.Patch{Status: &interviewing}) {
		t.Error("a new status should start the count again")
	}
	if run(ids["PendingNoDate"], applications.Patch{Status: &assessment, Action: &none}) {
		t.Error("a move to assessment should end the interview's reminders")
	}

	// A status move while the interview is still pending.
	id = ids["DoneScreening"]
	if !run(id, applications.Patch{Action: &interview, ActionDue: daysAgo(1), Status: &interviewing}) {
		t.Error("a held interview left on the list should be reminded about")
	}
	if _, err := s.Update(ctx, id, applications.Patch{Action: &interview, ActionDue: daysAgo(1)}); err != nil {
		t.Fatal(err)
	}
	if run(id, applications.Patch{Status: &assessment}) || run(id, done) {
		t.Error("a move to assessment should end a held interview's reminders, even if it is marked done later")
	}
	if run(id, applications.Patch{Action: &interview, ActionDue: daysAgo(-6)}) || run(id, applications.Patch{Status: &screening}) {
		t.Error("an interview should not be reminded about before 3 days have passed")
	}
	if !run(id, done) {
		t.Error("a status move before the interview should keep its reminder")
	}

	// id now has a pending follow-up with a due date.
	if run(id, applications.Patch{Action: &interview}) {
		t.Error("a pending interview with no date should not be reminded about")
	}
	a, err := s.Get(ctx, id)
	if err != nil || a.ActionDue != nil {
		t.Errorf("undated interview due = %v, %v; want none, not the follow-up's date", a.ActionDue, err)
	}
}

// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestMigrateClearsUnansweredFollowUps(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	after := 10 * 24 * time.Hour
	portal, recruiter := applications.FollowUpNote("", after), applications.FollowUpNote("recruiter-email", after)
	if _, err := s.pool.Exec(ctx, `INSERT INTO applications (company, role, status, action, action_note, action_due, nudge_count) VALUES
		('Uber',      'SWE', 'applied',   'follow_up', $1, now(), 1),
		('Agency',    'SWE', 'applied',   'follow_up', $2, now(), 2),
		('InTouch',   'SWE', 'screening', 'follow_up', $2, now(), 1),
		('SetByHand', 'SWE', 'applied',   'follow_up', 'ask Sam about the team', now(), 1),
		('ReplyCo',   'SWE', 'applied',   'reply',     'send availability', now(), 1)`, portal, recruiter); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '006_clear_unanswered_follow_ups.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(ctx, applications.ListFilter{})
	if err != nil || len(items) != 5 {
		t.Fatalf("list = %d items, %v", len(items), err)
	}
	for _, a := range items {
		cleared := a.Action == applications.ActionNone && a.ActionNote == "" && a.ActionDue == nil
		if want := a.Company == "Uber" || a.Company == "Agency"; cleared != want {
			t.Errorf("%s: cleared = %v, want %v (%+v)", a.Company, cleared, want, a)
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	// Rows saved before canonical links existed: two of them are the same LinkedIn posting.
	if _, err := s.pool.Exec(ctx, `INSERT INTO applications (company, role, job_url) VALUES
		('Acme', 'SWE', 'https://www.linkedin.com/jobs/view/111/?trk=a'),
		('Acme', 'SWE', 'https://linkedin.com/jobs/view/go-at-acme-111?refId=b'),
		('Beta', 'SWE', 'http://beta.example/jobs/2/?utm_source=x'),
		('Gamma', 'SWE', 'https://job-boards.greenhouse.io/gamma/jobs/9?gh_src=li')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = ANY($1)`, canonicalJobURLsMigrations); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	want := map[int64]string{
		1: "https://linkedin.com/jobs/view/111",
		2: "https://linkedin.com/jobs/view/go-at-acme-111?refId=b", // duplicate keeps its original link
		3: "https://beta.example/jobs/2",
		4: "https://boards.greenhouse.io/gamma/jobs/9",
	}
	for id, url := range want {
		a, err := s.Get(ctx, id)
		if err != nil || a.JobURL != url {
			t.Errorf("row %d job_url = %q, %v; want %q", id, a.JobURL, err, url)
		}
	}
}

// Production already ran go_001: go_002 alone must apply the newer rules.
// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestMigrateAppliesNewCanonicalRulesAfterFirstBackfill(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO applications (company, role, job_url) VALUES
		('Acme', 'SWE', 'https://jobs.lever.co/acme/abc-123/apply')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = 'go_002_canonical_ats_job_urls'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if a, err := s.Get(ctx, 1); err != nil || a.JobURL != "https://jobs.lever.co/acme/abc-123" {
		t.Errorf("job_url = %q, %v; want the Lever posting without /apply", a.JobURL, err)
	}
}

// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestStatusHistoryAgainstPostgres(t *testing.T) {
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
	if _, err := s.pool.Exec(ctx, `TRUNCATE applications RESTART IDENTITY CASCADE`); err != nil {
		t.Fatal(err)
	}

	a, err := s.Create(ctx, applications.NewApplication{Company: "Acme", Role: "SWE", Status: applications.StatusApplied})
	if err != nil {
		t.Fatal(err)
	}
	screening, offer := applications.StatusScreening, applications.StatusOffer
	notes := "no status change"
	for _, p := range []applications.Patch{{Status: &screening}, {Notes: &notes}, {Status: &offer}} {
		if _, err := s.Update(ctx, a.ID, p); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.History(ctx, a.ID)
	want := []applications.StatusChange{
		{To: applications.StatusApplied}, {From: applications.StatusApplied, To: screening}, {From: screening, To: offer},
	}
	if err != nil || len(got) != len(want) {
		t.Fatalf("history = %+v, %v", got, err)
	}
	for i := range want {
		if got[i].From != want[i].From || got[i].To != want[i].To || got[i].At.IsZero() {
			t.Errorf("step %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if !got[0].At.Equal(a.AppliedAt) {
		t.Errorf("first step at %v, want applied_at %v", got[0].At, a.AppliedAt)
	}
	if _, err := s.History(ctx, 999); !errors.Is(err, applications.ErrNotFound) {
		t.Fatalf("history of missing id err = %v, want ErrNotFound", err)
	}
	if _, err := s.Update(ctx, 999, applications.Patch{Status: &offer}); !errors.Is(err, applications.ErrNotFound) {
		t.Fatalf("update of missing id err = %v, want ErrNotFound", err)
	}

	if err := s.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM status_changes`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("status_changes left after delete = %d, %v", left, err)
	}
}

// Runs only when TEST_DATABASE_URL points at a disposable database.
func TestStatusHistoryBackfill(t *testing.T) {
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
	// Rows saved before history existed, then the history migration run again.
	if _, err := s.pool.Exec(ctx, `DROP TABLE status_changes; TRUNCATE applications RESTART IDENTITY;
		INSERT INTO applications (company, role, status, applied_at, updated_at) VALUES
			('Acme', 'SWE', 'applied',  '2026-11-01Z', '2026-11-05Z'),
			('Beta', 'SWE', 'rejected', '2026-11-02Z', '2026-11-20Z');
		DELETE FROM schema_migrations WHERE version = '005_status_history.sql'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	day := func(d string) time.Time { v, _ := time.Parse("2006-01-02", d); return v }
	want := map[int64][]applications.StatusChange{
		1: {{To: "applied", At: day("2026-11-01")}},
		2: {{To: "applied", At: day("2026-11-02")}, {From: "applied", To: "rejected", At: day("2026-11-20")}},
	}
	for id, steps := range want {
		got, err := s.History(ctx, id)
		if err != nil || len(got) != len(steps) {
			t.Fatalf("row %d history = %+v, %v; want %+v", id, got, err, steps)
		}
		for i := range steps {
			if got[i].From != steps[i].From || got[i].To != steps[i].To || !got[i].At.Equal(steps[i].At) {
				t.Errorf("row %d step %d = %+v, want %+v", id, i, got[i], steps[i])
			}
		}
	}
}
