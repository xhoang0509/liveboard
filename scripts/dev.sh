#!/usr/bin/env bash
# Chạy đồng thời Go relay và Vite dev server.
#   ./scripts/dev.sh         -> dữ liệu thật (relay tự dò nguồn dùng được)
#   ./scripts/dev.sh mock    -> dữ liệu giả
set -euo pipefail

mode="${1:-real}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

mkdir -p bin

echo "==> building relay"
go build -o bin/liveboard-dev ./cmd/relay

pids=()
cleanup() {
  for p in "${pids[@]:-}"; do
    kill "$p" 2>/dev/null || true
  done
  wait 2>/dev/null || true
}
trap cleanup EXIT INT TERM

echo "==> relay  http://localhost:8080  (mode=$mode${REPLAY:+, replay=$REPLAY})"
# Không dùng mảng rỗng "${flag[@]}" — bash 3.2 trên macOS coi đó là unbound.
flags="-addr :8080"
if [ "$mode" = "mock" ]; then
  flags="$flags -mock"
fi
if [ "${REPLAY:-}" = "1" ]; then
  flags="$flags -replay"
fi
./bin/liveboard-dev $flags &
pids+=($!)

echo "==> vite   http://localhost:5173"
(cd web && npm run dev) &
pids+=($!)

wait
