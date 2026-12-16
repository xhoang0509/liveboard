#!/usr/bin/env bash
# Chạy đồng thời Go relay và Vite dev server.
#   ./scripts/dev.sh         -> dữ liệu thật (relay tự dò nguồn dùng được)
#   ./scripts/dev.sh mock    -> dữ liệu giả
# Backend mặc định chạy qua Air (tự build lại khi đổi code Go); đặt
# NOAIR=1 để quay lại cách build-thủ-công cũ. Frontend luôn dùng Vite HMR.
set -euo pipefail

mode="${1:-real}"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

mkdir -p bin tmp

pids=()
cleanup() {
  for p in "${pids[@]:-}"; do
    kill "$p" 2>/dev/null || true
  done
  wait 2>/dev/null || true
  # Air con (relay) có thể còn sót nếu bị kill đột ngột — dọn cho sạch cổng 8080.
  pkill -f './tmp/liveboard' 2>/dev/null || true
}
trap cleanup EXIT INT TERM

# Không dùng mảng rỗng "${flag[@]}" — bash 3.2 trên macOS coi đó là unbound.
extra=""
if [ "$mode" = "mock" ]; then
  extra="$extra -mock"
fi
if [ "${REPLAY:-}" = "1" ]; then
  extra="$extra -replay"
fi

if [ "${NOAIR:-}" != "1" ] && go tool air -v >/dev/null 2>&1; then
  echo "==> relay  http://localhost:8080  (air hot-reload, mode=$mode${REPLAY:+, replay=$REPLAY})"
  LIVEBOARD_EXTRA_ARGS="$extra" go tool air &
  pids+=($!)
else
  echo "==> building relay (NOAIR)"
  go build -o bin/liveboard-dev ./cmd/relay
  echo "==> relay  http://localhost:8080  (mode=$mode${REPLAY:+, replay=$REPLAY})"
  # shellcheck disable=SC2086
  ./bin/liveboard-dev -addr :8080 $extra &
  pids+=($!)
fi

echo "==> vite   http://localhost:5173"
(cd web && npm run dev) &
pids+=($!)

wait
