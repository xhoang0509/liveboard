import { market } from './store';
import type { Candle, ConnStatus, Level, Ticker, Trade } from './lib/types';

/**
 * Buffer mutable + flush 8 lần/giây.
 *
 * Lý do: Binance !miniTicker@arr bắn ~1 msg/s chứa hàng trăm symbol, cộng thêm
 * book 100ms và aggTrade realtime. Nếu setState mỗi message, React sẽ chết.
 * Ở đây mọi thứ ghi vào buffer thường, và chỉ đẩy vào store theo nhịp cố định.
 */

const FLUSH_MS = 120;

const liveTickers = new Map<string, Ticker>();
let liveCandles: Candle[] = [];
let liveBids: Level[] = [];
let liveAsks: Level[] = [];
let liveTrades: Trade[] = [];
let liveCvd = 0;
let liveBuyVol = 0;
let liveSellVol = 0;
let lastPrice = 0;
let lastChg = 0;

let dirty = false;
let frameId = 0;
let lastFlush = 0;
let version = 0;

type CandleFn = (c: Candle) => void;
type SeedFn = (candles: Candle[]) => void;

const candleListeners = new Set<CandleFn>();
const seedListeners = new Set<SeedFn>();

export function subscribeCandle(fn: CandleFn): () => void {
  candleListeners.add(fn);
  return () => candleListeners.delete(fn);
}

export function subscribeSeed(fn: SeedFn): () => void {
  seedListeners.add(fn);
  return () => seedListeners.delete(fn);
}

/* ------------------------------------------------------------------ tickers */

export function setTicker(next: Omit<Ticker, 'prev' | 'seq'>): void {
  const old = liveTickers.get(next.sym);
  liveTickers.set(next.sym, {
    ...next,
    prev: old ? old.last : next.last,
    seq: old ? old.seq + 1 : 1,
  });
  dirty = true;
}

export function getTicker(sym: string): Ticker | undefined {
  return liveTickers.get(sym);
}

/** Thay toàn bộ map (dùng cho snapshot lúc mới connect / reconnect). */
export function replaceTickers(list: Ticker[]): void {
  liveTickers.clear();
  for (const t of list) {
    liveTickers.set(t.sym, { ...t, prev: t.last, seq: 1 });
  }
  dirty = true;
}

export function tickerCount(): number {
  return liveTickers.size;
}

/* ------------------------------------------------------------------ candles */

export function seedCandles(candles: Candle[]): void {
  liveCandles = candles;
  market.setState({ candles });
  for (const fn of seedListeners) fn(candles);
}

export function currentCandles(): Candle[] {
  return liveCandles;
}

export function pushCandle(c: Candle): void {
  const last = liveCandles[liveCandles.length - 1];
  if (last && last.time === c.time) liveCandles[liveCandles.length - 1] = c;
  else if (!last || c.time > last.time) liveCandles.push(c);
  else return;
  for (const fn of candleListeners) fn(c);
}

/* --------------------------------------------------------------- book/trades */

export function setBook(bids: Level[], asks: Level[]): void {
  liveBids = bids;
  liveAsks = asks;
  dirty = true;
}

export function pushTrade(t: Trade): void {
  liveTrades = [t, ...liveTrades].slice(0, 40);
  // maker=true nghĩa là buyer là maker => lệnh bán chủ động (taker sell).
  if (t.maker) {
    liveSellVol += t.qty;
    liveCvd -= t.qty;
  } else {
    liveBuyVol += t.qty;
    liveCvd += t.qty;
  }
  dirty = true;
}

export function resetFocus(): void {
  liveCandles = [];
  liveBids = [];
  liveAsks = [];
  liveTrades = [];
  liveCvd = 0;
  liveBuyVol = 0;
  liveSellVol = 0;
  lastPrice = 0;
  lastChg = 0;
  market.setState({ candles: [], bids: [], asks: [], trades: [], cvd: 0, buyVol: 0, sellVol: 0, last: 0, chg: 0 });
  for (const fn of seedListeners) fn([]);
}

export function setLast(price: number, chg: number): void {
  lastPrice = price;
  lastChg = chg;
  dirty = true;
}

export function setStatus(status: ConnStatus): void {
  if (market.getState().status !== status) market.setState({ status });
}

/* --------------------------------------------------------------------- pump */

function frame(now: number) {
  frameId = requestAnimationFrame(frame);
  if (!dirty || now - lastFlush < FLUSH_MS) return;
  lastFlush = now;
  dirty = false;
  market.setState({
    version: ++version,
    tickers: new Map(liveTickers),
    bids: liveBids,
    asks: liveAsks,
    trades: liveTrades,
    cvd: liveCvd,
    buyVol: liveBuyVol,
    sellVol: liveSellVol,
    last: lastPrice,
    chg: lastChg,
  });
}

export function startPump(): () => void {
  if (!frameId) frameId = requestAnimationFrame(frame);
  return () => {
    if (frameId) cancelAnimationFrame(frameId);
    frameId = 0;
  };
}
