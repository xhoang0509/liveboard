import type {
  BtcMetrics,
  Candle,
  ChainHealth,
  ChainStats,
  ConnStatus,
  Level,
  Perp,
  Reserve,
  StableMint,
  StableSupply,
  Ticker,
  Trade,
  VnBoard,
  Whale,
} from './types';

export interface SocketHandlers {
  onSnapshot: (tickers: Ticker[]) => void;
  onTickers: (tickers: Ticker[]) => void;
  onKline: (candle: Candle, symbol: string, interval: string) => void;
  onBook: (symbol: string, bids: Level[], asks: Level[]) => void;
  onTrade: (symbol: string, trade: Trade) => void;
  onStatus: (status: ConnStatus) => void;
  onChainStats?: (stats: ChainStats) => void;
  onWhale?: (whale: Whale) => void;
  onWhaleList?: (whales: Whale[]) => void;
  onChainHealth?: (chains: ChainHealth[]) => void;
  onStableSupply?: (supply: StableSupply) => void;
  onStableMint?: (mint: StableMint) => void;
  onStableList?: (coins: StableSupply[], mints: StableMint[]) => void;
  onReserves?: (reserves: Reserve[]) => void;
  onPerpList?: (perps: Perp[]) => void;
  onBtcList?: (metrics: BtcMetrics | null) => void;
  onVnBoard?: (board: VnBoard) => void;
}

export interface Connection {
  focus(symbol: string, interval: string): void;
  close(): void;
}

type RawLevel = [number, number];

function toLevels(rows: RawLevel[] | undefined): Level[] {
  if (!Array.isArray(rows)) return [];
  return rows.map(([price, qty]) => ({ price, qty }));
}

export function connect(h: SocketHandlers): Connection {
  let ws: WebSocket | null = null;
  let stopped = false;
  let retry = 0;
  let timer = 0;
  let focus: { symbol: string; interval: string } | null = null;

  const url = () => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    return `${proto}//${location.host}/ws`;
  };

  const sendFocus = () => {
    if (focus && ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({ op: 'focus', symbol: focus.symbol, interval: focus.interval }));
    }
  };

  const open = () => {
    h.onStatus('connecting');
    const sock = new WebSocket(url());
    ws = sock;

    sock.onopen = () => {
      retry = 0;
      sendFocus();
    };

    sock.onmessage = (ev: MessageEvent<string>) => {
      let m: { t: string; data: any };
      try {
        m = JSON.parse(ev.data);
      } catch {
        return;
      }
      switch (m.t) {
        case 'snapshot':
          h.onSnapshot(m.data?.tickers ?? []);
          h.onStatus('live');
          break;
        case 'tickers':
          h.onTickers(m.data ?? []);
          break;
        case 'kline':
          h.onKline(m.data.candle, m.data.symbol, m.data.interval);
          break;
        case 'book':
          h.onBook(m.data.symbol, toLevels(m.data.bids), toLevels(m.data.asks));
          break;
        case 'trade':
          h.onTrade(m.data.symbol, {
            id: String(m.data.id),
            price: m.data.price,
            qty: m.data.qty,
            ts: m.data.ts,
            maker: m.data.maker,
          });
          break;
        case 'status':
          h.onStatus(m.data?.status ?? 'live');
          break;
        case 'chain.stats':
          h.onChainStats?.(m.data as ChainStats);
          break;
        case 'whale.tx':
          h.onWhale?.(m.data as Whale);
          break;
        case 'whale.list':
          h.onWhaleList?.((m.data?.whales ?? []) as Whale[]);
          break;
        case 'onchain.health':
          h.onChainHealth?.((m.data?.chains ?? []) as ChainHealth[]);
          break;
        case 'stable.supply':
          h.onStableSupply?.(m.data as StableSupply);
          break;
        case 'stable.mint':
          h.onStableMint?.(m.data as StableMint);
          break;
        case 'stable.list':
          h.onStableList?.(
            (m.data?.coins ?? []) as StableSupply[],
            (m.data?.mints ?? []) as StableMint[],
          );
          break;
        case 'reserve.list':
          h.onReserves?.((m.data?.reserves ?? []) as Reserve[]);
          break;
        case 'perp.list':
          h.onPerpList?.((m.data?.perps ?? []) as Perp[]);
          break;
        case 'btclt.list':
          h.onBtcList?.((m.data?.metrics ?? null) as BtcMetrics | null);
          break;
        case 'vn.board':
          h.onVnBoard?.(m.data as VnBoard);
          break;
      }
    };

    sock.onerror = () => {
      try {
        sock.close();
      } catch {
        /* noop */
      }
    };

    sock.onclose = () => {
      h.onStatus('down');
      if (stopped) return;
      const delay = Math.min(15_000, 400 * 2 ** retry++) * (0.7 + Math.random() * 0.6);
      timer = window.setTimeout(open, delay);
    };
  };

  open();

  return {
    focus(symbol, interval) {
      focus = { symbol, interval };
      sendFocus();
    },
    close() {
      stopped = true;
      if (timer) window.clearTimeout(timer);
      ws?.close();
      ws = null;
    },
  };
}
