import { useEffect, useRef, useState } from 'react';
import {
  CandlestickSeries,
  ColorType,
  CrosshairMode,
  HistogramSeries,
  LineSeries,
  createChart,
  type CandlestickData,
  type HistogramData,
  type IChartApi,
  type ISeriesApi,
  type LineData,
  type UTCTimestamp,
} from 'lightweight-charts';
import { currentCandles, subscribeCandle, subscribeSeed } from '../runtime';
import { useMarket } from '../store';
import { dirClass, fmtPct, fmtPrice } from '../lib/format';
import { fetchKlines } from '../lib/api';
import type { Candle } from '../lib/types';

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

export function ChartPanel() {
  const boxRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const barRef = useRef<ISeriesApi<'Candlestick'> | null>(null);
  const volRef = useRef<ISeriesApi<'Histogram'> | null>(null);
  const mainLineRef = useRef<ISeriesApi<'Line'> | null>(null);
  const cmpLineRef = useRef<ISeriesApi<'Line'> | null>(null);
  const cmpCandlesRef = useRef<Candle[]>([]);
  const compareRef = useRef<string | null>(null);

  const [compareSym, setCompareSym] = useState<string>('');

  const symbol = useMarket((s) => s.symbol);
  const interval = useMarket((s) => s.interval);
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

    chart.priceScale('vol').applyOptions({ scaleMargins: { top: 0.84, bottom: 0 } });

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
    };
  }, []);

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

    const toLine = (pick: (c: Candle) => number, base: number): LineData<UTCTimestamp>[] =>
      common.map((c) => ({ time: c.time as UTCTimestamp, value: (pick(c) / base) * 100 }));

    mainLineRef.current.setData(toLine((c) => c.close, baseMain));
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
      bars.setData(list.map(toBar));
      vol.setData(list.map(toVol));
      chart.timeScale().fitContent();
      drawCompare(list);
    };

    setAll(currentCandles());

    const offSeed = subscribeSeed(setAll);
    const offCandle = subscribeCandle((c) => {
      bars.update(toBar(c));
      vol.update(toVol(c));
    });

    return () => {
      offSeed();
      offCandle();
    };
    // drawCompare ổn định theo refs nên không cần vào deps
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
