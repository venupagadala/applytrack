// Package applications holds the domain model for tracked job applications
// and the Store contract that persistence backends implement.
package applications

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// Status is the pipeline stage of an application.
type Status string

const (
	StatusApplied      Status = "applied"
	StatusScreening    Status = "screening"
	StatusAssessment   Status = "assessment"
	StatusInterviewing Status = "interviewing"
	StatusOffer        Status = "offer"
	StatusRejected     Status = "rejected"
	StatusWithdrawn    Status = "withdrawn"
)

// AllStatuses lists every valid status in pipeline order.
var AllStatuses = []Status{
	StatusApplied, StatusScreening, StatusAssessment, StatusInterviewing,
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

// Action is something the user has to do for an application (reply, take an
// assessment, attend an interview, follow up). Empty means nothing is pending.
type Action string

const (
	ActionNone       Action = ""
	ActionReply      Action = "reply"
	ActionAssessment Action = "assessment"
	ActionInterview  Action = "interview"
	ActionFollowUp   Action = "follow_up"
)

// AllActions lists every non-empty action.
var AllActions = []Action{ActionReply, ActionAssessment, ActionInterview, ActionFollowUp}

// Valid reports whether a is a known action or empty.
func (a Action) Valid() bool {
	if a == ActionNone {
		return true
	}
	for _, v := range AllActions {
		if a == v {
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

	Action     Action     `json:"action,omitempty"`
	ActionNote string     `json:"action_note,omitempty"`
	ActionDue  *time.Time `json:"action_due,omitempty"`
	ThreadURL  string     `json:"thread_url,omitempty"`

	ContactName  string `json:"contact_name,omitempty"`
	ContactEmail string `json:"contact_email,omitempty"`
}

// NeedsAttention reports whether the application has a pending action and is still open.
func (a Application) NeedsAttention() bool {
	return a.Action != ActionNone && a.Status != StatusRejected && a.Status != StatusWithdrawn
}

// StatusChange is one step in an application's status history. From is empty for
// the status the application was created with.
type StatusChange struct {
	From Status    `json:"from,omitempty"`
	To   Status    `json:"to"`
	At   time.Time `json:"at"`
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

	Action     Action     `json:"action"`
	ActionNote string     `json:"action_note"`
	ActionDue  *time.Time `json:"action_due"`
	ThreadURL  string     `json:"thread_url"`

	ContactName  string `json:"contact_name"`
	ContactEmail string `json:"contact_email"`
}

// Normalize trims whitespace and fills defaults.
func (n *NewApplication) Normalize() {
	n.Company = strings.TrimSpace(n.Company)
	n.Role = strings.TrimSpace(n.Role)
	n.JobURL = CanonicalJobURL(strings.TrimSpace(n.JobURL))
	n.Source = strings.TrimSpace(n.Source)
	n.Location = strings.TrimSpace(n.Location)
	n.Notes = strings.TrimSpace(n.Notes)
	n.ActionNote = strings.TrimSpace(n.ActionNote)
	n.ThreadURL = strings.TrimSpace(n.ThreadURL)
	n.ContactName = strings.TrimSpace(n.ContactName)
	n.ContactEmail = strings.TrimSpace(n.ContactEmail)
	if n.Status == "" {
		n.Status = StatusApplied
	}
	if n.Action == ActionNone {
		n.ActionNote, n.ActionDue = "", nil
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
	if err := validateContact(&n.ContactName, &n.ContactEmail); err != nil {
		return err
	}
	return validateAction(&n.Action, &n.ActionNote, &n.ThreadURL)
}

func validateContact(name, email *string) error {
	if name != nil {
		if err := maxLen("contact_name", *name, 200); err != nil {
			return err
		}
	}
	if email != nil && *email != "" {
		return validEmail("contact_email", *email)
	}
	return nil
}

func validateAction(action *Action, note, threadURL *string) error {
	if action != nil && !action.Valid() {
		return invalidAction()
	}
	if note != nil {
		if err := maxLen("action_note", *note, 1000); err != nil {
			return err
		}
	}
	if threadURL != nil && *threadURL != "" {
		return validURL("thread_url", *threadURL)
	}
	return nil
}

// Patch is a partial update; nil fields are left unchanged.
// Setting Action to "" clears the action together with its note and due date.
type Patch struct {
	Role     *string `json:"role,omitempty"`
	Source   *string `json:"source,omitempty"`
	Location *string `json:"location,omitempty"`
	Status   *Status `json:"status,omitempty"`
	Notes    *string `json:"notes,omitempty"`

	Action     *Action    `json:"action,omitempty"`
	ActionNote *string    `json:"action_note,omitempty"`
	ActionDue  *time.Time `json:"action_due,omitempty"`
	ThreadURL  *string    `json:"thread_url,omitempty"`

	ContactName  *string `json:"contact_name,omitempty"`
	ContactEmail *string `json:"contact_email,omitempty"`
}

// Empty reports whether the patch changes nothing.
func (p Patch) Empty() bool {
	return p.Role == nil && p.Source == nil && p.Location == nil && p.Status == nil && p.Notes == nil &&
		p.Action == nil && p.ActionNote == nil && p.ActionDue == nil && p.ThreadURL == nil &&
		p.ContactName == nil && p.ContactEmail == nil
}

// Normalize trims whitespace from the contact fields, as NewApplication.Normalize does,
// and clears the pending action when the patch closes the application (rejected or
// withdrawn) without setting an action itself, since nothing is left to act on.
func (p *Patch) Normalize() {
	for _, v := range []*string{p.ContactName, p.ContactEmail} {
		if v != nil {
			*v = strings.TrimSpace(*v)
		}
	}
	if p.Status != nil && (*p.Status == StatusRejected || *p.Status == StatusWithdrawn) && p.Action == nil {
		none := ActionNone
		p.Action = &none
	}
}

// ClearsAction reports whether the patch removes the pending action.
func (p Patch) ClearsAction() bool { return p.Action != nil && *p.Action == ActionNone }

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
	if err := validateContact(p.ContactName, p.ContactEmail); err != nil {
		return err
	}
	return validateAction(p.Action, p.ActionNote, p.ThreadURL)
}

// ListFilter narrows a List call.
type ListFilter struct {
	Status  Status
	Company string // case-insensitive substring
	JobURL  string // exact match
	// Attention keeps only open applications with a pending action, soonest due first.
	Attention bool
	Limit     int
	Offset    int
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

	Attention int `json:"attention"` // open applications with a pending action
	Overdue   int `json:"overdue"`   // of those, past their due date
}

// Store persists applications.
type Store interface {
	Create(ctx context.Context, in NewApplication) (Application, error)
	Get(ctx context.Context, id int64) (Application, error)
	List(ctx context.Context, f ListFilter) ([]Application, error)
	Update(ctx context.Context, id int64, p Patch) (Application, error)
	Delete(ctx context.Context, id int64) error
	// History returns the application's status changes, oldest first.
	History(ctx context.Context, id int64) ([]StatusChange, error)
	Stats(ctx context.Context) (Stats, error)
	// FlagFollowUps sets a follow_up action on stale applications (see FollowUpPolicy)
	// and returns the ones it flagged.
	FlagFollowUps(ctx context.Context, p FollowUpPolicy) ([]Application, error)
}

// FollowUpPolicy decides which applications get an automatic follow-up reminder.
//
// An application qualifies when it is screening, has no pending action, has been
// nudged fewer than MaxNudges times, has not been updated for After, its company has
// no other open action, and its company is known. One that is only applied never
// qualifies: until the company responds there is nothing for the user to do. Only
// the oldest qualifying application per company is flagged per run, so ten
// applications to one company produce one reminder, not ten.
//
// After an interview the wait is AfterInterview, whether the user marked the interview
// done or left it pending, and it replaces the rule above. It counts from the later of
// the interview and the last update; an interviewing application with no recorded
// interview counts from the last update. Moving to any status other than interviewing
// means the company answered, so an interview already held no longer counts. One more
// than a day ahead still does; the day's margin is because a date-only due date means
// the end of that day.
//
// A new status or a newly set interview starts the MaxNudges count again.
type FollowUpPolicy struct {
	After          time.Duration
	AfterInterview time.Duration
	MaxNudges      int
	DueIn          time.Duration // how long the user gets to act
}

// FollowUpNote is the action note for an automatic reminder.
func FollowUpNote(source string, after time.Duration) string {
	days := int(after.Hours() / 24)
	if source == "recruiter-email" {
		return fmt.Sprintf("No reply in %d+ days: send the recruiter a short follow-up", days)
	}
	return fmt.Sprintf("No response in %d+ days: check the candidate portal, or message a recruiter or hiring manager on LinkedIn", days)
}

// InterviewFollowUpNote is the action note for an automatic reminder after an interview.
func InterviewFollowUpNote(after time.Duration) string {
	return fmt.Sprintf("No reply %d+ days after your interview: send the recruiter a short follow-up", int(after.Hours()/24))
}

// UnknownCompany reports whether the company is a placeholder that cannot be followed up with.
func UnknownCompany(company string) bool { return strings.HasPrefix(company, "Unknown") }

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
	if utf8.RuneCountInString(v) > max {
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

// validEmail accepts one plain address (name@example.com), not "Name <a@b.com>" or a list.
func validEmail(field, v string) error {
	if len(v) > 254 {
		return &ValidationError{field, "must be at most 254 characters"}
	}
	addr, err := mail.ParseAddress(v)
	if err != nil || addr.Address != v {
		return &ValidationError{field, "must be a plain email address such as name@example.com"}
	}
	return nil
}

func invalidAction() error {
	names := make([]string, len(AllActions))
	for i, a := range AllActions {
		names[i] = string(a)
	}
	return &ValidationError{"action", "must be empty or one of " + strings.Join(names, ", ")}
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
