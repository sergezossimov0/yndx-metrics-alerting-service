#!/usr/bin/env bash
# profile-load.sh NAME — load the server with a fixed scenario and save its
# heap profile to profiles/NAME.pprof (Increment 17).
#
# Run it with NAME=base before the optimizations and NAME=result after them,
# then compare:
#
#	go tool pprof -top -diff_base=profiles/base.pprof profiles/result.pprof
#
# The scenario is fixed here on purpose (request counts, concurrency, server
# settings): a diff of two profiles means something only if both were taken
# under the same load. Needs: go, ab (ApacheBench), curl, gzip, openssl.
#
# Ports can be changed with LOAD_ADDR and LOAD_PPROF_ADDR.
set -euo pipefail

name=${1:?usage: $0 NAME (e.g. base or result)}

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"

addr=${LOAD_ADDR:-127.0.0.1:18080}
pprof_addr=${LOAD_PPROF_ADDR:-127.0.0.1:16060}

# The load. Same numbers for base and result.
warmup_n=1000      # POST /updates/ before the measured load
updates_n=20000    # POST /updates/, one agent batch each
updates_c=50
reads_n=5000       # GET / and POST /value/, each
reads_c=10

# Test-only signing key: it exists to switch the signature check on, it
# protects nothing.
key=bench-secret-key

profile="profiles/$name.pprof"
summary="profiles/${name}_ab.txt"
body=profiles/load/batch.json

work=$(mktemp -d "${TMPDIR:-/tmp}/profile-load.XXXXXX")
server_pid=
cleanup() {
	if [ -n "$server_pid" ] && kill -0 "$server_pid" 2>/dev/null; then
		kill "$server_pid" 2>/dev/null || true
		wait "$server_pid" 2>/dev/null || true
	fi
}
trap cleanup EXIT INT TERM

fail() {
	echo "profile-load: $*" >&2
	echo "profile-load: server log and ab output are in $work" >&2
	exit 1
}

echo "==> build"
# The profiles are committed, so they must not carry paths of the build
# machine: -trimpath strips the source paths, and the binary lives in the
# temporary directory, since the profile records its location.
go build -trimpath -o "$work/server" ./cmd/server

echo "==> request bodies"
gzip -1 -n -c "$body" >"$work/batch.json.gz"
# HashSHA256 covers the uncompressed body, base64 of the raw HMAC
sig=$(openssl dgst -sha256 -hmac "$key" -binary "$body" | base64)
printf '{"id":"HeapAlloc","type":"gauge"}' >"$work/value.json"

echo "==> start server on $addr, pprof on $pprof_addr"
# The user's environment must not change the scenario: clear every server
# variable, then set what the scenario needs.
env -u ADDRESS -u STORE_INTERVAL -u FILE_STORAGE_PATH -u RESTORE -u DATABASE_DSN \
	-u KEY -u AUDIT_FILE -u AUDIT_URL -u PPROF_ADDRESS -u LOG_LEVEL \
	ADDRESS="$addr" PPROF_ADDRESS="$pprof_addr" KEY="$key" \
	STORE_INTERVAL=300 RESTORE=false FILE_STORAGE_PATH="$work/metrics.json" \
	AUDIT_FILE="$work/audit.log" LOG_LEVEL=INFO \
	"$work/server" >"$work/server.log" 2>&1 &
server_pid=$!

up=
for _ in $(seq 50); do
	if curl -sf -o /dev/null "http://$pprof_addr/debug/pprof/" && curl -sf -o /dev/null "http://$addr/"; then
		up=1
		break
	fi
	kill -0 "$server_pid" 2>/dev/null || break
	sleep 0.1
done
[ -n "$up" ] || fail "server did not start"

post_updates() { # n c out
	ab -q -k -n "$1" -c "$2" -p "$work/batch.json.gz" -T application/json \
		-H 'Content-Encoding: gzip' -H 'Accept-Encoding: gzip' -H "HashSHA256: $sig" \
		"http://$addr/updates/" >"$3" 2>&1
}

# check_ab out: every request answered 2xx, no connection or receive errors.
# ab also counts as failed a response whose length differs from the first
# one ("Length"); GET / shows PollCount, which every POST /updates/ raises,
# so the page, and even more the size of its gzip body, changes from response
# to response. That is not an error.
check_ab() {
	grep -q '^Complete requests:' "$1" || fail "no ab result in $1"
	if ! grep -Eq '^Failed requests: +0$' "$1"; then
		grep -Eq '\(Connect: 0, Receive: 0, Length: [0-9]+, Exceptions: 0\)' "$1" ||
			fail "failed requests in $1"
	fi
	! grep -q '^Non-2xx responses' "$1" || fail "non-2xx responses in $1"
}

echo "==> warm-up: $warmup_n x POST /updates/"
post_updates "$warmup_n" "$updates_c" "$work/ab_warmup.txt" || fail "ab warm-up failed"
check_ab "$work/ab_warmup.txt"

echo "==> load: $updates_n x POST /updates/ (c=$updates_c), $reads_n x GET / and POST /value/ (c=$reads_c)"
ab -q -k -n "$reads_n" -c "$reads_c" -H 'Accept-Encoding: gzip' \
	"http://$addr/" >"$work/ab_list.txt" 2>&1 &
list_pid=$!
ab -q -k -n "$reads_n" -c "$reads_c" -p "$work/value.json" -T application/json \
	"http://$addr/value/" >"$work/ab_value.txt" 2>&1 &
value_pid=$!
post_updates "$updates_n" "$updates_c" "$work/ab_updates.txt" || fail "ab POST /updates/ failed"
wait "$list_pid" || fail "ab GET / failed"
wait "$value_pid" || fail "ab POST /value/ failed"
for f in ab_updates ab_list ab_value; do
	check_ab "$work/$f.txt"
done

echo "==> heap profile -> $profile"
# gc=1 runs a GC first, so inuse_* shows what is really retained;
# the alloc_* counters are cumulative and do not depend on it
curl -sf -o "$profile" "http://$pprof_addr/debug/pprof/heap?gc=1" || fail "could not fetch the heap profile"

{
	echo "# profile-load.sh $name: $(date -u +%Y-%m-%dT%H:%M:%SZ), $(go version)"
	for f in ab_updates ab_list ab_value; do
		echo
		echo "## $f"
		# the "(Connect: ..., Length: ...)" line explains a non-zero Failed requests
		grep -E '^(Document Path|Concurrency Level|Complete requests|Failed requests| +\(Connect|Non-2xx|Requests per second|Time per request|Transfer rate)' "$work/$f.txt"
		sed -n '/^Percentage of the requests/,$p' "$work/$f.txt"
	done
} >"$summary"

echo "==> stop server"
kill -TERM "$server_pid"
code=0
wait "$server_pid" || code=$?
server_pid=
[ "$code" -eq 0 ] || fail "server exited with code $code"

grep -h -E '^(Requests per second|Failed requests)' "$work/ab_updates.txt"
echo "==> done: $profile, $summary"
rm -rf "$work"
