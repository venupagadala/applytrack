package applications

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryStore is an in-process Store for tests and quick local runs.
// Data is lost when the process exits.
type MemoryStore struct {
	mu         sync.Mutex
	nextID     int64
	items      map[int64]Application
	nudges     map[int64]int       // automatic reminders sent, by application id
	interviews map[int64]time.Time // when the latest interview takes place, by application id
	history    map[int64][]StatusChange
	now        func() time.Time
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{items: map[int64]Application{}, nudges: map[int64]int{}, interviews: map[int64]time.Time{}, history: map[int64][]StatusChange{}, now: time.Now}
}

// SetClock replaces the store's clock (for tests).
func (m *MemoryStore) SetClock(now func() time.Time) { m.now = now }

func (m *MemoryStore) Create(_ context.Context, in NewApplication) (Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if in.JobURL != "" {
		for _, a := range m.items {
			if a.JobURL == in.JobURL {
				return Application{}, ErrDuplicate
			}
		}
	}
	now := m.now().UTC()
	applied := now
	if in.AppliedAt != nil {
		applied = in.AppliedAt.UTC()
	}
	m.nextID++
	a := Application{
		ID: m.nextID, Company: in.Company, Role: in.Role, JobURL: in.JobURL,
		Source: in.Source, Location: in.Location, Status: in.Status, Notes: in.Notes,
		AppliedAt: applied, CreatedAt: now, UpdatedAt: now,
		Action: in.Action, ActionNote: in.ActionNote, ActionDue: utcPtr(in.ActionDue), ThreadURL: in.ThreadURL,
		ContactName: in.ContactName, ContactEmail: in.ContactEmail,
	}
	m.items[a.ID] = a
	if a.Action == ActionInterview {
		m.setInterview(a.ID, a.ActionDue)
	}
	m.history[a.ID] = []StatusChange{{To: a.Status, At: applied}}
	return a, nil
}

func (m *MemoryStore) Get(_ context.Context, id int64) (Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.items[id]
	if !ok {
		return Application{}, ErrNotFound
	}
	return a, nil
}

func (m *MemoryStore) List(_ context.Context, f ListFilter) ([]Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	company := strings.ToLower(f.Company)
	out := []Application{}
	for _, a := range m.items {
		if f.Status != "" && a.Status != f.Status {
			continue
		}
		if f.JobURL != "" && a.JobURL != f.JobURL {
			continue
		}
		if f.Attention && !a.NeedsAttention() {
			continue
		}
		if company != "" && !strings.Contains(strings.ToLower(a.Company), company) {
			continue
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if f.Attention {
			di, dj := out[i].ActionDue, out[j].ActionDue
			switch {
			case di != nil && dj == nil:
				return true
			case di == nil && dj != nil:
				return false
			case di != nil && dj != nil && !di.Equal(*dj):
				return di.Before(*dj)
			}
		}
		if !out[i].AppliedAt.Equal(out[j].AppliedAt) {
			return out[i].AppliedAt.After(out[j].AppliedAt)
		}
		return out[i].ID > out[j].ID
	})
	if f.Offset >= len(out) {
		return []Application{}, nil
	}
	out = out[f.Offset:]
	if f.Limit > 0 && f.Limit < len(out) {
		out = out[:f.Limit]
	}
	return out, nil
}

func (m *MemoryStore) Update(_ context.Context, id int64, p Patch) (Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.items[id]
	if !ok {
		return Application{}, ErrNotFound
	}
	if p.Role != nil {
		a.Role = strings.TrimSpace(*p.Role)
	}
	if p.Source != nil {
		a.Source = *p.Source
	}
	if p.Location != nil {
		a.Location = *p.Location
	}
	before := a
	if p.Status != nil && *p.Status != a.Status {
		m.history[id] = append(m.history[id], StatusChange{From: a.Status, To: *p.Status, At: m.now().UTC()})
		a.Status = *p.Status
		delete(m.nudges, id)
	}
	if p.Notes != nil {
		a.Notes = *p.Notes
	}
	if p.Action != nil {
		a.Action = *p.Action
		if a.Action == ActionInterview {
			delete(m.nudges, id)
			if before.Action != ActionNone && before.Action != ActionInterview {
				a.ActionDue = nil // it was the other action's due date
			}
		}
	}
	if p.ActionNote != nil {
		a.ActionNote = *p.ActionNote
	}
	if p.ActionDue != nil {
		a.ActionDue = utcPtr(p.ActionDue)
	}
	if p.ThreadURL != nil {
		a.ThreadURL = *p.ThreadURL
	}
	if p.ContactName != nil {
		a.ContactName = *p.ContactName
	}
	if p.ContactEmail != nil {
		a.ContactEmail = *p.ContactEmail
	}
	if p.ClearsAction() {
		a.ActionNote, a.ActionDue = "", nil
	}
	a.UpdatedAt = m.now().UTC()
	m.items[id] = a
	m.updateInterview(before, a, p)
	return a, nil
}

// updateInterview keeps the interview date in step with a patch that turned before into a.
func (m *MemoryStore) updateInterview(before, a Application, p Patch) {
	at, dated := m.interviews[a.ID]
	set := p.Action != nil && *p.Action == ActionInterview
	rescheduled := p.Action == nil && p.ActionDue != nil && before.Action == ActionInterview
	answered := a.Status != before.Status && a.Status != StatusInterviewing &&
		(!dated || at.Before(m.now().AddDate(0, 0, 1)))
	markedDone := p.Action != nil && before.Action == ActionInterview
	switch {
	case set || rescheduled:
		m.setInterview(a.ID, a.ActionDue)
	case answered:
		delete(m.interviews, a.ID)
	case markedDone && before.ActionDue == nil && !dated:
		m.interviews[a.ID] = a.UpdatedAt
	}
}

// setInterview records when an interview takes place; nil means the date is unknown.
func (m *MemoryStore) setInterview(id int64, at *time.Time) {
	delete(m.interviews, id)
	if at != nil {
		m.interviews[id] = *at
	}
}

func (m *MemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return ErrNotFound
	}
	delete(m.items, id)
	delete(m.history, id)
	return nil
}

func (m *MemoryStore) History(_ context.Context, id int64) ([]StatusChange, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return nil, ErrNotFound
	}
	return append([]StatusChange{}, m.history[id]...), nil
}

func (m *MemoryStore) Stats(_ context.Context) (Stats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Stats{ByStatus: map[Status]int{}, Weekly: []WeekCount{}}
	cutoff := WeekStart(m.now()).AddDate(0, 0, -7*7)
	weeks := map[string]int{}
	now := m.now()
	for _, a := range m.items {
		s.Total++
		s.ByStatus[a.Status]++
		if a.NeedsAttention() {
			s.Attention++
			if a.ActionDue != nil && a.ActionDue.Before(now) {
				s.Overdue++
			}
		}
		if ws := WeekStart(a.AppliedAt); !ws.Before(cutoff) {
			weeks[ws.Format("2006-01-02")]++
		}
	}
	for k, v := range weeks {
		s.Weekly = append(s.Weekly, WeekCount{WeekStart: k, Count: v})
	}
	sort.Slice(s.Weekly, func(i, j int) bool { return s.Weekly[i].WeekStart > s.Weekly[j].WeekStart })
	return s, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (m *MemoryStore) FlagFollowUps(_ context.Context, p FollowUpPolicy) ([]Application, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()

	busy := map[string]bool{}
	for _, a := range m.items {
		if a.NeedsAttention() {
			busy[a.Company] = true
		}
	}
	interviewCutoff := now.Add(-p.AfterInterview)
	interviewed := []Application{}
	for _, a := range m.items {
		at, dated := m.interviews[a.ID]
		if !dated && a.Status == StatusInterviewing && a.Action == ActionNone {
			at, dated = a.UpdatedAt, true
		}
		if dated && at.Before(interviewCutoff) && a.UpdatedAt.Before(interviewCutoff) &&
			(a.Action == ActionNone || a.Action == ActionInterview) && m.nudges[a.ID] < p.MaxNudges &&
			a.Status != StatusOffer && a.Status != StatusRejected && a.Status != StatusWithdrawn {
			interviewed = append(interviewed, a)
			busy[a.Company] = true
		}
	}
	oldest := map[string]Application{}
	for _, a := range m.items {
		if a.Status != StatusScreening || a.Action != ActionNone ||
			m.nudges[a.ID] >= p.MaxNudges || !a.UpdatedAt.Before(now.Add(-p.After)) || busy[a.Company] || UnknownCompany(a.Company) {
			continue
		}
		if o, ok := oldest[a.Company]; !ok || a.AppliedAt.Before(o.AppliedAt) || (a.AppliedAt.Equal(o.AppliedAt) && a.ID < o.ID) {
			oldest[a.Company] = a
		}
	}
	out := []Application{}
	flag := func(a Application, note string) {
		due := now.Add(p.DueIn)
		a.Action, a.ActionNote, a.ActionDue, a.UpdatedAt = ActionFollowUp, note, &due, now
		m.items[a.ID] = a
		m.nudges[a.ID]++
		out = append(out, a)
	}
	for _, a := range interviewed {
		flag(a, InterviewFollowUpNote(p.AfterInterview))
	}
	for _, a := range oldest {
		flag(a, FollowUpNote(a.Source, p.After))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
