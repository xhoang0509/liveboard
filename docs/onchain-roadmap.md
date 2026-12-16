# On-chain & Whale Analytics — Roadmap + Backlog

Status: **draft for review**. Date: 2026-12-14.
Context: expanding LiveBoard (Go relay + React) from "prices & order books" to "on-chain
money flow and whale wallets" for the top 5 coins by market cap.

---

## 0. Decisions (changeable, but change them *before* P1)

| # | Topic | Decision | Why |
|---|-------|----------|-----|
| D1 | Top 5 | **BTC, ETH, USDT, BNB, SOL** (+ XRP in P3) | true market-cap order; USDT tracks mint/burn rather than "volume" |
| D2 | Alerts | P1–P3 **display on the board only**; alerting moves to P4 | do not build notifications before a trustworthy baseline exists |
| D3 | Whale feed | **realtime per block** (ETH 12s, BTC mempool ~30s) + 60s fallback when the RPC throttles | realtime is the core value; the fallback keeps it alive |
| D4 | Backfill | **yes**, 90 days, but only for aggregate metrics (BTC, stablecoins); ETH/SOL metrics **warm up gradually** | no keyless ETH backfill source exists (see §6) |
| D5 | Whale threshold | absolute floor + `max(floor, p99 24h)` | a fixed floor misses quiet markets and spams during volatility |

---

## 1. Goals / non-goals

**In scope:**
- Answer "is money flowing into or out of exchanges" per hour, for 5 chains.
- Realtime whale feed: large transactions, with labels (Binance hot wallet, ETF custody…) when known.
- Anomaly detection via z-score against a same-weekday/same-hour baseline, not % change.
- Net stablecoin mint/burn = a measure of "dry powder" before price moves.
- CVD from the existing trade tape → order flow, no extra source needed.

**Out of scope:**
- Never claim "we know whose wallet this is" from heuristics alone → always ship `confidence`.
- No tracking of internal transfers inside a CEX (invisible on-chain).
- Not a Nansen/Arkham replacement: this is a self-hosted board with self-built labels.
- No realtime ETF flows: issuers report T+1.
- No global whale scan on BSC and Solana (too heavy, see §3.4).

---

## 2. Constraints verified from this machine (2026-12-14)

The network sits behind Cloudflare Gateway. **Everything below was actually tested, not assumed.**

| Source | Endpoint | Result | Used for |
|---|---|---|---|
| ETH | `rpc.flashbots.net` | ✅ block 26,626,822 / 294 tx / 885 ETH native | whale scan + **eth_newFilter** |
| ETH (backup) | `eth-mainnet.public.blastapi.io` | ✅ | fallback |
| BSC | `bsc-dataseed.binance.org` | ✅ block 0x84cd2d | label flow |
| BTC | `blockstream.info/api` | ✅ block 980,096 / 5,661 tx | whale scan + tx detail |
| BTC (agg) | `api.blockchain.info/charts` | ✅ 30d tx count has data | backfill |
| BTC (backup) | `api.blockcypher.com/v1/btc/main` | ✅ | fallback / address balance |
| SOL | `api.mainnet-beta.solana.com` | ✅ `getSignaturesForAddress` returns real signatures; `getRecentPrioritizationFees` OK | label flow, fee level |
| XRP | `wss://xrplcluster.com` | ✅ ledger stream opens, ledger 108,977,489 | whale scan |
| XRP (REST) | `api.xrpscan.com/api/v1` | ✅ | label detail |
| Stablecoin | `stablecoins.llama.fi/stablecoin/1` | ✅ 993 daily history rows | supply + backfill |
| TVL/DEX | `api.llama.fi` | ✅ | context |
| Token holders | `api.ethplorer.io` (`freekey`) | ✅ (public key, may die) | optional label |

**Blocked — do not design around:** `etherscan.io`, `coinmetrics` community, `blockchair`,
`blockscout`, `coingecko`, `mempool.space`, `llamarpc`, `ankr`, `publicnode`, `drpc`.

### 2.1 Three findings that drive the architecture

1. **`eth_newFilter` works on flashbots.** → netflow over a known wallet set is **cheap**:
   create a filter on `address[]` and poll `eth_getFilterChanges` every 12s. No block scan needed.
2. **`eth_getBlockReceipts` = 1.5 MB / block, 2,012 logs.** → continuous receipt scanning is
   ~10 GB/day ⇒ **don't do it**. Use it for backfill/sampling only.
3. **DefiLlama has daily supply history, per chain.** → stablecoin backfill is **free**, and
   mint/burn z-scores are meaningful on day one.

---

## 3. Architecture

### 3.1 New packages

```
internal/chain/            interface + 4 adapters
  chain.go                 Block{Chain,Height,TS,Txs[]}, Tx{From,To,Amount,Symbol,Hash}
  evm.go                   ETH(flashbots→blastapi) + BSC(dataseed), shared code
  btc.go                   blockstream esplora (block, mempool/recent, address)
  sol.go                   public RPC, label-based
  xrp.go                   wss xrplcluster, "transactions" stream
internal/labels/           seed JSON + heuristics + resolve(addr) → Label{name,entity,kind,confidence}
internal/analytics/        rolling windows, adjusted volume, netflow, CVD, z-score
internal/store/            in-memory ring buffer (P1) → SQLite (P2), interface preserved
internal/onchain/          service: wiring chain→analytics→hub, health/freshness
```

Reusing existing principles: **1 upstream / N clients**, coalescing on the server, clients only
talk to the relay.

### 3.2 Flow

```
chain adapter ──Block──> analytics ──┬─> metric_minute ──> chain.stats (batch 1s)
                                     ├─> whale_event ────> whale.tx    (event, no coalesce)
                                     └─> flow_hourly ────> flow.hourly (30s)
labels.Resolve() ────────┘
```

### 3.3 Storage

P1: in-memory only (24h ring buffer) — no DB needed to prove the value.
P2: SQLite **pure-Go** (`modernc.org/sqlite`, no CGO) to keep a 90-day baseline + whale history.

```sql
CREATE TABLE metric_minute (chain TEXT, ts INTEGER, name TEXT, value REAL, PRIMARY KEY(chain,ts,name));
CREATE TABLE metric_hourly (chain TEXT, ts INTEGER, name TEXT, value REAL, PRIMARY KEY(chain,ts,name));
CREATE TABLE flow_hourly   (chain TEXT, ts INTEGER, entity TEXT, inflow REAL, outflow REAL, usd REAL,
                            PRIMARY KEY(chain,ts,entity));
CREATE TABLE whale_event   (id TEXT PRIMARY KEY, chain TEXT, ts INTEGER, hash TEXT, symbol TEXT,
                            amount REAL, usd REAL, from_addr TEXT, to_addr TEXT,
                            kind TEXT, confidence REAL);
CREATE TABLE label         (addr TEXT PRIMARY KEY, chain TEXT, name TEXT, entity TEXT, kind TEXT,
                            confidence REAL, source TEXT, updated INTEGER);
```

Retention: `whale_event` 180 days, `metric_hourly` forever, `metric_minute` 14 days.

### 3.4 Scan scope per chain (decided by bandwidth)

| Chain | Whale source | Load | Why |
|---|---|---|---|
| ETH | full block scan + `eth_newFilter` for labels | 250 KB/12s ≈ 1.8 GB/day | cheap enough, 12s blocks |
| BTC | esplora block (10 min) + `mempool/recent` (30s) | ~2 MB/10min | mempool for low latency |
| XRP | WS `transactions` stream | a few hundred KB/4s | every Payment is visible |
| SOL | **label-based only** (`getSignaturesForAddress`) | ~1 req/wallet/30s | global scan needs getBlock ~400ms, too heavy |
| BSC | **label-based only** (`eth_newFilter`) | 1 poll/3s | 3s blocks → global scan 7 GB/day |

> Consequence to state clearly to users: the BSC/SOL whale feed is **incomplete**, it only sees
> labelled wallets. The UI must show a "label-only" badge for these two chains.

---

## 4. Metric definitions (exact, to avoid arguments later)

```text
# BTC adjusted transfer volume — change outputs subtracted
inputs = set(vin[].prevout.addr)
volume = Σ vout.value  where vout.addr ∉ inputs  and  type ≠ op_return

# CVD (from the relay's trade tape, free)
delta = +qty if taker buy (maker=false)  |  −qty if taker sell

# Exchange net flow  (sign: positive = flowing INTO the exchange = bearish)
netInflow_1h(entity) = Σ inflow − Σ outflow

# Net position change of an entity (positive = accumulating)
Δposition_7d = −netInflow_7d

# Robust z-score (MAD, not std — fat-tailed distributions)
med = median(x over the same weekday×hour bucket, 90 days)
mad = median(|x − med|)
z   = (x − med) / max(1.4826·mad, eps)

# Whale threshold
thr = max(floor, p99(amount_usd, 24h))
floor = BTC 100 | ETH 1,000 | BNB 10,000 | SOL 50,000 | XRP 1,000,000
```

**Mandatory UI wording:** "transfer volume with change outputs subtracted" and "excludes internal
CEX transfers". Without it, numbers drift 2–3x versus Glassnode and users lose trust in the board.

---

## 5. Extended protocol (`/ws`)

```jsonc
{ "t":"chain.stats", "data":{ "chain":"eth", "ts":1797230541,
    "txPerSec":24.5, "txCount1h":88200, "activeAddr1h":52000,
    "gasGwei":4.1, "baseFeeGwei":3.4,
    "transferVolUsd1h":412000000, "transferVolUsd24h":9400000000,
    "z": { "vol":2.4, "tx":1.1 }, "baselineBuckets":672 } }

{ "t":"whale.tx", "data":{ "id":"eth:0xabc…", "chain":"eth", "ts":1797230541,
    "hash":"0xabc…", "symbol":"ETH", "amount":3200, "usd":152000000,
    "from":{"addr":"0x28C6…","label":"Binance 14","entity":"binance","confidence":0.95},
    "to":{"addr":"0x9f8B…","label":null,"entity":null,"confidence":0},
    "kind":"exchange_out", "confidence":0.9 } }

{ "t":"flow.hourly", "data":{ "chain":"btc", "hour":1797228000,
    "entity":"binance", "inflow":812, "outflow":1340, "net":-528,
    "usd":-25100000, "coverage":0.87 } }

{ "t":"stable.supply", "data":{ "symbol":"USDT", "chain":"ethereum",
    "supply":142000000000, "change24h":500000000, "change7d":-1200000000,
    "mints":[{"ts":1797230400,"amount":100000000,"hash":"0x…"}] } }
```

`kind`: `transfer` | `exchange_in` | `exchange_out` | `mint` | `burn` | `custody_in`.
`coverage` = share of estimated volume that is labelled — **must be displayed**, so viewers know
whether netflow is "representative" or "nearly complete".

New REST endpoints:

| endpoint | description |
|---|---|
| `GET /api/onchain/health` | freshness per source (seconds), `live/stale/down` |
| `GET /api/onchain/whales?chain=&min_usd=&limit=` | latest whales |
| `GET /api/onchain/metrics?chain=&name=&range=1h\|24h\|7d\|90d` | chart series |
| `GET /api/onchain/flow?chain=&entity=&range=` | netflow series |

---

## 6. Backfill & warm-up (where trust breaks most easily)

| Metric | 90d backfill source | Available |
|---|---|---|
| BTC tx count / volume / mempool | `blockchain.info/charts` | ✅ immediately |
| BTC whale history | esplora reverse scan ~13k blocks | ✅ but ~1h crawl, run in background |
| Stablecoin supply/mint | `stablecoins.llama.fi` | ✅ immediately |
| ETH tx count / gas / active addr | **no keyless source** | ❌ **warm up** |
| ETH netflow | filters only run from creation time | ❌ warm up |
| SOL fee / flow | RPC has no aggregate history | ❌ warm up, ~2 weeks |

**Decision:** ETH/SOL display `baselineBuckets: n/672`. Below 100 buckets there are **no alerts**
(z-scores are meaningless); show absolute numbers plus a "learning baseline (14%)" label.
That is the correct behaviour — do not pretend a baseline exists.

---

## 7. Roadmap

### Implementation status

| Phase | Status | Evidence |
|---|---|---|
| P0 | ✅ done 2026-12-14 | `docs/spike-results.md`; fixtures `internal/chain/testdata/{eth,btc}_block.json` |
| P1 | ✅ done 2026-12-14 | ETH+BTC live, whale feed (label + confidence), 4 REST + 4 WS topics, `-replay`; UI verified with 0 console errors |
| P2 | 🚧 in progress | OC-307/605/604/304/305 done; OC-502 SQLite + metrics series remaining |
| P6 (E10) | 🚧 in progress | BTC accumulation: OC-920 ✅ + SQLite (OC-502 ◐) done; next OC-921 → 924 |
| P7 (E11) | 🚧 in progress | Vietnam equities screen: OC-1001 → 1008 |
| P3–P5 | ⬜ not started | |

Backlog symbols: ✅ done · ◐ partial · (blank) not started.

Total: **~26 person-days** (5–6 weeks part-time).

### P0 — Spikes & fixtures · 2 days
Settle 5 technical questions, capture real fixtures for offline tests.
**Exit:** clear yes/no answers + `testdata/` with one block per chain.

| ID | Spike | Question to answer | Timebox |
|---|---|---|---|
| SP-01 | `eth_getFilterChanges` across blocks | how long does a filter survive before the node drops it? events lost on reconnect? | 3h |
| SP-02 | flashbots rate limit | are 20 req/s throttled? which headers? | 2h |
| SP-03 | XRP `transactions` stream | message size / latency / does it include amounts | 2h |
| SP-04 | Solana RPC quota | real req/s threshold before a 429 | 2h |
| SP-05 | BTC change-output detection | detection rate on a 100-tx sample (manual comparison) | 3h |

### P1 — BTC + ETH whale feed + macro stats · 5 days
- `internal/chain/evm.go`, `btc.go`; `internal/analytics` (rolling window, adjusted volume).
- **On-chain** UI tab: macro strip + whale feed (virtualized, label badge).
- `-replay` mode: replays fixtures at 10x so testing needs no network.

**Exit:** open the board and see tx > 100 BTC / > 1,000 ETH within 20s of going on-chain;
0 console errors; `/api/onchain/health` reports `live` for both chains.

### P2 — Stablecoins + CVD + netflow v1 + SQLite · 5 days
- DefiLlama supply + mint/burn stream; SQLite + retention.
- CVD from the trade tape (frontend + 1 endpoint only, no new source).
- `eth_newFilter` for ~40 labelled exchange wallets ⇒ `flow.hourly` + `coverage`.

**Exit:** 1h netflow for Binance/Coinbase/OKX/Bybit; coverage displayed correctly;
USDT mint/burn matches a manual Etherscan check for 3 consecutive days.

### P3 — SOL + XRP + BSC (label-only) · 5 days
- `sol.go` (signatures polling), `xrp.go` (WS), BSC through `evm.go` + `eth_newFilter`.
- UI: "label-only" badge for chains without a global scan.

**Exit:** 5 chains running for 24h with no goroutine leaks, RAM < 300 MB.

### P4 — Z-score, backfill, in-app alerts · 4 days
- Backfill BTC + stablecoins; `baselineBuckets`; rule engine (§4).
- Alerts shown in the UI (toast + "Signals" panel), no Telegram yet.

**Exit:** 6 rules running on replay data, each with a golden test; no false positives on 7 days
of backfilled BTC data (verified by replaying).

### P5 — Entity clustering + cross-signal · 5 days
- Union-find on "same funder" (1 hop), confidence decay.
- Cross-signal: netflow ↔ price ↔ funding rate ↔ CVD, shown when 2+ signals agree.

**Exit:** ≥ 80% of seed labels resolve to the right name; new clusters are reviewable by hand.

---

## 8. Backlog

Convention: S = 0.5d, M = 1–2d, L = 3–5d. P0 = blocks the phase, P1 = needed for exit criteria,
P2 = nice-to-have within the phase.

### Epic E1 — Chain adapters
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-101 ✅ | `chain.Block/Tx` interface + registry | S | P0 | — |
| OC-102 ✅ | EVM adapter: RPC discovery + fallback (flashbots → blastapi), health rotation | M | P0 | 101 |
| OC-103 ✅ | EVM: full `eth_getBlockByNumber` + native transfer parsing | M | P0 | 102 |
| OC-104 ✅ | BTC adapter: tip block, `/block/:hash/txs`, vin/vout parsing | M | P0 | 101 |
| OC-105 ◐ | BTC: mempool fast-path (`/mempool/recent`) | S | P1 | 104 |
| OC-106 | SOL adapter: label polling + fee level | M | P0 | 101 |
| OC-107 | XRP adapter: WS `transactions`, Payment filter | M | P0 | 101 |
| OC-108 | BSC: reuse the EVM adapter + `eth_newFilter` label set | S | P0 | 102 |
| OC-109 ◐ | Reconnect + backoff + gap detection (never skip a block) | M | P0 | 102,104 |
| OC-110 ✅ | `-replay` mode from fixtures | M | P0 | 101 |

### Epic E2 — Labels
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-201 ✅ | `label.Label{addr,name,entity,kind,confidence,source}` + O(1) resolver | S | P0 | — |
| OC-202 ◐ | Seed JSON: 20 wallets × 4 exchanges (hot/cold) | M | P0 | 201 |
| OC-203 | Seed: ETF custody, foundations, bridges, market makers | M | P1 | 202 |
| OC-204 | Heuristic: same funder → same entity (union-find, 1 hop) | L | P2 | 201 |
| OC-205 | Heuristic: exchange-like (fan-in/fan-out > N) | M | P2 | 204 |
| OC-206 | Hot reload of the label file, no restart | S | P2 | 201 |
| OC-207 | UI review tool: approve new clusters | M | P2 | 204 |

### Epic E3 — Analytics
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-301 ✅ | Rolling window (1m/5m/1h/24h) + percentiles | M | P0 | — |
| OC-302 ✅ | BTC adjusted volume (change subtracted), tested with fixtures | M | P0 | 301, 104 |
| OC-303 ✅ | Robust z-score by weekday×hour bucket | M | P0 | 301 |
| OC-304 ✅ | Netflow per entity + `coverage` | M | P0 | 201, 102 |
| OC-305 ✅ | CVD from the trade tape | S | P1 | — |
| OC-306 ✅ | Dynamic whale threshold (`max(floor,p99)`) | S | P1 | 301 |
| OC-307 ✅ | Stablecoin supply delta (1h/24h/7d) from DefiLlama | M | P0 | — |
| OC-308 | Rule engine: 6 rules, one pure function each | M | P0 | 303 |

### Epic E4 — Transport & protocol
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-401 ✅ | 4 new topics + envelope, 1s coalescing for stats | S | P0 | — |
| OC-402 ✅ | `whale.tx` fan-out (broadcast to all, no symbol filter) | S | P0 | 401 |
| OC-403 ◐ | 4 REST endpoints + 5–10s cache | M | P0 | 401 |
| OC-404 ✅ | `/api/onchain/health`: freshness + per-source status | S | P0 | — |
| OC-405 | Backpressure: slow client → drop old whales, never block | S | P1 | 402 |

### Epic E5 — Storage
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-501 ◐ | `store` interface (in-memory ring buffer) | S | P0 | — |
| OC-502 ◐ | Pure-Go SQLite + migrations + retention (indicators + 1w/1d candles; whale/flow tables later) | M | P1 | 501 |
| OC-503 ◐ | Series queries (BTC metrics history; other chains later) | M | P1 | 502 |
| OC-504 | Backfill BTC metrics from `blockchain.info/charts` | M | P1 | 502 |
| OC-505 | Backfill stablecoins from DefiLlama | S | P1 | 502 |
| OC-506 | Backfill BTC whales (reverse scan, background with progress) | L | P2 | 502 |

### Epic E6 — UI
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-601 ✅ | "On-chain" tab + lightweight router | S | P0 | — |
| OC-602 ✅ | Macro strip: tx/s, gas, 1h/24h volume, z badge | M | P0 | 401 |
| OC-603 ✅ | Virtualized whale feed: size, direction, label + confidence | M | P0 | 402 |
| OC-604 ✅ | Netflow diverging bar chart (5 entities) | M | P1 | 304 |
| OC-605 ✅ | Stablecoin mint/burn stream + supply line | M | P1 | 307 |
| OC-606 ✅ | Badges: "label-only" / "stale" / "learning baseline n%" | S | P0 | 404 |
| OC-607 ✅ | Click a whale row → focus the symbol on the chart | S | P1 | 603 |
| OC-608 | "Signals" panel for P4 alerts | M | P2 | 308 |
| OC-609 ✅ | Chart indicators: MA20/50/200, EMA20, Bollinger, VWAP, RSI+MACD (separate pane, toggles) | M | P1 | — |

### Epic E7 — Quality
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-701 ✅ | Real fixtures: 1 block / chain in `testdata/` | S | P0 | — |
| OC-702 ✅ | Golden parse test per adapter | M | P0 | 701 |
| OC-703 ✅ | Unit tests for metric math (adjusted vol, z-score, netflow) | M | P0 | 301 |
| OC-704 | Regression test: replaying 24h of fixtures must produce identical output | M | P1 | 702 |
| OC-705 | Load test: 50 clients subscribed to the whale feed | S | P2 | 402 |

### Epic E8 — Ops / docs
| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-801 ✅ | `make dev-chain` (relay + vite, on-chain enabled) | S | P0 | — |
| OC-802 ✅ | Makefile: `dev-chain-replay` (no network needed) | S | P1 | 110 |
| OC-803 ◐ | README: source table + rate limits + methodology | M | P0 | — |
| OC-804 | "Methodology" page in the UI (metric definitions) | S | P1 | 803 |
| OC-805 | Prometheus-lite dashboard: req/s, 429s, freshness | M | P2 | 404 |
| OC-806 ✅ | Backlog checker script (`scripts/check-backlog.mjs`, `--verify` cross-checks code evidence) | S | P1 | — |
| OC-807 ✅ | Dark/Light/System themes (header button, localStorage, charts follow the theme) | S | P1 | — |

### Epic E9 — Expansion brainstorm (added 2026-12-14)

Source: post-P1 brainstorm. Does not replace P2–P5; older IDs (OC-305/604/605…) still ship in
their own epics. Agreed order for this batch: OC-605 → OC-604 → OC-305 → OC-901 → OC-902 →
OC-903 → OC-904 → OC-905 → OC-907 → OC-906 → remaining tasks in numeric order.

| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-901 ✅ | Market breadth strip: % pairs up/down + 24h median from the ticker snapshot | S | P1 | — |
| OC-902 ✅ | OrderBook: imbalance % (bid/ask notional) + spread + highlight large walls | S | P1 | — |
| OC-903 ✅ | Screener in TickerWall: sort by Volume / Gainers / Losers | S | P1 | — |
| OC-904 ✅ | Deep-link URL: `?symbol=&iv=&view=` two-way sync + copy link | S | P1 | 601 |
| OC-905 ✅ | Whale drawer: from/to details, co-labelled entities, per-chain explorer link | S | P1 | 603 |
| OC-906 ✅ | Exchange reserves: poll labelled ETH wallet balances, 1h/24h delta + endpoint | M | P1 | 202 |
| OC-907 ✅ | Stablecoin depeg badge: warn when the price deviates from $1 by more than 0.1% | S | P1 | 605 |
| OC-908 ✅ | Top-5 comparison strip: 24h price + 1h whales + netflow side by side | S | P2 | 602 |
| OC-909 ✅ | Watchlist pins + custom groups (localStorage) in TickerWall | M | P1 | 903 |
| OC-910 ✅ | Command palette Ctrl+K symbol search + keyboard shortcuts for intervals | M | P1 | 904 |
| OC-911 ✅ | Chart overlay: add a second symbol, normalized % | M | P2 | — |
| OC-912 ✅ | TV mode: fullscreen + auto-rotate top symbols | M | P2 | 904 |
| OC-913 ✅ | PWA manifest + responsive mobile layout for the market grid | M | P2 | — |
| OC-914 ✅ | Frontend user alerts: price/vol/whale/mint, toast + sound + Notification, stored locally | M | P1 | 305 |
| OC-915 | Alert explainability: show the rule + the value that fired | S | P2 | 914, 308 |
| OC-916 | Rule effectiveness: hit rate per rule over stored history | M | P2 | 502, 308 |
| OC-917 ✅ | Perp spike: are BTC–ETH funding/OI reachable from keyless perp sources (report only) | S | P2 | — |
| OC-918 ✅ | "Dormant" flag for BTC whales: inputs asleep > 1 year (whale txs only) | M | P2 | 104 |
| OC-919 ✅ | Perp funding/OI BTC–ETH via Bybit-ge REST (60s poll) + `/api/onchain/perp` + UI | M | P1 | 917 |

### Epic E10 — Long-term BTC accumulation (5 years)

Principle: buy on a fixed schedule, never skip a week; each week's amount scales 0.5×–3× by price
zone (Accumulation Score). No indicator guarantees price — the app must show this disclaimer.

| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-920 ✅ | 5y BTC metrics backend: `W` interval + `/api/onchain/btc-metrics` (Mayer, 200WMA, drawdown from ATH, log bands, score/multiplier) + tests | M | P1 | 104 |
| OC-921 ◐ | "Accumulate" tab (UI removed 2026-12-14 on request; backend metrics + SQLite kept) | M | P1 | 920 |
| OC-922 | Personal DCA ledger (localStorage): buys, average cost, PnL, 5y goal progress | M | P1 | 921 |
| OC-923 | DCA backtest against weekly candle history, compared with fixed buys and all-in | M | P1 | 920 |
| OC-924 | Puell Multiple from `blockchain.info/miners-revenue`, folded into the score | S | P2 | 920 |

### Epic E11 — Vietnam equities screen

| ID | Story | Sz | Pri | Depends on |
|---|---|---|---|---|
| OC-1001 ◐ | VN source spike: VNDirect dchart ✅ OHLCV candles (tickers + VNINDEX + intraday); TCBS ❌ 403 blacklist, vndirect v4 ❌ timeout; realtime depth/foreign flow unconfirmed | M | P0 | — |
| OC-1002 ✅ | `vnstock` backend: poll the VN30 board + index from dchart, REST `/api/vn/board` + `/api/vn/bars`, WS `vn.board` | M | P0 | 1001 |
| OC-1003 ✅ | "VN equities" tab: VN30 table with ceiling/floor/reference colours + session status badge | M | P0 | 1002 |
| OC-1004 ✅ | VN ticker chart (daily/intraday candles) sharing the indicator set with the crypto chart | M | P1 | 1002 |
| OC-1005 | 3-level order book + foreign flow (waiting on the realtime source in OC-1001) | M | P1 | 1001 |
| OC-1006 ✅ | Sector heatmap + top liquidity/put-through | M | P2 | 1002 |
| OC-1007 | Fundamental screener + company profile/events | L | P2 | 1002 |
| OC-1008 | Watchlist + VN alerts (ceiling/floor hit, foreign flow spike) | M | P2 | 1003 |
| OC-1010 ✅ | Company profile + key ratios from Vietstock (P/E, P/B, P/S, EPS, BVPS, dividend, beta, market cap, 52W, foreign room, best bid/ask) + `/api/vn/profile` | M | P1 | 1002 |
| OC-1011 | Quarterly financial statements: reverse-engineer Vietstock's st-api streaming endpoint (probed: the statement page does not render quarterly tables server-side) | M | P2 | 1010 |

---

## 9. Risk register

| ID | Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|---|
| R1 | Public RPCs change policy or block mid-flight | **high** | board dies | fallback list + health rotation (pattern already used for the Binance adapter); `-replay` keeps demos working |
| R2 | `eth_newFilter` gets dropped → events lost, netflow silently wrong | **high** | wrong numbers, invisibly | `coverage` + gap detection; if the gap is > 2 blocks, recreate the filter and re-measure |
| R3 | Wrong label → feed attributes a wallet to "Binance" incorrectly | medium | loss of trust | `confidence`; below 0.8 show `~`; never assert an entity from heuristics alone |
| R4 | Bad BTC change detection → volume off by ±30% | medium | meaningless numbers | manual 100-tx test in SP-05; methodology shown right in the UI |
| R5 | Solana rate limits (429) | high | SOL feed goes silent | cache + 30s poll + label-only (already chosen) |
| R6 | Corporate network tightens further | medium | devs cannot test | fixtures + replay mode are mandatory from P1, not P4 |
| R7 | Users compare with Glassnode and see a gap | **high** | arguments | Methodology page + tooltip next to the number |
| R8 | Scope creep into "copy trading whales" | medium | roadmap slips | explicitly out of scope in §1 |

---

## 10. Request budget (keep it, do not exceed)

| Source | Cadence | Req/day | Note |
|---|---|---|---|
| flashbots `eth_getBlockByNumber` | 1/12s | 7,200 | 20 KB/s, negligible |
| flashbots `eth_getFilterChanges` | 1/12s | 7,200 | cheap, small responses |
| bsc-dataseed | 1/3s | 28,800 | **watch closely**, most likely to be blocked |
| blockstream block | 1/10min | 144 | + `mempool/recent` 1/30s = 2,880 |
| blockchain.info charts | 1/hour | 24 | |
| defillama | 1/10min | 144 | |
| solana RPC | ≤2 req/s sustained | ≤170k | **must cache**, this is the bottleneck |
| xrplcluster WS | 1 conn | — | |
| xrpscan | 1/10s | 8,640 | only for detail |

Rule: every adapter has its own token bucket; on 429 → exponential backoff and lower the rate,
never retry immediately.

---

## 11. Definition of Done (applies to every story)

1. `go vet` + `go build` clean; `gofmt`.
2. Has tests (unit or golden) — never merge logic without tests.
3. `-replay` works for that story (when it touches chain/analytics).
4. No mandatory API keys; if an optional key is used, document "degraded without the key".
5. New endpoints/topics documented in the README + Methodology.
6. Does not increase the request/day budget in §10 without updating that table.

---

## 12. Open questions (answer before P2)

1. Do we need **whale history** beyond 180 days? (affects DB size)
2. Should the label set be **imported by hand from Arkham/Nansen exports**, or built from scratch?
3. Do we want a **Telegram bot** in P4, or in-app only? (if yes: chat id + token, never in the repo)
4. Will this board run **24/7 on a personal machine** or move to a VPS? (drives retention + SQLite vs Postgres)
5. Do we need **multi-user**, or is it one viewer? (multi-user means auth for the on-chain endpoints)
