export interface Ticker {
  sym: string;
  base: string;
  quote: string;
  last: number;
  open: number;
  high: number;
  low: number;
  quoteVol: number;
  chg: number;
  /** giá ở lần update trước, dùng để tô màu flash */
  prev: number;
  /** tăng mỗi lần update, dùng làm key cho animation */
  seq: number;
  ts: number;
}

export interface Candle {
  time: number; // giây
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

export interface Level {
  price: number;
  qty: number;
}

export interface Trade {
  /** id dạng chuỗi — id của sàn là số 19 chữ số, vượt độ chính xác của Number */
  id: string;
  price: number;
  qty: number;
  ts: number;
  /** true = buyer là maker => lệnh bán chủ động */
  maker: boolean;
}

export type ConnStatus = 'connecting' | 'live' | 'down';

/* ------------------------------------------------------------------ on-chain */

export interface Peer {
  addr: string;
  label?: string;
  entity?: string;
  kind?: string;
  confidence?: number;
}

export interface Whale {
  id: string;
  chain: string;
  ts: number;
  hash: string;
  symbol: string;
  amount: number;
  usd: number;
  from: Peer;
  to: Peer;
  kind: 'transfer' | 'exchange_in' | 'exchange_out' | 'defi_in' | 'defi_out';
  confidence: number;
  pending: boolean;
  /** tuổi đồng xu đầu vào (BTC), chỉ có khi ≥ 365 ngày */
  dormantDays?: number;
}

export interface ChainStats {
  chain: string;
  symbol: string;
  ts: number;
  height: number;
  txPerSec: number;
  txCount1h: number;
  volumeUsd1h: number;
  volumeUsd24h: number;
  activeAddr: number;
  gasGwei: number;
  baseFeeGwei: number;
  mempoolTx: number;
  zVolume: number;
  baselineBuckets: number;
  txWindowSec: number;
  floorUsd: number;
  priceUsd: number;
}

export interface StableSupply {
  symbol: string;
  chain: string;
  ts: number;
  /** tổng cung on-chain trên Ethereum (totalSupply) */
  supply: number;
  /** thay đổi 1h on-chain; 0 khi chưa đủ dữ liệu 1h */
  change1h: number;
  /** tổng lưu hành mọi chain (DefiLlama) */
  total: number;
  change24h: number;
  change7d: number;
  price: number;
  updated: number;
  source: string;
}

export interface StableMint {
  symbol: string;
  chain: string;
  ts: number;
  /** dương = mint, âm = burn */
  amount: number;
  usd: number;
  supply: number;
  source: string;
}

/** Netflow 1h theo entity; net > 0 = chảy vào sàn. */
export interface Flow {
  chain: string;
  hour: number;
  entity: string;
  inflow: number;
  outflow: number;
  net: number;
  usd: number;
  coverage: number;
}

/** Reserve của các ví sàn đã label trên Ethereum (chỉ phần đã biết của seed). */
export interface Reserve {
  chain: string;
  symbol: string;
  entity: string;
  wallets: number;
  balanceNative: number;
  delta1h: number;
  delta24h: number;
  has1h: boolean;
  has24h: boolean;
  ts: number;
}

export interface Perp {
  symbol: string;
  base: string;
  ts: number;
  markPrice: number;
  indexPrice: number;
  /** theo chu kỳ funding, thường 8h */
  fundingRate: number;
  nextFundingTime: number;
  openInterest: number;
  deltaOi1hPct: number;
  hasOi1h: boolean;
}

export interface BtcSeriesPoint {
  ts: number;
  close: number;
  reg: number;
  upper: number;
  lower: number;
}

export interface BtcMetrics {
  symbol: string;
  ts: number;
  price: number;
  mayerMultiple: number;
  mayerApprox: boolean;
  vs200WMA: number;
  ath: number;
  athTime: number;
  drawdownAthPct: number;
  logZ: number;
  puell?: number;
  score: number;
  scoreMax: number;
  multiplier: number;
  weeklyCount: number;
  series: BtcSeriesPoint[];
}

export interface VnRow {
  symbol: string;
  close: number;
  prevClose: number;
  changePct: number;
  volume: number;
  ts: number;
}

export interface VnBoard {
  ts: number;
  session: string;
  indices: VnRow[];
  stocks: VnRow[];
  health?: string;
}

export interface VnBar {
  ts: number;
  open: number;
  high: number;
  low: number;
  close: number;
  volume: number;
}

export interface VnSearchResult {
  symbol: string;
  description: string;
  exchange: string;
  type: string;
}

export interface VnProfile {
  symbol: string;
  pe?: number;
  pb?: number;
  ps?: number;
  eps?: number;
  bvps?: number;
  dividend?: number;
  beta?: number;
  marketCapBillion?: number;
  max52W?: number;
  min52W?: number;
  foreignOwnedPct?: number;
  foreignRoomPct?: number;
  outstandingBuy?: number;
  outstandingSell?: number;
  foreignBuyVolume?: number;
  refPrice?: number;
  ceilingPrice?: number;
  floorPrice?: number;
  updated?: string;
}

export interface ChainHealth {  chain: string;
  symbol: string;
  status: 'live' | 'stale' | 'down' | 'connecting';
  lastBlockTs: number;
  lastSeen: number;
  height: number;
  error?: string;
}

/* ------------------------------------------------------------- performance */

/** Một kỳ hạn lookback do backend trả về (7d/30d/90d/180d/1y). */
export interface PerfPeriod {
  key: string;
  label: string;
  /** số ngày lịch của kỳ hạn */
  days: number;
}

/**
 * Close tham chiếu theo từng cặp và kỳ hạn. Frontend tự tính
 * pct = last / ref - 1 với giá realtime; thiếu key = cặp chưa đủ lịch sử.
 */
export interface PerformanceSnapshot {
  ready: boolean;
  asOf?: string;
  periods: PerfPeriod[];
  refs: Record<string, Record<string, number>>;
}
