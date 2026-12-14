import { useMarket } from '../store';
import { fmtPrice, fmtTime } from '../lib/format';

function fmtQty(n: number): string {
  if (Math.abs(n) >= 1000) return n.toFixed(1);
  if (Math.abs(n) >= 1) return n.toFixed(3);
  return n.toFixed(5);
}

export function TradeTape() {
  const trades = useMarket((s) => s.trades);
  const cvd = useMarket((s) => s.cvd);
  const buyVol = useMarket((s) => s.buyVol);
  const sellVol = useMarket((s) => s.sellVol);

  const total = buyVol + sellVol;
  const buyPct = total > 0 ? (buyVol / total) * 100 : 50;

  return (
    <section className="panel tape">
      <div className="panel-head">
        <h2>Trade tape</h2>
        <span className="muted">{trades.length}</span>
      </div>

      {/* CVD chỉ tính từ lúc focus symbol này — ghi rõ để không hiểu nhầm là CVD toàn phiên */}
      <div className="tape-cvd">
        <div className="tape-cvd-row">
          <span className="muted">CVD</span>
          <b className={cvd >= 0 ? 'up' : 'down'}>
            {cvd >= 0 ? '+' : '−'}
            {fmtQty(Math.abs(cvd))}
          </b>
        </div>
        <div className="tape-cvd-bar" title={`mua ${fmtQty(buyVol)} · bán ${fmtQty(sellVol)}`}>
          <i className="buy" style={{ width: `${buyPct}%` }} />
          <i className="sell" style={{ width: `${100 - buyPct}%` }} />
        </div>
        <div className="tape-cvd-row muted small">
          <span>mua {fmtQty(buyVol)}</span>
          <span>bán {fmtQty(sellVol)}</span>
        </div>
      </div>

      <div className="book-cols">
        <span>Giá</span>
        <span className="num">KL</span>
        <span className="num">Lúc</span>
      </div>

      <div className="tape-rows">
        {trades.map((t) => (
          <div className={t.maker ? 'trade-row sell' : 'trade-row buy'} key={`${t.id}-${t.ts}`}>
            <span className="tp">{fmtPrice(t.price)}</span>
            <span className="num tq">{t.qty.toFixed(4)}</span>
            <span className="num muted">{fmtTime(t.ts)}</span>
          </div>
        ))}
        {trades.length === 0 && <div className="empty">Đang chờ…</div>}
      </div>
    </section>
  );
}
