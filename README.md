# LiveBoard

Bảng crypto realtime: **Go relay** giữ kết nối tới sàn, **React + Vite** chỉ nói chuyện với relay.

```
┌────────────┐   WS (1 conn)   ┌──────────────────┐   WS /ws    ┌────────────┐
│  Exchange  │ ──────────────> │   Go relay       │ ──────────> │  Browser   │
│  (spot)    │  ticker/kline   │  • parse         │  8 Hz batch │  React     │
└────────────┘  orderbook      │  • coalesce      │  snapshot   │  Vite      │
                trades         │  • fan-out       │             └────────────┘
                               │  • refcount sub  │
                               └──────────────────┘
```

Frontend **không** gọi sàn trực tiếp. Lý do:

- 1 connection upstream cho N client (mỗi sàn đều giới hạn connection / IP).
- Coalescing: vài trăm message/giây ở sàn → 8 batch/giây ra client.
- Đổi sàn / đổi nguồn dữ liệu chỉ sửa backend, frontend giữ nguyên protocol.
- Không lộ logic, không phụ thuộc CORS/geo của browser.

## Chạy

```bash
make dev        # Go relay :8080 + Vite :5173, dữ liệu thật
make dev-mock   # như trên nhưng backend sinh dữ liệu giả
make build      # web/dist + bin/liveboard
make run        # build rồi chạy, serve tất cả ở :8080
make run-mock   # như run nhưng dữ liệu giả
```

Mở http://localhost:5173 (dev) hoặc http://localhost:8080 (sau `make run`).

## Deploy

Repo có sẵn Dockerfile 1 container (Vite build + Go relay) và GitHub Actions build
image đa kiến trúc lên GHCR. Hai đường deploy free:

- **Render** — `render.yaml`, URL `*.onrender.com`, sleep sau ~15' không traffic.
- **Oracle Cloud Always Free** — `deploy/oracle/`, chạy 24/7, domain riêng qua Caddy.

Chi tiết + secrets: [`docs/deploy.md`](docs/deploy.md).


## Nguồn dữ liệu

Relay tự dò nguồn lúc khởi động (`-exchange auto`, mặc định) và chọn nguồn
**đầu tiên thật sự dùng được**, theo thứ tự:

| # | Nguồn | Ghi chú |
|---|-------|---------|
| 1 | `binance` | `stream.binance.com` + `data-stream.binance.vision` + `:9443` |
| 2 | `bybit-ge` | Bybit Georgia — mirror đầy đủ, ~318 cặp USDT spot |
| 3 | `bybit-kz` | Bybit Kazakhstan — ~332 cặp USDT spot |
| 4 | `bybit-nl` | Bybit NL — instance hạn chế, chỉ 12 cặp USDC |
| 5 | `bybit` | `bybit.com` |

Mỗi candidate phải qua **hai** cửa: WS mở được **và** REST trả về thị trường
spot đủ lớn (có `BTCUSDT` + ≥100 cặp USDT). Cửa thứ hai để loại các mirror
"mở cổng nhưng rỗng dữ liệu" — ví dụ `api.bybit.nl` chỉ niêm yết vài cặp USDC.

Riêng `binance` còn phải qua **cửa thứ ba**: một request `klines` thật. Binance
chặn IP datacenter (Render, Cloud Run, VPS) bằng `418`/`451` — WS vẫn mở được và
`exchangeInfo` vẫn 200, nên chỉ probe WS sẽ chọn nhầm nguồn chết.

Chọn tay:

```bash
./bin/liveboard -exchange bybit-ge   # chỉ định region
./bin/liveboard -exchange bybit      # alias: region Bybit đầu tiên dùng được
./bin/liveboard -exchange binance
./bin/liveboard -mock                # dữ liệu giả
```

Toàn bộ API công khai, **không cần key**.

## Kiến trúc

```
cmd/relay/            entrypoint, flags
internal/exchange/    interface Exchange + helper Reachable() để probe WS
internal/binance/     upstream WS: 1 connection, dynamic SUBSCRIBE/UNSUBSCRIBE,
                      fallback host (443 → binance.vision → 9443), reconnect + backoff
internal/bybit/       Bybit v5: multi-region (ge/kz/nl/com), merge orderbook delta,
                      poll REST 2s cho ticker wall (Bybit không có stream all-symbol)
internal/market/      Store: snapshot ticker + tập "dirty" để coalescing
internal/hub/         Client, fan-out, refcount focus (nhiều user cùng symbol = 1 sub)
internal/mock/        sinh dữ liệu giả cùng shape
internal/server/      HTTP API + /ws + chọn nguồn + serve web/dist
web/                  Vite + React + lightweight-charts (TradingView)
```

### Protocol `/ws`

Client → server:

```json
{ "op": "focus", "symbol": "BTCUSDT", "interval": "1m" }
```

Server → client:

| `t`        | nội dung |
|------------|----------|
| `snapshot` | toàn bộ ticker hiện có (lúc mới connect / reconnect) |
| `tickers`  | **delta**: chỉ symbol thay đổi, tối đa 8 lần/giây |
| `kline`    | nến của symbol đang focus |
| `book`     | 20 level bid/ask, ~100ms (chỉ client cùng symbol) |
| `trade`    | trade realtime, `id` là **string** (id 19 chữ số vượt độ chính xác của JS number) |
| `status`   | `live` / `down` của upstream |

### REST

| endpoint | mô tả |
|---|---|
| `GET /api/health` | status upstream, tên nguồn, số ticker, số client |
| `GET /api/klines?symbol=&interval=&limit=` | nến lịch sử, cache 10s |
| `GET /api/tickers` | snapshot ticker |
| `GET /api/onchain/health` | trạng thái từng nguồn on-chain (khi bật `-onchain`) |
| `GET /api/onchain/stats` | stats BTC/ETH: tx/s, volume, gas/z-score |
| `GET /api/onchain/whales?min_usd=&limit=` | whale gần nhất |
| `GET /api/onchain/flow?chain=eth` | netflow 1h theo entity + coverage |
| `GET /api/onchain/stablecoins` | cung USDT/USDC: on-chain Ethereum + tổng DefiLlama |
| `GET /api/onchain/reserves` | số dư ví sàn đã label (ETH) + delta 1h/24h |
| `GET /api/onchain/perp` | funding/OI BTC–ETH qua Bybit-ge |
| `GET /api/onchain/btc-metrics` | metrics dài hạn BTC: Mayer, 200WMA, drawdown, log bands, Accumulation Score |
| `GET /api/onchain/btc-metrics/history?hours=` | chuỗi indicator BTC đã lưu trong SQLite |

SQLite (`data/liveboard.db`, đổi bằng `-db`, rỗng = tắt) lưu nến 1w/1d và
snapshot indicator BTC mỗi giờ chạy; retention xoá nến ngày quá 5 năm.

WS on-chain: `chain.stats`, `whale.tx`/`whale.list`, `onchain.health`,
`stable.supply`/`stable.mint`/`stable.list`, `reserve.list`, `perp.list`.

Kiểm tra backlog so với code thật: `make backlog` (`scripts/check-backlog.mjs`).

## Ghi chú vận hành

- Binance giới hạn **1024 stream / connection**, **300 connection / 5 phút / IP**, connection tối đa **24h**.
- `!miniTicker@arr` chỉ chứa symbol **có thay đổi** → `Store` merge, không replace.
- `@depth20@100ms` là partial book (snapshot mỗi lần) nên không cần đồng bộ diff depth.
- Bybit `orderbook.{depth}` gửi snapshot rồi delta → adapter merge trong map giá.
- Bybit không có stream "toàn bộ ticker" → ticker wall poll REST mỗi 2s (1 request trả hết).
- Mạng doanh nghiệp hay chặn `binance.com` / `bybit.com` nhưng cho qua hostname khu vực;
  `auto` sẽ tự tìm. Override: `-ws wss://...,wss://...` / `-rest https://...`.

## Thêm sàn mới

Thêm một package `internal/<exchange>` implement:

```go
type Exchange interface {
	Name() string
	Start(ctx context.Context, h Handlers)
	Subscribe(sym, iv string)
	Unsubscribe(sym, iv string)
	Klines(ctx context.Context, sym, iv string, limit int) ([]market.Candle, error)
}
```

Đăng ký một `candidate` trong `internal/server/server.go` (kèm `probe` WS và `check`
dữ liệu nếu sàn có nhiều instance khu vực). Phía frontend không phải sửa gì.

## Roadmap

Kế hoạch mở rộng sang **on-chain analytics + whale tracking** (top 5 coin):
xem [`docs/onchain-roadmap.md`](docs/onchain-roadmap.md).
