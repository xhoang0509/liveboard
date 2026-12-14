export type AlertKind = 'price_above' | 'price_below' | 'whale' | 'mint';

export interface AlertRule {
  id: string;
  kind: AlertKind;
  /** price_*: symbol đầy đủ (BTCUSDT). whale: trống = mọi chain, hoặc BTC/ETH. mint: USDT/USDC. */
  symbol: string;
  threshold: number;
  enabled: boolean;
  createdAt: number;
  lastFiredAt: number;
}

export interface FiredAlert {
  id: string;
  ruleId: string;
  message: string;
  ts: number;
}

const KEY = 'liveboard-alerts';
const COOLDOWN_MS = 60_000;

export function loadAlerts(): AlertRule[] {
  try {
    const raw = localStorage.getItem(KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (r): r is AlertRule =>
        !!r &&
        typeof r === 'object' &&
        typeof (r as AlertRule).id === 'string' &&
        ['price_above', 'price_below', 'whale', 'mint'].includes((r as AlertRule).kind) &&
        typeof (r as AlertRule).threshold === 'number',
    );
  } catch {
    return [];
  }
}

export function saveAlerts(rules: AlertRule[]): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(rules));
  } catch {
    /* bỏ qua: alerts chỉ là tiện ích cục bộ */
  }
}

export function makeRule(kind: AlertKind, symbol: string, threshold: number): AlertRule {
  return {
    id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
    kind,
    symbol: symbol.trim().toUpperCase(),
    threshold,
    enabled: true,
    createdAt: Date.now(),
    lastFiredAt: 0,
  };
}

export function inCooldown(rule: AlertRule, now = Date.now()): boolean {
  return now - rule.lastFiredAt < COOLDOWN_MS;
}

export function describeRule(rule: AlertRule): string {
  switch (rule.kind) {
    case 'price_above':
      return `${rule.symbol} ≥ ${formatNum(rule.threshold)}`;
    case 'price_below':
      return `${rule.symbol} ≤ ${formatNum(rule.threshold)}`;
    case 'whale':
      return `Whale ${rule.symbol ? `${rule.symbol} ` : ''}≥ $${formatNum(rule.threshold)}`;
    case 'mint':
      return `${rule.symbol || 'Stable'} mint/burn ≥ $${formatNum(rule.threshold)}`;
  }
}

export function formatNum(n: number): string {
  if (!isFinite(n)) return '—';
  if (Math.abs(n) >= 1e6) return (n / 1e6).toFixed(2) + 'M';
  if (Math.abs(n) >= 1e3) return (n / 1e3).toFixed(1) + 'K';
  return n.toFixed(n % 1 === 0 ? 0 : 2);
}
