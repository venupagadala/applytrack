// Package applications holds the domain model for tracked job applications
// and the Store contract that persistence backends implement.
package applications

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Status is the pipeline stage of an application.
type Status string

const (
	StatusApplied      Status = "applied"
	StatusScreening    Status = "screening"
	StatusInterviewing Status = "interviewing"
	StatusOffer        Status = "offer"
	StatusRejected     Status = "rejected"
	StatusWithdrawn    Status = "withdrawn"
)

// AllStatuses lists every valid status in pipeline order.
var AllStatuses = []Status{
	StatusApplied, StatusScreening, StatusInterviewing,
	StatusOffer, StatusRejected, StatusWithdrawn,
}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	for _, v := range AllStatuses {
		if s == v {
			return true
		}
	}
	return false
}

// Application is one tracked job application.
type Application struct {
	ID        int64     `json:"id"`
	Company   string    `json:"company"`
	Role      string    `json:"role"`
	JobURL    string    `json:"job_url,omitempty"`
	Source    string    `json:"source,omitempty"`
	Location  string    `json:"location,omitempty"`
	Status    Status    `json:"status"`
	Notes     string    `json:"notes,omitempty"`
	AppliedAt time.Time `json:"applied_at"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NewApplication is the input for creating an application.
type NewApplication struct {
	Company   string     `json:"company"`
	Role      string     `json:"role"`
	JobURL    string     `json:"job_url"`
	Source    string     `json:"source"`
	Location  string     `json:"location"`
	Status    Status     `json:"status"`
	Notes     string     `json:"notes"`
	AppliedAt *time.Time `json:"applied_at"`
}

// Normalize trims whitespace and fills defaults.
func (n *NewApplication) Normalize() {
	n.Company = strings.TrimSpace(n.Company)
	n.Role = strings.TrimSpace(n.Role)
	n.JobURL = strings.TrimSpace(n.JobURL)
	n.Source = strings.TrimSpace(n.Source)
	n.Location = strings.TrimSpace(n.Location)
	n.Notes = strings.TrimSpace(n.Notes)
	if n.Status == "" {
		n.Status = StatusApplied
	}
}

// Validate checks a normalized NewApplication.
func (n NewApplication) Validate() error {
	if err := required("company", n.Company, 200); err != nil {
		return err
	}
	if err := required("role", n.Role, 200); err != nil {
		return err
	}
	if n.JobURL != "" {
		if err := validURL("job_url", n.JobURL); err != nil {
			return err
		}
	}
	if err := maxLen("source", n.Source, 100); err != nil {
		return err
	}
	if err := maxLen("location", n.Location, 200); err != nil {
		return err
	}
	if err := maxLen("notes", n.Notes, 5000); err != nil {
		return err
	}
	if !n.Status.Valid() {
		return invalidStatus()
	}
	return nil
}

// Patch is a partial update; nil fields are left unchanged.
type Patch struct {
	Role     *string `json:"role"`
	Source   *string `json:"source"`
	Location *string `json:"location"`
	Status   *Status `json:"status"`
	Notes    *string `json:"notes"`
}

// Empty reports whether the patch changes nothing.
func (p Patch) Empty() bool {
	return p.Role == nil && p.Source == nil && p.Location == nil && p.Status == nil && p.Notes == nil
}

// Validate checks the fields that are set.
func (p Patch) Validate() error {
	if p.Role != nil {
		if err := required("role", strings.TrimSpace(*p.Role), 200); err != nil {
			return err
		}
	}
	if p.Source != nil {
		if err := maxLen("source", *p.Source, 100); err != nil {
			return err
		}
	}
	if p.Location != nil {
		if err := maxLen("location", *p.Location, 200); err != nil {
			return err
		}
	}
	if p.Notes != nil {
		if err := maxLen("notes", *p.Notes, 5000); err != nil {
			return err
		}
	}
	if p.Status != nil && !p.Status.Valid() {
		return invalidStatus()
	}
	return nil
}

// ListFilter narrows a List call.
type ListFilter struct {
	Status  Status
	Company string // case-insensitive substring
	JobURL  string // exact match
	Limit   int
	Offset  int
}

// WeekCount is the number of applications sent in the week starting WeekStart (Monday, UTC).
type WeekCount struct {
	WeekStart string `json:"week_start"`
	Count     int    `json:"count"`
}

// Stats summarizes the pipeline.
type Stats struct {
	Total    int            `json:"total"`
	ByStatus map[Status]int `json:"by_status"`
	Weekly   []WeekCount    `json:"weekly"` // last 8 weeks, newest first
}

// Store persists applications.
type Store interface {
	Create(ctx context.Context, in NewApplication) (Application, error)
	Get(ctx context.Context, id int64) (Application, error)
	List(ctx context.Context, f ListFilter) ([]Application, error)
	Update(ctx context.Context, id int64, p Patch) (Application, error)
	Delete(ctx context.Context, id int64) error
	Stats(ctx context.Context) (Stats, error)
}

var (
	// ErrNotFound is returned when no application has the given id.
	ErrNotFound = errors.New("application not found")
	// ErrDuplicate is returned when an application with the same job_url exists.
	ErrDuplicate = errors.New("an application with this job_url already exists")
)

// ValidationError describes a bad input field.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

func required(field, v string, max int) error {
	if v == "" {
		return &ValidationError{field, "is required"}
	}
	return maxLen(field, v, max)
}

func maxLen(field, v string, max int) error {
	if len(v) > max {
		return &ValidationError{field, fmt.Sprintf("must be at most %d characters", max)}
	}
	return nil
}

func validURL(field, v string) error {
	if len(v) > 2000 {
		return &ValidationError{field, "must be at most 2000 characters"}
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return &ValidationError{field, "must be an absolute http(s) URL"}
	}
	return nil
}

func invalidStatus() error {
	names := make([]string, len(AllStatuses))
	for i, s := range AllStatuses {
		names[i] = string(s)
	}
	return &ValidationError{"status", "must be one of " + strings.Join(names, ", ")}
}

// WeekStart returns the Monday 00:00 UTC that begins t's week.
func WeekStart(t time.Time) time.Time {
	t = t.UTC()
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}
