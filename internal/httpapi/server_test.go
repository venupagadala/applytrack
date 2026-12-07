package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/venupagadala/applytrack/internal/applications"
)

const testKey = "test-key"

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(New(applications.NewMemoryStore(), log, Config{APIKey: testKey}))
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path, body string, auth bool) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+testKey)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	if res.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatalf("%s %s: decode body: %v", method, path, err)
		}
	}
	return res.StatusCode, out
}

func TestHealthIsPublic(t *testing.T) {
	srv := newTestServer(t)
	for _, p := range []string{"/healthz", "/livez"} {
		if code, _ := do(t, srv, "GET", p, "", false); code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", p, code)
		}
	}
}

func TestV1RequiresAPIKey(t *testing.T) {
	srv := newTestServer(t)
	if code, _ := do(t, srv, "GET", "/v1/applications", "", false); code != http.StatusUnauthorized {
		t.Fatalf("no key = %d, want 401", code)
	}
}

func TestApplicationLifecycle(t *testing.T) {
	srv := newTestServer(t)

	code, created := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"Backend Engineer","job_url":"https://acme.example/jobs/1","source":"linkedin"}`, true)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, created)
	}
	if created["status"] != "applied" {
		t.Fatalf("default status = %v, want applied", created["status"])
	}
	id := int(created["id"].(float64))
	path := "/v1/applications/" + strconv.Itoa(id)

	if code, _ := do(t, srv, "GET", path, "", true); code != http.StatusOK {
		t.Fatalf("get = %d", code)
	}

	code, updated := do(t, srv, "PATCH", path, `{"status":"interviewing","notes":"onsite next week"}`, true)
	if code != http.StatusOK || updated["status"] != "interviewing" {
		t.Fatalf("patch = %d %v", code, updated)
	}

	code, list := do(t, srv, "GET", "/v1/applications?status=interviewing&company=acm", "", true)
	if code != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("filtered list = %d %v", code, list)
	}

	code, list = do(t, srv, "GET", "/v1/applications?job_url=https://acme.example/jobs/1", "", true)
	if code != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("job_url list = %d %v", code, list)
	}

	code, stats := do(t, srv, "GET", "/v1/stats", "", true)
	if code != http.StatusOK || stats["total"].(float64) != 1 {
		t.Fatalf("stats = %d %v", code, stats)
	}

	if code, _ := do(t, srv, "DELETE", path, "", true); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code, _ := do(t, srv, "GET", path, "", true); code != http.StatusNotFound {
		t.Fatalf("get after delete = %d, want 404", code)
	}
}

func TestDuplicateJobURLConflicts(t *testing.T) {
	srv := newTestServer(t)
	body := `{"company":"Acme","role":"SWE","job_url":"https://acme.example/jobs/9"}`
	if code, _ := do(t, srv, "POST", "/v1/applications", body, true); code != http.StatusCreated {
		t.Fatalf("first create = %d", code)
	}
	if code, _ := do(t, srv, "POST", "/v1/applications", body, true); code != http.StatusConflict {
		t.Fatalf("duplicate create = %d, want 409", code)
	}
}

func TestValidation(t *testing.T) {
	srv := newTestServer(t)
	cases := map[string]string{
		"missing company": `{"role":"SWE"}`,
		"bad status":      `{"company":"A","role":"SWE","status":"ghosted"}`,
		"bad url":         `{"company":"A","role":"SWE","job_url":"not-a-url"}`,
		"unknown field":   `{"company":"A","role":"SWE","salary":1}`,
		"malformed":       `{`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if code, _ := do(t, srv, "POST", "/v1/applications", body, true); code != http.StatusBadRequest {
				t.Fatalf("= %d, want 400", code)
			}
		})
	}
	if code, _ := do(t, srv, "PATCH", "/v1/applications/1", `{}`, true); code != http.StatusBadRequest {
		t.Fatalf("empty patch = %d, want 400", code)
	}
	if code, _ := do(t, srv, "GET", "/v1/applications/abc", "", true); code != http.StatusBadRequest {
		t.Fatalf("bad id = %d, want 400", code)
	}
}

func TestAttentionLifecycle(t *testing.T) {
	srv := newTestServer(t)
	_, a := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","action":"assessment","action_note":"HackerRank","action_due":"2020-01-01T00:00:00Z","thread_url":"https://mail.google.com/mail/u/0/#inbox/abc"}`, true)
	_, b := do(t, srv, "POST", "/v1/applications", `{"company":"Beta","role":"SWE","action":"reply"}`, true)
	do(t, srv, "POST", "/v1/applications", `{"company":"Gamma","role":"SWE"}`, true)
	do(t, srv, "POST", "/v1/applications", `{"company":"Delta","role":"SWE","status":"rejected","action":"reply"}`, true)

	code, list := do(t, srv, "GET", "/v1/applications?attention=true", "", true)
	items := list["items"].([]any)
	if code != http.StatusOK || len(items) != 2 || items[0].(map[string]any)["company"] != "Acme" {
		t.Fatalf("attention list = %d %v (want Acme first, Beta second; rejected excluded)", code, list)
	}

	_, stats := do(t, srv, "GET", "/v1/stats", "", true)
	if stats["attention"].(float64) != 2 || stats["overdue"].(float64) != 1 {
		t.Fatalf("stats = %v, want attention 2 overdue 1", stats)
	}

	code, cleared := do(t, srv, "PATCH", "/v1/applications/"+strconv.Itoa(int(a["id"].(float64))), `{"action":""}`, true)
	if code != http.StatusOK || cleared["action"] != nil || cleared["action_note"] != nil || cleared["action_due"] != nil {
		t.Fatalf("clear action = %d %v", code, cleared)
	}
	if cleared["thread_url"] == nil {
		t.Fatalf("clearing the action must keep thread_url: %v", cleared)
	}
	if code, _ := do(t, srv, "PATCH", "/v1/applications/"+strconv.Itoa(int(b["id"].(float64))), `{"action":"panic"}`, true); code != http.StatusBadRequest {
		t.Fatalf("bad action = %d, want 400", code)
	}
}

func TestCORS(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(New(applications.NewMemoryStore(), log, Config{APIKey: testKey, CORSOrigins: []string{"https://ui.example"}}))
	t.Cleanup(srv.Close)

	pre := func(origin string) *http.Response {
		req, _ := http.NewRequest(http.MethodOptions, srv.URL+"/v1/applications", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "PATCH")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	if res := pre("https://ui.example"); res.StatusCode != http.StatusNoContent || res.Header.Get("Access-Control-Allow-Origin") != "https://ui.example" {
		t.Fatalf("allowed preflight = %d %q", res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
	}
	if res := pre("https://evil.example"); res.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unlisted origin got CORS headers")
	}
}
