# Short aliases: up, down, test, lint (go vet + connect lint + connect test), bench, replay-dlq.
# Each target wraps one command so the README can show either form.
# Nothing here that CI does not also run.

CONNECT_IMAGE := docker.redpanda.com/redpandadata/connect:4.122.0
CONNECT := docker run --rm -v $(CURDIR)/connect:/connect:ro -w /connect -e CONNECT_DATABASE_URL=postgres://lint:lint@localhost/lint $(CONNECT_IMAGE)
MODELS ?=

.PHONY: up down test lint bench replay-dlq

up:
	docker compose up --build

down:
	docker compose down

test:
	go test -race ./...

lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	$(CONNECT) lint -r resources.yaml streams/ingest_trades.yaml streams/sink_findings.yaml streams/recheck.yaml
	$(CONNECT) test tests/ingest_trades_test.yaml

# make bench MODELS="model-a model-b"   (uses the Ollama on this machine unless LLM_BASE_URL is set)
bench:
	go run ./cmd/bench $(MODELS)

# Copies every dead-lettered move back to kalshi.moves. Safe to repeat: findings are idempotent.
replay-dlq:
	docker compose exec redpanda sh -c 'rpk topic consume kalshi.dlq -o :end -f "%k\t%v\n" | rpk topic produce kalshi.moves -f "%k\t%v\n"'
