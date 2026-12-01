#!/usr/bin/env bash
# Smoke test for the Compose stack: every service is up and configured as the app expects.
# Run after `task up`: `task stack:check`. Exits non-zero on the first failure.
set -euo pipefail

cd "$(dirname "$0")/.."
set -a
# shellcheck disable=SC1091
source .env
set +a

dc() { docker compose "$@"; }
fails=0
pass() { printf '  \033[32m✓\033[0m %s\n' "$1"; }
fail() { printf '  \033[31m✗\033[0m %s\n' "$1"; fails=$((fails + 1)); }
check() { # check <label> <command...>
  local label=$1; shift
  if "$@" >/dev/null 2>&1; then pass "$label"; else fail "$label"; fi
}
# http retries for up to 30 s: Loki and Tempo answer /ready with 503 for ~15 s after start,
# and their distroless images can't run a Compose healthcheck that `task up --wait` would wait on.
http() { curl -fsS --max-time 5 --retry 15 --retry-delay 2 --retry-all-errors "$1"; }

echo "Data"
check "postgres: accepts connections" \
  dc exec -T postgres pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB"
for ext in postgis pg_trgm; do
  check "postgres: $ext extension available" \
    sh -c "docker compose exec -T postgres psql -U '$POSTGRES_USER' -d '$POSTGRES_DB' -tAc \"SELECT 1 FROM pg_available_extensions WHERE name = '$ext'\" | grep -q 1"
done
check "redis: PING with password" \
  sh -c "docker compose exec -T redis redis-cli ping | grep -q PONG"
check "redis: rejects clients without password" \
  sh -c "docker compose exec -T -e REDISCLI_AUTH= redis redis-cli ping | grep -q NOAUTH"

echo "Messaging"
check "rabbitmq: node running" \
  dc exec -T rabbitmq rabbitmq-diagnostics -q check_running
check "rabbitmq: delayed-message plugin enabled" \
  dc exec -T rabbitmq rabbitmq-plugins is_enabled rabbitmq_delayed_message_exchange
check "rabbitmq: can declare an x-delayed-message exchange" \
  curl -fsS --max-time 5 -u "$RABBITMQ_USER:$RABBITMQ_PASSWORD" -X PUT -H 'content-type: application/json' \
    -d '{"type":"x-delayed-message","durable":false,"auto_delete":true,"arguments":{"x-delayed-type":"direct"}}' \
    "http://127.0.0.1:$RABBITMQ_UI_PORT/api/exchanges/%2F/stack-check.delayed"
curl -fsS --max-time 5 -u "$RABBITMQ_USER:$RABBITMQ_PASSWORD" -X DELETE \
  "http://127.0.0.1:$RABBITMQ_UI_PORT/api/exchanges/%2F/stack-check.delayed" >/dev/null 2>&1 || true

echo "Storage and mail"
check "minio: live" http "http://127.0.0.1:$MINIO_PORT/minio/health/live"
for b in "$STORAGE_BUCKET_LISTING_PHOTOS" "$STORAGE_BUCKET_KYC" "$STORAGE_BUCKET_INVOICES" "$STORAGE_BUCKET_EXPORTS" "$STORAGE_BUCKET_CHAT"; do
  check "minio: bucket $b exists" \
    dc exec -T minio sh -c "mc alias set l http://localhost:9000 \"\$MINIO_ROOT_USER\" \"\$MINIO_ROOT_PASSWORD\" >/dev/null && mc ls l/$b"
done
check "minio: $STORAGE_BUCKET_LISTING_PHOTOS is public-read" \
  sh -c "curl -s -o /dev/null -w '%{http_code}' 'http://127.0.0.1:$MINIO_PORT/$STORAGE_BUCKET_LISTING_PHOTOS/none.jpg' | grep -q 404"
check "minio: $STORAGE_BUCKET_KYC is private" \
  sh -c "curl -s -o /dev/null -w '%{http_code}' 'http://127.0.0.1:$MINIO_PORT/$STORAGE_BUCKET_KYC/none.jpg' | grep -q 403"
check "mailpit: API up" http "http://127.0.0.1:$MAILPIT_UI_PORT/api/v1/info"

echo "Observability"
check "otel-collector: healthy" http "http://127.0.0.1:$OTEL_HEALTH_PORT/"
check "otel-collector: accepts OTLP/HTTP traces" \
  curl -fsS --max-time 5 -X POST -H 'content-type: application/json' -d '{"resourceSpans":[]}' "http://127.0.0.1:$OTEL_HTTP_PORT/v1/traces"
check "prometheus: ready" http "http://127.0.0.1:$PROMETHEUS_PORT/-/ready"
check "loki: ready" http "http://127.0.0.1:$LOKI_PORT/ready"
check "tempo: ready" http "http://127.0.0.1:$TEMPO_PORT/ready"
check "grafana: healthy" http "http://127.0.0.1:$GRAFANA_PORT/api/health"
check "grafana: Prometheus, Loki and Tempo data sources provisioned" \
  sh -c "curl -fsS -u '$GRAFANA_ADMIN_USER:$GRAFANA_ADMIN_PASSWORD' 'http://127.0.0.1:$GRAFANA_PORT/api/datasources' | grep -q '\"uid\":\"prometheus\"' && curl -fsS -u '$GRAFANA_ADMIN_USER:$GRAFANA_ADMIN_PASSWORD' 'http://127.0.0.1:$GRAFANA_PORT/api/datasources' | grep -q '\"uid\":\"loki\"' && curl -fsS -u '$GRAFANA_ADMIN_USER:$GRAFANA_ADMIN_PASSWORD' 'http://127.0.0.1:$GRAFANA_PORT/api/datasources' | grep -q '\"uid\":\"tempo\"'"

echo
if [ "$fails" -gt 0 ]; then
  echo "$fails check(s) failed. See \`task logs\`."
  exit 1
fi
echo "All checks passed."
