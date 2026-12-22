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
	// add saves an application last updated daysAgo.
	add := func(company string, daysAgo int, status Status, action Action) Application {
		m.SetClock(func() time.Time { return *at(daysAgo) })
		defer m.SetClock(func() time.Time { return now })
		source := ""
		if company == "Agency" {
			source = "recruiter-email"
		}
		a, err := m.Create(ctx, NewApplication{Company: company, Role: "SWE", Status: status, Action: action, Source: source, AppliedAt: at(30)})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	add("Uber", 30, StatusApplied, "") // no one has responded: nothing to do
	amazonOld := add("Amazon", 20, StatusScreening, "")
	add("Amazon", 15, StatusScreening, "")       // same company: only the oldest is flagged
	add("Fresh", 3, StatusScreening, "")         // applied long ago, but in touch recently
	add("Busy", 30, StatusScreening, "")         // company already has an open action...
	add("Busy", 1, StatusScreening, ActionReply) // ...here
	add("Gone", 30, StatusRejected, "")          // closed
	add("Unknown employer (via Indeed)", 30, StatusScreening, "")
	recruiter := add("Agency", 12, StatusScreening, "")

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

func TestFlagFollowUpsAfterInterview(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	m := NewMemoryStore()
	daysAgo := func(d int) *time.Time { t := now.AddDate(0, 0, -d); return &t }
	setClock := func(d int) { m.SetClock(func() time.Time { return *daysAgo(d) }) }
	p := FollowUpPolicy{After: 10 * 24 * time.Hour, AfterInterview: 3 * 24 * time.Hour, MaxNudges: 2, DueIn: 48 * time.Hour}
	cases := []struct {
		company  string
		status   Status
		action   Action
		due      *time.Time
		done     bool
		updated  int // days ago
		reminded bool
	}{
		{"Undated", StatusInterviewing, "", nil, false, 4, true},
		{"UndatedRecent", StatusInterviewing, "", nil, false, 1, false},
		{"DoneNoReply", StatusInterviewing, ActionInterview, daysAgo(6), true, 4, true},
		{"DoneScreening", StatusScreening, ActionInterview, daysAgo(6), true, 4, true},
		{"DoneApplied", StatusApplied, ActionInterview, daysAgo(6), true, 4, true},
		{"DoneNoDate", StatusScreening, ActionInterview, nil, true, 4, true},
		{"DoneEarly", StatusInterviewing, ActionInterview, daysAgo(-2), true, 4, false},
		{"LeftOnList", StatusScreening, ActionInterview, daysAgo(4), false, 6, true},
		{"HeldYesterday", StatusInterviewing, ActionInterview, daysAgo(1), false, 6, false},
		{"Upcoming", StatusInterviewing, ActionInterview, daysAgo(-2), false, 6, false},
		{"PendingNoDate", StatusInterviewing, ActionInterview, nil, false, 6, false},
		{"HeardBack", StatusInterviewing, ActionInterview, daysAgo(4), false, 1, false},
		{"Offer", StatusOffer, ActionInterview, daysAgo(4), false, 6, false},
		{"Rejected", StatusRejected, ActionInterview, daysAgo(4), false, 6, false},
		{"ScreeningOnly", StatusScreening, "", nil, false, 4, false},
		{"AppliedOnly", StatusApplied, "", nil, false, 30, false},
	}
	none, interview := ActionNone, ActionInterview
	ids := map[string]int64{}
	for _, c := range cases {
		setClock(c.updated)
		a, err := m.Create(ctx, NewApplication{Company: c.company, Role: "SWE", Status: c.status, Action: c.action, ActionDue: c.due})
		if err != nil {
			t.Fatal(err)
		}
		if c.done {
			if _, err := m.Update(ctx, a.ID, Patch{Action: &none}); err != nil {
				t.Fatal(err)
			}
		}
		ids[c.company] = a.ID
	}
	setClock(12)
	quiet, err := m.Create(ctx, NewApplication{Company: "Undated", Role: "Other", Status: StatusScreening})
	if err != nil {
		t.Fatal(err)
	}
	setClock(0)
	if _, err := m.FlagFollowUps(ctx, p); err != nil {
		t.Fatal(err)
	}
	if a, _ := m.Get(ctx, quiet.ID); a.Action != ActionNone {
		t.Errorf("screening action = %q, want none while the company has an interview reminder", a.Action)
	}
	for _, c := range cases {
		a, _ := m.Get(ctx, ids[c.company])
		if got := a.Action == ActionFollowUp && a.ActionNote == InterviewFollowUpNote(p.AfterInterview); got != c.reminded {
			t.Errorf("%s: reminded = %v, want %v (%+v)", c.company, got, c.reminded, a)
		}
	}

	// run applies the patch, lets 4 days pass and reports whether the job reminded.
	day := 0
	run := func(id int64, patch Patch) bool {
		t.Helper()
		if _, err := m.Update(ctx, id, patch); err != nil {
			t.Fatal(err)
		}
		day += 4
		setClock(-day)
		if _, err := m.FlagFollowUps(ctx, p); err != nil {
			t.Fatal(err)
		}
		a, _ := m.Get(ctx, id)
		return a.Action == ActionFollowUp
	}

	screening, interviewing, assessment := StatusScreening, StatusInterviewing, StatusAssessment
	done := Patch{Action: &none}
	id := ids["DoneNoReply"]
	if !run(id, done) || run(id, done) {
		t.Error("want exactly two reminders per interview")
	}
	if !run(id, Patch{Action: &interview, ActionDue: daysAgo(4)}) {
		t.Error("a new interview should start the count again")
	}
	if !run(id, done) || run(id, done) {
		t.Error("want exactly two reminders for the new interview")
	}
	if run(id, Patch{Status: &screening}) {
		t.Error("a move to screening should end the interview's reminders")
	}
	if !run(id, Patch{Status: &interviewing}) {
		t.Error("a new status should start the count again")
	}
	if run(ids["PendingNoDate"], Patch{Status: &assessment, Action: &none}) {
		t.Error("a move to assessment should end the interview's reminders")
	}

	// A status move while the interview is still pending.
	id = ids["DoneScreening"]
	if !run(id, Patch{Action: &interview, ActionDue: daysAgo(1 - day), Status: &interviewing}) {
		t.Error("a held interview left on the list should be reminded about")
	}
	if _, err := m.Update(ctx, id, Patch{Action: &interview, ActionDue: daysAgo(1 - day)}); err != nil {
		t.Fatal(err)
	}
	if run(id, Patch{Status: &assessment}) || run(id, done) {
		t.Error("a move to assessment should end a held interview's reminders, even if it is marked done later")
	}
	if run(id, Patch{Action: &interview, ActionDue: daysAgo(-6 - day)}) || run(id, Patch{Status: &screening}) {
		t.Error("an interview should not be reminded about before 3 days have passed")
	}
	if !run(id, done) {
		t.Error("a status move before the interview should keep its reminder")
	}

	// id now has a pending follow-up with a due date.
	if run(id, Patch{Action: &interview}) {
		t.Error("a pending interview with no date should not be reminded about")
	}
	if a, _ := m.Get(ctx, id); a.ActionDue != nil {
		t.Errorf("undated interview due = %v, want none, not the follow-up's date", a.ActionDue)
	}
}
