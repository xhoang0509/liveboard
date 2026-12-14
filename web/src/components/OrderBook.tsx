import { useMemo } from 'react';
import { useMarket } from '../store';
import { fmtPrice } from '../lib/format';
import type { Level } from '../lib/types';

const ROWS = 10;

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

export function OrderBook() {
  const bids = useMarket((s) => s.bids);
  const asks = useMarket((s) => s.asks);

  const { bidRows, askRows, max, bidNotional, askNotional, wallThreshold } = useMemo(() => {
    const b = accumulate(bids);
    const a = accumulate(asks);
    const notion = (rows: Row[]) => rows.reduce((s, l) => s + l.price * l.qty, 0);
    const qtys = [...b.rows, ...a.rows].map((l) => l.qty).sort((x, y) => x - y);
    const medianQty = qtys.length ? qtys[Math.floor(qtys.length / 2)] : 0;
    return {
      bidRows: b.rows,
      askRows: a.rows,
      max: Math.max(b.total, a.total, 1e-9),
      bidNotional: notion(b.rows),
      askNotional: notion(a.rows),
      wallThreshold: medianQty * 4,
    };
  }, [bids, asks]);

  const imbalance =
    bidNotional + askNotional > 0
      ? ((bidNotional - askNotional) / (bidNotional + askNotional)) * 100
      : 0;
  const isWall = (qty: number) => wallThreshold > 0 && qty >= wallThreshold;

  const bestBid = bidRows[0]?.price ?? 0;
  const bestAsk = askRows[0]?.price ?? 0;
  const spread = bestAsk > 0 && bestBid > 0 ? bestAsk - bestBid : 0;
  const spreadPct = bestBid > 0 ? (spread / bestBid) * 100 : 0;

  return (
    <section className="panel book">
      <div className="panel-head">
        <h2>Order book</h2>
        <span className="muted">20 levels</span>
      </div>

      <div className="book-cols">
        <span>Giá</span>
        <span className="num">KL</span>
      </div>

      {/* imbalance trên notional 10 level đầu: dương = cầu dày hơn cung.
          Wall = level có KL >= 4x median, tô đậm để mắt thấy vùng đỡ/chặn. */}
      <div className="book-imbalance" title="Cầu − Cung theo giá trị USD của 10 level gần nhất">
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
        {[...askRows].reverse().map((l) => (
          <div
            className={isWall(l.qty) ? 'book-row ask wall' : 'book-row ask'}
            key={`a${l.price}`}
            title={isWall(l.qty) ? 'Wall bán: KL ≥ 4× median' : undefined}
          >
            <i className="bar" style={{ width: `${(l.cum / max) * 100}%` }} />
            <span className="bp">{fmtPrice(l.price)}</span>
            <span className="num bq">{l.qty.toFixed(4)}</span>
          </div>
        ))}

        <div className="spread">
          <span>{fmtPrice((bestBid + bestAsk) / 2 || 0)}</span>
          <span className="muted">
            {spread > 0 ? `${spreadPct.toFixed(3)}%` : '—'}
          </span>
        </div>

        {bidRows.map((l) => (
          <div
            className={isWall(l.qty) ? 'book-row bid wall' : 'book-row bid'}
            key={`b${l.price}`}
            title={isWall(l.qty) ? 'Wall mua: KL ≥ 4× median' : undefined}
          >
            <i className="bar" style={{ width: `${(l.cum / max) * 100}%` }} />
            <span className="bp">{fmtPrice(l.price)}</span>
            <span className="num bq">{l.qty.toFixed(4)}</span>
          </div>
        ))}

        {askRows.length === 0 && bidRows.length === 0 && <div className="empty">Đang chờ…</div>}
      </div>
    </section>
  );
}
