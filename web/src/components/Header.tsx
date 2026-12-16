import { useMemo, useRef, useState } from 'react';
import { selectInterval, selectSymbol, useMarket } from '../store';
import { dirClass, fmtPct, fmtPrice } from '../lib/format';
import { Monitor, Moon, Sun } from 'lucide-react';
import type { ThemePref } from '../lib/theme';

const INTERVALS = ['1m', '5m', '15m', '1h', '4h', '1d'];

export type View = 'market' | 'onchain' | 'stocks';

export function Header({
  view,
  onView,
  tvMode,
  onToggleTv,
  alertsCount,
  onOpenAlerts,
  themePref,
  onCycleTheme,
}: {
  view: View;
  onView: (v: View) => void;
  tvMode?: boolean;
  onToggleTv?: () => void;
  alertsCount?: number;
  onOpenAlerts?: () => void;
  themePref?: ThemePref;
  onCycleTheme?: () => void;
}) {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  const symbol = useMarket((s) => s.symbol);
  const interval = useMarket((s) => s.interval);
  const status = useMarket((s) => s.status);
  const tickers = useMarket((s) => s.tickers);

  const focus = tickers.get(symbol);

  const results = useMemo(() => {
    const all = [...tickers.values()].sort((a, b) => b.quoteVol - a.quoteVol);
    const needle = q.trim().toUpperCase();
    if (!needle) return all.slice(0, 8);
    return all.filter((t) => t.base.includes(needle) || t.sym.includes(needle)).slice(0, 8);
  }, [q, tickers]);

  const pick = (sym: string) => {
    selectSymbol(sym);
    setQ('');
    setOpen(false);
    inputRef.current?.blur();
  };

  return (
    <header className="header">
      <div className="brand">
        <span className="logo">◆</span>
        <span className="brand-name">LIVEBOARD</span>
      </div>

      <div className="tabs">
        <button
          className={view === 'market' ? 'tab active' : 'tab'}
          onClick={() => onView('market')}
        >
          Thị trường
        </button>
        <button
          className={view === 'onchain' ? 'tab active' : 'tab'}
          onClick={() => onView('onchain')}
        >
          On-chain
        </button>
        <button
          className={view === 'stocks' ? 'tab active' : 'tab'}
          onClick={() => onView('stocks')}
          title="Chứng khoán Việt Nam: bảng VN30, VNINDEX, chart mã"
        >
          Cổ phiếu VN
        </button>
      </div>

      {view === 'market' && (
        <>
          <div className="search">
        <input
          ref={inputRef}
          value={q}
          spellCheck={false}
          placeholder="Tìm symbol… (BTC, ETH, SOL)"
          onChange={(e) => {
            setQ(e.target.value);
            setOpen(true);
          }}
          onFocus={() => setOpen(true)}
          onBlur={() => window.setTimeout(() => setOpen(false), 120)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && results[0]) pick(results[0].sym);
            if (e.key === 'Escape') setOpen(false);
          }}
        />
        {open && results.length > 0 && (
          <div className="results">
            {results.map((t) => (
              <button key={t.sym} className="result" onMouseDown={() => pick(t.sym)}>
                <span className="r-base">
                  {t.base}
                  <em>/{t.quote}</em>
                </span>
                <span className="r-price">{fmtPrice(t.last)}</span>
                <span className={dirClass(t.chg)}>{fmtPct(t.chg)}</span>
              </button>
            ))}
          </div>
        )}
      </div>

      <div className="intervals">
        {INTERVALS.map((iv) => (
          <button
            key={iv}
            className={iv === interval ? 'iv active' : 'iv'}
            onClick={() => selectInterval(iv)}
          >
            {iv}
          </button>
        ))}
      </div>
        </>
      )}

      <div className="headline">
        <span className="hl-sym">{symbol}</span>
        <span className="hl-price">{fmtPrice(focus?.last ?? 0)}</span>
        <span className={dirClass(focus?.chg ?? 0)}>{fmtPct(focus?.chg ?? 0)}</span>
      </div>

      <div className="right">
        {onCycleTheme && themePref && (
          <button
            className="tv-btn theme-btn"
            onClick={onCycleTheme}
            title="Theme: Dark → Light → System (theo hệ điều hành)"
          >
            {themePref === 'dark' ? (
              <Moon size={14} strokeWidth={2} aria-hidden />
            ) : themePref === 'light' ? (
              <Sun size={14} strokeWidth={2} aria-hidden />
            ) : (
              <Monitor size={14} strokeWidth={2} aria-hidden />
            )}
            {themePref === 'dark' ? 'Dark' : themePref === 'light' ? 'Light' : 'System'}
          </button>
        )}
        {onOpenAlerts && (
          <button
            className="tv-btn"
            onClick={onOpenAlerts}
            title="Alerts: giá cắt ngưỡng, whale, mint/burn"
          >
            Alerts{alertsCount ? ` (${alertsCount})` : ''}
          </button>
        )}
        {onToggleTv && (
          <button
            className={tvMode ? 'tv-btn active' : 'tv-btn'}
            onClick={onToggleTv}
            title="Chế độ TV: fullscreen + tự xoay vòng top symbol mỗi 20s (Esc để thoát)"
          >
            TV
          </button>
        )}
        <span className={`dot ${status}`} />
        <span className="status-text">
          {status === 'live' ? 'live' : status === 'connecting' ? 'kết nối…' : 'mất kết nối'}
        </span>
      </div>
    </header>
  );
}
