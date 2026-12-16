import { useEffect, useRef, useState } from 'react';
import {
  CandlestickSeries,
  ColorType,
  CrosshairMode,
  HistogramSeries,
  LineSeries,
  LineStyle,
  createChart,
  type CandlestickData,
  type HistogramData,
  type IChartApi,
  type ISeriesApi,
  type LineData,
  type UTCTimestamp,
} from 'lightweight-charts';
import { currentCandles, subscribeCandle, subscribeSeed } from '../runtime';
import { selectInterval, useMarket } from '../store';
import { dirClass, fmtPct, fmtPrice } from '../lib/format';
import { pctFromRef } from '../lib/perf';
import { fetchKlines } from '../lib/api';
import { bollinger, ema, macdSeries, rsiSeries, sma, toLineData, vwapSeries } from '../lib/indicators';
import type { Candle } from '../lib/types';

type PaneApi = ReturnType<IChartApi['addPane']>;

// Dùng khi backend chưa crawl xong giá tham chiếu: hiện chip rỗng thay vì nhảy layout.
const PERF_FALLBACK = [
  { key: '7d', label: '7d', days: 7 },
  { key: '30d', label: '30d', days: 30 },
  { key: '90d', label: '90d', days: 90 },
  { key: '180d', label: '180d', days: 180 },
  { key: '1y', label: '1y', days: 365 },
];

function toBar(c: Candle): CandlestickData<UTCTimestamp> {
  return {
    time: c.time as UTCTimestamp,
    open: c.open,
    high: c.high,
    low: c.low,
    close: c.close,
  };
}

function toVol(c: Candle): HistogramData<UTCTimestamp> {
  return {
    time: c.time as UTCTimestamp,
    value: c.volume,
    color: c.close >= c.open ? 'rgba(14,203,129,.35)' : 'rgba(246,70,93,.35)',
  };
}

/* ------------------------------------------------------------ indicators */

type IndKey = 'ma' | 'ema' | 'bb' | 'vwap' | 'rsi' | 'macd';

const IND_DEFS: { key: IndKey; label: string; title: string }[] = [
  { key: 'ma', label: 'MA', title: 'SMA 20 / 50 / 200' },
  { key: 'ema', label: 'EMA', title: 'EMA 20' },
  { key: 'bb', label: 'BB', title: 'Bollinger Bands 20, 2σ' },
  { key: 'vwap', label: 'VWAP', title: 'VWAP từ dữ liệu đã tải' },
  { key: 'rsi', label: 'RSI', title: 'RSI 14 (pane dưới)' },
  { key: 'macd', label: 'MACD', title: 'MACD 12,26,9 (pane dưới)' },
];

export function ChartPanel() {
  const boxRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const barRef = useRef<ISeriesApi<'Candlestick'> | null>(null);
  const volRef = useRef<ISeriesApi<'Histogram'> | null>(null);
  const mainLineRef = useRef<ISeriesApi<'Line'> | null>(null);
  const cmpLineRef = useRef<ISeriesApi<'Line'> | null>(null);
  const cmpCandlesRef = useRef<Candle[]>([]);
  const compareRef = useRef<string | null>(null);

  const candlesRef = useRef<Candle[]>([]);
  // Số nến cần zoom sau khi nạp dữ liệu cho một kỳ hạn (chip 7d/30d/…).
  const zoomBarsRef = useRef<number | null>(null);
  const ma20Ref = useRef<ISeriesApi<'Line'> | null>(null);
  const ma50Ref = useRef<ISeriesApi<'Line'> | null>(null);
  const ma200Ref = useRef<ISeriesApi<'Line'> | null>(null);
  const emaRef = useRef<ISeriesApi<'Line'> | null>(null);
  const bbMidRef = useRef<ISeriesApi<'Line'> | null>(null);
  const bbUpperRef = useRef<ISeriesApi<'Line'> | null>(null);
  const bbLowerRef = useRef<ISeriesApi<'Line'> | null>(null);
  const vwapRef = useRef<ISeriesApi<'Line'> | null>(null);
  const rsiRef = useRef<ISeriesApi<'Line'> | null>(null);
  const rsi70Ref = useRef<ISeriesApi<'Line'> | null>(null);
  const rsi30Ref = useRef<ISeriesApi<'Line'> | null>(null);
  const macdLineRef = useRef<ISeriesApi<'Line'> | null>(null);
  const macdSigRef = useRef<ISeriesApi<'Line'> | null>(null);
  const macdHistRef = useRef<ISeriesApi<'Histogram'> | null>(null);
  const rsiPaneRef = useRef<PaneApi | null>(null);
  const macdPaneRef = useRef<PaneApi | null>(null);

  const [compareSym, setCompareSym] = useState<string>('');
  const [indicators, setIndicators] = useState<Record<IndKey, boolean>>({
    ma: true,
    ema: false,
    bb: true,
    vwap: false,
    rsi: false,
    macd: false,
  });
  const indRef = useRef(indicators);
  indRef.current = indicators;

  const symbol = useMarket((s) => s.symbol);
  const interval = useMarket((s) => s.interval);
  const perfRefs = useMarket((s) => s.perfRefs);
  const perfPeriods = useMarket((s) => s.perfPeriods);
  const tickers = useMarket((s) => s.tickers);
  const t = tickers.get(symbol);

  compareRef.current = compareSym || null;

  const topOptions = [...tickers.values()]
    .filter((x) => x.sym !== symbol)
    .sort((a, b) => b.quoteVol - a.quoteVol)
    .slice(0, 15);

  useEffect(() => {
    const el = boxRef.current;
    if (!el) return;

    const light = document.documentElement.dataset.theme === 'light';
    const chart = createChart(el, {
      autoSize: true,
      layout: {
        background: { type: ColorType.Solid, color: light ? '#ffffff' : '#0b0e11' },
        textColor: light ? '#5f6f7d' : '#7d8896',
        fontSize: 11,
        attributionLogo: false,
      },
      grid: {
        vertLines: { color: light ? '#e6ebf0' : '#141a22' },
        horzLines: { color: light ? '#e6ebf0' : '#141a22' },
      },
      crosshair: {
        mode: CrosshairMode.Normal,
        vertLine: { color: light ? '#aebac5' : '#2b3543', width: 1, style: 3, labelBackgroundColor: '#1e252e' },
        horzLine: { color: light ? '#aebac5' : '#2b3543', width: 1, style: 3, labelBackgroundColor: '#1e252e' },
      },
      rightPriceScale: { borderColor: light ? '#d8e0e8' : '#1e252e' },
      timeScale: { borderColor: light ? '#d8e0e8' : '#1e252e', timeVisible: true, secondsVisible: false },
    });

    const bars = chart.addSeries(CandlestickSeries, {
      upColor: '#0ecb81',
      downColor: '#f6465d',
      borderVisible: false,
      wickUpColor: '#0ecb81',
      wickDownColor: '#f6465d',
      priceLineVisible: false,
    });

    const vol = chart.addSeries(HistogramSeries, {
      priceScaleId: 'vol',
      priceFormat: { type: 'volume' },
      priceLineVisible: false,
      lastValueVisible: false,
    });

    chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.88, bottom: 0 } });

    chartRef.current = chart;
    barRef.current = bars;
    volRef.current = vol;

    const observer = new MutationObserver(() => {
      const l = document.documentElement.dataset.theme === 'light';
      chart.applyOptions({
        layout: {
          background: { type: ColorType.Solid, color: l ? '#ffffff' : '#0b0e11' },
          textColor: l ? '#5f6f7d' : '#7d8896',
        },
        grid: {
          vertLines: { color: l ? '#e6ebf0' : '#141a22' },
          horzLines: { color: l ? '#e6ebf0' : '#141a22' },
        },
      });
    });
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });

    return () => {
      observer.disconnect();
      chart.remove();
      chartRef.current = null;
      barRef.current = null;
      volRef.current = null;
      mainLineRef.current = null;
      cmpLineRef.current = null;
      // Series/pane thuộc chart vừa bị destroy: giữ ref lại sẽ khiến lần mount
      // sau dùng object chết (paneIndex() = -1 → assert ở removePane).
      ma20Ref.current = null;
      ma50Ref.current = null;
      ma200Ref.current = null;
      emaRef.current = null;
      bbMidRef.current = null;
      bbUpperRef.current = null;
      bbLowerRef.current = null;
      vwapRef.current = null;
      rsiRef.current = null;
      rsi70Ref.current = null;
      rsi30Ref.current = null;
      macdLineRef.current = null;
      macdSigRef.current = null;
      macdHistRef.current = null;
      rsiPaneRef.current = null;
      macdPaneRef.current = null;
      candlesRef.current = [];
      cmpCandlesRef.current = [];
    };
  }, []);

  /* ---------------------------------------------------------- indicators */

  const applyMargins = (f: Record<IndKey, boolean>) => {
    const chart = chartRef.current;
    if (!chart) return;
    chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.88, bottom: 0 } });
    // Scale của series nến không nhất thiết là 'right' trong v5 — lấy qua series.
    barRef.current?.priceScale().applyOptions({
      scaleMargins: { top: 0.08, bottom: 0.14 },
    });
    void f;
  };

  const recomputeIndicators = () => {
    const chart = chartRef.current;
    const candles = candlesRef.current;
    if (!chart || candles.length < 2) return;
    const f = indRef.current;
    const closes = candles.map((c) => c.close);

    const remove = (ref: { current: ISeriesApi<'Line'> | ISeriesApi<'Histogram'> | null }) => {
      if (ref.current) {
        chart.removeSeries(ref.current);
        ref.current = null;
      }
    };
    const ensureLine = (
      ref: { current: ISeriesApi<'Line'> | null },
      opts: Parameters<IChartApi['addSeries']>[1],
    ): ISeriesApi<'Line'> => {
      if (!ref.current) ref.current = chart.addSeries(LineSeries, opts);
      return ref.current;
    };
    // Chart tự xoá pane ngay khi series cuối cùng của pane bị removeSeries
    // (_private__cleanupIfPaneIsEmpty), nên ref có thể trỏ tới pane đã chết.
    // Luôn đối chiếu với chart.panes() thay vì tin vào paneIndex() cũ: index
    // đó sẽ là -1 và v5 assert "Invalid pane index".
    const paneAlive = (ref: { current: PaneApi | null }): ref is { current: PaneApi } =>
      ref.current !== null && chart.panes().includes(ref.current);

    const ensurePane = (ref: { current: PaneApi | null }): PaneApi => {
      if (!paneAlive(ref)) ref.current = null;
      if (!ref.current) {
        ref.current = chart.addPane();
        chart.panes()[0]?.setStretchFactor(3);
        ref.current.setStretchFactor(1);
      }
      return ref.current;
    };
    const removePane = (ref: { current: PaneApi | null }) => {
      if (!ref.current) return;
      const index = chart.panes().indexOf(ref.current);
      // index < 0: pane đã bị xoá tự động cùng series cuối, không cần làm gì.
      if (index >= 0) chart.removePane(index);
      ref.current = null;
    };
    const ensureLineInPane = (
      pane: PaneApi,
      ref: { current: ISeriesApi<'Line'> | null },
      opts: Parameters<PaneApi['addSeries']>[1],
    ): ISeriesApi<'Line'> => {
      if (!ref.current) ref.current = pane.addSeries(LineSeries, opts);
      return ref.current;
    };

    if (f.ma) {
      ensureLine(ma20Ref, { color: '#f0b90b', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLine(ma50Ref, { color: '#5aa9e6', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLine(ma200Ref, { color: '#b48ce6', lineWidth: 2, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ma20Ref.current?.setData(toLineData(candles, sma(closes, 20)));
      ma50Ref.current?.setData(toLineData(candles, sma(closes, 50)));
      ma200Ref.current?.setData(toLineData(candles, sma(closes, 200)));
    } else {
      remove(ma20Ref); remove(ma50Ref); remove(ma200Ref);
    }

    if (f.ema) {
      ensureLine(emaRef, { color: '#ff8c42', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      emaRef.current?.setData(toLineData(candles, ema(closes, 20)));
    } else {
      remove(emaRef);
    }

    if (f.bb) {
      ensureLine(bbMidRef, { color: 'rgba(150,160,175,0.8)', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLine(bbUpperRef, { color: 'rgba(14,203,129,0.7)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLine(bbLowerRef, { color: 'rgba(246,70,93,0.7)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      const bb = bollinger(closes);
      bbMidRef.current?.setData(toLineData(candles, bb.mid));
      bbUpperRef.current?.setData(toLineData(candles, bb.upper));
      bbLowerRef.current?.setData(toLineData(candles, bb.lower));
    } else {
      remove(bbMidRef); remove(bbUpperRef); remove(bbLowerRef);
    }

    if (f.vwap) {
      ensureLine(vwapRef, { color: '#e6e6e6', lineWidth: 2, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      vwapRef.current?.setData(toLineData(candles, vwapSeries(candles)));
    } else {
      remove(vwapRef);
    }

    if (f.rsi) {
      const pane = ensurePane(rsiPaneRef);
      ensureLineInPane(pane, rsiRef, { color: '#b48ce6', lineWidth: 2, priceFormat: { type: 'price', precision: 0, minMove: 1 }, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLineInPane(pane, rsi70Ref, { color: 'rgba(246,70,93,0.6)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLineInPane(pane, rsi30Ref, { color: 'rgba(14,203,129,0.6)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      rsiRef.current?.setData(toLineData(candles, rsiSeries(closes)));
      const band = (v: number): LineData<UTCTimestamp>[] => [
        { time: candles[0].time as UTCTimestamp, value: v },
        { time: candles[candles.length - 1].time as UTCTimestamp, value: v },
      ];
      rsi70Ref.current?.setData(band(70));
      rsi30Ref.current?.setData(band(30));
    } else {
      remove(rsiRef); remove(rsi70Ref); remove(rsi30Ref);
      removePane(rsiPaneRef);
    }

    if (f.macd) {
      const pane = ensurePane(macdPaneRef);
      if (!macdHistRef.current) {
        macdHistRef.current = pane.addSeries(HistogramSeries, { priceLineVisible: false, lastValueVisible: false });
      }
      ensureLineInPane(pane, macdLineRef, { color: '#5aa9e6', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      ensureLineInPane(pane, macdSigRef, { color: '#f0b90b', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false });
      const { line, signal, hist } = macdSeries(closes);
      macdLineRef.current?.setData(toLineData(candles, line));
      macdSigRef.current?.setData(toLineData(candles, signal));
      const histData: HistogramData<UTCTimestamp>[] = [];
      for (let i = 0; i < candles.length; i++) {
        if (hist[i] !== null) {
          histData.push({
            time: candles[i].time as UTCTimestamp,
            value: hist[i] as number,
            color: (hist[i] as number) >= 0 ? 'rgba(14,203,129,.5)' : 'rgba(246,70,93,.5)',
          });
        }
      }
      macdHistRef.current!.setData(histData);
    } else {
      remove(macdHistRef); remove(macdLineRef); remove(macdSigRef);
      removePane(macdPaneRef);
    }

    applyMargins(f);
  };

  useEffect(() => {
    recomputeIndicators();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [indicators]);

  // Vẽ 2 đường normalize % trên price scale 'compare' (bên trái, gốc = 100 tại
  // nến chung đầu tiên). Nến chính giữ nguyên giá thật ở scale phải.
  const drawCompare = (main: Candle[]) => {
    const chart = chartRef.current;
    const cmp = cmpCandlesRef.current;
    if (!chart || !compareRef.current || cmp.length < 2 || main.length < 2) return;

    if (!mainLineRef.current || !cmpLineRef.current) {
      mainLineRef.current = chart.addSeries(LineSeries, {
        priceScaleId: 'compare',
        color: '#f0b90b',
        lineWidth: 2,
        priceLineVisible: false,
        lastValueVisible: false,
        crosshairMarkerVisible: false,
      });
      cmpLineRef.current = chart.addSeries(LineSeries, {
        priceScaleId: 'compare',
        color: '#5aa9e6',
        lineWidth: 2,
        priceLineVisible: false,
        lastValueVisible: false,
        crosshairMarkerVisible: false,
      });
      chart.priceScale('compare').applyOptions({
        scaleMargins: { top: 0.08, bottom: 0.22 },
        borderColor: '#1e252e',
      });
    }

    const cmpByTime = new Map(cmp.map((c) => [c.time, c.close]));
    const common = main.filter((c) => cmpByTime.has(c.time));
    if (common.length < 2) return;
    const baseMain = common[0].close;
    const baseCmp = cmpByTime.get(common[0].time);
    if (!baseMain || !baseCmp) return;

    const toLineCmp = (pick: (c: Candle) => number, base: number): LineData<UTCTimestamp>[] =>
      common.map((c) => ({ time: c.time as UTCTimestamp, value: (pick(c) / base) * 100 }));

    mainLineRef.current.setData(toLineCmp((c) => c.close, baseMain));
    cmpLineRef.current.setData(
      common.map((c) => ({
        time: c.time as UTCTimestamp,
        value: (cmpByTime.get(c.time) as number) / baseCmp * 100,
      })),
    );
  };

  const clearCompare = () => {
    const chart = chartRef.current;
    if (!chart) return;
    if (mainLineRef.current) {
      chart.removeSeries(mainLineRef.current);
      mainLineRef.current = null;
    }
    if (cmpLineRef.current) {
      chart.removeSeries(cmpLineRef.current);
      cmpLineRef.current = null;
    }
    cmpCandlesRef.current = [];
  };

  useEffect(() => {
    const bars = barRef.current;
    const vol = volRef.current;
    const chart = chartRef.current;
    if (!bars || !vol || !chart) return;

    const setAll = (list: Candle[]) => {
      candlesRef.current = list;
      bars.setData(list.map(toBar));
      vol.setData(list.map(toVol));

      // Chip kỳ hạn: vẽ đúng vùng nến của kỳ hạn đó thay vì toàn bộ 400 nến.
      const bars_ = zoomBarsRef.current;
      if (bars_ && list.length > 2) {
        zoomBarsRef.current = null;
        const from = Math.max(0, list.length - bars_ - 1);
        chart.timeScale().setVisibleLogicalRange({ from, to: list.length + 1 });
      } else {
        chart.timeScale().fitContent();
      }
      drawCompare(list);
      recomputeIndicators();
    };

    setAll(currentCandles());

    const offSeed = subscribeSeed(setAll);
    const offCandle = subscribeCandle((c) => {
      bars.update(toBar(c));
      vol.update(toVol(c));
      const arr = candlesRef.current;
      const last = arr[arr.length - 1];
      if (last && last.time === c.time) arr[arr.length - 1] = c;
      else if (!last || c.time > last.time) arr.push(c);
      recomputeIndicators();
    });

    return () => {
      offSeed();
      offCandle();
    };
    // drawCompare/recomputeIndicators ổn định theo refs nên không cần vào deps
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Tải nến của symbol so sánh (cùng interval) + poll 30s vì compare không có
  // WS focus riêng — backend đã cache klines 10s nên chi phí thấp.
  useEffect(() => {
    if (!compareSym) {
      clearCompare();
      return;
    }
    let stopped = false;
    const load = async () => {
      try {
        const list = await fetchKlines(compareSym, interval, 400);
        if (stopped) return;
        cmpCandlesRef.current = list;
        drawCompare(currentCandles());
      } catch {
        /* giữ đường cũ đến nhịp poll sau */
      }
    };
    void load();
    const id = window.setInterval(load, 30_000);
    return () => {
      stopped = true;
      window.clearInterval(id);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [compareSym, interval, symbol]);

  // Chip kỳ hạn: chuyển chart sang nến ngày và zoom đúng số nến của kỳ hạn.
  const pickPeriod = (days: number) => {
    if (interval === '1d') {
      const chart = chartRef.current;
      const list = candlesRef.current;
      if (chart && list.length > 2) {
        const from = Math.max(0, list.length - days - 1);
        chart.timeScale().setVisibleLogicalRange({ from, to: list.length + 1 });
      }
      return;
    }
    zoomBarsRef.current = days;
    selectInterval('1d');
  };

  return (
    <section className="panel chart">
      <div className="panel-head">
        <div className="chart-title">
          <h2>
            {symbol}
            <em>· {interval}</em>
          </h2>
          <span className="chart-price">{fmtPrice(t?.last ?? 0)}</span>
          <span className={dirClass(t?.chg ?? 0)}>{fmtPct(t?.chg ?? 0)}</span>

          <div className="perf-chips" aria-label="Hiệu suất theo kỳ hạn">
            {(perfPeriods.length > 0 ? perfPeriods : PERF_FALLBACK).map((p) => {
              const pct = pctFromRef(t, perfRefs[symbol]?.[p.key]);
              return (
                <button
                  key={p.key}
                  className={`perf-chip ${pct === null ? 'empty' : dirClass(pct)}`}
                  title={
                    pct === null
                      ? `${symbol} chưa đủ lịch sử cho ${p.label}`
                      : `So với close ${p.days} ngày trước (nến ngày UTC)`
                  }
                  onClick={() => pickPeriod(p.days)}
                >
                  <em>{p.label}</em>
                  {pct === null ? ' —' : ` ${fmtPct(pct)}`}
                </button>
              );
            })}
          </div>
        </div>

        <div className="ind-toggles" aria-label="Chỉ báo trên chart">
          {IND_DEFS.map((d) => (
            <button
              key={d.key}
              className={indicators[d.key] ? 'ind-chip active' : 'ind-chip'}
              title={d.title}
              aria-pressed={indicators[d.key]}
              onClick={() => setIndicators((prev) => ({ ...prev, [d.key]: !prev[d.key] }))}
            >
              {d.label}
            </button>
          ))}
        </div>

        <div className="chart-compare">
          {compareSym && (
            <span className="cmp-legend">
              <i className="main" /> {symbol} (%)
              <i className="cmp" /> {compareSym.replace(/USDT$/, '')} (%)
            </span>
          )}
          <label className="muted" htmlFor="cmp-select">
            So sánh
          </label>
          <select
            id="cmp-select"
            className="cmp-select"
            value={compareSym}
            onChange={(e) => setCompareSym(e.target.value)}
          >
            <option value="">Tắt</option>
            {topOptions.map((x) => (
              <option key={x.sym} value={x.sym}>
                {x.base}
              </option>
            ))}
            {compareSym && !topOptions.some((x) => x.sym === compareSym) && (
              <option value={compareSym}>{compareSym.replace(/USDT$/, '')}</option>
            )}
          </select>
        </div>
      </div>
      <div className="chart-box" ref={boxRef} />
    </section>
  );
}
