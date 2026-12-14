import type { BtcMetrics, Candle, Flow, Perp, Reserve, StableMint, StableSupply } from './types';

export async function fetchKlines(symbol: string, interval: string, limit = 400): Promise<Candle[]> {
  const qs = new URLSearchParams({ symbol, interval, limit: String(limit) });
  const res = await fetch(`/api/klines?${qs.toString()}`, { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as Candle[];
}

export async function fetchFlows(chain = 'eth'): Promise<Flow[]> {
  const res = await fetch(`/api/onchain/flow?chain=${encodeURIComponent(chain)}`, {
    signal: AbortSignal.timeout(10_000),
  });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as Flow[];
}

export interface StableSnapshot {
  enabled: boolean;
  coins: StableSupply[];
  mints: StableMint[];
}

export async function fetchStableCoins(): Promise<StableSnapshot> {
  const res = await fetch('/api/onchain/stablecoins', { signal: AbortSignal.timeout(10_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as StableSnapshot;
}

export async function fetchReserves(): Promise<Reserve[]> {
  const res = await fetch('/api/onchain/reserves', { signal: AbortSignal.timeout(10_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { reserves?: Reserve[] };
  return body.reserves ?? [];
}

export async function fetchPerp(): Promise<Perp[]> {
  const res = await fetch('/api/onchain/perp', { signal: AbortSignal.timeout(10_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { perps?: Perp[] };
  return body.perps ?? [];
}

export async function fetchBtcMetrics(): Promise<BtcMetrics | null> {
  const res = await fetch('/api/onchain/btc-metrics', { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { enabled?: boolean; metrics?: BtcMetrics | null };
  return body.enabled ? (body.metrics ?? null) : null;
}
