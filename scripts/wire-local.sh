#!/bin/sh
# Starts the non-Go parts of the system by hand (no compose yet): Redpanda, Postgres, the Kalshi stub and Connect.
# The Go binaries then run on the host against 127.0.0.1:28092 (broker) and 127.0.0.1:28432 (Postgres); see the usage text printed at the end.
# `scripts/wire-local.sh down` removes exactly the four containers and the network this script created.
set -eu
cd "$(dirname "$0")/.."

NET=uc2wire
RP_IMAGE=docker.redpanda.com/redpandadata/redpanda:v26.3.2
CONNECT_IMAGE=docker.redpanda.com/redpandadata/connect:4.122.0
PW=local-dev-only   # throwaway password for a database that lives only as long as this script's containers

if [ "${1:-up}" = down ]; then
  docker rm -f uc2w-connect uc2w-stub uc2w-postgres uc2w-redpanda >/dev/null 2>&1 || true
  docker network rm $NET >/dev/null 2>&1 || true
  exit 0
fi

docker network create $NET >/dev/null 2>&1 || true

# Two listeners: one for containers on the network, one advertised as localhost for the host binaries.
docker run -d --name uc2w-redpanda --network $NET -p 127.0.0.1:28092:28092 $RP_IMAGE \
  redpanda start --mode=dev-container --smp=1 --memory=1G \
  --kafka-addr=internal://0.0.0.0:9092,external://0.0.0.0:28092 \
  --advertise-kafka-addr=internal://uc2w-redpanda:9092,external://127.0.0.1:28092 >/dev/null

docker run -d --name uc2w-postgres --network $NET -p 127.0.0.1:28432:5432 \
  -e POSTGRES_PASSWORD=$PW -e POSTGRES_DB=integrity \
  -e CONNECT_DB_PASSWORD=$PW -e WORKER_DB_PASSWORD=$PW -e API_DB_PASSWORD=$PW \
  -v "$PWD/db/schema.sql:/docker-entrypoint-initdb.d/01-schema.sql:ro" \
  -v "$PWD/db/init.sh:/docker-entrypoint-initdb.d/02-roles.sh:ro" postgres:16 >/dev/null

mkdir -p bin
GOOS=linux CGO_ENABLED=0 go build -o bin/stub-linux ./cmd/stub
docker run -d --name uc2w-stub --network $NET -p 127.0.0.1:28081:8080 -v "$PWD/bin:/app:ro" \
  -e STUB_WINDOW="${STUB_WINDOW:-1m}" -e STUB_JUMP_EVERY="${STUB_JUMP_EVERY:-3}" \
  gcr.io/distroless/static-debian12:nonroot /app/stub-linux >/dev/null

echo "waiting for the broker and the database..."
until docker exec uc2w-redpanda rpk cluster health 2>/dev/null | grep -q 'Healthy:.*true'; do sleep 1; done
until docker exec uc2w-postgres psql -U postgres -d integrity -c 'select 1 from connect_cursor' >/dev/null 2>&1; do sleep 1; done

docker exec uc2w-redpanda rpk topic create kalshi.trades kalshi.trades.skipped kalshi.moves kalshi.dlq -p 6 >/dev/null
docker exec uc2w-redpanda rpk topic create kalshi.findings -p 6 -c cleanup.policy=compact >/dev/null

docker run -d --name uc2w-connect --network $NET -v "$PWD/connect:/connect:ro" -w /connect \
  -e KAFKA_BROKERS=uc2w-redpanda:9092 \
  -e CONNECT_DATABASE_URL="postgres://connect_rw:$PW@uc2w-postgres:5432/integrity?sslmode=disable" \
  -e KALSHI_BASE_URL=http://uc2w-stub:8080/trade-api/v2 \
  -e RECHECK_INTERVAL="${RECHECK_INTERVAL:-5m}" -e RECHECK_AFTER="${RECHECK_AFTER:-60 minutes}" \
  $CONNECT_IMAGE streams -r resources.yaml streams/ingest_trades.yaml streams/sink_findings.yaml streams/recheck.yaml >/dev/null

cat <<EOF
up. Now run the Go binaries on the host, each in its own terminal:

  export KAFKA_BROKERS=127.0.0.1:28092
  DETECT_WINDOW=1m DETECT_VOLUME_MULT=1 OPS_ADDR=127.0.0.1:28190 go run ./cmd/detector
  DATABASE_URL='postgres://worker_ro:$PW@127.0.0.1:28432/integrity?sslmode=disable' \\
    LLM_BASE_URL=http://127.0.0.1:11434/v1 LLM_MODEL=<your model> KALSHI_BASE_URL=http://127.0.0.1:28081/trade-api/v2 \\
    OPS_ADDR=127.0.0.1:28191 go run ./cmd/worker
  DATABASE_URL='postgres://api_ro:$PW@127.0.0.1:28432/integrity?sslmode=disable' API_ADDR=127.0.0.1:28080 go run ./cmd/api

then open http://127.0.0.1:28080/ . Stop with: scripts/wire-local.sh down
EOF
