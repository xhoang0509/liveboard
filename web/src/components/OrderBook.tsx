import { useMemo, useState } from 'react';
import { Flame } from 'lucide-react';
import { useMarket } from '../store';
import { fmtPrice } from '../lib/format';
import type { Level } from '../lib/types';

const ROWS = 10;

const FILTERS: { value: number; label: string }[] = [
  { value: 0, label: 'Tất cả' },
  { value: 0.1, label: '≥0.1' },
  { value: 10, label: '≥10' },
  { value: 100, label: '≥100' },
  { value: 1000, label: '≥1000' },
];

interface Row extends Level {
  cum: number;
}

function accumulate(levels: Level[]): { rows: Row[]; total: number } {
  let cum = 0;
  const rows = levels.slice(0, ROWS).map((l) => {
    cum += l.qty;
    return { ...l, cum };
  });
  return { rows, total: cum };
}

function fmtUsd(n: number): string {
  if (n >= 1e6) return '$' + (n / 1e6).toFixed(2) + 'M';
  if (n >= 1e3) return '$' + (n / 1e3).toFixed(1) + 'K';
  return '$' + n.toFixed(0);
}

export function OrderBook() {
  const bids = useMarket((s) => s.bids);
  const asks = useMarket((s) => s.asks);
  const [minQty, setMinQty] = useState(0);
  const [heat, setHeat] = useState(true);

  // Thống kê nền (imbalance/wall) luôn tính trên 10 mức tốt nhất, không phụ
  // thuộc filter hiển thị — filter chỉ là ống kính nhìn các lệnh lớn.
  const base = useMemo(() => {
    const b = accumulate(bids);
    const a = accumulate(asks);
    const notion = (rows: Row[]) => rows.reduce((s, l) => s + l.price * l.qty, 0);
    const qtys = [...b.rows, ...a.rows].map((l) => l.qty).sort((x, y) => x - y);
    const medianQty = qtys.length ? qtys[Math.floor(qtys.length / 2)] : 0;
    const maxQty = Math.max(0, ...bids.map((l) => l.qty), ...asks.map((l) => l.qty));
    return {
      bidNotional: notion(b.rows),
      askNotional: notion(a.rows),
      wallThreshold: medianQty * 4,
      maxQty,
    };
  }, [bids, asks]);

  const display = useMemo(() => {
    const pass = (l: Level) => l.qty >= minQty;
    const b = accumulate(bids.filter(pass));
    const a = accumulate(asks.filter(pass));
    return {
      bidRows: b.rows,
      askRows: a.rows,
      maxCum: Math.max(b.total, a.total, 1e-9),
      shown: b.rows.length + a.rows.length,
    };
  }, [bids, asks, minQty]);

  const imbalance =
    base.bidNotional + base.askNotional > 0
      ? ((base.bidNotional - base.askNotional) / (base.bidNotional + base.askNotional)) * 100
      : 0;
  const isWall = (qty: number) => base.wallThreshold > 0 && qty >= base.wallThreshold;

  // Heatmap: cường độ màu theo log(KL) để lệnh nhỏ không bị nuốt bởi lệnh khổng lồ.
  const heatAlpha = (qty: number): number => {
    if (!heat || base.maxQty <= 0) return 0;
    const ratio = Math.log1p(qty) / Math.log1p(base.maxQty);
    return 0.04 + 0.3 * ratio;
  };
  const heatBg = (qty: number, side: 'bid' | 'ask'): string | undefined => {
    const a = heatAlpha(qty);
    if (!a) return undefined;
    return side === 'bid' ? `rgba(14,203,129,${a.toFixed(3)})` : `rgba(246,70,93,${a.toFixed(3)})`;
  };

  const bestBid = bids[0]?.price ?? 0;
  const bestAsk = asks[0]?.price ?? 0;
  const spread = bestAsk > 0 && bestBid > 0 ? bestAsk - bestBid : 0;
  const spreadPct = bestBid > 0 ? (spread / bestBid) * 100 : 0;

  const rowTitle = (l: Level, side: 'mua' | 'bán') => {
    const parts = [`Lệnh ${side} chờ`, `KL ${l.qty}`, `≈ ${fmtUsd(l.price * l.qty)}`];
    if (isWall(l.qty)) parts.push(side === 'mua' ? 'Wall mua: KL ≥ 4× median' : 'Wall bán: KL ≥ 4× median');
    return parts.join(' · ');
  };

  return (
    <section className="panel book">
      <div className="panel-head">
        <h2>Order book</h2>
        <span className="muted">20 levels</span>
      </div>

      <div className="book-filter">
        <span className="muted book-filter-label">Lọc lệnh ≥</span>
        {FILTERS.map((f) => (
          <button
            key={f.label}
            className={minQty === f.value ? 'book-chip active' : 'book-chip'}
            onClick={() => setMinQty(f.value)}
            aria-pressed={minQty === f.value}
            title={`Chỉ hiện lệnh chờ có khối lượng ≥ ${f.value} (đơn vị base coin)`}
          >
            {f.label}
          </button>
        ))}
        <button
          className={heat ? 'book-chip heat active' : 'book-chip heat'}
          onClick={() => setHeat((v) => !v)}
          aria-pressed={heat}
          title="Heatmap: màu nền đậm theo khối lượng lệnh chờ (xanh = cầu, đỏ = cung)"
        >
          <Flame size={12} strokeWidth={2} aria-hidden /> Heat
        </button>
        {minQty > 0 && <span className="muted book-filter-count">{display.shown} mức đạt</span>}
      </div>

      <div className="book-cols">
        <span>Giá</span>
        <span className="num">KL</span>
        <span className="num" title="Giá trị lệnh chờ = Giá × KL (USD)">Giá trị $</span>
      </div>

      {/* imbalance trên notional 10 level đầu: dương = cầu dày hơn cung.
          Wall = level có KL >= 4x median, tô đậm để mắt thấy vùng đỡ/chặn. */}
      <div className="book-imbalance" title="Cầu − Cung theo giá trị USD của 10 level tốt nhất (không phụ thuộc filter)">
        <span className="muted">lệch cung cầu</span>
        <span className="imb-track">
          <i
            className={imbalance >= 0 ? 'fill bid' : 'fill ask'}
            style={{
              left: `${imbalance >= 0 ? 50 : 50 + imbalance / 2}%`,
              width: `${Math.abs(imbalance) / 2}%`,
            }}
          />
        </span>
        <b className={imbalance >= 0 ? 'up' : 'down'}>
          {imbalance >= 0 ? '+' : ''}
          {imbalance.toFixed(0)}%
        </b>
      </div>

      <div className="book-rows">
        {[...display.askRows].reverse().map((l) => (
          <div
            className={isWall(l.qty) ? 'book-row ask wall' : 'book-row ask'}
            key={`a${l.price}`}
            style={{ backgroundColor: heatBg(l.qty, 'ask') }}
            title={rowTitle(l, 'bán')}
          >
            <i className="bar" style={{ width: `${(l.cum / display.maxCum) * 100}%` }} />
            <span className="bp">{fmtPrice(l.price)}</span>
            <span className="num bq">{l.qty.toFixed(4)}</span>
            <span className="num bv" title="Giá × KL">{fmtUsd(l.price * l.qty)}</span>
          </div>
        ))}

        <div className="spread">
          <span>{fmtPrice((bestBid + bestAsk) / 2 || 0)}</span>
          <span className="muted">
            {spread > 0 ? `${spreadPct.toFixed(3)}%` : '—'}
          </span>
        </div>

        {display.bidRows.map((l) => (
          <div
            className={isWall(l.qty) ? 'book-row bid wall' : 'book-row bid'}
            key={`b${l.price}`}
            style={{ backgroundColor: heatBg(l.qty, 'bid') }}
            title={rowTitle(l, 'mua')}
          >
            <i className="bar" style={{ width: `${(l.cum / display.maxCum) * 100}%` }} />
            <span className="bp">{fmtPrice(l.price)}</span>
            <span className="num bq">{l.qty.toFixed(4)}</span>
            <span className="num bv" title="Giá × KL">{fmtUsd(l.price * l.qty)}</span>
          </div>
        ))}

        {bids.length === 0 && asks.length === 0 && <div className="empty">Đang chờ…</div>}
        {display.shown === 0 && (bids.length > 0 || asks.length > 0) && (
          <div className="empty">Không có lệnh chờ ≥ {minQty} trong các mức hiện tại.</div>
        )}
      </div>
    </section>
  );
}
