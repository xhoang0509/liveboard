import { createStore } from 'zustand/vanilla';
import { useStore } from 'zustand';
import type { Candle, ConnStatus, Level, PerfPeriod, Ticker, Trade } from './lib/types';

export interface MarketState {
  version: number;
  status: ConnStatus;
  symbol: string;
  interval: string;
  tickers: Map<string, Ticker>;
  candles: Candle[];
  bids: Level[];
  asks: Level[];
  trades: Trade[];
  /** CVD tích lũy từ lúc focus symbol này: mua chủ động − bán chủ động (đơn vị base coin) */
  cvd: number;
  buyVol: number;
  sellVol: number;
  /** giá cuối của symbol đang focus */
  last: number;
  chg: number;
  error: string | null;
  /** close tham chiếu theo (symbol, kỳ hạn) để tự tính % hiệu suất */
  perfRefs: Record<string, Record<string, number>>;
  perfPeriods: PerfPeriod[];
  perfReady: boolean;
}

export const market = createStore<MarketState>()(() => ({
  version: 0,
  status: 'connecting',
  symbol: 'BTCUSDT',
  interval: '1m',
  tickers: new Map(),
  candles: [],
  bids: [],
  asks: [],
  trades: [],
  cvd: 0,
  buyVol: 0,
  sellVol: 0,
  last: 0,
  chg: 0,
  error: null,
  perfRefs: {},
  perfPeriods: [],
  perfReady: false,
}));

export function useMarket<T>(selector: (s: MarketState) => T): T {
  return useStore(market, selector);
}

export function selectSymbol(symbol: string): void {
  const s = symbol.trim().toUpperCase();
  if (s && s !== market.getState().symbol) market.setState({ symbol: s, error: null });
}

export function selectInterval(interval: string): void {
  market.setState({ interval });
}

export function setError(error: string | null): void {
  if (market.getState().error !== error) market.setState({ error });
}

/** Nạp giá tham chiếu các kỳ hạn; % hiệu suất được tính từ giá realtime. */
export function setPerformance(refs: Record<string, Record<string, number>>, periods: PerfPeriod[], ready: boolean): void {
  market.setState({ perfRefs: refs, perfPeriods: periods, perfReady: ready });
}
