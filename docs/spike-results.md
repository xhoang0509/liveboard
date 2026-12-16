# Spike results — P0

Ngày 2026-12-14. Môi trường: mạng sau Cloudflare Gateway, không API key.

| ID | Câu hỏi | Kết quả | Ảnh hưởng |
|----|---------|---------|-----------|
| SP-01 | `eth_newFilter` dùng được cho netflow? | ❌ Filter bị evict sau **~30–39s** (`filter not found`), trả 0 log trước đó | **Bỏ** phương án filter. Netflow lấy từ block scan |
| SP-02 | flashbots rate limit? | ✅ 25 req/song song: 25/25 OK, 1.6s, không 429 | An toàn ở 2–5 req/s |
| SP-03 | XRP WS `transactions` đủ dữ liệu? | ✅ 156 tx / 14s, 30 Payment; `Amount` là drops string | Whale XRP phải tính **USD**, không phải số XRP |
| SP-04 | Solana public RPC quota? | ✅ 15 req burst: 15/15 OK, 0.6s | Đủ cho label polling, không cần cache phức tạp |
| SP-05 | BTC change-output detection | ✅ 24 tx mẫu: raw 250.59 BTC → adjusted 11.18 BTC (**22x** thổi) | Bắt buộc trừ change; sai số lớn nếu bỏ qua |
| SP-06 | `eth_getLogs` cho token flow? | ✅ 20 block: 21,076 log không filter; USDT-only 1,576; lọc theo label ~0.7s | Dùng cho ERC20 flow ở P2 (1 req/30s) |
| SP-07 | Chi phí scan 1 block ETH | ✅ 178 tx, 1,013ms, ~250 KB | 1.8 GB/ngày, chấp nhận được |

## Ba thay đổi so với roadmap

1. **Netflow không dùng `eth_newFilter`** (OC-304). Lấy từ block scan đã có — một nguồn dữ liệu
   dùng cho cả whale feed và netflow, ít sai lệch hơn.
2. **Ngưỡng whale tính bằng USD**, không bằng đơn vị coin. Spike SP-03 cho thấy Payment lớn nhất
   trong 14s chỉ 865 XRP — floor 1,000,000 XRP trong roadmap là vô nghĩa.
   `thr = max($1M, p99 24h)`.
3. **BTC `/block/:hash/txs` chỉ trả 25 tx/trang** → phải page. 1 block 2,884 tx ≈ 115 request,
   throttle 200ms ⇒ ~23s/block, vừa với block time 600s.

## Fixture đã capture

`internal/chain/testdata/` — block thật đã trim, dùng cho golden test + `-replay`.

## Bổ sung khi làm P2 (2026-12-14)

| Phát hiện | Chi tiết | Ảnh hưởng |
|---|---|---|
| `eth_call` bị flashbots chặn | `{"code":-32601,"message":"rpc method is not whitelisted"}` | Reader ERC20 dùng list riêng: `blastapi` → `eth-pokt.nodies.app` |
| `eth_call` chạy được ở đâu | `eth-mainnet.public.blastapi.io`, `eth-pokt.nodies.app` (cả 2 trả cùng giá trị) | 2 endpoint đủ failover |
| `totalSupply()` ≠ circulating | USDT trên Ethereum: **80.28 B** (on-chain, khớp ethplorer) vs **64.9 B** (DefiLlama circulating) | UI phải ghi rõ "tổng cung on-chain" vs "lưu hành" — không trộn |
| DefiLlama granularity | `stablecoins.llama.fi` chỉ có theo ngày (`circulatingPrevDay/PrevWeek`) | 1h delta và mint/burn phải đọc `totalSupply()` mỗi 60s |
| Esplora `/mempool/recent` | Chỉ trả **10 tx**, không có địa chỉ | Bỏ khỏi whale feed; mempool chỉ dùng cho thống kê |

## OC-917 — Perp funding/OI spike (2026-12-14)

| Nguồn | Kết quả |
|---|---|
| `api.bybitgeorgia.ge/v5/market/instruments-info?category=linear&symbol=BTCUSDT` | ✅ `LinearPerpetual`, Trading |
| `.../funding/history?category=linear&symbol=BTCUSDT` | ✅ fundingRate thật theo mốc 8h (vd 0.00002026) |
| `.../open-interest?category=linear&symbol=BTCUSDT&intervalTime=1h` | ✅ OI ~72,840 BTC, timestamp theo giờ |
| `fapi.binance.com/fapi/v1/premiumIndex` | ❌ 303 (vẫn bị chặn như spot) |

Kết luận: perp keyless khả thi qua Bybit-ge REST (poll, không cần WS riêng).
Triển khai thành OC-919.

## Sự cố 429 khi ingest BTC (2026-12-14 16:13)

Block 980111 bị Blockstream trả 429 hàng loạt từ trang ~135 khi 4 worker page
song song không giới hạn nhịp; bản cũ log từng trang và vẫn tính block thiếu
trang như block đủ (volume sai). Đã sửa:

- Rate limiter toàn cục ~2 req/s cho mọi request esplora (mempool/tip/page/enrich)
- Retry 6 lần với backoff mũ + jitter, tôn trọng `Retry-After`, cho 429/5xx/lỗi mạng/timeout
- Trang lỗi được đếm và log tổng hợp 1 lần/block; block thiếu trang đánh dấu
  `Incomplete` — vẫn dùng whale lấy được nhưng bỏ qua mẫu volume/txCount
- `tipHash` dùng chung lõi retry với `getJSON`; lỗi chỉ log và thử lại chu kỳ sau, không panic/crash

## OC-1001 — Nguồn chứng khoán VN (2026-12-14)

| Nguồn | Kết quả |
|---|---|
| `dchart-api.vndirect.com.vn/dchart/history` | ✅ OHLCV cho mã + VNINDEX, resolution D và intraday (5m) đều 200 |
| `api.vndirect.com.vn/v4/stock_prices` | ❌ Timeout (000) từ mạng này |
| TCBS Insight | ❌ 403 "IP Addr has been blacklist" |
| FireAnt | Host tới được, endpoint đoán sai (404); cần tìm đúng endpoint/token |
| hose.vn | 302 tới được |

Kết luận: nến + giá đóng cửa/mới nhất lấy được qua dchart. Sổ 3 mức, dư
mua/bán, khối ngoại realtime chưa có nguồn xác nhận — OC-1005 treo vào spike tiếp.
