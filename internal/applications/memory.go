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
	mu     sync.Mutex
	nextID int64
	items  map[int64]Application
	now    func() time.Time
}

// NewMemoryStore returns an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{items: map[int64]Application{}, now: time.Now}
}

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
	}
	m.items[a.ID] = a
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
	if p.Status != nil {
		a.Status = *p.Status
	}
	if p.Notes != nil {
		a.Notes = *p.Notes
	}
	if p.Action != nil {
		a.Action = *p.Action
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
	if p.ClearsAction() {
		a.ActionNote, a.ActionDue = "", nil
	}
	a.UpdatedAt = m.now().UTC()
	m.items[id] = a
	return a, nil
}

func (m *MemoryStore) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[id]; !ok {
		return ErrNotFound
	}
	delete(m.items, id)
	return nil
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
