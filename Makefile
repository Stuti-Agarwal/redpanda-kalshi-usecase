# Short aliases: up, down, migrate, migrate-status, test, lint (go vet + connect lint + connect test), bench, bench-verify, live-check, replay-dlq.
# Each target wraps one command so the README can show either form.
# Nothing here that CI does not also run.

CONNECT_IMAGE := docker.redpanda.com/redpandadata/connect:4.122.0
CONNECT := docker run --rm -v $(CURDIR)/connect:/connect:ro -w /connect -e CONNECT_DATABASE_URL=postgres://lint:lint@localhost/lint $(CONNECT_IMAGE)
MODELS ?=

.PHONY: up down test lint migrate migrate-status bench bench-verify replay-dlq live-check

up:
	docker compose up --build

down:
	docker compose down

test:
	go test -race ./...

lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	$(CONNECT) lint -r resources.yaml streams/ingest_trades.yaml streams/sink_findings.yaml streams/recheck.yaml live_check.yaml
	$(CONNECT) test tests/ingest_trades_test.yaml

# Apply any migration in db/migrations that the database does not have yet. `up` does this by itself; this is for a running stack.
migrate:
	docker compose run --rm migrate up

migrate-status:
	docker compose run --rm migrate status

# make bench MODELS="model-a model-b"   (uses the Ollama on this machine unless LLM_BASE_URL is set)
bench:
	go run ./cmd/bench $(MODELS)

# make bench-verify MODELS="model-a model-b" N=5   the verify question only, N runs of each case, for choosing VERIFY_MODEL
N ?= 1
bench-verify:
	go run ./cmd/bench -n $(N) -verify eval/verify_cases.json $(MODELS)

# First run on a network that can reach Kalshi: three small requests through the real trade mapping, one JSON report.
# Writes nothing. Uses KALSHI_BASE_URL and HTTP_USER_AGENT from the environment if set.
live-check:
	docker run --rm -v $(CURDIR)/connect:/connect:ro -w /connect -e KALSHI_BASE_URL -e HTTP_USER_AGENT -e LIVE_CHECK_LIMIT $(CONNECT_IMAGE) run live_check.yaml

# Copies every dead-lettered move back to kalshi.moves. Safe to repeat: findings are idempotent.
replay-dlq:
	docker compose exec redpanda sh -c 'rpk topic consume kalshi.dlq -o :end -f "%k\t%v\n" | rpk topic produce kalshi.moves -f "%k\t%v\n"'
