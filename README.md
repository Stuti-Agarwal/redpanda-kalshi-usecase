# Kalshi market-integrity watch

Outline stage: every file holds a three-line description of what it will contain, and every Go package has a `doc.go` stating its single job. Run instructions, architecture and the failure table arrive with the build; the write-up sections are written by hand by the author.

## Repository layout

| Path | What it holds |
|---|---|
| `cmd/` | One folder per binary (`detector`, `worker`, `api`, `stub`, `bench`). Each `main.go` only wires packages together |
| `internal/` | Go packages. `market` is types only; `detect` and `explain` are pure logic; `evidence`, `llm`, `kafka`, `store` are adapters, one external system each; `worker` and `api` are glue; `config`, `ops`, `retry` are shared plumbing |
| `connect/` | Redpanda Connect in streams mode: `resources.yaml` (cursor cache, rate limit), `streams/` (ingest, sink, recheck), `mappings/` (the trade filter and projection), `tests/` (unit tests for that mapping) |
| `db/` | Postgres schema and the init script that creates the least-privilege roles |
| `seed/` | Seed data: the weather-station table and benchmark cases (described in `seed/README.md`) |
| `.github/workflows/` | CI: vet, tests, vulnerability check, Connect lint and tests |
| `docker-compose.yml`, `Dockerfile`, `Makefile`, `.env.example` | How it runs locally: every service, one image for all binaries, short aliases, every setting |
