import { useMemo, useState } from 'react';
import { useMarket } from '../store';
import { fmtPct, fmtPrice } from '../lib/format';
import type { ChainHealth, ChainStats, Flow, Perp, Reserve, StableMint, StableSupply, Whale } from '../lib/types';

function compact(n: number): string {
  if (!isFinite(n) || n === 0) return '0';
  const abs = Math.abs(n);
  if (abs >= 1e9) return (n / 1e9).toFixed(2) + 'B';
  if (abs >= 1e6) return (n / 1e6).toFixed(2) + 'M';
  if (abs >= 1e3) return (n / 1e3).toFixed(1) + 'K';
  return n.toFixed(0);
}

function usd(n: number): string {
  if (n >= 1e9) return '$' + (n / 1e9).toFixed(2) + 'B';
  if (n >= 1e6) return '$' + (n / 1e6).toFixed(2) + 'M';
  if (n >= 1e3) return '$' + (n / 1e3).toFixed(0) + 'K';
  return '$' + n.toFixed(0);
}

function ago(ts: number): string {
  const s = Math.max(0, (Date.now() - ts) / 1000);
  if (s < 60) return Math.floor(s) + 's';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  return Math.floor(s / 3600) + 'h';
}

const KIND_TEXT: Record<string, string> = {
  exchange_in: 'vào sàn',
  exchange_out: 'ra khỏi sàn',
  defi_in: 'vào DeFi',
  defi_out: 'ra DeFi',
  transfer: 'chuyển',
};

// Nhịp dữ liệu khác nhau giữa các chain: ETH có block 12s, BTC 10 phút (mempool
// chỉ để thống kê). Một ngưỡng chung sẽ báo "cũ" sai với BTC, hoặc bỏ sót lỗi
// thật với ETH.
const FRESH_MS: Record<string, number> = { eth: 60_000, btc: 180_000 };

function freshness(chain: string, ts: number): { status: string; ageMs: number } {
  const age = ts ? Date.now() - ts : Number.MAX_SAFE_INTEGER;
  const fresh = FRESH_MS[chain] ?? 120_000;
  if (age < fresh) return { status: 'live', ageMs: age };
  if (age < fresh * 4) return { status: 'stale', ageMs: age };
  return { status: 'down', ageMs: age };
}

function explorerTxUrl(chain: string, hash: string): string | null {
  if (!hash) return null;
  switch (chain.toLowerCase()) {
    case 'eth':
      return `https://etherscan.io/tx/${hash}`;
    case 'bsc':
      return `https://bscscan.com/tx/${hash}`;
    case 'btc':
      return `https://blockstream.info/tx/${hash}`;
    case 'sol':
      return `https://explorer.solana.com/tx/${hash}`;
    case 'xrp':
      return `https://xrpscan.com/tx/${hash}`;
    default:
      return null;
  }
}

function peerName(p: Whale['from']): string {
  if (!p || !p.addr) return '—';
  if (p.label) return (p.confidence && p.confidence < 0.8 ? '~' : '') + p.label;
  return p.addr.slice(0, 6) + '…' + p.addr.slice(-4);
}

function signedUsd(n: number): string {
  if (n === 0) return '$0';
  return (n > 0 ? '+' : '−') + usd(Math.abs(n));
}

function zBadge(z: number) {
  if (!isFinite(z) || Math.abs(z) < 2) return null;
  const hot = z > 0;
  return (
    <span className={hot ? 'zbadge hot' : 'zbadge cold'} title="z-score so với cùng thứ/giờ, 90 ngày">
      z {z > 0 ? '+' : ''}
      {z.toFixed(1)}
    </span>
  );
}

export function OnchainPanel({
  stats,
  whales,
  health,
  stableCoins,
  mints,
  flows,
  reserves,
  perps,
  onPick,
}: {
  stats: Record<string, ChainStats>;
  whales: Whale[];
  health: Record<string, ChainHealth>;
  stableCoins: StableSupply[];
  mints: StableMint[];
  flows: Flow[];
  reserves: Reserve[];
  perps: Perp[];
  onPick: (symbol: string) => void;
}) {
  const chains = useMemo(() => Object.values(stats).sort((a, b) => a.chain.localeCompare(b.chain)), [stats]);
  const [selected, setSelected] = useState<Whale | null>(null);

  // Top-5 strip: giá từ ticker wall, whale count đếm trong 1h từ feed hiện có.
  const btcT = useMarket((s) => s.tickers.get('BTCUSDT'));
  const ethT = useMarket((s) => s.tickers.get('ETHUSDT'));
  const bnbT = useMarket((s) => s.tickers.get('BNBUSDT'));
  const solT = useMarket((s) => s.tickers.get('SOLUSDT'));
  const whaleCount1h = useMemo(() => {
    const since = Date.now() - 3_600_000;
    const m = new Map<string, number>();
    for (const w of whales) {
      if (w.ts >= since) m.set(w.symbol, (m.get(w.symbol) ?? 0) + 1);
    }
    return m;
  }, [whales]);
  const ethNetUsd = flows.reduce((s, f) => s + f.usd, 0);
  const usdtStable = stableCoins.find((c) => c.symbol === 'USDT');

  return (
    <div className="onchain">
      <section className="oc-compare">
        <div className="oc-feed-head">
          <h3>So sánh nhanh — top 5</h3>
          <span className="muted">BNB/SOL chưa có global scan (P3) nên chỉ có giá; bấm tile để mở chart</span>
        </div>
        <div className="oc-compare-grid">
          {(
            [
              { sym: 'BTC', t: btcT, chain: 'btc', note: stats.btc ? `vol 1h ${usd(stats.btc.volumeUsd1h)}` : 'chưa scan' },
              {
                sym: 'ETH',
                t: ethT,
                chain: 'eth',
                note: `netflow 1h ${signedUsd(ethNetUsd)}`,
              },
              { sym: 'BNB', t: bnbT, chain: null, note: 'label-only (P3)' },
              { sym: 'SOL', t: solT, chain: null, note: 'label-only (P3)' },
            ] as const
          ).map((c) => (
            <button className="oc-tile" key={c.sym} onClick={() => onPick(c.sym)}>
              <span className="oc-tile-sym">{c.sym}</span>
              <span className="oc-tile-price">{c.t ? fmtPrice(c.t.last) : '—'}</span>
              <span className={c.t && c.t.chg >= 0 ? 'up' : 'down'}>{c.t ? fmtPct(c.t.chg) : ''}</span>
              <span className="muted">
                whale 1h: {whaleCount1h.get(c.sym) ?? 0} · {c.note}
              </span>
            </button>
          ))}

          <button className="oc-tile" onClick={() => onPick('USDT')}>
            <span className="oc-tile-sym">USDT</span>
            <span className="oc-tile-price">
              {usdtStable?.price ? `$${usdtStable.price.toFixed(4)}` : '—'}
            </span>
            <span className={(usdtStable?.change24h ?? 0) >= 0 ? 'up' : 'down'}>
              {usdtStable && usdtStable.total
                ? fmtPct((usdtStable.change24h / usdtStable.total) * 100)
                : ''}
            </span>
            <span className="muted">
              Δ cung 24h {usdtStable ? signedUsd(usdtStable.change24h) : '—'}
            </span>
          </button>
        </div>
      </section>

      <div className="oc-cards">
        {chains.length === 0 && (
          <div className="oc-empty">
            Đang chờ block đầu tiên… (BTC cần tải cả block, ~20–30s)
          </div>
        )}
        {chains.map((s) => {
          // Trạng thái suy ra từ chính tuổi của stats: health snapshot chỉ gửi
          // lúc connect nên không dùng làm nguồn freshness được.
          const { status } = freshness(s.chain, s.ts);
          const h = health[s.chain];
          const learning = s.baselineBuckets < 100;
          return (
            <div className="oc-card" key={s.chain}>
              <div className="oc-card-head">
                <span className={`dot ${status === 'live' ? 'live' : status === 'stale' ? 'connecting' : 'down'}`} />
                <span className="oc-sym">{s.symbol}</span>
                <span className="oc-price">{usd(s.priceUsd)}</span>
                <span className="oc-chain">{s.chain}</span>
                {zBadge(s.zVolume)}
              </div>

              <div className="oc-metrics">
                <div>
                  <label title={`cửa sổ ${Math.round((s.txWindowSec || 60) / 60)} phút — theo nhịp block của ${s.symbol}`}>
                    tx/s{s.txWindowSec > 120 ? ` (${Math.round(s.txWindowSec / 60)}m)` : ''}
                  </label>
                  <b>{s.txPerSec.toFixed(1)}</b>
                </div>
                <div>
                  <label>tx 1h</label>
                  <b>{compact(s.txCount1h)}</b>
                </div>
                <div>
                  <label>volume 1h</label>
                  <b>{usd(s.volumeUsd1h)}</b>
                </div>
                <div>
                  <label>volume 24h</label>
                  <b>{usd(s.volumeUsd24h)}</b>
                </div>
                {s.chain === 'eth' && (
                  <div>
                    <label>gas</label>
                    <b>{s.gasGwei.toFixed(3)} gwei</b>
                  </div>
                )}
                {s.chain === 'btc' && (
                  <div>
                    <label>mempool</label>
                    <b>{compact(s.mempoolTx)}</b>
                  </div>
                )}
                <div>
                  <label>whale ≥</label>
                  <b>{usd(s.floorUsd)}</b>
                </div>
              </div>

              <div className="oc-foot">
                <span>{h ? `block ${h.height || '…'}` : 'chưa nối'}</span>
                <span>{s.ts ? `cập nhật ${ago(s.ts)} trước` : 'chưa nhận block đầu (BTC cần tải cả block)'}</span>
                {status === 'stale' && <span className="warn">dữ liệu cũ</span>}
                {status === 'down' && <span className="warn">mất dữ liệu</span>}
                {learning && (
                  <span className="warn" title="Chưa đủ 100 mẫu cùng thứ/giờ để tính z-score">
                    đang học baseline {s.baselineBuckets}/100
                  </span>
                )}
              </div>
            </div>
          );
        })}
      </div>

      {/* Stablecoin: cung Ethereum đọc trực tiếp bằng totalSupply(), tổng toàn
          cầu từ DefiLlama. Hai con số khác nhau là đúng bản chất, không gộp. */}
      <section className="oc-stable">
        <div className="oc-feed-head">
          <h3>Stablecoin</h3>
          <span className="muted">
            Ethereum = totalSupply on-chain · Toàn cầu = circulating DefiLlama (trừ treasury, gồm Tron)
          </span>
        </div>

        {stableCoins.length === 0 && (
          <div className="oc-empty">Đang chờ lần đọc totalSupply đầu tiên…</div>
        )}

        <div className="oc-stable-grid">
          {stableCoins.map((c) => (
            <div className="oc-stable-card" key={c.symbol}>
              <div className="oc-card-head">
                <span className="oc-sym">{c.symbol}</span>
                <span className="oc-price">${c.price ? c.price.toFixed(4) : '—'}</span>
                {c.price > 0 && Math.abs(c.price - 1) >= 0.001 && (
                  <span className="depeg-badge" title="Giá lệch khỏi $1 quá 0.1%">
                    depeg {c.price >= 1 ? '+' : '−'}
                    {Math.abs(c.price - 1) * 100 >= 1
                      ? (Math.abs(c.price - 1) * 100).toFixed(2)
                      : (Math.abs(c.price - 1) * 100).toFixed(2)}
                    %
                  </span>
                )}
                <span className="oc-chain">{c.chain}</span>
                {c.updated ? <span className="oc-updated">llama {ago(c.updated)} trước</span> : null}
              </div>
              <div className="oc-metrics">
                <div>
                  <label title="totalSupply() trên Ethereum">cung ETH</label>
                  <b>{usd(c.supply)}</b>
                </div>
                <div>
                  <label>Δ 1h (ETH)</label>
                  <b className={c.change1h > 0 ? 'up' : c.change1h < 0 ? 'down' : ''}>
                    {c.supply && c.change1h === 0 ? '—' : signedUsd(c.change1h)}
                  </b>
                </div>
                <div>
                  <label title="Circulating mọi chain theo DefiLlama">tổng toàn cầu</label>
                  <b>{c.total ? usd(c.total) : '—'}</b>
                </div>
                <div>
                  <label>Δ 24h</label>
                  <b className={c.change24h > 0 ? 'up' : c.change24h < 0 ? 'down' : ''}>{signedUsd(c.change24h)}</b>
                </div>
                <div>
                  <label>Δ 7d</label>
                  <b className={c.change7d > 0 ? 'up' : c.change7d < 0 ? 'down' : ''}>{signedUsd(c.change7d)}</b>
                </div>
              </div>
            </div>
          ))}
        </div>

        <div className="oc-mints">
          {mints.length === 0 && (
            <span className="muted">Chưa phát hiện mint/burn ≥ $100K trên Ethereum trong phiên này.</span>
          )}
          {mints.slice(0, 6).map((m, i) => (
            <div className="oc-mint" key={`${m.symbol}-${m.ts}-${i}`}>
              <b className={m.amount >= 0 ? 'up' : 'down'}>
                {m.amount >= 0 ? 'MINT' : 'BURN'} {signedUsd(Math.abs(m.usd))} {m.symbol}
              </b>
              <span className="muted">
                {ago(m.ts)} trước · cung ETH sau đó {usd(m.supply)}
              </span>
            </div>
          ))}
        </div>
      </section>

      {/* Netflow theo entity đã label được trên Ethereum. */}
      <section className="oc-netflow">
        <div className="oc-feed-head">
          <h3>Netflow 1h theo sàn (ETH)</h3>
          <span className="muted">dương = chảy vào sàn (bearish) · âm = rút ra · chỉ tính ví đã label</span>
        </div>

        {flows.length === 0 && (
          <div className="oc-empty">
            Chưa có giao dịch qua ví sàn đã label trong giờ này — không phải lỗi, coverage đang thấp.
          </div>
        )}

        {flows.map((f) => {
          const maxAbs = Math.max(1, ...flows.map((x) => Math.abs(x.usd)));
          const half = (Math.abs(f.usd) / maxAbs) * 50;
          const isIn = f.usd >= 0;
          return (
            <div className="oc-flow-row" key={f.entity}>
              <span className="oc-flow-entity">{f.entity}</span>
              <span className="oc-flow-track">
                <i
                  className={isIn ? 'fill in' : 'fill out'}
                  style={{ left: `${isIn ? 50 : 50 - half}%`, width: `${half}%` }}
                />
              </span>
              <span className={`oc-flow-val ${isIn ? 'down' : 'up'}`}>{signedUsd(f.usd)}</span>
              <span className="muted oc-flow-cov" title="Tỉ trọng giao dịch đã label được trong mẫu">
                cov {Math.round((f.coverage || 0) * 100)}%
              </span>
            </div>
          );
        })}
      </section>

      <section className="oc-netflow">
        <div className="oc-feed-head">
          <h3>Reserve ví sàn đã label (ETH)</h3>
          <span className="muted">
            số dư ETH cộng dồn của ví trong seed — sàn còn nắm ERC20/stablecoin và ví chưa label
          </span>
        </div>
        {reserves.length === 0 && (
          <div className="oc-empty">Chưa đọc được số dư ví nào.</div>
        )}
        {reserves.map((r) => (
          <div className="oc-flow-row" key={r.entity}>
            <span className="oc-flow-entity">{r.entity}</span>
            <span className="muted">
              {r.wallets} ví · {compact(r.balanceNative)} ETH
              {stats.eth?.priceUsd ? ` (~${usd(r.balanceNative * stats.eth.priceUsd)})` : ''}
            </span>
            <span className={r.has1h && r.delta1h < 0 ? 'up' : r.has1h ? 'down' : 'muted'}>
              {r.has1h ? `Δ1h ${r.delta1h > 0 ? '+' : ''}${compact(r.delta1h)} ETH` : 'Δ1h —'}
            </span>
            <span className="muted oc-flow-cov">{ago(r.ts)}</span>
          </div>
        ))}
      </section>

      <section className="oc-netflow">
        <div className="oc-feed-head">
          <h3>Perp qua Bybit-ge</h3>
          <span className="muted">funding/OI realtime từ REST (Binance USDM bị chặn ở mạng này)</span>
        </div>
        {perps.length === 0 && <div className="oc-empty">Đang chờ lần poll perp đầu tiên…</div>}
        {perps.map((p) => {
          const untilMs = p.nextFundingTime - Date.now();
          const until =
            untilMs <= 0
              ? 'đang tới hạn'
              : `còn ${Math.floor(untilMs / 3_600_000)}h${String(Math.floor((untilMs % 3_600_000) / 60_000)).padStart(2, '0')}m`;
          return (
            <div className="oc-flow-row" key={p.symbol}>
              <span className="oc-flow-entity">{p.base} perp</span>
              <span className="muted">
                mark {fmtPrice(p.markPrice)} · OI {compact(p.openInterest)} {p.base}
                {p.hasOi1h ? ` (${p.deltaOi1hPct >= 0 ? '+' : ''}${p.deltaOi1hPct.toFixed(1)}% 1h)` : ''}
              </span>
              <span className={p.fundingRate >= 0 ? 'down' : 'up'} title="Funding theo chu kỳ (thường 8h); dương = long trả short">
                {(p.fundingRate * 100).toFixed(4)}%
              </span>
              <span className="muted oc-flow-cov">{until}</span>
            </div>
          );
        })}
      </section>

      {selected && (
        <section className="whale-detail">
          <div className="whale-detail-head">
            <b>
              {selected.symbol} · {usd(selected.usd)} · {KIND_TEXT[selected.kind] ?? selected.kind}
            </b>
            <span className="muted">
              {selected.chain} · {ago(selected.ts)} trước
              {selected.pending ? ' · pending' : ''}
            </span>
            <button className="wd-close" onClick={() => setSelected(null)} aria-label="Đóng">
              ✕
            </button>
          </div>

          <div className="wd-rows">
            <div>
              <label>từ</label>
              <span>{selected.from?.label ?? '—'}</span>
              <code>{selected.from?.addr || '—'}</code>
            </div>
            <div>
              <label>đến</label>
              <span>{selected.to?.label ?? '—'}</span>
              <code>{selected.to?.addr || '—'}</code>
            </div>
            <div>
              <label>hash</label>
              <code className="wd-hash">{selected.hash}</code>
            </div>
          </div>

          <div className="wd-actions">
            <button className="wd-chart" onClick={() => onPick(selected.symbol)}>
              Mở chart {selected.symbol}USDT →
            </button>
            {explorerTxUrl(selected.chain, selected.hash) && (
              <a
                href={explorerTxUrl(selected.chain, selected.hash) ?? undefined}
                target="_blank"
                rel="noreferrer"
              >
                Xem trên explorer ↗
              </a>
            )}
          </div>
        </section>
      )}

      <section className="oc-feed">
        <div className="oc-feed-head">
          <h3>Ví cá mập</h3>
          <span className="muted">
            ngưỡng động = max(sàn, p99 24h); tx mempool cần gấp đôi
          </span>
        </div>

        <div className="oc-feed-cols">
          <span />
          <span>thời gian</span>
          <span>chain</span>
          <span>giá trị</span>
          <span>hướng</span>
          <span>từ → đến</span>
        </div>

        {whales.length === 0 && (
          <div className="oc-empty">
            Chưa có giao dịch vượt ngưỡng. Feed im lặng nghĩa là thị trường đang yên —
            không phải lỗi.
          </div>
        )}

        {whales.map((w) => {
          const out = w.kind === 'exchange_in' || w.kind === 'defi_in';
          return (
            <div
              className={selected?.id === w.id ? 'oc-row selected' : 'oc-row'}
              key={w.id}
              onClick={() => setSelected(w)}
              title={`${w.hash}\n${w.from?.addr ?? ''} → ${w.to?.addr ?? ''}`}
            >
              <span className={`oc-arrow ${out ? 'in' : 'out'}`}>{out ? '↓' : '↑'}</span>
              <span className="oc-time">
                {ago(w.ts)} {w.pending && <em className="pending">pending</em>}
              </span>
              <span className="oc-chain-badge">{w.chain}</span>
              <span className="oc-amount">
                <b>{usd(w.usd)}</b>
                <em>
                  {w.amount >= 1000 ? compact(w.amount) : w.amount.toFixed(4).replace(/0+$/, '').replace(/\.$/, '')}{' '}
                  {w.symbol}
                  {w.dormantDays ? (
                    <span className="dormant-badge" title="Đồng xu đầu vào đã không di chuyển nhiều năm">
                      ngủ {(w.dormantDays / 365).toFixed(1)} năm
                    </span>
                  ) : null}
                </em>
              </span>
              <span className={`oc-kind ${out ? 'in' : 'out'}`}>{KIND_TEXT[w.kind] ?? w.kind}</span>
              <span className="oc-route">
                <span>{peerName(w.from)}</span>
                <i>→</i>
                <span>{peerName(w.to)}</span>
              </span>
            </div>
          );
        })}
      </section>

      <p className="oc-note">
        Volume BTC đã trừ change output. BTC cập nhật theo block (~10 phút), ETH theo block 12s —
        feed im lặng giữa hai block là bình thường. Mempool BTC chỉ hiện số lượng: Esplora không
        trả địa chỉ cho tx chưa xác nhận nên không đưa vào feed. Chỉ thấy giao dịch on-chain;
        chuyển nội bộ trong sàn và flow ETF (công bố T+1) không xuất hiện.
      </p>
    </div>
  );
}
