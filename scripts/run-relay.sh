#!/usr/bin/env bash
# Air chạy script này thay cho binary: flags phụ (mock/replay) truyền qua
# biến môi trường LIVEBOARD_EXTRA_ARGS do dev.sh xuất. Word-splitting ở
# $LIVEBOARD_EXTRA_ARGS là chủ ý để tách từng flag.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.." || exit 1
# shellcheck disable=SC2086
exec ./tmp/liveboard -addr :8080 ${LIVEBOARD_EXTRA_ARGS:-}
