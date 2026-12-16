# LiveBoard

**Live:** https://liveboard-8hyn.onrender.com/ — free Render plan sleeps after ~15 min idle,
so the first load can take ~30s.

Realtime crypto dashboard: a **Go relay** owns the exchange connections, and **React + Vite**
only ever talks to the relay.

```
┌────────────┐   WS (1 conn)   ┌──────────────────┐   WS /ws    ┌────────────┐
│  Exchange  │ ──────────────> │   Go relay       │ ──────────> │  Browser   │
│  (spot)    │  ticker/kline   │  • parse         │  8 Hz batch │  React     │
└────────────┘  orderbook      │  • coalesce      │  snapshot   │  Vite      │
                trades         │  • fan-out       │             └────────────┘
                               │  • refcount sub  │
                               └──────────────────┘
```

The frontend **never** calls an exchange directly. Why:

- One upstream connection for N clients (every exchange limits connections per IP).
- Coalescing: hundreds of messages/second upstream become 8 batches/second to clients.
- Switching exchange or data source is a backend-only change; the frontend protocol stays the same.
- No leaked logic, no CORS or browser geolocation issues.

## Running

```bash
make dev        # Go relay :8080 + Vite :5173, real data
make dev-mock   # same, but the backend generates fake data
make build      # web/dist + bin/liveboard
make run        # build then run, serves everything on :8080
make run-mock   # like run but with fake data
```

Open http://localhost:5173 (dev) or http://localhost:8080 (after `make run`).

## Deploy

The repo ships a single-container Dockerfile (Vite build + Go relay) and GitHub Actions
builds a multi-arch image on GHCR. Two free deployment paths:

- **Render** — `render.yaml`, `*.onrender.com` URL, sleeps after ~15 min idle.
- **Oracle Cloud Always Free** — `deploy/oracle/`, runs 24/7, own domain through Caddy.

Details and secrets: [`docs/deploy.md`](docs/deploy.md).

## Data sources

At startup the relay probes sources (`-exchange auto`, the default) and picks the
**first one that is actually usable**, in this order:

| # | Source | Notes |
|---|--------|-------|
| 1 | `binance` | `stream.binance.com` + `data-stream.binance.vision` + `:9443` |
| 2 | `bybit-ge` | Bybit Georgia — full mirror, ~318 USDT spot pairs |
| 3 | `bybit-kz` | Bybit Kazakhstan — ~332 USDT spot pairs |
| 4 | `bybit-nl` | Bybit NL — restricted instance, only 12 USDC pairs |
| 5 | `bybit` | `bybit.com` |

Every candidate must pass **two** gates: the WS opens **and** REST returns a large
enough spot market (has `BTCUSDT` + ≥100 USDT pairs). The second gate filters out
mirrors that "open a port but serve nothing" — e.g. `api.bybit.nl` lists only a few
USDC pairs.

`binance` must additionally pass a **third gate**: a real `klines` request. Binance
blocks datacenter IPs (Render, Cloud Run, VPS) with `418`/`451` — the WS still opens
and `exchangeInfo` still returns 200, so a WS-only probe would pick a dead source.

Select manually:

```bash
./bin/liveboard -exchange bybit-ge   # pick a region
./bin/liveboard -exchange bybit      # alias: first usable Bybit region
./bin/liveboard -exchange binance
./bin/liveboard -mock                # fake data
```

All APIs are public — **no keys required**.

## Architecture

```
cmd/relay/            entrypoint, flags
internal/exchange/    Exchange interface + Reachable() helper to probe a WS
internal/binance/     upstream WS: 1 connection, dynamic SUBSCRIBE/UNSUBSCRIBE,
                      host fallback (443 → binance.vision → 9443), reconnect + backoff
internal/bybit/       Bybit v5: multi-region (ge/kz/nl/com), merges orderbook deltas,
                      polls REST every 2s for the ticker wall (no all-symbol stream)
internal/market/      Store: ticker snapshot + "dirty" set for coalescing
internal/perf/        daily-close crawler: 7d/30d/90d/180d/1y reference prices
                      (one crawl at boot, refreshed when the UTC day rolls over)
internal/hub/         Client, fan-out, refcounted focus (many users on one symbol = 1 sub)
internal/mock/        generates fake data with the same shape
internal/chain/       BTC/ETH block ingestion (esplora + JSON-RPC), rate limited, retries
internal/onchain/     whale feed, per-chain stats, netflow
internal/labels/      exchange wallet labels
internal/reserve/     labelled exchange wallet balances
internal/stablecoin/  USDT/USDC supply on-chain + DefiLlama totals
internal/perp/        funding rate / open interest via Bybit-ge REST
internal/btcmetrics/  long-horizon BTC indicators (Mayer, 200WMA, drawdown, log bands)
internal/vnstock/     VN30 equities + index candles via VNDirect dchart
internal/storage/     SQLite (candles, indicator snapshots)
internal/server/      HTTP API + /ws + source selection + serves web/dist
web/                  Vite + React + lightweight-charts (TradingView)
```

### `/ws` protocol

Client → server:

```json
{ "op": "focus", "symbol": "BTCUSDT", "interval": "1m" }
```

Server → client:

| `t`        | payload |
|------------|---------|
| `snapshot` | every ticker currently known (on connect / reconnect) |
| `tickers`  | **delta**: only changed symbols, max 8 times/second |
| `kline`    | candles for the focused symbol |
| `book`     | 20 bid/ask levels, ~100ms (only clients on that symbol) |
| `trade`    | realtime trades; `id` is a **string** (19-digit ids exceed JS number precision) |
| `status`   | upstream `live` / `down` |

### REST

| endpoint | description |
|---|---|
| `GET /api/health` | upstream status, source name, ticker count, client count |
| `GET /api/klines?symbol=&interval=&limit=` | historical candles, 10s cache |
| `GET /api/tickers` | ticker snapshot |
| `GET /api/performance` | reference daily closes per pair for 7d/30d/90d/180d/1y; the UI computes `last/ref - 1` from the live ticker |
| `GET /api/onchain/health` | health of each on-chain source (when `-onchain` is on) |
| `GET /api/onchain/stats` | BTC/ETH stats: tx/s, volume, gas/z-score |
| `GET /api/onchain/whales?min_usd=&limit=` | latest whales |
| `GET /api/onchain/flow?chain=eth` | 1h netflow by entity + coverage |
| `GET /api/onchain/stablecoins` | USDT/USDC supply: Ethereum on-chain + DefiLlama totals |
| `GET /api/onchain/reserves` | labelled exchange wallet balances (ETH) + 1h/24h delta |
| `GET /api/onchain/perp` | BTC–ETH funding/OI via Bybit-ge |
| `GET /api/onchain/btc-metrics` | long-horizon BTC metrics: Mayer, 200WMA, drawdown, log bands, Accumulation Score |
| `GET /api/onchain/btc-metrics/history?hours=` | BTC indicator series stored in SQLite |

SQLite (`data/liveboard.db`, change with `-db`, empty = disabled) stores 1w/1d candles
and an hourly BTC indicator snapshot; retention drops daily candles older than 5 years.

On-chain WS messages: `chain.stats`, `whale.tx`/`whale.list`, `onchain.health`,
`stable.supply`/`stable.mint`/`stable.list`, `reserve.list`, `perp.list`.

Check the backlog against the real code: `make backlog` (`scripts/check-backlog.mjs`).

## Operational notes

- Binance limits **1024 streams / connection**, **300 connections / 5 min / IP**, and a
  connection lives at most **24h**.
- `!miniTicker@arr` only contains symbols that **changed** → the `Store` merges instead of replacing.
- `@depth20@100ms` is a partial book (a snapshot each time), so no diff-depth syncing is needed.
- Bybit `orderbook.{depth}` sends a snapshot then deltas → the adapter merges into a price map.
- Bybit has no "all tickers" stream → the ticker wall polls REST every 2s (one request returns everything).
- Corporate networks often block `binance.com` / `bybit.com` but allow regional hostnames;
  `auto` finds them. Override with `-ws wss://...,wss://...` / `-rest https://...`.
- Datacenter IPs (Render, Cloud Run, VPS) get `418`/`451` from Binance — the source probe
  catches this, so `auto` falls back to a Bybit region.

## Adding an exchange

Add a package `internal/<exchange>` implementing:

```go
type Exchange interface {
	Name() string
	Start(ctx context.Context, h Handlers)
	Subscribe(sym, iv string)
	Unsubscribe(sym, iv string)
	Klines(ctx context.Context, sym, iv string, limit int) ([]market.Candle, error)
}
```

Register a `candidate` in `internal/server/server.go` (with a WS `probe` and, for
exchanges that have several regional instances, a data `check`). The frontend needs
no changes.

## Roadmap

The plan to expand into **on-chain analytics + whale tracking** (top 5 coins):
see [`docs/onchain-roadmap.md`](docs/onchain-roadmap.md).
