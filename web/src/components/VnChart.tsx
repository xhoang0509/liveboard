import { useEffect, useRef, useState } from 'react';
import {
  CandlestickSeries,
  ColorType,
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
import { fetchVnBars } from '../lib/api';
import { bollinger, ema, macdSeries, rsiSeries, sma, toLineData, vwapSeries } from '../lib/indicators';
import type { Candle } from '../lib/types';

type PaneApi = ReturnType<IChartApi['addPane']>;
type IndKey = 'ma' | 'ema' | 'bb' | 'vwap' | 'rsi' | 'macd';

const RESOLUTIONS: { key: string; label: string; title: string }[] = [
  { key: 'D', label: 'Ngày', title: 'Nến ngày' },
  { key: '60', label: '1H', title: 'Nến 1 giờ' },
  { key: '15', label: '15m', title: 'Nến 15 phút' },
  { key: '5', label: '5m', title: 'Nến 5 phút' },
  { key: '1', label: '1m', title: 'Nến 1 phút' },
];

const IND_DEFS: { key: IndKey; label: string; title: string }[] = [
  { key: 'ma', label: 'MA', title: 'SMA 20 / 50 / 200' },
  { key: 'ema', label: 'EMA', title: 'EMA 20' },
  { key: 'bb', label: 'BB', title: 'Bollinger Bands 20, 2σ' },
  { key: 'vwap', label: 'VWAP', title: 'VWAP từ dữ liệu đã tải' },
  { key: 'rsi', label: 'RSI', title: 'RSI 14 (pane dưới)' },
  { key: 'macd', label: 'MACD', title: 'MACD 12,26,9 (pane dưới)' },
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

/** Chart chứng khoán VN: nến VNDirect + bộ indicator dùng chung với chart crypto. */
export function VnChart({ symbol }: { symbol: string }) {
  const boxRef = useRef<HTMLDivElement>(null);
  const chartRef = useRef<IChartApi | null>(null);
  const barRef = useRef<ISeriesApi<'Candlestick'> | null>(null);
  const volRef = useRef<ISeriesApi<'Histogram'> | null>(null);
  const candlesRef = useRef<Candle[]>([]);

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

  const [resolution, setResolution] = useState('D');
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
      priceFormat: { type: 'price', precision: 2, minMove: 0.01 },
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
    };
  }, []);

  const recompute = () => {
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
      pane?: PaneApi,
    ): ISeriesApi<'Line'> => {
      if (!ref.current) {
        ref.current = pane ? pane.addSeries(LineSeries, opts) : chart.addSeries(LineSeries, opts);
      }
      return ref.current;
    };
    const ensurePane = (ref: { current: PaneApi | null }): PaneApi => {
      if (!ref.current) {
        ref.current = chart.addPane();
        chart.panes()[0]?.setStretchFactor(3);
        ref.current.setStretchFactor(1);
      }
      return ref.current;
    };
    const removePane = (ref: { current: PaneApi | null }) => {
      if (ref.current) {
        chart.removePane(ref.current.paneIndex());
        ref.current = null;
      }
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
      ensureLine(rsiRef, { color: '#b48ce6', lineWidth: 2, priceFormat: { type: 'price', precision: 0, minMove: 1 }, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false }, pane);
      ensureLine(rsi70Ref, { color: 'rgba(246,70,93,0.6)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false }, pane);
      ensureLine(rsi30Ref, { color: 'rgba(14,203,129,0.6)', lineWidth: 1, lineStyle: LineStyle.Dashed, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false }, pane);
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
      ensureLine(macdLineRef, { color: '#5aa9e6', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false }, pane);
      ensureLine(macdSigRef, { color: '#f0b90b', lineWidth: 1, priceLineVisible: false, lastValueVisible: false, crosshairMarkerVisible: false }, pane);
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
  };

  useEffect(() => {
    recompute();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [indicators]);

  useEffect(() => {
    let stopped = false;
    (async () => {
      try {
        const bars = await fetchVnBars(symbol, resolution);
        if (stopped) return;
        const candles: Candle[] = bars.map((b) => ({
          time: Math.floor(b.ts / 1000),
          open: b.open,
          high: b.high,
          low: b.low,
          close: b.close,
          volume: b.volume,
        }));
        candlesRef.current = candles;
        barRef.current?.setData(candles.map(toBar));
        volRef.current?.setData(candles.map(toVol));
        chartRef.current?.timeScale().fitContent();
        recompute();
      } catch {
        /* giữ dữ liệu cũ */
      }
    })();
    return () => {
      stopped = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [symbol, resolution]);

  return (
    <div className="vn-chart">
      <div className="vn-chart-head">
        <b>{symbol}</b>
        <span className="muted">nghìn đồng · VNDirect</span>
        <span className="vn-res">
          {RESOLUTIONS.map((r) => (
            <button
              key={r.key}
              className={resolution === r.key ? 'ind-chip active' : 'ind-chip'}
              title={r.title}
              onClick={() => setResolution(r.key)}
            >
              {r.label}
            </button>
          ))}
        </span>
        <span className="ind-toggles">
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
        </span>
      </div>
      <div className="vn-chart-box" ref={boxRef} />
    </div>
  );
}
