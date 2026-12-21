package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/venupagadala/applytrack/internal/applications"
	"github.com/venupagadala/applytrack/internal/client"
	"github.com/venupagadala/applytrack/internal/httpapi"
)

// connect wires MCP client -> MCP server -> HTTP client -> real API handler -> memory store.
func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	api := httptest.NewServer(httpapi.New(applications.NewMemoryStore(), slog.New(slog.NewTextHandler(io.Discard, nil)), httpapi.Config{APIKey: "k"}))
	t.Cleanup(api.Close)

	ct, st := mcp.NewInMemoryTransports()
	if _, err := New(client.New(api.URL, "k"), "test").Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call[T any](t *testing.T, cs *mcp.ClientSession, name string, args any) (T, *mcp.CallToolResult) {
	t.Helper()
	var out T
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		return out, res
	}
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: decode structured content: %v", name, err)
	}
	return out, res
}

func TestToolsEndToEnd(t *testing.T) {
	cs := connect(t)

	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("list tools = %v, %v", tools, err)
	}

	args := map[string]any{"company": "Acme", "role": "Go Engineer", "job_url": "https://acme.example/jobs/7", "source": "linkedin"}
	first, res := call[LogOutput](t, cs, "log_application", args)
	if res.IsError || first.AlreadyLogged || first.Application.ID == 0 {
		t.Fatalf("first log = %+v %+v", first, res.Content)
	}

	again, res := call[LogOutput](t, cs, "log_application", args)
	if res.IsError || !again.AlreadyLogged || again.Application.ID != first.Application.ID {
		t.Fatalf("retry log = %+v %+v", again, res.Content)
	}

	upd, res := call[applications.Application](t, cs, "update_application",
		map[string]any{"id": first.Application.ID, "status": "interviewing", "notes": "tech screen Tue"})
	if res.IsError || upd.Status != applications.StatusInterviewing {
		t.Fatalf("update = %+v %+v", upd, res.Content)
	}

	flagged, res := call[applications.Application](t, cs, "update_application",
		map[string]any{"id": first.Application.ID, "action": "assessment", "action_note": "CodeSignal", "action_due": "2030-01-15"})
	if res.IsError || flagged.Action != applications.ActionAssessment || flagged.ActionDue == nil ||
		flagged.ActionDue.In(time.Local).Format("2006-01-02 15:04") != "2030-01-15 23:59" {
		t.Fatalf("flag = %+v %+v", flagged, res.Content)
	}
	withContact, res := call[applications.Application](t, cs, "update_application",
		map[string]any{"id": first.Application.ID, "contact_name": "Kanchan", "contact_email": "k@example.com"})
	if res.IsError || withContact.ContactName != "Kanchan" || withContact.ContactEmail != "k@example.com" {
		t.Fatalf("set contact = %+v %+v", withContact, res.Content)
	}
	if _, res := call[applications.Application](t, cs, "update_application",
		map[string]any{"id": first.Application.ID, "contact_email": "Kanchan <k@example.com>"}); !res.IsError {
		t.Fatal("display-name email must be rejected")
	}
	logged, res := call[LogOutput](t, cs, "log_application",
		map[string]any{"company": "Beta", "role": "SWE", "contact_name": "Raj", "contact_email": "raj@example.com"})
	if res.IsError || logged.Application.ContactEmail != "raj@example.com" {
		t.Fatalf("log with contact = %+v %+v", logged, res.Content)
	}
	att, res := call[ListOutput](t, cs, "list_applications", map[string]any{"attention": true})
	if res.IsError || len(att.Items) != 1 {
		t.Fatalf("attention = %+v %+v", att, res.Content)
	}

	list, res := call[ListOutput](t, cs, "list_applications", map[string]any{"status": "interviewing"})
	if res.IsError || len(list.Items) != 1 {
		t.Fatalf("list = %+v %+v", list, res.Content)
	}

	// Two applications, newest first: page through them one at a time.
	page1, res := call[ListOutput](t, cs, "list_applications", map[string]any{"limit": 1})
	if res.IsError || len(page1.Items) != 1 || page1.Items[0].Company != "Beta" || page1.NextOffset != 1 {
		t.Fatalf("page 1 = %+v %+v", page1, res.Content)
	}
	page2, res := call[ListOutput](t, cs, "list_applications", map[string]any{"limit": 1, "offset": page1.NextOffset})
	if res.IsError || len(page2.Items) != 1 || page2.Items[0].Company != "Acme" || page2.NextOffset != 2 {
		t.Fatalf("page 2 = %+v %+v", page2, res.Content)
	}
	page3, res := call[ListOutput](t, cs, "list_applications", map[string]any{"limit": 1, "offset": page2.NextOffset})
	if res.IsError || len(page3.Items) != 0 || page3.NextOffset != 0 {
		t.Fatalf("page 3 = %+v %+v", page3, res.Content)
	}
	if list.NextOffset != 0 {
		t.Fatalf("a short page must not offer more: %+v", list)
	}

	hist, res := call[HistoryOutput](t, cs, "get_history", map[string]any{"id": first.Application.ID})
	if res.IsError || len(hist.Items) != 2 || hist.Items[0].To != applications.StatusApplied ||
		hist.Items[1].From != applications.StatusApplied || hist.Items[1].To != applications.StatusInterviewing {
		t.Fatalf("history = %+v %+v", hist, res.Content)
	}

	stats, res := call[applications.Stats](t, cs, "get_stats", map[string]any{})
	if res.IsError || stats.Total != 2 {
		t.Fatalf("stats = %+v %+v", stats, res.Content)
	}
}

func TestToolErrorsAreReportedToTheAgent(t *testing.T) {
	cs := connect(t)
	cases := map[string]struct {
		tool string
		args map[string]any
	}{
		"bad status":            {"log_application", map[string]any{"company": "A", "role": "B", "status": "ghosted"}},
		"missing id":            {"update_application", map[string]any{"id": 999, "status": "offer"}},
		"empty update":          {"update_application", map[string]any{"id": 1}},
		"missing fields":        {"log_application", map[string]any{"company": "A"}},
		"bad due date":          {"update_application", map[string]any{"id": 1, "action": "reply", "action_due": "next week"}},
		"history of missing id": {"get_history", map[string]any{"id": 999}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			if err == nil && !res.IsError {
				t.Fatalf("expected an error, got %+v", res.Content)
			}
		})
	}
}
