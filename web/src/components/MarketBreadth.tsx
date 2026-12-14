import { useMemo } from 'react';
import { useMarket } from '../store';
import { fmtPct, fmtVol } from '../lib/format';

/**
 * Độ rộng thị trường: trên 300 cặp USDT, median 24h và tỉ lệ tăng/giảm cho
 * biết đà là "rộng" (nhiều coin cùng chiều) hay chỉ vài trụ kéo chỉ số.
 * Tính hoàn toàn từ ticker đã có trong store — không thêm request nào.
 */
export function MarketBreadth() {
  const tickers = useMarket((s) => s.tickers);

  const stats = useMemo(() => {
    const list = [...tickers.values()];
    let up = 0;
    let down = 0;
    let vol = 0;
    const chgs: number[] = [];
    for (const t of list) {
      if (t.chg > 0) up++;
      else if (t.chg < 0) down++;
      vol += t.quoteVol || 0;
      chgs.push(t.chg);
    }
    chgs.sort((a, b) => a - b);
    const median = chgs.length ? chgs[Math.floor(chgs.length / 2)] : 0;
    const total = Math.max(1, up + down);
    return {
      count: list.length,
      up,
      down,
      vol,
      median,
      upPct: (up / total) * 100,
      downPct: (down / total) * 100,
    };
  }, [tickers]);

  if (stats.count === 0) return null;

  return (
    <div className="market-breadth" title="Median và tỉ lệ tăng/giảm của toàn bộ cặp USDT đang theo dõi">
      <span className="mb-title">Độ rộng thị trường</span>
      <span className="muted">{stats.count} cặp</span>

      <span className="mb-bar">
        <i className="up" style={{ width: `${stats.upPct}%` }} />
        <i className="down" style={{ width: `${stats.downPct}%` }} />
      </span>
      <span className="up">{stats.up} tăng ({stats.upPct.toFixed(0)}%)</span>
      <span className="down">{stats.down} giảm</span>

      <span className="mb-item">
        <label>median 24h</label>
        <b className={stats.median >= 0 ? 'up' : 'down'}>{fmtPct(stats.median)}</b>
      </span>
      <span className="mb-item">
        <label>vol 24h</label>
        <b>{fmtVol(stats.vol)}</b>
      </span>
    </div>
  );
}
