import { useMemo } from 'react';
import { fmtPrice } from '../lib/format';
import type { BtcMetrics } from '../lib/types';

function usd(n: number): string {
  if (n >= 1e9) return '$' + (n / 1e9).toFixed(2) + 'B';
  if (n >= 1e6) return '$' + (n / 1e6).toFixed(1) + 'M';
  if (n >= 1e3) return '$' + (n / 1e3).toFixed(1) + 'K';
  return '$' + n.toFixed(0);
}

function ago(ts: number): string {
  const s = Math.max(0, (Date.now() - ts) / 1000);
  if (s < 60) return Math.floor(s) + 's';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  return Math.floor(s / 3600) + 'h';
}

function zone(score: number): { text: string; cls: string } {
  if (score >= 75) return { text: 'Rẻ — tích lũy mạnh', cls: 'cheap' };
  if (score >= 60) return { text: 'Hời — mua nhiều hơn thường lệ', cls: 'good' };
  if (score >= 40) return { text: 'Bình thường — mua đều', cls: 'mid' };
  return { text: 'Đắt — mua ít, không bỏ nhịp', cls: 'hot' };
}

function fmtMult(m: number): string {
  return (Number.isInteger(m) ? String(m) : m.toFixed(1)) + '×';
}

function LogChart({ m }: { m: BtcMetrics }) {
  const { paths, band } = useMemo(() => {
    const s = m.series;
    if (!s.length) return { paths: '', band: '' };
    const W = 800;
    const H = 280;
    const padL = 6;
    const padR = 6;
    const padT = 12;
    const padB = 20;
    let lo = Infinity;
    let hi = -Infinity;
    for (const p of s) {
      lo = Math.min(lo, Math.log(Math.max(p.lower, 1)));
      hi = Math.max(hi, Math.log(Math.max(p.upper, 1)));
    }
    if (!isFinite(lo) || !isFinite(hi) || hi <= lo) return { paths: '', band: '' };
    const x = (i: number) => padL + (i / Math.max(1, s.length - 1)) * (W - padL - padR);
    const y = (v: number) => padT + (1 - (Math.log(Math.max(v, 1)) - lo) / (hi - lo)) * (H - padT - padB);
    const line = (pick: (p: (typeof s)[number]) => number) =>
      s.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)},${y(pick(p)).toFixed(1)}`).join(' ');
    const bandPath =
      s.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(i).toFixed(1)},${y(p.upper).toFixed(1)}`).join(' ') +
      ' ' +
      [...s].reverse().map((p, ri) => {
        const i = s.length - 1 - ri;
        return `L${x(i).toFixed(1)},${y(p.lower).toFixed(1)}`;
      }).join(' ') +
      ' Z';
    return { paths: line((p) => p.close) + '|' + line((p) => p.reg), band: bandPath };
  }, [m.series]);

  const [closePath, regPath] = paths.split('|');
  if (!closePath) return <div className="oc-empty">Chưa đủ dữ liệu biểu đồ.</div>;

  return (
    <svg className="accum-chart" viewBox="0 0 800 280" preserveAspectRatio="none" role="img">
      <path d={band} fill="rgba(240,185,11,0.07)" stroke="none" />
      <path d={regPath} fill="none" stroke="#55606d" strokeWidth="1.5" strokeDasharray="5 4" />
      <path d={closePath} fill="none" stroke="#f0b90b" strokeWidth="2" />
    </svg>
  );
}

export function AccumPanel({ metrics }: { metrics: BtcMetrics | null }) {
  if (!metrics) {
    return (
      <div className="onchain">
        <div className="oc-empty">
          Đang tải dữ liệu 5 năm… (backend lấy ~285 nến tuần + 1000 nến ngày rồi tính indicator; các lần sau
          đọc từ SQLite nên gần như tức thì)
        </div>
      </div>
    );
  }

  const m = metrics;
  const z = zone(m.score);
  const vs200Pct = (m.vs200WMA - 1) * 100;

  return (
    <div className="onchain accum">
      <section className="oc-card accum-score">
        <div className="oc-card-head">
          <span className="oc-sym">BTC TÍCH SẢN</span>
          <span className="oc-price">{fmtPrice(m.price)}</span>
          <span className={`accum-zone ${z.cls}`}>{z.text}</span>
          <span className="accum-mult" title="Hệ số nhân số tiền mua của kỳ này so với mức cơ bản">
            Tuần này mua {fmtMult(m.multiplier)}
          </span>
        </div>

        <div className="accum-gauge" title={`Accumulation Score ${m.score}/${m.scoreMax} (chuẩn hoá 100)`}>
          <div className="accum-gauge-fill" style={{ left: `${Math.max(0, Math.min(100, m.score))}%` }} />
        </div>
        <div className="accum-gauge-scale muted">
          <span>0 đắt nhất</span>
          <b>
            Điểm tích lũy {m.score}
            <span className="muted"> /100</span>
          </b>
          <span>100 rẻ nhất</span>
        </div>

        <div className="oc-metrics accum-metrics">
          <div>
            <label title="Giá ÷ trung bình 200 ngày. <0.8 là rẻ so với lịch sử gần">Mayer Multiple</label>
            <b>
              {m.mayerMultiple.toFixed(2)}
              {m.mayerApprox ? <span className="muted"> ~</span> : ''}
            </b>
          </div>
          <div>
            <label title="Giá so với MA200 tuần. Dưới 1.0 là vùng hiếm trong lịch sử">vs 200W MA</label>
            <b className={vs200Pct < 0 ? 'up' : 'down'}>
              {vs200Pct >= 0 ? '+' : ''}
              {vs200Pct.toFixed(1)}%
            </b>
          </div>
          <div>
            <label>Giảm từ đỉnh ATH</label>
            <b>
              −{m.drawdownAthPct.toFixed(1)}%
              <span className="muted"> (ATH {usd(m.ath)})</span>
            </b>
          </div>
          <div>
            <label title="Z của log giá so với đường hồi quy log toàn lịch sử. Âm = rẻ so với trend">Log Z</label>
            <b className={m.logZ < 0 ? 'up' : 'down'}>
              {m.logZ >= 0 ? '+' : ''}
              {m.logZ.toFixed(2)}
            </b>
          </div>
          {m.puell !== undefined && (
            <div>
              <label title="Doanh thu thợ đào ÷ trung bình 365 ngày. <0.5 là thợ đào capitulation">Puell</label>
              <b>{m.puell.toFixed(2)}</b>
            </div>
          )}
          <div>
            <label>Dữ liệu</label>
            <b>
              {m.weeklyCount} tuần
              <span className="muted"> · cập nhật {ago(m.ts)} trước</span>
            </b>
          </div>
        </div>
      </section>

      <section className="oc-feed accum-chart-card">
        <div className="oc-feed-head">
          <h3>Giá theo hồi quy log (5 năm)</h3>
          <span className="muted">
            <i className="legend-line gold" /> giá đóng tuần · <i className="legend-line dashed" /> trend log ·
            dải mờ ±2σ
          </span>
        </div>
        <LogChart m={m} />
      </section>

      <p className="oc-note">
        Hệ thống tích sản: mua đều mỗi kỳ, không bỏ nhịp nào. Vùng rẻ tự động mua 2–3× mức cơ bản, vùng đắt
        mua 0.5× để dành tiền cho nhịp giảm. Điểm số chỉ là công cụ kỷ luật — quá khứ không đảm bảo tương
        lai, chỉ dùng tiền nhàn rỗi và không dùng đòn bẩy. Mayer{~m.mayerApprox ? ' đang tính xấp xỉ từ nến tuần' : ''} dùng MA200 ngày.
      </p>
    </div>
  );
}
