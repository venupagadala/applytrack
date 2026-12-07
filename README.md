# applytrack

[![ci](https://github.com/venupagadala/applytrack/actions/workflows/ci.yml/badge.svg)](https://github.com/venupagadala/applytrack/actions/workflows/ci.yml)

**Live:** https://applytrack-6a8r.onrender.com/healthz. It's deployed on Render (Docker), with Postgres on Neon. On the free tier the service sleeps when idle, so the first request after a while takes about 30 seconds.

A small Go REST API for tracking job applications. It's built so an AI agent can record each application the moment it submits one.

I use Claude to help me apply for jobs. Every application it sends is saved here through the API, so I always know where each one stands: applied, screening, interviewing, offer, rejected or withdrawn. I can also see how many I send each week.

## Highlights

- **Go standard library only for HTTP.** Routing uses Go 1.22+ `net/http` patterns, with no web framework.
- **PostgreSQL** through `pgx`. The SQL migrations are embedded in the binary and run when the service starts.
- **Safe for agents to retry.** A unique index on `job_url` means the same posting can't be saved twice. A repeated save gets `409 Conflict`.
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
| GET | `/healthz` | Liveness check, and whether the database is reachable |
| POST | `/v1/applications` | Record an application (`company` and `role` are required) |
| GET | `/v1/applications?status=&company=&job_url=&limit=&offset=` | List applications, newest first |
| GET | `/v1/applications/{id}` | Fetch one application |
| PATCH | `/v1/applications/{id}` | Update `status`, `notes`, `role`, `source` or `location` |
| DELETE | `/v1/applications/{id}` | Remove an application |
| GET | `/v1/stats` | Totals by status, and the last 8 weeks of applications |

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
| `list_applications` | Look up applications. Filtering by `job_url` answers "have I already applied to this job?" |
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

## Roadmap

- [x] Deploy (free tier): Neon for Postgres, with the container on Render
- [x] MCP server, so Claude can log and update applications as a native tool
- [ ] Follow-up reminders (`follow_up_at`, plus a "due" endpoint)
- [ ] Dashboard page on my portfolio site
- [ ] Portfolio contact-form endpoint (replacing client-side EmailJS)
