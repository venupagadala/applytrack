// Package postgres is the PostgreSQL implementation of applications.Store.
package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/venupagadala/applytrack/internal/applications"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const columns = `id, company, role, job_url, source, location, status, notes, applied_at, created_at, updated_at, action, action_note, action_due, thread_url, contact_name, contact_email`

// Store is a pgx-backed applications.Store.
type Store struct {
	pool *pgxpool.Pool
}

var _ applications.Store = (*Store)(nil)

// Open connects to databaseURL and verifies the connection.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases the connection pool.
func (s *Store) Close() { s.pool.Close() }

// Ping checks the database is reachable (used by /healthz).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Migrate applies embedded SQL files that have not run yet, in name order,
// each in its own transaction, recording them in schema_migrations.
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version    TEXT PRIMARY KEY,
		applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		sql, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return err
		}
		apply := func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, string(sql))
			return err
		}
		if err := s.applyMigration(ctx, e.Name(), apply); err != nil {
			return fmt.Errorf("migration %s: %w", e.Name(), err)
		}
	}
	// Go migrations run after every SQL file, because they need the full schema.
	// Each canonical-link version reruns the backfill once, after
	// applications.CanonicalJobURL learns new rules.
	for _, name := range canonicalJobURLsMigrations {
		if err := s.applyMigration(ctx, name, canonicalizeJobURLs); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// canonicalJobURLsMigrations: go_002 added the Greenhouse, Lever, Ashby and Dice rules.
var canonicalJobURLsMigrations = []string{"go_001_canonical_job_urls", "go_002_canonical_ats_job_urls"}

// canonicalizeJobURLs rewrites saved job_url values to applications.CanonicalJobURL.
// When two rows turn out to be the same posting, the oldest takes the canonical link
// and the later ones keep their original link, so no row is lost and the unique
// index holds; the user can then delete the duplicates.
func canonicalizeJobURLs(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT id, job_url FROM applications WHERE job_url <> '' ORDER BY id`)
	if err != nil {
		return err
	}
	type saved struct {
		id  int64
		url string
	}
	var all []saved
	for rows.Next() {
		var r saved
		if err := rows.Scan(&r.id, &r.url); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		canonical := applications.CanonicalJobURL(r.url)
		if canonical == r.url {
			continue
		}
		if _, err := tx.Exec(ctx, `
			UPDATE applications SET job_url = $2
			WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM applications WHERE job_url = $2)`,
			r.id, canonical); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, name string, apply func(context.Context, pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Serialize concurrent instances starting at once.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727274)`); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1) ON CONFLICT DO NOTHING`, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil // already applied
	}
	if err := apply(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func scanApplication(row pgx.Row) (applications.Application, error) {
	var a applications.Application
	var status, action string
	err := row.Scan(&a.ID, &a.Company, &a.Role, &a.JobURL, &a.Source, &a.Location,
		&status, &a.Notes, &a.AppliedAt, &a.CreatedAt, &a.UpdatedAt,
		&action, &a.ActionNote, &a.ActionDue, &a.ThreadURL, &a.ContactName, &a.ContactEmail)
	a.Status, a.Action = applications.Status(status), applications.Action(action)
	a.AppliedAt, a.CreatedAt, a.UpdatedAt = a.AppliedAt.UTC(), a.CreatedAt.UTC(), a.UpdatedAt.UTC()
	if a.ActionDue != nil {
		due := a.ActionDue.UTC()
		a.ActionDue = &due
	}
	return a, err
}

func (s *Store) Create(ctx context.Context, in applications.NewApplication) (applications.Application, error) {
	row := s.pool.QueryRow(ctx, `
		WITH created AS (
			INSERT INTO applications (company, role, job_url, source, location, status, notes, applied_at,
				action, action_note, action_due, thread_url, contact_name, contact_email, interview_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8::timestamptz, now()), $9, $10, $11, $12, $13, $14,
				CASE WHEN $9 = 'interview' THEN $11::timestamptz END)
			RETURNING `+columns+`
		), first_status AS (
			INSERT INTO status_changes (application_id, to_status, changed_at)
			SELECT id, status, applied_at FROM created
		)
		SELECT `+columns+` FROM created`,
		in.Company, in.Role, in.JobURL, in.Source, in.Location, string(in.Status), in.Notes, in.AppliedAt,
		string(in.Action), in.ActionNote, in.ActionDue, in.ThreadURL, in.ContactName, in.ContactEmail)
	a, err := scanApplication(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return applications.Application{}, applications.ErrDuplicate
	}
	return a, err
}

func (s *Store) Get(ctx context.Context, id int64) (applications.Application, error) {
	a, err := scanApplication(s.pool.QueryRow(ctx, `SELECT `+columns+` FROM applications WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return applications.Application{}, applications.ErrNotFound
	}
	return a, err
}

func (s *Store) List(ctx context.Context, f applications.ListFilter) ([]applications.Application, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+columns+` FROM applications
		WHERE ($1 = '' OR status = $1)
		  AND ($2 = '' OR company ILIKE '%' || $2 || '%')
		  AND ($5 = '' OR job_url = $5)
		  AND (NOT $6::bool OR (action <> '' AND status NOT IN ('rejected','withdrawn')))
		ORDER BY (CASE WHEN $6::bool THEN action_due END) ASC NULLS LAST, applied_at DESC, id DESC
		LIMIT $3 OFFSET $4`,
		string(f.Status), escapeLike(f.Company), limit, f.Offset, f.JobURL, f.Attention)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []applications.Application{}
	for rows.Next() {
		a, err := scanApplication(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) Update(ctx context.Context, id int64, p applications.Patch) (applications.Application, error) {
	var status *string
	if p.Status != nil {
		v := string(*p.Status)
		status = &v
	}
	var action *string
	if p.Action != nil {
		v := string(*p.Action)
		action = &v
	}
	var role *string
	if p.Role != nil {
		v := strings.TrimSpace(*p.Role)
		role = &v
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return applications.Application{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var before string
	err = tx.QueryRow(ctx, `SELECT status FROM applications WHERE id = $1 FOR UPDATE`, id).Scan(&before)
	if errors.Is(err, pgx.ErrNoRows) {
		return applications.Application{}, applications.ErrNotFound
	}
	if err != nil {
		return applications.Application{}, err
	}
	a, err := scanApplication(tx.QueryRow(ctx, `
		UPDATE applications SET
			role       = COALESCE($2, role),
			source     = COALESCE($3, source),
			location   = COALESCE($4, location),
			status     = COALESCE($5, status),
			notes      = COALESCE($6, notes),
			action      = COALESCE($7, action),
			action_note = CASE WHEN $7::text = '' THEN '' ELSE COALESCE($8, action_note) END,
			action_due  = CASE
				WHEN $7::text = '' THEN NULL
				-- a new interview does not take over another action's due date
				WHEN $7::text = 'interview' AND action NOT IN ('','interview') THEN $9
				ELSE COALESCE($9, action_due) END,
			thread_url  = COALESCE($10, thread_url),
			contact_name  = COALESCE($11, contact_name),
			contact_email = COALESCE($12, contact_email),
			nudge_count = CASE WHEN $5::text <> status OR $7::text = 'interview' THEN 0 ELSE nudge_count END,
			interview_at = CASE
				WHEN $7::text = 'interview' AND action NOT IN ('','interview') THEN $9
				WHEN $7::text = 'interview' THEN COALESCE($9, action_due)
				WHEN $7::text IS NULL AND action = 'interview' AND $9 IS NOT NULL THEN $9
				WHEN $5::text <> status AND $5::text <> 'interviewing'
					AND COALESCE(interview_at, now()) < now() + interval '1 day' THEN NULL
				WHEN $7::text IS NOT NULL AND action = 'interview' AND action_due IS NULL THEN COALESCE(interview_at, now())
				ELSE interview_at END,
			updated_at = now()
		WHERE id = $1
		RETURNING `+columns,
		id, role, p.Source, p.Location, status, p.Notes, action, p.ActionNote, p.ActionDue, p.ThreadURL,
		p.ContactName, p.ContactEmail))
	if err != nil {
		return applications.Application{}, err
	}
	if string(a.Status) != before {
		if _, err := tx.Exec(ctx, `
			INSERT INTO status_changes (application_id, from_status, to_status, changed_at)
			VALUES ($1, $2, $3, $4)`, id, before, string(a.Status), a.UpdatedAt); err != nil {
			return applications.Application{}, err
		}
	}
	return a, tx.Commit(ctx)
}

func (s *Store) History(ctx context.Context, id int64) ([]applications.StatusChange, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT from_status, to_status, changed_at FROM status_changes
		WHERE application_id = $1 ORDER BY changed_at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []applications.StatusChange{}
	for rows.Next() {
		var from, to string
		var c applications.StatusChange
		if err := rows.Scan(&from, &to, &c.At); err != nil {
			return nil, err
		}
		c.From, c.To, c.At = applications.Status(from), applications.Status(to), c.At.UTC()
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	// Every application has at least its first status, so no rows means no application.
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM applications WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return applications.ErrNotFound
	}
	return nil
}

func (s *Store) Stats(ctx context.Context) (applications.Stats, error) {
	st := applications.Stats{ByStatus: map[applications.Status]int{}, Weekly: []applications.WeekCount{}}

	rows, err := s.pool.Query(ctx, `SELECT status, count(*) FROM applications GROUP BY status`)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return st, err
		}
		st.ByStatus[applications.Status(status)] = n
		st.Total += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}

	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE open),
		       count(*) FILTER (WHERE open AND action_due < now())
		FROM (SELECT action_due, action <> '' AND status NOT IN ('rejected','withdrawn') AS open
		      FROM applications) t`).Scan(&st.Attention, &st.Overdue); err != nil {
		return st, err
	}

	rows, err = s.pool.Query(ctx, `
		SELECT to_char(date_trunc('week', applied_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD') AS wk, count(*)
		FROM applications
		WHERE applied_at >= (date_trunc('week', now() AT TIME ZONE 'UTC') - interval '7 weeks') AT TIME ZONE 'UTC'
		GROUP BY wk
		ORDER BY wk DESC`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var w applications.WeekCount
		if err := rows.Scan(&w.WeekStart, &w.Count); err != nil {
			return st, err
		}
		st.Weekly = append(st.Weekly, w)
	}
	return st, rows.Err()
}

// FlagFollowUps implements applications.Store; see applications.FollowUpPolicy.
func (s *Store) FlagFollowUps(ctx context.Context, p applications.FollowUpPolicy) ([]applications.Application, error) {
	rows, err := s.pool.Query(ctx, `
		WITH busy AS (
			SELECT DISTINCT company FROM applications
			WHERE action <> '' AND status NOT IN ('rejected','withdrawn')
		), interviewed AS (
			SELECT id, company, $7::text AS note FROM applications
			WHERE status NOT IN ('offer','rejected','withdrawn')
			  AND action IN ('','interview')
			  AND nudge_count < $1
			  AND updated_at < now() - $6::interval
			  AND COALESCE(interview_at, CASE WHEN status = 'interviewing' AND action = '' THEN updated_at END) < now() - $6::interval
		), gone_quiet AS (
			SELECT DISTINCT ON (company) id, CASE WHEN source = 'recruiter-email' THEN $3::text ELSE $4::text END AS note
			FROM applications
			WHERE status = 'screening'
			  AND action = ''
			  AND nudge_count < $1
			  AND updated_at < now() - $2::interval
			  AND company NOT LIKE 'Unknown%'
			  AND company NOT IN (SELECT company FROM busy)
			  AND company NOT IN (SELECT company FROM interviewed)
			ORDER BY company, applied_at, id
		), picked AS (
			SELECT id, note FROM gone_quiet UNION ALL SELECT id, note FROM interviewed
		)
		UPDATE applications a SET
			action      = 'follow_up',
			action_note = picked.note,
			action_due  = now() + $5::interval,
			nudge_count = a.nudge_count + 1,
			updated_at  = now()
		FROM picked
		WHERE a.id = picked.id
		RETURNING `+qualified("a", columns),
		p.MaxNudges, p.After, applications.FollowUpNote("recruiter-email", p.After),
		applications.FollowUpNote("", p.After), p.DueIn,
		p.AfterInterview, applications.InterviewFollowUpNote(p.AfterInterview))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []applications.Application{}
	for rows.Next() {
		a, err := scanApplication(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// qualified prefixes each column in a comma-separated list with a table alias.
func qualified(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// escapeLike makes user input match literally inside an ILIKE pattern.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
