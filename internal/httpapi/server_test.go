package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestSamePostingWithTrackingParamsIsDetected(t *testing.T) {
	srv := newTestServer(t)
	code, created := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","job_url":"https://www.linkedin.com/jobs/view/4012345678/?refId=a&trk=b"}`, true)
	if code != http.StatusCreated || created["job_url"] != "https://linkedin.com/jobs/view/4012345678" {
		t.Fatalf("create = %d %v, want 201 with the canonical job_url", code, created)
	}

	code, list := do(t, srv, "GET", "/v1/applications?job_url="+
		url.QueryEscape("https://in.linkedin.com/jobs/view/go-engineer-at-acme-4012345678?trackingId=c"), "", true)
	if code != http.StatusOK || len(list["items"].([]any)) != 1 {
		t.Fatalf("lookup by a differently shared link = %d %v, want 1 item", code, list)
	}

	if code, _ := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","job_url":"https://linkedin.com/jobs/view/4012345678#top"}`, true); code != http.StatusConflict {
		t.Fatalf("second create of the same posting = %d, want 409", code)
	}
}

func TestHistoryRecordsEachStatusChange(t *testing.T) {
	srv := newTestServer(t)
	_, created := do(t, srv, "POST", "/v1/applications", `{"company":"Acme","role":"SWE"}`, true)
	path := "/v1/applications/" + strconv.Itoa(int(created["id"].(float64)))

	do(t, srv, "PATCH", path, `{"status":"screening"}`, true)
	do(t, srv, "PATCH", path, `{"notes":"no status change"}`, true)
	do(t, srv, "PATCH", path, `{"status":"screening"}`, true)
	do(t, srv, "PATCH", path, `{"status":"rejected"}`, true)

	code, body := do(t, srv, "GET", path+"/history", "", true)
	if code != http.StatusOK {
		t.Fatalf("history = %d %v", code, body)
	}
	var steps []string
	for _, item := range body["items"].([]any) {
		c := item.(map[string]any)
		from, _ := c["from"].(string)
		steps = append(steps, from+">"+c["to"].(string))
	}
	if got, want := strings.Join(steps, " "), ">applied applied>screening screening>rejected"; got != want {
		t.Fatalf("history steps = %q, want %q", got, want)
	}

	if code, _ := do(t, srv, "GET", "/v1/applications/999/history", "", true); code != http.StatusNotFound {
		t.Fatalf("history of a missing application = %d, want 404", code)
	}
}

func TestPatchTrimsContactFields(t *testing.T) {
	srv := newTestServer(t)
	_, created := do(t, srv, "POST", "/v1/applications", `{"company":"Acme","role":"SWE"}`, true)
	path := "/v1/applications/" + strconv.Itoa(int(created["id"].(float64)))

	code, patched := do(t, srv, "PATCH", path, `{"contact_name":"  Kanchan  ","contact_email":" k@example.com "}`, true)
	if code != http.StatusOK || patched["contact_name"] != "Kanchan" || patched["contact_email"] != "k@example.com" {
		t.Fatalf("padded contact patch = %d %v, want 200 with trimmed values", code, patched)
	}
}

func TestContactNameLimitCountsCharacters(t *testing.T) {
	srv := newTestServer(t)
	name := func(n int) string { return strings.Repeat("వ", n) } // 3 bytes per character in UTF-8
	if code, body := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","contact_name":"`+name(200)+`"}`, true); code != http.StatusCreated {
		t.Fatalf("200-character Telugu name = %d %v, want 201", code, body)
	}
	if code, body := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","contact_name":"`+name(201)+`"}`, true); code != http.StatusBadRequest || body["field"] != "contact_name" {
		t.Fatalf("201-character Telugu name = %d %v, want 400 on contact_name", code, body)
	}
}

func TestClosingAnApplicationClearsItsAction(t *testing.T) {
	srv := newTestServer(t)
	for _, status := range []string{"rejected", "withdrawn"} {
		_, created := do(t, srv, "POST", "/v1/applications",
			`{"company":"Acme","role":"SWE","action":"reply","action_note":"answer recruiter","action_due":"2030-01-15T00:00:00Z"}`, true)
		path := "/v1/applications/" + strconv.Itoa(int(created["id"].(float64)))

		code, closed := do(t, srv, "PATCH", path, `{"status":"`+status+`"}`, true)
		if code != http.StatusOK || closed["action"] != nil || closed["action_note"] != nil || closed["action_due"] != nil {
			t.Fatalf("%s = %d %v, want the action, note and due date cleared", status, code, closed)
		}
	}

	_, created := do(t, srv, "POST", "/v1/applications", `{"company":"Beta","role":"SWE"}`, true)
	path := "/v1/applications/" + strconv.Itoa(int(created["id"].(float64)))
	code, kept := do(t, srv, "PATCH", path, `{"status":"rejected","action":"follow_up","action_note":"ask for feedback"}`, true)
	if code != http.StatusOK || kept["action"] != "follow_up" {
		t.Fatalf("rejected with an explicit action = %d %v, want the action kept", code, kept)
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

func TestContactLifecycle(t *testing.T) {
	srv := newTestServer(t)
	code, created := do(t, srv, "POST", "/v1/applications",
		`{"company":"Acme","role":"SWE","contact_name":"Kanchan Sharma","contact_email":"kanchan@example.com"}`, true)
	if code != http.StatusCreated || created["contact_name"] != "Kanchan Sharma" || created["contact_email"] != "kanchan@example.com" {
		t.Fatalf("create = %d %v", code, created)
	}
	path := "/v1/applications/" + strconv.Itoa(int(created["id"].(float64)))

	_, got := do(t, srv, "GET", path, "", true)
	if got["contact_email"] != "kanchan@example.com" {
		t.Fatalf("get = %v", got)
	}
	_, list := do(t, srv, "GET", "/v1/applications", "", true)
	if list["items"].([]any)[0].(map[string]any)["contact_name"] != "Kanchan Sharma" {
		t.Fatalf("list = %v", list)
	}

	code, patched := do(t, srv, "PATCH", path, `{"contact_email":"new@example.com"}`, true)
	if code != http.StatusOK || patched["contact_email"] != "new@example.com" || patched["contact_name"] != "Kanchan Sharma" || patched["role"] != "SWE" {
		t.Fatalf("patch one field = %d %v", code, patched)
	}
	code, cleared := do(t, srv, "PATCH", path, `{"contact_name":"","contact_email":""}`, true)
	if code != http.StatusOK || cleared["contact_name"] != nil || cleared["contact_email"] != nil {
		t.Fatalf("clear = %d %v", code, cleared)
	}

	_, plain := do(t, srv, "POST", "/v1/applications", `{"company":"Beta","role":"SWE"}`, true)
	if _, ok := plain["contact_email"]; ok {
		t.Fatalf("empty contact must be omitted: %v", plain)
	}
}

func TestContactValidation(t *testing.T) {
	srv := newTestServer(t)
	_, a := do(t, srv, "POST", "/v1/applications", `{"company":"Acme","role":"SWE"}`, true)
	path := "/v1/applications/" + strconv.Itoa(int(a["id"].(float64)))
	long := strings.Repeat("a", 250) + "@b.com"
	bad := map[string]string{
		"display name":  `{"contact_email":"Name <a@b.com>"}`,
		"no at sign":    `{"contact_email":"example.com"}`,
		"two addresses": `{"contact_email":"a@b.com, c@d.com"}`,
		"too long":      `{"contact_email":"` + long + `"}`,
	}
	for name, body := range bad {
		for _, call := range []struct{ method, path, body string }{
			{"PATCH", path, body},
			{"POST", "/v1/applications", `{"company":"X","role":"Y",` + body[1:]},
		} {
			t.Run(call.method+" "+name, func(t *testing.T) {
				code, res := do(t, srv, call.method, call.path, call.body, true)
				if code != http.StatusBadRequest || res["field"] != "contact_email" {
					t.Fatalf("= %d %v, want 400 on contact_email", code, res)
				}
			})
		}
	}
	tooLongName := `{"contact_name":"` + strings.Repeat("n", 201) + `"}`
	if code, res := do(t, srv, "PATCH", path, tooLongName, true); code != http.StatusBadRequest || res["field"] != "contact_name" {
		t.Fatalf("long name = %d %v", code, res)
	}
	if code, _ := do(t, srv, "PATCH", path, `{"contact_name":"`+strings.Repeat("n", 200)+`"}`, true); code != http.StatusOK {
		t.Fatalf("200-char name = %d, want 200", code)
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
