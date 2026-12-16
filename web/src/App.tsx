import { useEffect, useRef, useState } from 'react';
import { Header, type View } from './components/Header';
import { TickerWall } from './components/TickerWall';
import { ChartPanel } from './components/ChartPanel';
import { OrderBook } from './components/OrderBook';
import { TradeTape } from './components/TradeTape';
import { OnchainPanel } from './components/OnchainPanel';
import { VnPanel } from './components/VnPanel';
import { MarketBreadth } from './components/MarketBreadth';
import { CommandPalette } from './components/CommandPalette';
import { AlertsEngine, AlertsPanel, beep } from './components/AlertsPanel';
import { loadAlerts, saveAlerts, type AlertRule, type FiredAlert } from './lib/alerts';
import {
  applyTheme,
  loadThemePref,
  nextThemePref,
  onSystemThemeChange,
  saveThemePref,
  type ThemePref,
} from './lib/theme';
import { market, selectInterval, selectSymbol, setError, setPerformance, useMarket } from './store';
import {
  pushCandle,
  pushTrade,
  replaceTickers,
  resetFocus,
  seedCandles,
  setBook,
  setLast,
  setStatus,
  setTicker,
  startPump,
} from './runtime';
import { connect, type Connection } from './lib/socket';
import { fetchFlows, fetchKlines, fetchPerformance, fetchPerp, fetchReserves, fetchStableCoins, fetchVnBoard } from './lib/api';
import type {
  ChainHealth,
  ChainStats,
  Flow,
  Perp,
  Reserve,
  VnBoard,
  StableMint,
  StableSupply,
  Ticker,
  Whale,
} from './lib/types';

export default function App() {
  const symbol = useMarket((s) => s.symbol);
  const interval = useMarket((s) => s.interval);
  const error = useMarket((s) => s.error);
  const status = useMarket((s) => s.status);
  const connRef = useRef<Connection | null>(null);

  const parseView = (raw: string | null): View =>
    raw === 'onchain' ? 'onchain' : raw === 'stocks' ? 'stocks' : 'market';
  const [view, setView] = useState<View>(() =>
    parseView(new URLSearchParams(window.location.search).get('view')),
  );
  const [stats, setStats] = useState<Record<string, ChainStats>>({});
  const [whales, setWhales] = useState<Whale[]>([]);
  const [health, setHealth] = useState<Record<string, ChainHealth>>({});
  const [stable, setStable] = useState<Record<string, StableSupply>>({});
  const [mints, setMints] = useState<StableMint[]>([]);
  const [flows, setFlows] = useState<Flow[]>([]);
  const [reserves, setReserves] = useState<Reserve[]>([]);
  const [perps, setPerps] = useState<Perp[]>([]);
  const [vnBoard, setVnBoard] = useState<VnBoard | null>(null);
  const [themePref, setThemePref] = useState<ThemePref>(() => loadThemePref());
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [alertRules, setAlertRules] = useState<AlertRule[]>(() => loadAlerts());
  const [alertHistory, setAlertHistory] = useState<FiredAlert[]>([]);
  const [alertsOpen, setAlertsOpen] = useState(false);
  const [dismissedToasts, setDismissedToasts] = useState<Set<string>>(new Set());
  const [tvMode, setTvMode] = useState(false);

  const onChangeAlertRules = (next: AlertRule[]) => {
    setAlertRules(next);
    saveAlerts(next);
  };

  const fireAlert = (rule: AlertRule, message: string) => {
    const fired: FiredAlert = {
      id: `${rule.id}-${Date.now()}`,
      ruleId: rule.id,
      message,
      ts: Date.now(),
    };
    setAlertHistory((prev) => [fired, ...prev].slice(0, 50));
    setAlertRules((prev) => {
      const next = prev.map((r) => (r.id === rule.id ? { ...r, lastFiredAt: Date.now() } : r));
      saveAlerts(next);
      return next;
    });
    beep();
    if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
      try {
        new Notification('LiveBoard alert', { body: message });
      } catch {
        /* bỏ qua */
      }
    }
  };

  // Buffer -> store, tối đa ~8 lần/giây thay vì mỗi message.
  useEffect(() => startPump(), []);

  // Giá tham chiếu 7d..1y cho toàn board. Backend crawl một lần/ngày nên khi đã
  // có dữ liệu thì hỏi lại rất thưa; lúc chưa sẵn sàng (cold start, Render ngủ)
  // thì hỏi lại sớm để chip hiện số thay vì "—".
  useEffect(() => {
    let stopped = false;
    let timer = 0;
    const load = async () => {
      try {
        const snap = await fetchPerformance();
        if (stopped) return;
        setPerformance(snap.refs ?? {}, snap.periods ?? [], !!snap.ready);
        timer = window.setTimeout(load, snap.ready ? 10 * 60_000 : 20_000);
      } catch {
        if (!stopped) timer = window.setTimeout(load, 30_000);
      }
    };
    void load();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, []);

  // Phím tắt toàn cục: Ctrl/Cmd+K bật palette; 1–6 đổi interval khi không
  // đang gõ vào input nào (tránh cướp phím khỏi ô tìm kiếm).
  useEffect(() => {
    const intervals = ['1m', '5m', '15m', '1h', '4h', '1d'];
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setPaletteOpen((v) => !v);
        return;
      }
      const target = e.target as HTMLElement | null;
      const typing = !!target && (
        target.tagName === 'INPUT' ||
        target.tagName === 'TEXTAREA' ||
        target.tagName === 'SELECT' ||
        target.isContentEditable
      );
      if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
      const idx = Number(e.key) - 1;
      if (idx >= 0 && idx < intervals.length) selectInterval(intervals[idx]);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Deep-link: ?symbol=BTCUSDT&iv=1h&view=onchain — mở link là vào đúng trạng thái.
  useEffect(() => {
    const p = new URLSearchParams(window.location.search);
    const sym = p.get('symbol')?.toUpperCase();
    const iv = p.get('iv');
    if (sym && /^[A-Z0-9]{3,20}$/.test(sym)) selectSymbol(sym);
    if (iv && ['1m', '5m', '15m', '1h', '4h', '1d'].includes(iv)) selectInterval(iv);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const p = new URLSearchParams(window.location.search);
    p.set('symbol', symbol);
    p.set('iv', interval);
    if (view !== 'market') p.set('view', view);
    else p.delete('view');
    window.history.replaceState(null, '', `${window.location.pathname}?${p.toString()}`);
  }, [symbol, interval, view]);

  useEffect(() => {
    const onPop = () => {
      const p = new URLSearchParams(window.location.search);
      const sym = p.get('symbol')?.toUpperCase();
      const iv = p.get('iv');
      if (sym) selectSymbol(sym);
      if (iv && ['1m', '5m', '15m', '1h', '4h', '1d'].includes(iv)) selectInterval(iv);
      setView(parseView(p.get('view')));
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);

  useEffect(() => {
    connRef.current = connect({
      onSnapshot: (list) => {
        replaceTickers(list);
        setError(null);
      },
      onTickers: (list) => {
        for (const t of list) setTicker(t as Omit<Ticker, 'prev' | 'seq'>);
      },
      onKline: (candle, sym, iv) => {
        const s = market.getState();
        if (s.symbol === sym && s.interval === iv) pushCandle(candle);
      },
      onBook: (sym, bids, asks) => {
        if (market.getState().symbol === sym) setBook(bids, asks);
      },
      onTrade: (sym, trade) => {
        if (market.getState().symbol !== sym) return;
        pushTrade(trade);
        setLast(trade.price, market.getState().chg);
      },
      onStatus: setStatus,
      onChainStats: (s) => setStats((prev) => ({ ...prev, [s.chain]: s })),
      onWhale: (w) => setWhales((prev) => [w, ...prev].slice(0, 80)),
      onWhaleList: (list) => setWhales(list.slice(0, 80)),
      onChainHealth: (list) =>
        setHealth(Object.fromEntries(list.map((c) => [c.chain, c] as const))),
      onStableSupply: (s) => setStable((prev) => ({ ...prev, [s.symbol]: s })),
      onStableMint: (m) =>
        setMints((prev) =>
          prev.some((x) => x.symbol === m.symbol && x.ts === m.ts && x.amount === m.amount)
            ? prev
            : [m, ...prev].slice(0, 40),
        ),
      onReserves: (list) => setReserves(list),
      onPerpList: (list) => setPerps(list),
      onVnBoard: (b) => setVnBoard(b),
      onStableList: (coins, list) => {
        setStable(Object.fromEntries(coins.map((c) => [c.symbol, c] as const)));
        setMints(list.slice(0, 40));
      },
    });

    return () => {
      connRef.current?.close();
      connRef.current = null;
    };
  }, []);

  useEffect(() => {
    resetFocus();
    connRef.current?.focus(symbol, interval);

    let cancelled = false;
    setError(null);

    fetchKlines(symbol, interval)
      .then((list) => {
        if (!cancelled) seedCandles(list);
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        // Production: không lộ chi tiết upstream cho người dùng cuối.
        setError(
          import.meta.env.DEV
            ? `Không tải được nến ${symbol}: ${String(err)}`
            : `Chưa tải được nến ${symbol} — đang thử lại.`,
        );
      });

    return () => {
      cancelled = true;
    };
  }, [symbol, interval]);

  // TV mode: fullscreen + tự xoay top symbol. Esc của trình duyệt thoát
  // fullscreen thì tắt luôn trạng thái TV để UI không lệch với thực tế.
  useEffect(() => {
    const onFs = () => {
      if (!document.fullscreenElement) setTvMode(false);
    };
    document.addEventListener('fullscreenchange', onFs);
    return () => document.removeEventListener('fullscreenchange', onFs);
  }, []);

  useEffect(() => {
    if (!tvMode) return;
    const id = window.setInterval(() => {
      const st = market.getState();
      const top = [...st.tickers.values()]
        .sort((a, b) => b.quoteVol - a.quoteVol)
        .slice(0, 10)
        .map((t) => t.sym);
      if (!top.length) return;
      const idx = top.indexOf(st.symbol);
      selectSymbol(top[(idx + 1) % top.length]);
    }, 20_000);
    return () => window.clearInterval(id);
  }, [tvMode]);

  const toggleTv = () => {
    if (!tvMode) {
      setTvMode(true);
      document.documentElement.requestFullscreen?.().catch(() => {
        /* không xin được fullscreen (iframe/block) thì vẫn chạy rotate + ẩn panel */
      });
    } else {
      setTvMode(false);
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    }
  };

  // Theme: áp lựa chọn; system thì nghe thay đổi của hệ điều hành.
  useEffect(() => {
    applyTheme(themePref);
    saveThemePref(themePref);
    if (themePref !== 'system') return;
    return onSystemThemeChange(() => applyTheme('system'));
  }, [themePref]);


  // Tab Cổ phiếu VN: WS vn.board là kênh chính; REST poll làm nền khi WS gián đoạn.
  useEffect(() => {
    if (view !== 'stocks') return;
    let stopped = false;
    const load = async () => {
      try {
        const b = await fetchVnBoard();
        if (!stopped && b) setVnBoard(b);
      } catch {
        /* giữ board cũ */
      }
    };
    void load();
    const id = window.setInterval(load, 15_000);
    return () => {
      stopped = true;
      window.clearInterval(id);
    };
  }, [view]);

  // Netflow + stablecoin không có WS topic riêng cho flow (chỉ REST), nên poll
  // khi đang ở tab On-chain. Stable vẫn nhận qua WS làm kênh chính.
  useEffect(() => {
    if (view !== 'onchain') return;
    let stopped = false;
    const load = async () => {
      try {
        const [f, st, rv, pp] = await Promise.all([
          fetchFlows('eth').catch(() => null),
          fetchStableCoins().catch(() => null),
          fetchReserves().catch(() => null),
          fetchPerp().catch(() => null),
        ]);
        if (stopped) return;
        if (f) setFlows(f);
        if (rv && rv.length) setReserves(rv);
        if (pp && pp.length) setPerps(pp);
        if (st?.enabled) {
          setStable((prev) => ({ ...Object.fromEntries(st.coins.map((c) => [c.symbol, c] as const)), ...prev }));
          setMints((prev) => (prev.length ? prev : st.mints));
        }
      } catch {
        /* giữ nguyên dữ liệu cũ, nhịp sau thử lại */
      }
    };
    void load();
    const id = window.setInterval(load, 15_000);
    return () => {
      stopped = true;
      window.clearInterval(id);
    };
  }, [view]);

  // Nếu 10s mà chưa có ticker nào: gần như chắc chắn backend không tới được sàn.
  // Chỉ gợi ý `make dev-mock` khi chạy dev; production chỉ báo đang thử lại.
  useEffect(() => {
    const id = window.setTimeout(() => {
      if (status !== 'live') {
        setError(
          import.meta.env.DEV
            ? 'Chưa nhận được dữ liệu. Nếu mạng chặn Binance, chạy backend bằng `make dev-mock`.'
            : 'Chưa nhận được dữ liệu từ nguồn — đang thử lại.',
        );
      }
    }, 10_000);
    return () => window.clearTimeout(id);
  }, [status]);

  return (
    <div className={tvMode ? 'app tv' : 'app'}>
      <Header
        view={view}
        onView={setView}
        tvMode={tvMode}
        onToggleTv={toggleTv}
        alertsCount={alertRules.filter((r) => r.enabled).length}
        onOpenAlerts={() => setAlertsOpen(true)}
        themePref={themePref}
        onCycleTheme={() => setThemePref((p) => nextThemePref(p))}
      />
      <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} />
      <AlertsEngine
        rules={alertRules}
        latestWhale={whales[0] ?? null}
        latestMint={mints[0] ?? null}
        onFire={fireAlert}
      />
      <AlertsPanel
        open={alertsOpen}
        onClose={() => setAlertsOpen(false)}
        rules={alertRules}
        onChange={onChangeAlertRules}
        history={alertHistory}
      />
      <div className="toasts">
        {alertHistory
          .filter((h) => !dismissedToasts.has(h.id))
          .slice(0, 3)
          .map((h) => (
            <button
              key={h.id}
              className="toast"
              onClick={() =>
                setDismissedToasts((prev) => new Set(prev).add(h.id))
              }
              title="Bấm để tắt"
            >
              {h.message}
            </button>
          ))}
      </div>

      {error && (
        <div className="banner">
          <span>{error}</span>
          <button onClick={() => setError(null)}>đóng</button>
        </div>
      )}

      {view === 'market' ? (
        <>
          <MarketBreadth />
          <main className="main">
          <TickerWall />
          <ChartPanel />
          <div className="side">
            <OrderBook />
            <TradeTape />
          </div>
          </main>
        </>
      ) : view === 'onchain' ? (
        <main className="main onchain-main">
          <OnchainPanel
            stats={stats}
            whales={whales}
            health={health}
            stableCoins={Object.values(stable)}
            mints={mints}
            flows={flows}
            reserves={reserves}
            perps={perps}
            onPick={(sym) => {
              selectSymbol(sym + 'USDT');
              setView('market');
            }}
          />
        </main>
      ) : (
        <main className="main onchain-main">
          <VnPanel board={vnBoard} />
        </main>
      )}
    </div>
  );
}
