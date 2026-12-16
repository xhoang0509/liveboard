import { memo, useMemo, useState } from 'react';
import { selectSymbol, useMarket } from '../store';
import { dirClass, fmtPct, fmtPrice, fmtVol } from '../lib/format';
import { pctFromRef } from '../lib/perf';
import { allPinned, groupOf, loadWatchlist, saveWatchlist, togglePin, type Watchlist } from '../lib/watchlist';
import type { Ticker } from '../lib/types';

const MAX_ROWS = 150;

type ScreenerMode = 'vol' | 'gain' | 'lose';

function normalizeSym(raw: string | null): string | null {
  if (!raw) return null;
  const s = raw.trim().toUpperCase().replace(/[^A-Z0-9]/g, '');
  return /^[A-Z0-9]{3,20}$/.test(s) ? s : null;
}

export function TickerWall() {
  const tickers = useMarket((s) => s.tickers);
  const symbol = useMarket((s) => s.symbol);
  const perfRefs = useMarket((s) => s.perfRefs);
  const perfPeriods = useMarket((s) => s.perfPeriods);
  const [mode, setMode] = useState<ScreenerMode>('vol');
  // Kỳ hạn cho cột % và cho bộ lọc Tăng/Giảm: '24h' dùng chg của ticker,
  // các kỳ hạn dài dùng close tham chiếu do backend crawl.
  const [period, setPeriod] = useState('24h');
  const [wl, setWl] = useState<Watchlist>(() => loadWatchlist());

  const pinnedSet = useMemo(() => new Set(allPinned(wl)), [wl]);

  const rows = useMemo(() => {
    const list = [...tickers.values()].filter((t) => !pinnedSet.has(t.sym));

    // Cặp chưa đủ lịch sử (null) luôn xuống cuối, không bị coi là 0%.
    const metric = (t: Ticker): number | null =>
      period === '24h' ? t.chg : pctFromRef(t, perfRefs[t.sym]?.[period]);

    const by: Record<ScreenerMode, (a: Ticker, b: Ticker) => number> = {
      vol: (a, b) => b.quoteVol - a.quoteVol,
      gain: (a, b) => {
        const pa = metric(a);
        const pb = metric(b);
        if (pa === null || pb === null) return pa === null ? (pb === null ? 0 : 1) : -1;
        return pb - pa;
      },
      lose: (a, b) => {
        const pa = metric(a);
        const pb = metric(b);
        if (pa === null || pb === null) return pa === null ? (pb === null ? 0 : 1) : -1;
        return pa - pb;
      },
    };
    return list.sort(by[mode]).slice(0, MAX_ROWS);
  }, [tickers, mode, pinnedSet, period, perfRefs]);

  const groupSections = useMemo(
    () =>
      Object.entries(wl.groups)
        .map(([name, syms]) => ({
          name,
          rows: syms
            .map((sym) => tickers.get(sym))
            .filter((t): t is Ticker => !!t)
            .sort((a, b) => b.quoteVol - a.quoteVol),
        }))
        .filter((g) => g.rows.length > 0),
    [wl, tickers],
  );

  const update = (next: Watchlist) => {
    setWl(next);
    saveWatchlist(next);
  };

  const onTogglePin = (sym: string) => update(togglePin(wl, sym));

  const onAddGroup = () => {
    const name = window.prompt('Tên nhóm watchlist mới:');
    const clean = name?.trim().slice(0, 24);
    if (!clean || wl.groups[clean]) return;
    update({ groups: { ...wl.groups, [clean]: [] } });
  };

  const onAddSymbol = (group: string) => {
    const sym = normalizeSym(window.prompt(`Thêm symbol vào "${group}" (vd BTCUSDT):`));
    if (!sym) return;
    if (groupOf(wl, sym)) return;
    update({ groups: { ...wl.groups, [group]: [sym, ...(wl.groups[group] ?? [])] } });
  };

  const onRemoveGroup = (group: string) => {
    if (!window.confirm(`Xóa nhóm "${group}"? Các symbol sẽ bỏ ghim.`)) return;
    const groups = { ...wl.groups };
    delete groups[group];
    if (Object.keys(groups).length === 0) groups.Watchlist = [];
    update({ groups });
  };

  return (
    <section className="panel wall">
      <div className="panel-head">
        <h2>Thị trường</h2>
        <span className="muted">{tickers.size} cặp</span>
        <button className="wl-add-group" onClick={onAddGroup} title="Tạo nhóm watchlist">
          + Nhóm
        </button>
      </div>

      <div className="screener-seg" role="tablist" aria-label="Chế độ sắp xếp">
        {(
          [
            ['vol', 'Vol'],
            ['gain', 'Tăng'],
            ['lose', 'Giảm'],
          ] as [ScreenerMode, string][]
        ).map(([key, label]) => (
          <button
            key={key}
            role="tab"
            aria-selected={mode === key}
            className={mode === key ? 'seg active' : 'seg'}
            onClick={() => setMode(key)}
          >
            {label}
          </button>
        ))}

        <select
          className="period-select"
          value={period}
          onChange={(e) => setPeriod(e.target.value)}
          aria-label="Kỳ hạn hiệu suất"
          title="Kỳ hạn cho cột % và cho bộ lọc Tăng/Giảm"
        >
          <option value="24h">24h</option>
          {perfPeriods.map((p) => (
            <option key={p.key} value={p.key}>
              {p.label}
            </option>
          ))}
        </select>
      </div>

      <div className="table">
        <div className="tr th">
          <span />
          <span>Cặp</span>
          <span className="num">Giá</span>
          <span className="num">{period === '24h' ? '24h' : period}</span>
          <span className="num">Vol</span>
        </div>
        <div className="tbody">
          {groupSections.map((g) => (
            <div key={g.name}>
              <div className="wl-group-head">
                <span>
                  ★ {g.name} <span className="muted">({g.rows.length})</span>
                </span>
                <span className="wl-group-actions">
                  <button onClick={() => onAddSymbol(g.name)} title="Thêm symbol">
                    +
                  </button>
                  <button onClick={() => onRemoveGroup(g.name)} title="Xóa nhóm">
                    ✕
                  </button>
                </span>
              </div>
              {g.rows.map((t) => (
                <Row
                  key={t.sym}
                  t={t}
                  active={t.sym === symbol}
                  pinned
                  period={period}
                  refPrice={perfRefs[t.sym]?.[period]}
                  onTogglePin={onTogglePin}
                />
              ))}
            </div>
          ))}

          {groupSections.length > 0 && <div className="wl-divider">Tất cả</div>}

          {rows.map((t) => (
            <Row
              key={t.sym}
              t={t}
              active={t.sym === symbol}
              pinned={false}
              period={period}
              refPrice={perfRefs[t.sym]?.[period]}
              onTogglePin={onTogglePin}
            />
          ))}
          {rows.length === 0 && groupSections.length === 0 && <div className="empty">Đang chờ dữ liệu…</div>}
        </div>
      </div>
    </section>
  );
}

const Row = memo(function Row({
  t,
  active,
  pinned,
  period,
  refPrice,
  onTogglePin,
}: {
  t: Ticker;
  active: boolean;
  pinned: boolean;
  period: string;
  refPrice?: number;
  onTogglePin: (sym: string) => void;
}) {
  const pct = period === '24h' ? t.chg : pctFromRef(t, refPrice);
  const changed = t.last !== t.prev;
  const up = t.last >= t.prev;
  return (
    <button className={active ? 'tr row active' : 'tr row'} onClick={() => selectSymbol(t.sym)}>
      {changed && <i key={t.seq} className={`flash ${up ? 'up' : 'down'}`} />}
      <span
        className={pinned ? 'wl-star on' : 'wl-star'}
        role="button"
        title={pinned ? 'Bỏ ghim' : 'Ghim vào watchlist'}
        onClick={(e) => {
          e.stopPropagation();
          onTogglePin(t.sym);
        }}
      >
        {pinned ? '★' : '☆'}
      </span>
      <span className="sym">
        {t.base}
        <em>/{t.quote}</em>
      </span>
      <span className="num price">{fmtPrice(t.last)}</span>
      <span className={`num ${pct === null ? 'muted' : dirClass(pct)}`}>
        {pct === null ? '—' : fmtPct(pct)}
      </span>
      <span className="num muted">{fmtVol(t.quoteVol)}</span>
    </button>
  );
});
