# applytrack

[![ci](https://github.com/venupagadala/applytrack/actions/workflows/ci.yml/badge.svg)](https://github.com/venupagadala/applytrack/actions/workflows/ci.yml)

**Live:** https://applytrack-6a8r.onrender.com/healthz. It's deployed on Render (Docker), with Postgres on Neon. On the free tier the service sleeps when idle, so the first request after a while takes about 30 seconds.

A small Go REST API for tracking job applications. It's built so an AI agent can record each application the moment it submits one.

I use Claude to help me apply for jobs. Every application it sends is saved here through the API, so I always know where each one stands: applied, screening, assessment, interviewing, offer, rejected or withdrawn. I can also see how many I send each week.

The API also tracks **what needs my attention**: an email waiting for my reply, an assessment to finish, an interview to prepare for, or a recruiter to follow up with. Each item has a due date and a link to the email, so nothing slips. A private dashboard (a separate repo) shows these first.

## Highlights

- **Go standard library only for HTTP.** Routing uses Go 1.22+ `net/http` patterns, with no web framework.
- **PostgreSQL** through `pgx`. Versioned SQL migrations are embedded in the binary. On startup, the service applies any that haven't run, each in its own transaction, and records them in `schema_migrations`. An advisory lock stops two instances from migrating at the same time.
- **Safe for agents to retry.** A unique index on `job_url` means the same posting can't be saved twice. A repeated save gets `409 Conflict`. Links are stored in one canonical form (https, no `www.`, fragment, trailing slash or tracking parameters such as `utm_*`, `trk` and `refId`; LinkedIn and Indeed links reduced to their job ID), so the same posting shared through a different link is still caught, and the `job_url` filter matches it the same way.
- **API-key auth** using a constant-time comparison. `/healthz` is the only route that doesn't need a key.
- **Production basics:** structured JSON logs (`log/slog`), panic recovery, request size limits, strict JSON decoding, server timeouts, and graceful shutdown on `SIGTERM`.
- **Tests at two levels.** HTTP tests run against an in-memory store. Integration tests run against real Postgres, in CI too.
- A **~20 MB distroless Docker image** that runs as a non-root user.

## Architecture

```mermaid
flowchart LR
    Claude[Claude] -->|MCP stdio| MCP[applytrack-mcp]
    MCP -->|HTTPS + API key| API
    Agent[curl / dashboard] -->|Bearer API key| API
    subgraph API[applytrack]
        H[httpapi<br/>routing, auth, validation] --> S[(applications.Store)]
    end
    S -->|pgx| PG[(PostgreSQL)]
    S -.->|tests / quick runs| MEM[in-memory store]
```

```
cmd/api/              entrypoint: config, wiring, graceful shutdown
internal/applications domain model, validation, Store interface, in-memory store
internal/postgres     pgx Store + embedded migrations
internal/httpapi      handlers, middleware, HTTP tests
internal/client       typed Go client for the API
internal/mcpserver    MCP tools for AI agents
cmd/applytrack-mcp    MCP server binary (stdio)
```

## API

All `/v1` routes require `Authorization: Bearer $API_KEY`.

| Method | Path | Purpose |
| ------ | ---- | ------- |
| GET | `/healthz` | Health check, including whether the database is reachable |
| GET | `/livez` | Liveness only. It never touches the database, so the uptime pinger keeps the web service awake without keeping the database awake |
| POST | `/v1/follow-ups/run` | Flag stale applications for follow-up now, instead of waiting for the background job |
| POST | `/v1/applications` | Record an application (`company` and `role` are required). Optional `contact_name` (max 200 characters) and `contact_email` (one plain address such as `name@example.com`, max 254) record the recruiter; both are omitted from responses when empty, and an empty string in a PATCH clears them |
| GET | `/v1/applications?status=&company=&job_url=&limit=&offset=` | List applications, newest first |
| GET | `/v1/applications?attention=true` | Applications that need my attention, soonest due first (rejected and withdrawn are left out) |
| GET | `/v1/applications/{id}` | Fetch one application |
| PATCH | `/v1/applications/{id}` | Update `status`, `notes`, `role`, `source`, `location`, `action`, `action_note`, `action_due`, `thread_url`, `contact_name` or `contact_email`. Setting `"action": ""` marks the item done. Setting `status` to `rejected` or `withdrawn` clears the action too, unless the same request sets one |
| DELETE | `/v1/applications/{id}` | Remove an application |
| GET | `/v1/applications/{id}/history` | When the application moved through each status, oldest first: `{"items":[{"to":"applied","at":"..."},{"from":"applied","to":"screening","at":"..."}]}`. Applications saved before history existed show `applied` at `applied_at` and, if they have moved on, their current status at their last update |
| GET | `/v1/stats` | Totals by status, the last 8 weeks of applications, and counts of items needing attention or overdue |

```bash
curl -X POST localhost:8080/v1/applications \
  -H "Authorization: Bearer dev-key" \
  -d '{"company":"Acme","role":"Backend Engineer (Go)","job_url":"https://acme.example/jobs/42","source":"linkedin"}'

curl -X PATCH localhost:8080/v1/applications/1 \
  -H "Authorization: Bearer dev-key" \
  -d '{"status":"interviewing","notes":"Onsite Thursday"}'

curl -H "Authorization: Bearer dev-key" localhost:8080/v1/stats
# {"total":1,"by_status":{"interviewing":1},"weekly":[{"week_start":"2026-11-30","count":1}]}
```

Errors are always JSON: `{"error": "...", "field": "..."}`, with status 400, 401, 404, 409 or 500.

## MCP server: Claude logs applications itself

`cmd/applytrack-mcp` is an [MCP](https://modelcontextprotocol.io) server built with the official Go SDK. It gives an AI agent four tools, and each one calls the REST API above:

| Tool | What the agent uses it for |
| ---- | -------------------------- |
| `log_application` | Record a job right after applying. A retry is safe: an already-logged `job_url` returns the existing record with `already_logged: true` |
| `update_application` | Change the status or notes when a recruiter replies or an interview is booked |
| `list_applications` | Look up applications. Filtering by `job_url` answers "have I already applied to this job?" Results are paged: pass `next_offset` back as `offset` for more |
| `get_history` | When an application moved through each status |
| `get_stats` | Summarize the search: totals by stage and applications per week |

Install it and register it with Claude Code:

```bash
make install-mcp
claude mcp add applytrack --scope user \
  -e APPLYTRACK_URL=https://applytrack-6a8r.onrender.com \
  -e APPLYTRACK_API_KEY=<your key> \
  -- "$(go env GOPATH)/bin/applytrack-mcp"
```

The tests cover the whole chain in one process: MCP client → MCP tool → HTTP client → API handler → store (`internal/mcpserver`).

## Run locally

Requires Go 1.27 or later. Docker is needed only if you want Postgres.

```bash
make run                # uses .env (e.g. a Neon DATABASE_URL); copy .env.example to start
make run-local          # starts a Postgres container, then runs the API against it
make run-mem            # in-memory store on :8080, API key "dev-key"
make up                 # runs the API and Postgres both in containers
make test               # unit and HTTP tests
make test-integration   # includes the Postgres integration test
```

Configuration (see `.env.example`):

- `API_KEY`: required.
- `DATABASE_URL`: leave it empty to use the in-memory store.
- `PORT`: defaults to 8080.
- `CORS_ORIGINS`: a comma-separated list of browser origins allowed to call the API, such as the dashboard URL.
- `FOLLOW_UP_AFTER_DAYS`: defaults to 10. Set it to 0 to turn off automatic follow-ups.

## Automatic follow-ups

A background goroutine runs a minute after startup and then every 6 hours. It flags `screening` applications, where a recruiter has been in touch, that have not been updated for `FOLLOW_UP_AFTER_DAYS`:
- It never flags an application that is only `applied`: until the company responds there is nothing to act on.
- It flags only the oldest such application per company, so ten applications to one company produce one reminder, not ten.
- It skips any company that already has an open action, and placeholder companies such as "Unknown employer".
- After an interview it waits only 3 days. It flags an application once 3 days pass after its interview with no update, whether you marked the interview done or left it on the list. An `interviewing` application with no interview recorded counts from its last update.
- It nudges each application at most twice, and starts counting again when the status changes or a new interview is set.
- It runs as one idempotent SQL `UPDATE`, so overlapping runs are harmless.
- The reminder's wording depends on where the application came from: "message the recruiter" for recruiter emails, otherwise "check the portal, or reach out on LinkedIn".

## Keep-awake

Render's free tier sleeps after 15 idle minutes. `.github/workflows/keep-awake.yml` pings `/livez` every 5 minutes, and one always-on free service fits within Render's 750 free hours a month. `/livez` skips the database on purpose: Neon's free tier bills compute by the hour, so its database is left free to scale to zero.

## Roadmap

- [x] Deploy (free tier): Neon for Postgres, with the container on Render
- [x] MCP server, so Claude can log and update applications as a native tool
- [x] Attention items: replies, assessments, interviews and follow-ups, with due dates
- [x] Private dashboard (separate repo)
- [x] Scheduled Gmail sweep that flags new attention items automatically
- [x] Automatic follow-up reminders
- [ ] Portfolio contact-form endpoint (replacing client-side EmailJS)
