# On-chain & Whale Analytics — Roadmap + Backlog

Trạng thái: **draft để review**. Ngày: 2026-12-14.
Bối cảnh: mở rộng LiveBoard (Go relay + React) từ "giá & sổ lệnh" sang "dòng tiền on-chain
và ví cá mập" cho top 5 coin theo vốn hoá.

---

## 0. Quyết định chốt (có thể đổi, nhưng cần đổi *trước* P1)

| # | Vấn đề | Chốt | Lý do |
|---|--------|------|-------|
| D1 | Top 5 | **BTC, ETH, USDT, BNB, SOL** (+ XRP ở P3) | đúng nghĩa vốn hoá; USDT theo dõi mint/burn chứ không phải "volume" |
| D2 | Alert | P1–P3 **chỉ hiển thị trên board**; alert đẩy sang P4 | tránh xây notification trước khi có baseline tin cậy |
| D3 | Whale feed | **realtime theo block** (ETH 12s, BTC mempool ~30s) + fallback 60s khi RPC throttle | realtime là giá trị cốt lõi; fallback để không chết |
| D4 | Backfill | **có**, 90 ngày, nhưng chỉ cho metric tổng hợp (BTC, stablecoin); metric ETH/SOL **warm-up dần** | nguồn backfill ETH keyless không tồn tại (xem §6) |
| D5 | Ngưỡng whale | floor tuyệt đối + `max(floor, p99 24h)` | floor cố định sẽ bỏ sót khi thị trường yên và spam khi biến động |

---

## 1. Mục tiêu / không mục tiêu

**Làm được:**
- Trả lời "tiền đang chảy vào hay ra khỏi sàn" theo giờ, cho 5 chain.
- Feed cá mập realtime: tx lớn, kèm nhãn (Binance hot wallet, ETF custody…) nếu biết.
- Phát hiện bất thường bằng z-score so với baseline cùng thứ/giờ, không dùng % change.
- Stablecoin mint/burn ròng = đo "dry powder" trước khi giá chạy.
- CVD từ trade tape sẵn có → order-flow, không cần thêm nguồn.

**Không làm:**
- Không hứa "biết ví của ai" khi chỉ có heuristic → luôn kèm `confidence`.
- Không theo dõi chuyển nội bộ trong CEX (vô hình on-chain).
- Không thay thế Nansen/Arkham: đây là board tự host, label do mình tự xây.
- Không làm ETF flow realtime: issuer công bố T+1.
- Không chạy global whale scan trên BSC và Solana (quá nặng, xem §3.4).

---

## 2. Ràng buộc đã kiểm chứng từ máy này (2026-12-14)

Mạng đang ở sau Cloudflare Gateway. **Mọi thứ dưới đây đã test thật, không phải giả định.**

| Nguồn | Endpoint | Kết quả | Dùng cho |
|---|---|---|---|
| ETH | `rpc.flashbots.net` | ✅ block 26,626,822 / 294 tx / 885 ETH native | whale scan + **eth_newFilter** |
| ETH (backup) | `eth-mainnet.public.blastapi.io` | ✅ | fallback |
| BSC | `bsc-dataseed.binance.org` | ✅ block 0x84cd2d | label flow |
| BTC | `blockstream.info/api` | ✅ block 980,096 / 5,661 tx | whale scan + tx detail |
| BTC (agg) | `api.blockchain.info/charts` | ✅ 30d tx count có data | backfill |
| BTC (backup) | `api.blockcypher.com/v1/btc/main` | ✅ | fallback / address balance |
| SOL | `api.mainnet-beta.solana.com` | ✅ `getSignaturesForAddress` trả signature thật; `getRecentPrioritizationFees` OK | label flow, fee level |
| XRP | `wss://xrplcluster.com` | ✅ ledger stream mở, ledger 108,977,489 | whale scan |
| XRP (REST) | `api.xrpscan.com/api/v1` | ✅ | label detail |
| Stablecoin | `stablecoins.llama.fi/stablecoin/1` | ✅ 993 dòng lịch sử ngày | supply + backfill |
| TVL/DEX | `api.llama.fi` | ✅ | context |
| Token holders | `api.ethplorer.io` (`freekey`) | ✅ (key công khai, có thể chết) | optional label |

**Bị chặn — đừng thiết kế dựa vào:** `etherscan.io`, `coinmetrics` community, `blockchair`,
`blockscout`, `coingecko`, `mempool.space`, `llamarpc`, `ankr`, `publicnode`, `drpc`.

### 2.1 Ba phát hiện quyết định kiến trúc

1. **`eth_newFilter` chạy được trên flashbots.** → netflow theo tập ví đã biết là **rẻ**:
   tạo filter theo `address[]`, poll `eth_getFilterChanges` mỗi 12s. Không cần scan block.
2. **`eth_getBlockReceipts` = 1.5 MB / block, 2,012 logs.** → scan receipt liên tục là
   ~10 GB/ngày ⇒ **không làm**. Chỉ dùng cho backfill/sampling.
3. **DefiLlama có lịch sử supply theo ngày, từng chain.** → backfill stablecoin **miễn phí**,
   z-score cho mint/burn có ý nghĩa ngay ngày đầu.

---

## 3. Kiến trúc

### 3.1 Package mới

```
internal/chain/            interface + 4 adapter
  chain.go                 Block{Chain,Height,TS,Txs[]}, Tx{From,To,Amount,Symbol,Hash}
  evm.go                   ETH(flashbots→blastapi) + BSC(dataseed), chung code
  btc.go                   blockstream esplora (block, mempool/recent, address)
  sol.go                   public RPC, label-based
  xrp.go                   wss xrplcluster, stream "transactions"
internal/labels/           seed JSON + heuristics + resolve(addr) → Label{name,entity,kind,confidence}
internal/analytics/        rolling windows, adjusted volume, netflow, CVD, z-score
internal/store/            ring buffer in-memory (P1) → SQLite (P2), giữ interface
internal/onchain/          service: wiring chain→analytics→hub, health/freshness
```

Tái dùng nguyên tắc đang có: **1 upstream / N client**, coalescing ở server, client chỉ nói
chuyện với relay.

### 3.2 Luồng

```
chain adapter ──Block──> analytics ──┬─> metric_minute ──> chain.stats (batch 1s)
                                     ├─> whale_event ────> whale.tx    (event, no coalesce)
                                     └─> flow_hourly ────> flow.hourly (30s)
labels.Resolve() ────────┘
```

### 3.3 Storage

P1: chỉ in-memory (ring buffer 24h) — không cần DB để chứng minh giá trị.
P2: SQLite **pure-Go** (`modernc.org/sqlite`, không CGO) để giữ 90 ngày baseline + whale history.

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

Retention: `whale_event` 180 ngày, `metric_hourly` vĩnh viễn, `metric_minute` 14 ngày.

### 3.4 Phạm vi scan theo chain (quyết định vì băng thông)

| Chain | Cách lấy whale | Tải | Vì sao |
|---|---|---|---|
| ETH | scan full block + `eth_newFilter` cho label | 250 KB/12s ≈ 1.8 GB/ngày | đủ rẻ, block 12s |
| BTC | esplora block (10 phút) + `mempool/recent` (30s) | ~2 MB/10min | mempool cho độ trễ thấp |
| XRP | WS stream `transactions` | vài trăm KB/4s | mọi Payment đều thấy |
| SOL | **chỉ label-based** (`getSignaturesForAddress`) | ~1 req/ví/30s | global scan cần getBlock ~400ms, quá nặng |
| BSC | **chỉ label-based** (`eth_newFilter`) | 1 poll/3s | block 3s → global scan 7 GB/ngày |

> Hệ quả cần nói rõ với người dùng: whale feed BSC/SOL **không đầy đủ**, chỉ thấy ví đã label.
> UI phải hiện badge "label-only" cho 2 chain này.

---

## 4. Định nghĩa metric (chính xác, để không cãi nhau sau này)

```text
# BTC adjusted transfer volume — trừ change output
inputs = set(vin[].prevout.addr)
volume = Σ vout.value  với vout.addr ∉ inputs  và  type ≠ op_return

# CVD (từ trade tape của relay, miễn phí)
delta = +qty nếu taker mua (maker=false)  |  −qty nếu taker bán

# Exchange net flow  (dấu: dương = chảy VÀO sàn = bearish)
netInflow_1h(entity) = Σ inflow − Σ outflow

# Net position change của entity (dương = gom thêm)
Δposition_7d = −netInflow_7d

# Z-score robust (dùng MAD, không dùng std — phân phối đuôi dày)
med = median(x cùng bucket weekday×hour, 90 ngày)
mad = median(|x − med|)
z   = (x − med) / max(1.4826·mad, eps)

# Ngưỡng whale
thr = max(floor, p99(amount_usd, 24h))
floor = BTC 100 | ETH 1,000 | BNB 10,000 | SOL 50,000 | XRP 1,000,000
```

**Quy ước bắt buộc hiển thị trong UI:** "transfer volume đã trừ change output" và "không gồm
chuyển nội bộ CEX". Nếu không ghi, con số sẽ lệch 2–3x so với Glassnode và người dùng sẽ
mất niềm tin vào board.

---

## 5. Protocol mở rộng (`/ws`)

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
`coverage` = phần trăm volume ước tính đã label được — **phải hiện**, để người xem biết
netflow là "đại diện" hay "gần đầy đủ".

REST mới:

| endpoint | mô tả |
|---|---|
| `GET /api/onchain/health` | độ tươi từng nguồn (giây), trạng thái `live/stale/down` |
| `GET /api/onchain/whales?chain=&min_usd=&limit=` | whale gần nhất |
| `GET /api/onchain/metrics?chain=&name=&range=1h\|24h\|7d\|90d` | series cho chart |
| `GET /api/onchain/flow?chain=&entity=&range=` | netflow series |

---

## 6. Backfill & warm-up (điểm dễ vỡ niềm tin nhất)

| Metric | Nguồn backfill 90d | Có không |
|---|---|---|
| BTC tx count / volume / mempool | `blockchain.info/charts` | ✅ có ngay |
| BTC whale history | esplora scan ngược ~13k block | ✅ nhưng tốn ~1h crawl, chạy nền |
| Stablecoin supply/mint | `stablecoins.llama.fi` | ✅ có ngay |
| ETH tx count / gas / active addr | **không có nguồn keyless** | ❌ **warm-up dần** |
| ETH netflow | filter chỉ chạy từ lúc tạo | ❌ warm-up |
| SOL fee / flow | RPC không có history aggregate | ❌ warm-up, ~2 tuần |

**Quyết định:** ETH/SOL hiển thị `baselineBuckets: n/672`. Dưới 100 bucket thì **không alert**
(z-score vô nghĩa), chỉ hiện số tuyệt đối + nhãn "đang học baseline (14%)".
Đây là hành vi đúng, đừng giả vờ có baseline.

---

## 7. Roadmap

### Trạng thái triển khai

| Phase | Trạng thái | Bằng chứng |
|---|---|---|
| P0 | ✅ xong 2026-12-14 | `docs/spike-results.md`; fixture `internal/chain/testdata/{eth,btc}_block.json` |
| P1 | ✅ xong 2026-12-14 | ETH+BTC live, whale feed (label + confidence), 4 REST + 4 WS topic, `-replay`; UI verify 0 console error |
| P2 | 🚧 đang làm | OC-307/605/604/304/305 xong; còn OC-502 SQLite + metrics series |
| P6 (E10) | 🚧 đang làm | Tích sản BTC: OC-920 ✅ + SQLite (OC-502 ◐) xong; tiếp OC-921 → 924 |
| P7 (E11) | 🚧 đang làm | Màn Chứng khoán VN: OC-1001 → 1008 |
| P3–P5 | ⬜ chưa | |

Ký hiệu trong backlog: ✅ xong · ◐ một phần · (trống) chưa làm.

Tổng: **~26 ngày công** (5–6 tuần nếu làm part-time).

### P0 — Spike & fixtures · 2 ngày
Chốt 5 câu hỏi kỹ thuật, capture fixture thật để test offline.
**Exit:** 5 câu trả lời có/không rõ ràng + `testdata/` có 1 block mỗi chain.

| ID | Spike | Câu hỏi cần trả lời | Timebox |
|---|---|---|---|
| SP-01 | `eth_getFilterChanges` qua nhiều block | filter sống bao lâu trước khi node drop? mất event khi reconnect? | 3h |
| SP-02 | flashbots rate limit | 20 req/s có bị chặn không? header gì? | 2h |
| SP-03 | XRP `transactions` stream | message size / độ trễ / có kèm amount không | 2h |
| SP-04 | Solana RPC quota | ngưỡng thật là bao nhiêu req/s trước khi 429 | 2h |
| SP-05 | BTC change-output detection | tỉ lệ detect đúng trên 100 tx mẫu (so tay) | 3h |

### P1 — BTC + ETH whale feed + macro stats · 5 ngày
- `internal/chain/evm.go`, `btc.go`; `internal/analytics` (rolling window, adjusted volume).
- UI tab **On-chain**: strip macro + whale feed (virtualized, label badge).
- `-replay` mode: phát lại fixture ở 10x để test không cần mạng.

**Exit:** mở board, thấy tx > 100 BTC / > 1,000 ETH trong < 20s kể từ lúc on-chain; console 0 error;
`/api/onchain/health` báo `live` cho cả 2 chain.

### P2 — Stablecoin + CVD + netflow v1 + SQLite · 5 ngày
- DefiLlama supply + mint/burn stream; SQLite + retention.
- CVD từ trade tape (chỉ sửa frontend + 1 endpoint, không cần nguồn mới).
- `eth_newFilter` cho ~40 ví sàn đã label ⇒ `flow.hourly` + `coverage`.

**Exit:** netflow 1h cho Binance/Coinbase/OKX/Bybit; coverage hiển thị đúng;
USDT mint/burn khớp thủ công với Etherscan 3 ngày liên tiếp.

### P3 — SOL + XRP + BSC (label-only) · 5 ngày
- `sol.go` (signatures polling), `xrp.go` (WS), BSC qua `evm.go` + `eth_newFilter`.
- UI: badge "label-only" cho chain không có global scan.

**Exit:** 5 chain cùng chạy 24h không rò rỉ goroutine, RAM < 300 MB.

### P4 — Z-score, backfill, alert in-app · 4 ngày
- Backfill BTC + stablecoin; `baselineBuckets`; rule engine (§4).
- Alert hiện trong UI (toast + panel "Signals"), chưa cần Telegram.

**Exit:** 6 rule chạy trên dữ liệu replay, mỗi rule có test golden; không false positive
trên 7 ngày dữ liệu BTC backfill (kiểm bằng cách replay).

### P5 — Entity clustering + cross-signal · 5 ngày
- Union-find theo "cùng funder" (1 hop), confidence decay.
- Cross-signal: netflow ↔ giá ↔ funding rate ↔ CVD, hiển thị khi 2+ tín hiệu cùng chiều.

**Exit:** ≥ 80% label seed resolve được đúng tên; danh sách cluster mới review tay được.

---

## 8. Backlog

Quy ước: S = 0.5d, M = 1–2d, L = 3–5d. P0 = chặn phase, P1 = cần cho exit criteria,
P2 = nice-to-have trong phase.

### Epic E1 — Chain adapters
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-101 ✅ | `chain.Block/Tx` interface + registry | S | P0 | — |
| OC-102 ✅ | EVM adapter: dò + fallback RPC (flashbots → blastapi), health rotation | M | P0 | 101 |
| OC-103 ✅ | EVM: `eth_getBlockByNumber` full + parse native transfer | M | P0 | 102 |
| OC-104 ✅ | BTC adapter: tip block, `/block/:hash/txs`, parse vin/vout | M | P0 | 101 |
| OC-105 ◐ | BTC: mempool fast-path (`/mempool/recent`) | S | P1 | 104 |
| OC-106 | SOL adapter: label polling + fee level | M | P0 | 101 |
| OC-107 | XRP adapter: WS `transactions`, filter Payment | M | P0 | 101 |
| OC-108 | BSC: dùng lại EVM adapter + `eth_newFilter` label set | S | P0 | 102 |
| OC-109 ◐ | Reconnect + backoff + gap detection (không bỏ block) | M | P0 | 102,104 |
| OC-110 ✅ | `-replay` mode từ fixture | M | P0 | 101 |

### Epic E2 — Labels
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-201 ✅ | `label.Label{addr,name,entity,kind,confidence,source}` + resolver O(1) | S | P0 | — |
| OC-202 ◐ | Seed JSON: 20 ví sàn × 4 sàn (hot/cold) | M | P0 | 201 |
| OC-203 | Seed: ETF custody, foundation, bridge, market maker | M | P1 | 202 |
| OC-204 | Heuristic: cùng funder → cùng entity (union-find, 1 hop) | L | P2 | 201 |
| OC-205 | Heuristic: exchange-like (fan-in/fan-out > N) | M | P2 | 204 |
| OC-206 | Hot reload label file, không restart | S | P2 | 201 |
| OC-207 | UI review tool: duyệt cluster mới | M | P2 | 204 |

### Epic E3 — Analytics
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-301 ✅ | Rolling window (1m/5m/1h/24h) + percentile | M | P0 | — |
| OC-302 ✅ | BTC adjusted volume (trừ change), test với fixture | M | P0 | 301, 104 |
| OC-303 ✅ | Robust z-score theo bucket weekday×hour | M | P0 | 301 |
| OC-304 ✅ | Netflow theo entity + `coverage` | M | P0 | 201, 102 |
| OC-305 ✅ | CVD từ trade tape | S | P1 | — |
| OC-306 ✅ | Whale threshold động (`max(floor,p99)`) | S | P1 | 301 |
| OC-307 ✅ | Stablecoin supply delta (1h/24h/7d) từ DefiLlama | M | P0 | — |
| OC-308 | Rule engine: 6 rule, mỗi rule 1 pure function | M | P0 | 303 |

### Epic E4 — Transport & protocol
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-401 ✅ | 4 topic mới + envelope, coalescing 1s cho stats | S | P0 | — |
| OC-402 ✅ | `whale.tx` fan-out (broadcast all, không filter symbol) | S | P0 | 401 |
| OC-403 ◐ | 4 REST endpoint + cache 5–10s | M | P0 | 401 |
| OC-404 ✅ | `/api/onchain/health`: freshness + trạng thái từng nguồn | S | P0 | — |
| OC-405 | Backpressure: client chậm → drop whale cũ, không block | S | P1 | 402 |

### Epic E5 — Storage
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-501 ◐ | `store` interface (in-memory ring buffer) | S | P0 | — |
| OC-502 ◐ | SQLite pure-Go + migration + retention (indicator + nến 1w/1d; whale/flow tables sau) | M | P1 | 501 |
| OC-503 ◐ | Query series (BTC metrics history; các chain khác sau) | M | P1 | 502 |
| OC-504 | Backfill BTC metrics từ `blockchain.info/charts` | M | P1 | 502 |
| OC-505 | Backfill stablecoin từ DefiLlama | S | P1 | 502 |
| OC-506 | Backfill whale BTC (scan ngược, chạy nền có progress) | L | P2 | 502 |

### Epic E6 — UI
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-601 ✅ | Tab "On-chain" + router nhẹ | S | P0 | — |
| OC-602 ✅ | Macro strip: tx/s, gas, volume 1h/24h, z badge | M | P0 | 401 |
| OC-603 ✅ | Whale feed virtualized: size, hướng, label + confidence | M | P0 | 402 |
| OC-604 ✅ | Netflow diverging bar chart (5 entity) | M | P1 | 304 |
| OC-605 ✅ | Stablecoin mint/burn stream + supply line | M | P1 | 307 |
| OC-606 ✅ | Badge "label-only" / "stale" / "learning baseline n%" | S | P0 | 404 |
| OC-607 ✅ | Click whale row → focus symbol trên chart | S | P1 | 603 |
| OC-608 | Panel "Signals" cho alert P4 | M | P2 | 308 |
| OC-609 ✅ | Chart indicators: MA20/50/200, EMA20, Bollinger, VWAP, RSI+MACD (pane riêng, nút bật/tắt) | M | P1 | — |

### Epic E7 — Quality
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-701 ✅ | Fixture thật: 1 block / chain vào `testdata/` | S | P0 | — |
| OC-702 ✅ | Golden test parse mỗi adapter | M | P0 | 701 |
| OC-703 ✅ | Unit test metric math (adjusted vol, z-score, netflow) | M | P0 | 301 |
| OC-704 | Test chống hồi quy: replay 24h fixture phải ra cùng output | M | P1 | 702 |
| OC-705 | Load test 50 client cùng subscribe whale feed | S | P2 | 402 |

### Epic E8 — Ops / docs
| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-801 ✅ | `make dev-chain` (relay + vite, bật on-chain) | S | P0 | — |
| OC-802 ✅ | Makefile: `dev-chain-replay` (không cần mạng) | S | P1 | 110 |
| OC-803 ◐ | README: bảng nguồn + rate limit + methodology | M | P0 | — |
| OC-804 | Trang "Methodology" trong UI (định nghĩa metric) | S | P1 | 803 |
| OC-805 | Dashboard Prometheus-lite: req/s, 429, freshness | M | P2 | 404 |
| OC-806 ✅ | Script check backlog (`scripts/check-backlog.mjs`, `--verify` đối chiếu bằng chứng code) | S | P1 | — |
| OC-807 ✅ | Theme Dark/Light/System (nút Header, lưu localStorage, chart đổi màu theo theme) | S | P1 | — |

### Epic E9 — Brainstorm mở rộng (thêm 2026-12-14)

Nguồn: brainstorm sau P1. Không thay thế P2–P5; các ID cũ (OC-305/604/605...) vẫn làm ở epic của chúng.
Thứ tự thực hiện đã chốt cho đợt này: OC-605 → OC-604 → OC-305 → OC-901 → OC-902 → OC-903 → OC-904 → OC-905 → OC-907 → OC-906 → các task còn lại theo số thứ tự.

| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-901 ✅ | Market breadth strip: % cặp tăng/giảm + median 24h từ ticker snapshot | S | P1 | — |
| OC-902 ✅ | OrderBook: imbalance % (bid/ask notional) + spread + highlight wall lớn | S | P1 | — |
| OC-903 ✅ | Screener trong TickerWall: sort theo Volume / Gainers / Losers | S | P1 | — |
| OC-904 ✅ | Deep-link URL: `?symbol=&iv=&view=` đồng bộ 2 chiều + copy link | S | P1 | 601 |
| OC-905 ✅ | Whale drawer: chi tiết from/to, entity cùng nhãn, link explorer theo chain | S | P1 | 603 |
| OC-906 ✅ | Exchange reserve: poll số dư ví ETH đã label, delta 1h/24h + endpoint | M | P1 | 202 |
| OC-907 ✅ | Stablecoin depeg badge: cảnh báo khi giá lệch $1 quá 0.1% | S | P1 | 605 |
| OC-908 ✅ | Strip so sánh top-5 coin: giá 24h + whale 1h + netflow cạnh nhau | S | P2 | 602 |
| OC-909 ✅ | Watchlist ghim + nhóm tự đặt (localStorage) ở TickerWall | M | P1 | 903 |
| OC-910 ✅ | Command palette Ctrl+K tìm symbol + phím tắt đổi interval | M | P1 | 904 |
| OC-911 ✅ | Chart overlay: thêm symbol thứ 2, normalize % | M | P2 | — |
| OC-912 ✅ | TV mode: fullscreen + tự xoay vòng top symbol | M | P2 | 904 |
| OC-913 ✅ | PWA manifest + responsive mobile cho grid market | M | P2 | — |
| OC-914 ✅ | Alert người dùng ở frontend: giá/vol/whale/mint, toast + âm thanh + Notification, lưu local | M | P1 | 305 |
| OC-915 | Alert explainability: hiện rule + giá trị lúc kích hoạt | S | P2 | 914, 308 |
| OC-916 | Rule effectiveness: tỉ lệ đúng của từng rule trên lịch sử đã lưu | M | P2 | 502, 308 |
| OC-917 ✅ | Spike perp: funding/OI BTC–ETH từ nguồn perp keyless có tới được không (chỉ báo cáo) | S | P2 | — |
| OC-918 ✅ | Cờ "dormant" cho whale BTC: input đã ngủ > 1 năm (chỉ tính trên tx whale) | M | P2 | 104 |
| OC-919 ✅ | Perp funding/OI BTC–ETH qua Bybit-ge REST (poll 60s) + endpoint `/api/onchain/perp` + UI | M | P1 | 917 |

### Epic E10 — Tích sản BTC dài hạn (5 năm)

Nguyên tắc: mua đều theo lịch, không bỏ tuần nào; số tiền từng tuần điều tiết 0.5×–3× theo vùng giá (Accumulation Score). Không chỉ báo nào đảm bảo giá — app phải ghi disclaimer này.

| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-920 ✅ | Backend BTC metrics 5y: interval `W` + `/api/onchain/btc-metrics` (Mayer, 200WMA, drawdown ATH, log bands, score/multiplier) + test | M | P1 | 104 |
| OC-921 ◐ | Tab "Tích sản" (UI đã gỡ 2026-12-14 theo yêu cầu; backend metrics + SQLite giữ nguyên) | M | P1 | 920 |
| OC-922 | Sổ DCA cá nhân (localStorage): lệnh mua, giá vốn TB, PnL, tiến độ mục tiêu 5y | M | P1 | 921 |
| OC-923 | Backtest DCA theo rule trên lịch sử nến tuần, so với mua đều và all-in | M | P1 | 920 |
| OC-924 | Puell Multiple từ `blockchain.info/miners-revenue` đưa vào score | S | P2 | 920 |

### Epic E11 — Màn Chứng khoán VN

| ID | Story | Sz | Pri | Phụ thuộc |
|---|---|---|---|---|
| OC-1001 ◐ | Spike nguồn VN: VNDirect dchart ✅ nến OHLCV (mã + VNINDEX + intraday); TCBS ❌ 403 blacklist, vndirect v4 ❌ timeout; realtime depth/khối ngoại chưa xác nhận | M | P0 | — |
| OC-1002 ✅ | Backend `vnstock`: poll board VN30 + chỉ số từ dchart, REST `/api/vn/board` + `/api/vn/bars`, WS `vn.board` | M | P0 | 1001 |
| OC-1003 ✅ | Tab "Cổ phiếu VN": bảng VN30 màu trần/sàn/tham chiếu + badge trạng thái phiên | M | P0 | 1002 |
| OC-1004 ✅ | Chart mã VN (nến ngày/intraday) dùng chung bộ indicator với chart crypto | M | P1 | 1002 |
| OC-1005 | Sổ lệnh 3 mức + dòng tiền khối ngoại (chờ nguồn realtime OC-1001) | M | P1 | 1001 |
| OC-1006 ✅ | Heatmap ngành + top thanh khoản/thỏa thuận | M | P2 | 1002 |
| OC-1007 | Fundamental screener + hồ sơ/sự kiện doanh nghiệp | L | P2 | 1002 |
| OC-1008 | Watchlist + alerts VN (chạm trần/sàn, khối ngoại đột biến) | M | P2 | 1003 |
| OC-1010 ✅ | Hồ sơ doanh nghiệp + chỉ số cơ bản từ Vietstock (P/E, P/B, P/S, EPS, BVPS, cổ tức, beta, vốn hoá, 52W, room ngoại, dư mua/bán best) + `/api/vn/profile` | M | P1 | 1002 |
| OC-1011 | BCTC theo quý: reverse-engineer streaming API st-api của Vietstock (đã probe: trang statement không render sẵn bảng quý) | M | P2 | 1010 |

---

## 9. Risk register

| ID | Rủi ro | Xác suất | Tác động | Giảm thiểu |
|---|---|---|---|---|
| R1 | Public RPC đổi policy/chặn giữa đường | **cao** | board chết | danh sách fallback + health rotation (đã có pattern ở adapter Binance); `-replay` để vẫn demo được |
| R2 | `eth_newFilter` bị drop → mất event, netflow sai âm thầm | **cao** | số liệu sai mà không biết | `coverage` + gap detection; nếu gap > 2 block thì tái tạo filter và đo lại |
| R3 | Label sai → feed gán nhầm "Binance" cho ví khác | trung bình | mất niềm tin | `confidence`; dưới 0.8 hiện `~`; không bao giờ khẳng định entity khi chỉ có heuristic |
| R4 | BTC change detection sai → volume lệch ±30% | trung bình | số vô nghĩa | test tay 100 tx ở SP-05; ghi methodology ngay trên UI |
| R5 | Solana rate limit 429 | cao | feed SOL im | cache + poll 30s + chỉ label-based (đã chọn) |
| R6 | Mạng công ty siết thêm | trung bình | dev không test được | fixture + replay mode là bắt buộc từ P1, không phải P4 |
| R7 | Người dùng so sánh với Glassnode thấy lệch | **cao** | tranh cãi | trang Methodology + tooltip ngay cạnh số |
| R8 | Scope creep sang "copy trading theo whale" | trung bình | trễ roadmap | ghi rõ out-of-scope §1 |

---

## 10. Ngân sách request (phải giữ, đừng vượt)

| Nguồn | Nhịp | Req/ngày | Ghi chú |
|---|---|---|---|
| flashbots `eth_getBlockByNumber` | 1/12s | 7,200 | 20 KB/s, không đáng kể |
| flashbots `eth_getFilterChanges` | 1/12s | 7,200 | rẻ, response nhỏ |
| bsc-dataseed | 1/3s | 28,800 | **theo dõi chặt**, đây là chỗ dễ bị chặn nhất |
| blockstream block | 1/10min | 144 | + `mempool/recent` 1/30s = 2,880 |
| blockchain.info charts | 1/giờ | 24 | |
| defillama | 1/10min | 144 | |
| solana RPC | ≤2 req/s sustained | ≤170k | **phải cache**, đây là điểm nghẽn |
| xrplcluster WS | 1 conn | — | |
| xrpscan | 1/10s | 8,640 | chỉ khi cần detail |

Quy tắc: mọi adapter có token-bucket riêng; khi 429 → exponential backoff + giảm nhịp,
không retry ngay.

---

## 11. Definition of Done (áp cho mọi story)

1. `go vet` + `go build` sạch; `gofmt`.
2. Có test (unit hoặc golden) — không merge story logic mà không có test.
3. `-replay` chạy được story đó (nếu thuộc chain/analytics).
4. Không thêm API key bắt buộc; nếu phải dùng key optional thì ghi rõ "degraded khi không có key".
5. Endpoint/topic mới có trong README + Methodology.
6. Không làm tăng request/ngày của §10 mà không cập nhật bảng.

---

## 12. Câu hỏi còn mở (cần trả lời trước P2)

1. Có cần lưu **lịch sử whale** > 180 ngày không? (ảnh hưởng kích thước DB)
2. Label set có cần **nhập từ Arkham/Nansen export tay** không, hay chỉ tự xây?
3. Có muốn **Telegram bot** ở P4, hay chỉ in-app? (nếu có: cần chat id + token, không đưa vào repo)
4. Board này chạy **24/7 trên máy cá nhân** hay sẽ lên VPS? (quyết định retention + SQLite vs Postgres)
5. Có cần **multi-user** không, hay chỉ 1 người xem? (nếu multi-user phải tính auth cho endpoint on-chain)
