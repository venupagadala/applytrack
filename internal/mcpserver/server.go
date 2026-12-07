// Package mcpserver exposes applytrack to AI agents as MCP tools.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/venupagadala/applytrack/internal/applications"
	"github.com/venupagadala/applytrack/internal/client"
)

const statusHelp = "one of: applied, screening, interviewing, offer, rejected, withdrawn"

// LogInput is the input of log_application.
type LogInput struct {
	Company  string `json:"company" jsonschema:"company name"`
	Role     string `json:"role" jsonschema:"job title as posted"`
	JobURL   string `json:"job_url,omitempty" jsonschema:"URL of the job posting; used to detect duplicates, so always pass it when known"`
	Source   string `json:"source,omitempty" jsonschema:"where the job was found, e.g. linkedin, indeed, dice, company-site, referral"`
	Location string `json:"location,omitempty" jsonschema:"job location or remote"`
	Notes    string `json:"notes,omitempty" jsonschema:"anything worth remembering: resume version used, recruiter name, salary range"`
	Status   string `json:"status,omitempty" jsonschema:"defaults to applied; one of: applied, screening, interviewing, offer, rejected, withdrawn"`
}

// LogOutput is the result of log_application.
type LogOutput struct {
	Application   applications.Application `json:"application"`
	AlreadyLogged bool                     `json:"already_logged" jsonschema:"true when this job_url was logged before; the existing record is returned unchanged"`
}

// UpdateInput is the input of update_application.
type UpdateInput struct {
	ID       int64   `json:"id" jsonschema:"application id from log_application or list_applications"`
	Status   *string `json:"status,omitempty" jsonschema:"new status; one of: applied, screening, interviewing, offer, rejected, withdrawn"`
	Notes    *string `json:"notes,omitempty" jsonschema:"replaces the existing notes"`
	Role     *string `json:"role,omitempty"`
	Location *string `json:"location,omitempty"`
	Source   *string `json:"source,omitempty"`
}

// ListInput is the input of list_applications.
type ListInput struct {
	Status  string `json:"status,omitempty" jsonschema:"filter by status"`
	Company string `json:"company,omitempty" jsonschema:"case-insensitive substring of the company name"`
	JobURL  string `json:"job_url,omitempty" jsonschema:"exact job posting URL; use to check whether a job was already applied to"`
	Limit   int    `json:"limit,omitempty" jsonschema:"max results, 1-200, default 50"`
}

// ListOutput is the result of list_applications.
type ListOutput struct {
	Items []applications.Application `json:"items"`
}

// StatsInput is the (empty) input of get_stats.
type StatsInput struct{}

// New builds the MCP server backed by the applytrack API client.
func New(c *client.Client, version string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "applytrack", Version: version}, &mcp.ServerOptions{
		Instructions: "applytrack is the user's job application tracker. Call log_application right after " +
			"submitting any job application, always including job_url when known. Before applying, " +
			"list_applications with job_url tells you whether the job was already applied to. " +
			"Use update_application when the user reports progress (screen, interview, offer, rejection).",
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "log_application",
		Description: "Record a job application the user just submitted. Safe to retry: an already-logged job_url returns the existing record with already_logged=true.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in LogInput) (*mcp.CallToolResult, LogOutput, error) {
		a, err := c.Create(ctx, applications.NewApplication{
			Company: in.Company, Role: in.Role, JobURL: in.JobURL, Source: in.Source,
			Location: in.Location, Notes: in.Notes, Status: applications.Status(in.Status),
		})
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
		Description: "Update an application's status or notes, e.g. when a recruiter replies or an interview is scheduled. Status is " + statusHelp + ".",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, applications.Application, error) {
		p := applications.Patch{Notes: in.Notes, Role: in.Role, Location: in.Location, Source: in.Source}
		if in.Status != nil {
			st := applications.Status(*in.Status)
			p.Status = &st
		}
		if p.Empty() {
			return nil, applications.Application{}, fmt.Errorf("nothing to update: pass at least one of status, notes, role, location, source")
		}
		a, err := c.Update(ctx, in.ID, p)
		return nil, a, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_applications",
		Description: "List tracked applications, newest first, optionally filtered by status, company or exact job_url.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListInput) (*mcp.CallToolResult, ListOutput, error) {
		items, err := c.List(ctx, applications.ListFilter{
			Status: applications.Status(in.Status), Company: in.Company, JobURL: in.JobURL, Limit: in.Limit,
		})
		if items == nil {
			items = []applications.Application{}
		}
		return nil, ListOutput{Items: items}, err
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_stats",
		Description: "Summarize the job search: total applications, counts per status, and applications per week for the last 8 weeks.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ StatsInput) (*mcp.CallToolResult, applications.Stats, error) {
		st, err := c.Stats(ctx)
		return nil, st, err
	})

	return s
}
