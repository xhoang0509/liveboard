import { useEffect, useMemo, useRef, useState } from 'react';
import { selectSymbol, useMarket } from '../store';
import { fmtPct, fmtPrice, fmtVol } from '../lib/format';

export function CommandPalette({ open, onClose }: { open: boolean; onClose: () => void }) {
  const tickers = useMarket((s) => s.tickers);
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (open) {
      setQ('');
      setActive(0);
      // chờ render xong mới focus để trình duyệt không bỏ qua
      requestAnimationFrame(() => inputRef.current?.focus());
    }
  }, [open]);

  const results = useMemo(() => {
    const needle = q.trim().toUpperCase();
    const all = [...tickers.values()].sort((a, b) => b.quoteVol - a.quoteVol);
    if (!needle) return all.slice(0, 12);
    return all
      .filter((t) => t.base.includes(needle) || t.sym.includes(needle))
      .slice(0, 12);
  }, [tickers, q]);

  useEffect(() => setActive(0), [q]);

  if (!open) return null;

  const pick = (sym: string) => {
    selectSymbol(sym);
    onClose();
  };

  return (
    <div
      className="command-palette"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="cp-box" role="dialog" aria-label="Tìm symbol">
        <input
          ref={inputRef}
          className="cp-input"
          placeholder="Tìm symbol… (vd BTC, SOL)"
          value={q}
          onChange={(e) => setQ(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape') onClose();
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              setActive((i) => Math.min(results.length - 1, i + 1));
            }
            if (e.key === 'ArrowUp') {
              e.preventDefault();
              setActive((i) => Math.max(0, i - 1));
            }
            if (e.key === 'Enter' && results[active]) {
              pick(results[active].sym);
            }
          }}
        />
        <div className="cp-list">
          {results.map((t, i) => (
            <button
              key={t.sym}
              className={i === active ? 'cp-row active' : 'cp-row'}
              onMouseEnter={() => setActive(i)}
              onClick={() => pick(t.sym)}
            >
              <span className="cp-sym">
                {t.base}
                <em>/{t.quote}</em>
              </span>
              <span className="num">{fmtPrice(t.last)}</span>
              <span className={`num ${t.chg >= 0 ? 'up' : 'down'}`}>{fmtPct(t.chg)}</span>
              <span className="num muted">{fmtVol(t.quoteVol)}</span>
            </button>
          ))}
          {results.length === 0 && <div className="empty">Không thấy symbol khớp.</div>}
        </div>
        <div className="cp-foot muted">
          ↑↓ chọn · Enter mở chart · Esc đóng · phím 1–6 đổi interval khi palette đóng
        </div>
      </div>
    </div>
  );
}
