#!/bin/sh
set -eu

tmp=$(mktemp -d)
suffix=$(basename "$tmp" | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9')
project="seqguard-smoke-$suffix"
APP_PORT=
export APP_PORT

compose() {
    docker compose -f compose.yaml -p "$project" "$@"
}

cleanup() {
    status=$?
    trap - EXIT
    if [ "$status" -ne 0 ]; then
        compose logs --no-color >&2 || true
    fi
    if ! compose down --volumes --rmi local; then
        status=1
    fi
    rm -rf "$tmp"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

wait_status() {
    path=$1
    expected=$2
    deadline=$(($(date +%s) + 35))
    while [ "$(date +%s)" -lt "$deadline" ]; do
        actual=$(curl --silent --max-time 2 --output /dev/null --write-out '%{http_code}' "$base$path") || actual=000
        if [ "$actual" = "$expected" ]; then
            return
        fi
        sleep 1
    done
    printf '%s: expected HTTP %s, got %s\n' "$path" "$expected" "$actual" >&2
    return 1
}

compose up -d --build --wait --wait-timeout 60
base="http://$(compose port app 8080)"
wait_status /api/health/live 200
wait_status /api/health/ready 200

curl --fail --silent --show-error --max-time 5 "$base/" -o "$tmp/index.html"
asset=$(sed -n 's|.*<script[^>]*src="\(/assets/[^"]*\.js\)".*|\1|p' "$tmp/index.html")
test -n "$asset"
curl --fail --silent --show-error --max-time 5 "$base$asset" -o "$tmp/app.js"
test -s "$tmp/app.js"
code=$(curl --silent --show-error --max-time 5 --output "$tmp/missing.json" \
    --write-out '%{http_code}' "$base/api/missing")
test "$code" = 404
test "$(cat "$tmp/missing.json")" = '{"error":"not found"}'

compose stop -t 10 db
wait_status /api/health/ready 503
wait_status /api/health/live 200
compose start db
wait_status /api/health/ready 200
printf 'Smoke passed for %s\n' "$project"
