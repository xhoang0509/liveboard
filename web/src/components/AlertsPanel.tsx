import { useEffect, useRef, useState } from 'react';
import { useMarket } from '../store';
import { fmtPrice } from '../lib/format';
import {
  describeRule,
  formatNum,
  inCooldown,
  makeRule,
  type AlertKind,
  type AlertRule,
  type FiredAlert,
} from '../lib/alerts';
import type { StableMint, Whale } from '../lib/types';

const KIND_LABELS: Record<AlertKind, string> = {
  price_above: 'Giá ≥',
  price_below: 'Giá ≤',
  whale: 'Whale ≥ USD',
  mint: 'Mint/burn ≥ USD',
};

/**
 * Bộ máy alert luôn chạy (ngay cả khi drawer đóng): giá kiểm tra trên mỗi đợt
 * ticker, whale/mint kiểm tra khi có sự kiện mới. Chỉ bắn khi GIÁ CẮT qua
 * ngưỡng (edge) và có cooldown 60s — tránh spam khi giá nằm yên trên ngưỡng.
 */
export function AlertsEngine({
  rules,
  latestWhale,
  latestMint,
  onFire,
}: {
  rules: AlertRule[];
  latestWhale: Whale | null;
  latestMint: StableMint | null;
  onFire: (rule: AlertRule, message: string) => void;
}) {
  const tickers = useMarket((s) => s.tickers);
  const aboveRef = useRef<Map<string, boolean>>(new Map());
  const seenWhaleRef = useRef<string>('');
  const seenMintRef = useRef<string>('');

  useEffect(() => {
    const now = Date.now();
    for (const rule of rules) {
      if (!rule.enabled || inCooldown(rule, now)) continue;
      if (rule.kind !== 'price_above' && rule.kind !== 'price_below') continue;
      const price = tickers.get(rule.symbol)?.last;
      if (!price) continue;
      const above = rule.kind === 'price_above' ? price >= rule.threshold : price <= rule.threshold;
      const prev = aboveRef.current.get(rule.id);
      aboveRef.current.set(rule.id, above);
      if (prev === false && above) {
        onFire(
          rule,
          `${rule.symbol} ${rule.kind === 'price_above' ? 'vượt lên' : 'rớt xuống'} ${fmtPrice(rule.threshold)} — hiện ${fmtPrice(price)}`,
        );
      }
    }
    // onFire thay đổi theo render của App; cố ý không đưa vào deps để tránh
    // vòng lặp fire → setState → effect.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tickers, rules]);

  useEffect(() => {
    if (!latestWhale || latestWhale.id === seenWhaleRef.current) return;
    seenWhaleRef.current = latestWhale.id;
    for (const rule of rules) {
      if (!rule.enabled || rule.kind !== 'whale' || inCooldown(rule)) continue;
      if (rule.symbol && latestWhale.symbol !== rule.symbol) continue;
      if (latestWhale.usd >= rule.threshold) {
        onFire(
          rule,
          `Whale ${latestWhale.chain} $${formatNum(latestWhale.usd)} (${latestWhale.kind}) vượt ngưỡng $${formatNum(rule.threshold)}`,
        );
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [latestWhale, rules]);

  useEffect(() => {
    if (!latestMint) return;
    const key = `${latestMint.symbol}-${latestMint.ts}-${latestMint.amount}`;
    if (key === seenMintRef.current) return;
    seenMintRef.current = key;
    for (const rule of rules) {
      if (!rule.enabled || rule.kind !== 'mint' || inCooldown(rule)) continue;
      if (rule.symbol && latestMint.symbol !== rule.symbol) continue;
      if (Math.abs(latestMint.usd) >= rule.threshold) {
        onFire(
          rule,
          `${latestMint.symbol} ${latestMint.amount >= 0 ? 'mint' : 'burn'} $${formatNum(Math.abs(latestMint.usd))}`,
        );
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [latestMint, rules]);

  return null;
}

export function AlertsPanel({
  open,
  onClose,
  rules,
  onChange,
  history,
}: {
  open: boolean;
  onClose: () => void;
  rules: AlertRule[];
  onChange: (rules: AlertRule[]) => void;
  history: FiredAlert[];
}) {
  const symbol = useMarket((s) => s.symbol);
  const [kind, setKind] = useState<AlertKind>('price_above');
  const [sym, setSym] = useState(symbol);
  const [threshold, setThreshold] = useState('50000');
  const [perm, setPerm] = useState<string>(
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );

  useEffect(() => {
    if (open) setSym((prev) => prev || symbol);
  }, [open, symbol]);

  if (!open) return null;

  const add = () => {
    const value = Number(threshold.replace(/,/g, ''));
    if (!isFinite(value) || value <= 0) return;
    const finalSym = kind === 'whale' ? sym.trim().toUpperCase().replace(/USDT$/, '') : sym;
    onChange([makeRule(kind, finalSym, value), ...rules]);
  };

  const requestNotify = async () => {
    if (typeof Notification === 'undefined') return;
    const res = await Notification.requestPermission();
    setPerm(res);
  };

  return (
    <div className="alerts-drawer-wrap" onClick={(e) => e.target === e.currentTarget && onClose()}>
      <aside className="alerts-drawer">
        <div className="alerts-head">
          <b>Alerts</b>
          <span className="muted">lưu trên máy này · bắn toast + âm thanh</span>
          <button className="wd-close" onClick={onClose}>
            ✕
          </button>
        </div>

        <div className="alerts-form">
          <select value={kind} onChange={(e) => setKind(e.target.value as AlertKind)}>
            {Object.entries(KIND_LABELS).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
          <input
            value={sym}
            onChange={(e) => setSym(e.target.value)}
            placeholder={
              kind === 'whale'
                ? 'BTC / ETH / trống = mọi chain'
                : kind === 'mint'
                  ? 'USDT / USDC'
                  : 'BTCUSDT'
            }
          />
          <input
            value={threshold}
            onChange={(e) => setThreshold(e.target.value)}
            inputMode="decimal"
            placeholder={kind.startsWith('price') ? '50000' : 'USD'}
          />
          <button className="alerts-add" onClick={add}>
            Thêm alert
          </button>
        </div>

        <div className="alerts-list">
          {rules.length === 0 && <div className="empty">Chưa có alert nào.</div>}
          {rules.map((r) => (
            <div className="alerts-row" key={r.id}>
              <input
                type="checkbox"
                checked={r.enabled}
                onChange={(e) =>
                  onChange(rules.map((x) => (x.id === r.id ? { ...x, enabled: e.target.checked } : x)))
                }
              />
              <span className={r.enabled ? '' : 'muted'}>{describeRule(r)}</span>
              <button
                className="alerts-del"
                onClick={() => onChange(rules.filter((x) => x.id !== r.id))}
                title="Xóa"
              >
                ✕
              </button>
            </div>
          ))}
        </div>

        <div className="alerts-notify">
          <span className="muted">Thông báo trình duyệt: {perm}</span>
          {perm === 'default' && (
            <button className="alerts-add" onClick={requestNotify}>
              Bật thông báo
            </button>
          )}
        </div>

        <div className="alerts-history">
          <b>Lịch sử kích hoạt</b>
          {history.length === 0 && <div className="muted">Chưa có lần nào bắn.</div>}
          {history.slice(0, 12).map((h) => (
            <div className="alerts-fired" key={h.id}>
              <span>{h.message}</span>
              <span className="muted">{new Date(h.ts).toLocaleTimeString('vi-VN')}</span>
            </div>
          ))}
        </div>
      </aside>
    </div>
  );
}

export function beep(): void {
  try {
    const Ctx = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!Ctx) return;
    const ctx = new Ctx();
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.frequency.value = 880;
    gain.gain.setValueAtTime(0.12, ctx.currentTime);
    gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + 0.35);
    osc.connect(gain).connect(ctx.destination);
    osc.start();
    osc.stop(ctx.currentTime + 0.4);
  } catch {
    /* âm thanh chỉ là phụ trợ */
  }
}
