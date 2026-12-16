import type { BtcMetrics, Candle, Flow, PerformanceSnapshot, Perp, Reserve, StableMint, StableSupply, VnBar, VnBoard, VnProfile, VnRow, VnSearchResult } from './types';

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

export async function fetchVnBoard(): Promise<VnBoard | null> {
  const res = await fetch('/api/vn/board', { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { enabled?: boolean; board?: VnBoard | null };
  return body.enabled ? (body.board ?? null) : null;
}

export async function fetchVnBars(symbol: string, resolution = 'D'): Promise<VnBar[]> {
  const qs = new URLSearchParams({ symbol, resolution });
  const res = await fetch(`/api/vn/bars?${qs.toString()}`, { signal: AbortSignal.timeout(20_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { bars?: VnBar[] };
  return body.bars ?? [];
}

export async function searchVn(q: string): Promise<VnSearchResult[]> {
  const qs = new URLSearchParams({ q });
  const res = await fetch(`/api/vn/search?${qs.toString()}`, { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { results?: VnSearchResult[] };
  return body.results ?? [];
}

export async function fetchVnQuote(symbol: string): Promise<VnRow | null> {
  const qs = new URLSearchParams({ symbol });
  const res = await fetch(`/api/vn/quote?${qs.toString()}`, { signal: AbortSignal.timeout(15_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { row?: VnRow | null };
  return body.row ?? null;
}

export async function fetchVnProfile(symbol: string): Promise<VnProfile | null> {
  const qs = new URLSearchParams({ symbol });
  const res = await fetch(`/api/vn/profile?${qs.toString()}`, { signal: AbortSignal.timeout(30_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const body = (await res.json()) as { profile?: VnProfile | null };
  return body.profile ?? null;
}

export async function fetchPerformance(): Promise<PerformanceSnapshot> {
  const res = await fetch('/api/performance', { signal: AbortSignal.timeout(30_000) });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return (await res.json()) as PerformanceSnapshot;
}
