# Spike results — P0

Date 2026-12-14. Environment: network behind Cloudflare Gateway, no API keys.

| ID | Question | Result | Impact |
|----|----------|--------|--------|
| SP-01 | Is `eth_newFilter` usable for netflow? | ❌ Filter is evicted after **~30–39s** (`filter not found`) and returned 0 logs before that | **Dropped** the filter approach. Netflow comes from block scans |
| SP-02 | flashbots rate limit? | ✅ 25 concurrent requests: 25/25 OK in 1.6s, no 429 | Safe at 2–5 req/s |
| SP-03 | Does the XRP `transactions` WS stream carry enough data? | ✅ 156 tx / 14s, 30 of them Payments; `Amount` is a drops string | XRP whales must be measured in **USD**, not XRP |
| SP-04 | Solana public RPC quota? | ✅ 15-request burst: 15/15 OK, 0.6s | Enough for label polling, no complex cache needed |
| SP-05 | BTC change-output detection | ✅ 24 sample txs: raw 250.59 BTC → adjusted 11.18 BTC (**22x** inflation) | Change outputs must be subtracted; the error is huge otherwise |
| SP-06 | `eth_getLogs` for token flow? | ✅ 20 blocks: 21,076 unfiltered logs; USDT-only 1,576; label-filtered ~0.7s | Used for ERC20 flow in P2 (1 req/30s) |
| SP-07 | Cost of scanning one ETH block | ✅ 178 tx, 1,013ms, ~250 KB | 1.8 GB/day, acceptable |

## Three changes versus the roadmap

1. **Netflow does not use `eth_newFilter`** (OC-304). It reuses the existing block scan — one data
   source feeding both the whale feed and netflow, with fewer discrepancies.
2. **Whale thresholds are in USD**, not coin units. Spike SP-03 showed the largest Payment in 14s
   was only 865 XRP — the roadmap's 1,000,000 XRP floor is meaningless. `thr = max($1M, p99 24h)`.
3. **BTC `/block/:hash/txs` only returns 25 txs per page** → paging is required. One block of
   2,884 tx ≈ 115 requests; throttled to 200ms ⇒ ~23s/block, which fits the 600s block time.

## Captured fixtures

`internal/chain/testdata/` — real trimmed blocks, used for golden tests + `-replay`.

## Additions while building P2 (2026-12-14)

| Finding | Detail | Impact |
|---|---|---|
| `eth_call` blocked by flashbots | `{"code":-32601,"message":"rpc method is not whitelisted"}` | The ERC20 reader uses its own list: `blastapi` → `eth-pokt.nodies.app` |
| Where `eth_call` works | `eth-mainnet.public.blastapi.io`, `eth-pokt.nodies.app` (both return identical values) | 2 endpoints are enough for failover |
| `totalSupply()` ≠ circulating | USDT on Ethereum: **80.28 B** (on-chain, matches ethplorer) vs **64.9 B** (DefiLlama circulating) | The UI must say "on-chain total supply" vs "circulating" — never mix them |
| DefiLlama granularity | `stablecoins.llama.fi` is daily only (`circulatingPrevDay/PrevWeek`) | 1h deltas and mint/burn must read `totalSupply()` every 60s |
| Esplora `/mempool/recent` | Returns only **10 txs**, with no addresses | Dropped from the whale feed; mempool is used for stats only |

## OC-917 — Perp funding/OI spike (2026-12-14)

| Source | Result |
|---|---|
| `api.bybitgeorgia.ge/v5/market/instruments-info?category=linear&symbol=BTCUSDT` | ✅ `LinearPerpetual`, Trading |
| `.../funding/history?category=linear&symbol=BTCUSDT` | ✅ real fundingRate per 8h mark (e.g. 0.00002026) |
| `.../open-interest?category=linear&symbol=BTCUSDT&intervalTime=1h` | ✅ OI ~72,840 BTC, hourly timestamps |
| `fapi.binance.com/fapi/v1/premiumIndex` | ❌ 303 (still blocked like spot) |

Conclusion: keyless perp data is feasible through Bybit-ge REST (polling, no separate WS).
Shipped as OC-919.

## 429 incident during BTC ingestion (2026-12-14 16:13)

Block 980111 got mass 429s from Blockstream starting around page 135, caused by 4 page workers
running in parallel without pacing; the old code logged every page and still treated a
partially-fetched block as complete (wrong volume). Fixed:

- Global rate limiter ~2 req/s for every esplora request (mempool/tip/page/enrich)
- 6 retries with exponential backoff + jitter, honouring `Retry-After`, for 429/5xx/network errors/timeouts
- Failed pages are counted and logged once per block; a block missing pages is marked
  `Incomplete` — its whales are still used but volume/txCount samples are skipped
- `tipHash` shares the retry core with `getJSON`; errors are only logged and retried next cycle, never panic/crash

## OC-1001 — Vietnam equities data source (2026-12-14)

| Source | Result |
|---|---|
| `dchart-api.vndirect.com.vn/dchart/history` | ✅ OHLCV for tickers + VNINDEX, both daily and intraday (5m) return 200 |
| `api.vndirect.com.vn/v4/stock_prices` | ❌ Timeout (000) from this network |
| TCBS Insight | ❌ 403 "IP Addr has been blacklist" |
| FireAnt | Host reachable, guessed endpoint wrong (404); still need the real endpoint/token |
| hose.vn | 302 reachable |

Conclusion: candles plus last/close prices are available via dchart. The 3-level order book,
bid/ask depth and realtime foreign flow have no confirmed source — OC-1005 waits on another spike.
