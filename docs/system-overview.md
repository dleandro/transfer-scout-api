# Transfer Scout: system overview

One page for orienting across both repositories. Each repo's `CLAUDE.md`
remains the source of truth for its own decisions; this file only says how
the pieces fit together.

There is no parent git repository. `transfer-scout-api` and
`transfer-scout-web` are independent repos under github.com/dleandro, each
with its own branches, CI and deploys. Nothing should assume a repo-wide git
operation.

| Repo | What it is | Start here |
|---|---|---|
| [transfer-scout-api](https://github.com/dleandro/transfer-scout-api) | Go backend: ingests news, extracts and clusters rumours, serves the REST API | [CLAUDE.md](../CLAUDE.md), [README.md](../README.md) |
| [transfer-scout-web](https://github.com/dleandro/transfer-scout-web) | Next.js frontend; has no data of its own, it is a client of the API | [CLAUDE.md](https://github.com/dleandro/transfer-scout-web/blob/main/CLAUDE.md), [README.md](https://github.com/dleandro/transfer-scout-web/blob/main/README.md) |

## Data flow

```
 RSS feeds ──► pipeline job (Cloud Run Job, weekly via Cloud Scheduler)
                 1. ingest:  fetch feeds, store new articles (processed = false)
                 2. extract: drain the unprocessed queue
                      Jev classifier ── below JEV_MIN_PROBABILITY ──► rejected, Claude never called
                           │ at or above
                           ▼
                      Claude (forced record_rumour tool) ──► cluster into a rumour thread
                                                              (UNIQUE player, to_club, window)
                                     │
                                     ▼
                              Postgres (Neon)
                                     ▲
                                     │  REST /api/v1 (JSON, gzip)
 Browser ──► transfer-scout-web (Vercel, Next.js Server Components)
               └─ Google sign-in (Auth.js) ──► POST /api/v1/auth/google ──► API-issued JWT
```

- **Ingest and extract** are stages of one process, `cmd/pipeline`. Extract
  always runs after ingest, because its input is the database queue rather
  than "what ingest just found". `cmd/ingest` and `cmd/extract` remain as
  one-stage binaries for manual runs.
- **The rumour** is the core entity: a long-lived thread per player, buying
  club and transfer window. Each later article appends a `rumour_event`, and
  status only moves forward (`rumoured → … → confirmed | collapsed`).
- **Clubs** resolve against an embedded multi-league roster
  (`internal/store/roster/*.json`), which `cmd/migrate up` syncs into every
  database.
- **Auth**: the web holds the Google session and an API-issued JWT. The JWT is
  read server-side only and forwarded as a bearer token, so the browser never
  calls the API directly.

## Production

| Piece | Where | Notes |
|---|---|---|
| REST API (`cmd/api`) | Cloud Run service `transfer-scout-api`, GCP project `transfer-scout-105151`, `europe-west1` | Public reads; writes behind `RequireAuth` and a per-user rate limit |
| Scheduled pipeline (`cmd/pipeline`) | Cloud Run Job, triggered weekly by Cloud Scheduler | Needs `DATABASE_URL`, `EXTRACT_API_KEY`, `TYPESAFE_API_KEY`; see `.env.example` |
| Migrations (`cmd/migrate up`) | Cloud Run Job `transfer-scout-migrate` | Runs against the **unpooled** Neon endpoint; also re-syncs the club roster |
| Database | Neon Postgres | The API uses the pooled endpoint, migrations the direct one |
| Images | Artifact Registry `transfer-scout` (`europe-west1`) | One image for the service and every job |
| Web | Vercel project `transfer-scout-web` | Pushing to `main` deploys production |

The deploy runbook (build, then migrate, then deploy, then smoke-check) is
the `deploy-transfer-scout` skill in the headquarters repo. Migrations run
**before** the service deploy and are written to be additive, so the old
revision keeps working against the new schema.

## Running both locally

```sh
# transfer-scout-api
docker compose up -d db
DATABASE_URL_UNPOOLED=postgres://transferscout:transferscout@localhost:5432/transferscout?sslmode=disable make migrate-up
make seed
make run-api                      # http://localhost:8080

# transfer-scout-web
cp .env.example .env              # API_BASE_URL=http://localhost:8080
pnpm install && pnpm dev          # http://localhost:3000
```

`make migrate-up` reads `DATABASE_URL_UNPOOLED`, and `.env.example` points
that at a remote host. Override it as above, or set it in `.env`, when
migrating the compose database.

## History and decisions

Decisions, milestone history and open work live in the headquarters ledger
(`./bin/hq ls --project transfer-scout-api`, `--project transfer-scout-web`),
not in either repo.
