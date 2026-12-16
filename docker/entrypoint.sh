#!/bin/sh
# Cấu hình container qua biến môi trường — dùng chung cho Render và Oracle VM.
#
#   PORT      cổng HTTP/WS (Render tự inject, mặc định 8080)
#   DB_PATH   SQLite; đặt rỗng để tắt hẳn persistence
#   EXCHANGE  auto | binance | bybit | bybit-ge | bybit-kz | bybit-nl
#   ONCHAIN   1/0 bật phân tích on-chain
#   MOCK      1/0 dữ liệu giả (không cần mạng)
#   REPLAY    1/0 phát lại block đã capture
set -eu

# Lưu ý: cờ bool của Go chỉ nhận dạng -x=0 / -x=1 (viết "-x 0" sẽ thành true).
exec /usr/local/bin/liveboard \
  -addr ":${PORT:-8080}" \
  -web /app/web/dist \
  -db "${DB_PATH-/app/data/liveboard.db}" \
  -exchange "${EXCHANGE:-auto}" \
  -onchain="${ONCHAIN:-1}" \
  -mock="${MOCK:-0}" \
  -replay="${REPLAY:-0}"
