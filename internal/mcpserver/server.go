// Package mcpserver exposes applytrack to AI agents as MCP tools.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/venupagadala/applytrack/internal/applications"
	"github.com/venupagadala/applytrack/internal/client"
)

const (
	statusHelp = "one of: applied, screening, assessment, interviewing, offer, rejected, withdrawn"
	actionHelp = "what the user must do next: reply (an email needs an answer), assessment (a test/take-home to complete), interview (one is scheduled), follow_up (nudge a recruiter); empty string clears it once done"
	dueHelp    = "when the action is due: YYYY-MM-DD (end of that day, user's local time) or RFC3339"
	threadHelp = "link to the email thread, e.g. https://mail.google.com/mail/u/0/#inbox/<threadId>"
)

// parseDue accepts a date (meaning the end of that day, local time) or an RFC3339 timestamp.
func parseDue(v string) (*time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		t = t.Add(24*time.Hour - time.Minute)
		return &t, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, fmt.Errorf("action_due must be YYYY-MM-DD or RFC3339, got %q", v)
	}
	return &t, nil
}

// LogInput is the input of log_application.
type LogInput struct {
	Company  string `json:"company" jsonschema:"company name"`
	Role     string `json:"role" jsonschema:"job title as posted"`
	JobURL   string `json:"job_url,omitempty" jsonschema:"URL of the job posting; used to detect duplicates, so always pass it when known"`
	Source   string `json:"source,omitempty" jsonschema:"where the job was found, e.g. linkedin, indeed, dice, company-site, referral"`
	Location string `json:"location,omitempty" jsonschema:"job location or remote"`
	Notes    string `json:"notes,omitempty" jsonschema:"anything worth remembering: resume version used, recruiter name, salary range"`
	Status   string `json:"status,omitempty" jsonschema:"defaults to applied; one of: applied, screening, assessment, interviewing, offer, rejected, withdrawn"`

	Action     string `json:"action,omitempty" jsonschema:"what the user must do next: reply, assessment, interview or follow_up"`
	ActionNote string `json:"action_note,omitempty" jsonschema:"short description of the pending action, e.g. 'HackerRank test, 90 min'"`
	ActionDue  string `json:"action_due,omitempty" jsonschema:"when the action is due: YYYY-MM-DD (end of that day, local time) or RFC3339"`
	ThreadURL  string `json:"thread_url,omitempty" jsonschema:"link to the related email thread"`

	ContactName  string `json:"contact_name,omitempty" jsonschema:"recruiter or hiring contact's name, max 200 characters"`
	ContactEmail string `json:"contact_email,omitempty" jsonschema:"recruiter or hiring contact's email: one plain address like name@example.com, no display name"`
}

// LogOutput is the result of log_application.
type LogOutput struct {
	Application   applications.Application `json:"application"`
	AlreadyLogged bool                     `json:"already_logged" jsonschema:"true when this job_url was logged before; the existing record is returned unchanged"`
}

// UpdateInput is the input of update_application.
type UpdateInput struct {
	ID       int64   `json:"id" jsonschema:"application id from log_application or list_applications"`
	Status   *string `json:"status,omitempty" jsonschema:"new status; one of: applied, screening, assessment, interviewing, offer, rejected, withdrawn"`
	Notes    *string `json:"notes,omitempty" jsonschema:"replaces the existing notes"`
	Role     *string `json:"role,omitempty"`
	Location *string `json:"location,omitempty"`
	Source   *string `json:"source,omitempty"`

	Action     *string `json:"action,omitempty" jsonschema:"what the user must do next: reply, assessment, interview, follow_up; pass an empty string to clear it once done"`
	ActionNote *string `json:"action_note,omitempty" jsonschema:"short description of the pending action"`
	ActionDue  *string `json:"action_due,omitempty" jsonschema:"when the action is due: YYYY-MM-DD (end of that day, local time) or RFC3339"`
	ThreadURL  *string `json:"thread_url,omitempty" jsonschema:"link to the related email thread"`

	ContactName  *string `json:"contact_name,omitempty" jsonschema:"recruiter or hiring contact's name; pass an empty string to clear it"`
	ContactEmail *string `json:"contact_email,omitempty" jsonschema:"recruiter or hiring contact's email: one plain address like name@example.com, no display name; pass an empty string to clear it"`
}

// ListInput is the input of list_applications.
type ListInput struct {
	Status  string `json:"status,omitempty" jsonschema:"filter by status"`
	Company string `json:"company,omitempty" jsonschema:"case-insensitive substring of the company name"`
	JobURL  string `json:"job_url,omitempty" jsonschema:"exact job posting URL; use to check whether a job was already applied to"`
	Limit   int    `json:"limit,omitempty" jsonschema:"max results, 1-200, default 50"`
	Offset  int    `json:"offset,omitempty" jsonschema:"skip this many results; pass the previous result's next_offset to get the next page"`
	// Attention lists only open applications with a pending action, soonest due first.
	Attention bool `json:"attention,omitempty" jsonschema:"true = only applications that need the user's attention (pending reply, assessment, interview, follow-up), soonest due first"`
}

// ListOutput is the result of list_applications.
type ListOutput struct {
	Items []applications.Application `json:"items"`
	// NextOffset is set when the page was full, so more results may follow.
	NextOffset int `json:"next_offset,omitempty"`
}

// defaultListLimit is the API's page size when no limit is given.
const defaultListLimit = 50

// HistoryInput is the input of get_history.
type HistoryInput struct {
	ID int64 `json:"id" jsonschema:"application id from log_application or list_applications"`
}

// HistoryOutput is the result of get_history.
type HistoryOutput struct {
	Items []applications.StatusChange `json:"items"`
}

// StatsInput is the (empty) input of get_stats.
type StatsInput struct{}

// New builds the MCP server backed by the applytrack API client.
func New(c *client.Client, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "applytrack", Version: version}, &mcp.ServerOptions{
		Instructions: "applytrack is the user's job application tracker. Call log_application right after " +
			"submitting any job application, always including job_url when known. Before applying, " +
			"list_applications with job_url tells you whether the job was already applied to. " +
			"Use update_application when the user reports progress (screen, interview, offer, rejection). " +
			"When an email needs the user's reply, an assessment arrives, or an interview is scheduled, set action " +
			"(reply, assessment, interview, follow_up) with action_note, action_due and thread_url; clear it with " +
			"action=\"\" once done. list_applications with attention=true shows what needs the user now.",
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "log_application",
		Description: "Record a job application the user just submitted, with the recruiter's contact_name and contact_email when known. Safe to retry: an already-logged job_url returns the existing record with already_logged=true.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LogInput) (*mcp.CallToolResult, LogOutput, error) {
		na := applications.NewApplication{
			Company: in.Company, Role: in.Role, JobURL: in.JobURL, Source: in.Source,
			Location: in.Location, Notes: in.Notes, Status: applications.Status(in.Status),
			Action: applications.Action(in.Action), ActionNote: in.ActionNote, ThreadURL: in.ThreadURL,
			ContactName: in.ContactName, ContactEmail: in.ContactEmail,
		}
		if in.ActionDue != "" {
			due, err := parseDue(in.ActionDue)
			if err != nil {
				return nil, LogOutput{}, err
			}
			na.ActionDue = due
		}
		a, err := c.Create(ctx, na)
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict && in.JobURL != "" {
			existing, lerr := c.List(ctx, applications.ListFilter{JobURL: in.JobURL, Limit: 1})
			if lerr == nil && len(existing) == 1 {
				return nil, LogOutput{Application: existing[0], AlreadyLogged: true}, nil
			}
		}
		if err != nil {
			return nil, LogOutput{}, err
		}
		return nil, LogOutput{Application: a}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "update_application",
		Description: "Update an application's status, notes or pending action, e.g. when a recruiter replies, an assessment arrives or an interview is scheduled. Status is " + statusHelp + ". Action is " + actionHelp + ". action_due: " + dueHelp + ". thread_url: " + threadHelp + ". contact_name and contact_email save the recruiter's contact; an empty string clears either.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, applications.Application, error) {
		p := applications.Patch{Notes: in.Notes, Role: in.Role, Location: in.Location, Source: in.Source,
			ActionNote: in.ActionNote, ThreadURL: in.ThreadURL,
			ContactName: in.ContactName, ContactEmail: in.ContactEmail}
		if in.Status != nil {
			st := applications.Status(*in.Status)
			p.Status = &st
		}
		if in.Action != nil {
			a := applications.Action(*in.Action)
			p.Action = &a
		}
		if in.ActionDue != nil && *in.ActionDue != "" {
			due, err := parseDue(*in.ActionDue)
			if err != nil {
				return nil, applications.Application{}, err
			}
			p.ActionDue = due
		}
		if p.Empty() {
			return nil, applications.Application{}, fmt.Errorf("nothing to update: pass at least one field to change")
		}
		a, err := c.Update(ctx, in.ID, p)
		return nil, a, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_applications",
		Description: "List tracked applications, newest first, optionally filtered by status, company or exact job_url. Results come in pages: when next_offset is set, call again with offset=next_offset for more. With attention=true, list only what needs the user now (pending replies, assessments, interviews, follow-ups), soonest due first.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListInput) (*mcp.CallToolResult, ListOutput, error) {
		items, err := c.List(ctx, applications.ListFilter{
			Status: applications.Status(in.Status), Company: in.Company, JobURL: in.JobURL, Limit: in.Limit,
			Offset: in.Offset, Attention: in.Attention,
		})
		if items == nil {
			items = []applications.Application{}
		}
		out := ListOutput{Items: items}
		limit := in.Limit
		if limit == 0 {
			limit = defaultListLimit
		}
		if len(items) == limit {
			out.NextOffset = in.Offset + limit
		}
		return nil, out, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_history",
		Description: "Show when an application moved through each status (applied, screening, interviewing, ...), oldest first. from is empty for the status it was logged with.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in HistoryInput) (*mcp.CallToolResult, HistoryOutput, error) {
		items, err := c.History(ctx, in.ID)
		if items == nil {
			items = []applications.StatusChange{}
		}
		return nil, HistoryOutput{Items: items}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_stats",
		Description: "Summarize the job search: total applications, counts per status, applications per week for the last 8 weeks, and how many items need attention or are overdue.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ StatsInput) (*mcp.CallToolResult, applications.Stats, error) {
		st, err := c.Stats(ctx)
		return nil, st, err
	})

	return s
}
