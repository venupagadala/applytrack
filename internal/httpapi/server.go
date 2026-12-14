// Package httpapi exposes the applications Store as a JSON REST API.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/venupagadala/applytrack/internal/applications"
)

// Pinger is implemented by stores that can report their health.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Config configures the API handler.
type Config struct {
	APIKey      string   // required on every /v1 route as "Authorization: Bearer <key>"
	CORSOrigins []string // browser origins (e.g. the dashboard's URL) allowed to call the API
	FollowUp    applications.FollowUpPolicy
}

type server struct {
	store  applications.Store
	apiKey string
	policy applications.FollowUpPolicy
	log    *slog.Logger
}

// New returns the API handler.
func New(store applications.Store, log *slog.Logger, cfg Config) http.Handler {
	s := &server{store: store, apiKey: cfg.APIKey, policy: cfg.FollowUp, log: log}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.health)
	// livez answers without touching the database, so an uptime pinger keeps the
	// web service awake without keeping the (separately billed) database awake.
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	authed := func(h http.HandlerFunc) http.Handler { return s.requireKey(h) }
	mux.Handle("POST /v1/applications", authed(s.create))
	mux.Handle("GET /v1/applications", authed(s.list))
	mux.Handle("GET /v1/applications/{id}", authed(s.get))
	mux.Handle("PATCH /v1/applications/{id}", authed(s.update))
	mux.Handle("DELETE /v1/applications/{id}", authed(s.delete))
	mux.Handle("GET /v1/applications/{id}/history", authed(s.history))
	mux.Handle("GET /v1/stats", authed(s.stats))
	mux.Handle("POST /v1/follow-ups/run", authed(s.runFollowUps))

	return recoverPanics(log, logRequests(log, cors(cfg.CORSOrigins, mux)))
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if p, ok := s.store.(Pinger); ok {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := p.Ping(ctx); err != nil {
			s.log.Error("health check failed", "err", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) create(w http.ResponseWriter, r *http.Request) {
	var in applications.NewApplication
	if !decode(w, r, &in) {
		return
	}
	in.Normalize()
	if err := in.Validate(); err != nil {
		s.fail(w, err)
		return
	}
	a, err := s.store.Create(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Location", "/v1/applications/"+strconv.FormatInt(a.ID, 10))
	writeJSON(w, http.StatusCreated, a)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := applications.ListFilter{
		Status:    applications.Status(q.Get("status")),
		Company:   strings.TrimSpace(q.Get("company")),
		JobURL:    applications.CanonicalJobURL(strings.TrimSpace(q.Get("job_url"))),
		Attention: q.Get("attention") == "true",
		Limit:     50,
	}
	if f.Status != "" && !f.Status.Valid() {
		s.fail(w, &applications.ValidationError{Field: "status", Message: "unknown status"})
		return
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			s.fail(w, &applications.ValidationError{Field: "limit", Message: "must be between 1 and 200"})
			return
		}
		f.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.fail(w, &applications.ValidationError{Field: "offset", Message: "must be 0 or more"})
			return
		}
		f.Offset = n
	}
	items, err := s.store.List(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "limit": f.Limit, "offset": f.Offset})
}

func (s *server) get(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	a, err := s.store.Get(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *server) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p applications.Patch
	if !decode(w, r, &p) {
		return
	}
	if p.Empty() {
		writeError(w, http.StatusBadRequest, "no fields to update", "")
		return
	}
	p.Normalize()
	if err := p.Validate(); err != nil {
		s.fail(w, err)
		return
	}
	a, err := s.store.Update(r.Context(), id, p)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *server) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.Delete(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) history(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	items, err := s.store.History(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Stats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// runFollowUps flags stale applications now instead of waiting for the background run.
func (s *server) runFollowUps(w http.ResponseWriter, r *http.Request) {
	if s.policy.After <= 0 {
		writeError(w, http.StatusConflict, "automatic follow-ups are disabled", "")
		return
	}
	flagged, err := s.store.FlagFollowUps(r.Context(), s.policy)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flagged": flagged})
}

// fail maps domain errors to HTTP responses and logs anything unexpected.
func (s *server) fail(w http.ResponseWriter, err error) {
	var ve *applications.ValidationError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, ve.Message, ve.Field)
	case errors.Is(err, applications.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error(), "")
	case errors.Is(err, applications.ErrDuplicate):
		writeError(w, http.StatusConflict, err.Error(), "job_url")
	default:
		s.log.Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error", "")
	}
}

func (s *server) requireKey(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.apiKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="applytrack"`)
			writeError(w, http.StatusUnauthorized, "missing or invalid API key", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "id must be a positive integer", "id")
		return 0, false
	}
	return id, true
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error(), "")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg, field string) {
	body := map[string]string{"error": msg}
	if field != "" {
		body["field"] = field
	}
	writeJSON(w, status, body)
}
