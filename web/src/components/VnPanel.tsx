import { useEffect, useMemo, useState } from 'react';
import { Search } from 'lucide-react';
import { VnChart } from './VnChart';
import { fetchVnProfile, fetchVnQuote, searchVn } from '../lib/api';
import type { VnBoard, VnProfile, VnRow, VnSearchResult } from '../lib/types';

const SESSION_LABELS: Record<string, string> = {
  pre: 'Trước giờ mở cửa',
  ato: 'Khớp lệnh ATO',
  trading: 'Đang giao dịch',
  lunch: 'Nghỉ trưa',
  atc: 'Khớp lệnh ATC',
  closed: 'Đóng cửa',
};

function fmtPrice(thousand: number): string {
  return Math.round(thousand * 1000).toLocaleString('en-US');
}

function fmtVol(n: number): string {
  if (n >= 1e6) return (n / 1e6).toFixed(2) + 'M';
  if (n >= 1e3) return (n / 1e3).toFixed(1) + 'K';
  return String(Math.round(n));
}

function fmtChange(chg: number): string {
  return `${chg > 0 ? '+' : ''}${chg.toFixed(2)}%`;
}

// Quy ước màu bảng giá VN: tím = trần, xanh lá = tăng, vàng (accent) =
// tham chiếu, đỏ = giảm, xanh dương nhạt = sàn.
function rowClass(chg: number): string {
  if (chg >= 6.9) return 'ceil';
  if (chg > 0) return 'up';
  if (chg < 0) return 'down';
  return 'ref';
}

function fmtDong(v: number): string {
  return Math.round(v).toLocaleString('en-US');
}

function fmtRatio(v: number): string {
  return v.toFixed(2);
}

// Trần/sàn theo sàn: HOSE ±7%, HNX ±10%, UPCOM ±15% quanh giá tham chiếu,
// làm tròn theo tick (giá <10k: 50đ, 10–50k: 100đ, >50k: 500đ — nghìn đồng).
function bandOf(exchange: string): number {
  if (exchange === 'HNX') return 0.1;
  if (exchange === 'UPCOM') return 0.15;
  return 0.07;
}

function ceilingFloor(prevThousand: number, exchange = 'HOSE'): { ceil: number; floor: number } {
  const tick = prevThousand < 10 ? 0.05 : prevThousand < 50 ? 0.1 : 0.5;
  const band = bandOf(exchange);
  return {
    ceil: Math.floor((prevThousand * (1 + band)) / tick) * tick,
    floor: Math.ceil((prevThousand * (1 - band)) / tick) * tick,
  };
}

// Ánh xạ ngành cho cấu phần VN30 (đủ dùng để gom heatmap; phân loại chi
// tiết theo ICB để ở OC-1007 khi có nguồn fundamental).
const SECTORS: Record<string, string[]> = {
  'Ngân hàng': ['ACB', 'BID', 'CTG', 'HDB', 'MBB', 'SHB', 'SSB', 'STB', 'TCB', 'TPB', 'VCB', 'VIB'],
  'Bất động sản': ['BCM', 'VHM', 'VIC', 'VRE'],
  'Bán lẻ & tiêu dùng': ['MSN', 'MWG', 'SAB', 'VNM'],
  'Dầu khí & năng lượng': ['GAS', 'PLX', 'POW'],
  'Thép': ['HPG'],
  'Công nghệ': ['FPT'],
  'Hàng không': ['VJC'],
  'Cao su': ['GVR'],
  'Bảo hiểm': ['BVH'],
  'Chứng khoán': ['SSI'],
};

function IndexCard({ row }: { row: VnRow }) {
  return (
    <div className="oc-card vn-index-card">
      <div className="oc-card-head">
        <span className="oc-sym">{row.symbol}</span>
        <span className="oc-price">{row.close.toFixed(2)}</span>
        <span className={row.changePct >= 0 ? 'up' : 'down'}>{fmtChange(row.changePct)}</span>
      </div>
      <div className="muted vn-index-vol">KL khớp {fmtVol(row.volume)}</div>
    </div>
  );
}

export function VnPanel({ board }: { board: VnBoard | null }) {
  const [selected, setSelected] = useState('VCB');

  const sectorStats = useMemo(() => {
    const bySym = new Map((board?.stocks ?? []).map((s) => [s.symbol, s]));
    return Object.entries(SECTORS)
      .map(([name, syms]) => {
        const rows = syms.map((sym) => bySym.get(sym)).filter((r): r is VnRow => !!r);
        if (!rows.length) return null;
        const avg = rows.reduce((sum, r) => sum + r.changePct, 0) / rows.length;
        const up = rows.filter((r) => r.changePct > 0).length;
        return { name, avg, up, total: rows.length };
      })
      .filter((x): x is NonNullable<typeof x> => !!x)
      .sort((a, b) => b.avg - a.avg);
  }, [board]);

  const [q, setQ] = useState('');
  const [results, setResults] = useState<VnSearchResult[]>([]);
  const [showDrop, setShowDrop] = useState(false);
  const [searchedRow, setSearchedRow] = useState<VnRow | null>(null);
  const [selInfo, setSelInfo] = useState<{ exchange: string; description: string }>({
    exchange: 'HOSE',
    description: '',
  });
  const [profiles, setProfiles] = useState<Record<string, VnProfile>>({});
  const [profileLoading, setProfileLoading] = useState(false);

  // Hồ sơ + chỉ số cơ bản của mã đang chọn (cache theo mã ở frontend,
  // backend cache thêm 15 phút).
  useEffect(() => {
    if (!selected || profiles[selected]) return;
    let cancelled = false;
    setProfileLoading(true);
    fetchVnProfile(selected)
      .then((prof) => {
        if (!cancelled && prof) setProfiles((prev) => ({ ...prev, [selected]: prof }));
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setProfileLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // profiles[selected] là điều kiện dừng; cố ý không đưa cả object vào deps
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected]);

  // Tìm mã theo tiền tố (dchart search bao phủ HOSE/HNX/UPCOM), debounce 250ms.
  useEffect(() => {
    const query = q.trim().toUpperCase();
    if (!query) {
      setResults([]);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(() => {
      searchVn(query)
        .then((r) => {
          if (!cancelled) {
            setResults(r);
            setShowDrop(true);
          }
        })
        .catch(() => {
          if (!cancelled) setResults([]);
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [q]);

  const inBoard = !!board?.stocks.some((st) => st.symbol === selected);

  // Mã ngoài VN30: lấy giá khớp riêng qua /api/vn/quote.
  useEffect(() => {
    if (inBoard) {
      setSearchedRow(null);
      return;
    }
    let cancelled = false;
    fetchVnQuote(selected)
      .then((row) => {
        if (!cancelled) setSearchedRow(row);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [selected, inBoard]);

  const pickResult = (r: VnSearchResult) => {
    setSelected(r.symbol);
    setSelInfo({ exchange: r.exchange || 'HOSE', description: r.description || '' });
    setQ('');
    setResults([]);
    setShowDrop(false);
  };

  const pickBoard = (sym: string) => {
    setSelected(sym);
    setSelInfo({ exchange: 'HOSE', description: '' });
    setSearchedRow(null);
  };

  if (!board) {
    return (
      <div className="onchain">
        <div className="oc-empty">
          Đang tải bảng giá VN30… (backend poll VNDirect dchart; lần đầu mất vài giây)
        </div>
      </div>
    );
  }

  const selRow = board.stocks.find((s) => s.symbol === selected);
  const effRow = selRow ?? searchedRow;
  const bandPct = Math.round(bandOf(selInfo.exchange) * 100);

  // Ưu tiên trần/sàn chính thức từ Vietstock (đồng) khi hồ sơ đã tải;
  // chưa có thì tự tính từ giá tham chiếu theo biên độ sàn.
  const profForBands = profiles[selected];
  const bands =
    profForBands?.ceilingPrice !== undefined && profForBands?.floorPrice !== undefined
      ? { ceil: profForBands.ceilingPrice / 1000, floor: profForBands.floorPrice / 1000 }
      : effRow && effRow.prevClose > 0
        ? ceilingFloor(effRow.prevClose, selInfo.exchange)
        : null;
  const sessionText = SESSION_LABELS[board.session] ?? board.session;

  return (
    <div className="onchain vn">
      <div className="vn-index-strip">
        {board.indices.map((idx) => (
          <IndexCard key={idx.symbol} row={idx} />
        ))}
        <div className="oc-card vn-session-card">
          <div className="oc-card-head">
            <span className={`dot ${board.session === 'trading' || board.session === 'ato' || board.session === 'atc' ? 'live' : 'connecting'}`} />
            <span className="oc-sym">HOSE</span>
            <span className="oc-price">{sessionText}</span>
          </div>
          <div className="muted vn-index-vol">
            Nguồn VNDirect (trễ theo nến) · cập nhật {new Date(board.ts).toLocaleTimeString('vi-VN')}
            {board.health ? ` · cảnh báo: ${board.health}` : ''}
          </div>
        </div>
      </div>

      <div className="vn-sectors" title="Biến động trung bình từng ngành trong rổ VN30">
        {sectorStats.map((sec) => (
          <div className="vn-sector" key={sec.name}>
            <span className="vn-sector-name">{sec.name}</span>
            <b className={sec.avg > 0 ? 'up' : sec.avg < 0 ? 'down' : 'ref'}>
              {sec.avg > 0 ? '+' : ''}
              {sec.avg.toFixed(2)}%
            </b>
            <span className="muted">
              {sec.up}/{sec.total} mã tăng
            </span>
          </div>
        ))}
      </div>

      <div className="vn-layout">
        <section className="panel vn-board">
          <div className="panel-head">
            <h2>Bảng VN30</h2>
            <span className="muted">{board.stocks.length} mã</span>
          </div>
          <div className="vn-search">
            <Search className="vn-search-icon" size={14} aria-hidden />
            <input
              className="vn-search-input"
              value={q}
              placeholder="Tìm mã mọi sàn: VCB, GMD, HPG…"
              onChange={(e) => setQ(e.target.value)}
              onFocus={() => q.trim() && setShowDrop(true)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && results[0]) pickResult(results[0]);
                if (e.key === 'Escape') setShowDrop(false);
              }}
              aria-label="Tìm mã chứng khoán"
            />
            {showDrop && q.trim() && (
              <div className="vn-search-drop">
                {results.length === 0 && <div className="empty">Không thấy mã khớp.</div>}
                {results.map((r) => (
                  <button
                    key={r.symbol}
                    className="vn-search-item"
                    onMouseDown={(e) => {
                      e.preventDefault();
                      pickResult(r);
                    }}
                  >
                    <b>{r.symbol}</b>
                    <span className={`vn-exch exch-${r.exchange || 'HOSE'}`}>{r.exchange || 'HOSE'}</span>
                    <span className="muted vn-search-desc">{r.description}</span>
                  </button>
                ))}
              </div>
            )}
          </div>
          <div className="tr th vn-board-head">
            <span>Mã</span>
            <span className="num">Giá khớp</span>
            <span className="num">±%</span>
            <span className="num">KL</span>
          </div>
          <div className="tbody">
            {board.stocks.map((s) => (
              <button
                key={s.symbol}
                className={s.symbol === selected ? `vn-row active ${rowClass(s.changePct)}` : `vn-row ${rowClass(s.changePct)}`}
                onClick={() => pickBoard(s.symbol)}
              >
                <span className="vn-sym">{s.symbol}</span>
                <span className="num vn-price">{fmtPrice(s.close)}</span>
                <span className="num vn-chg">{fmtChange(s.changePct)}</span>
                <span className="num muted">{fmtVol(s.volume)}</span>
              </button>
            ))}
            {board.stocks.length === 0 && <div className="empty">Chưa có dữ liệu bảng giá.</div>}
          </div>
        </section>

        <section className="panel vn-center">
          <VnChart symbol={selected} />
        </section>

        <aside className="vn-side">
          <div className="oc-card">
            <div className="oc-card-head">
              <span className="oc-sym">{selected}</span>
              <span className={`vn-exch exch-${selInfo.exchange}`}>{selInfo.exchange}</span>
              {effRow && (
                <span className={effRow.changePct >= 0 ? 'up' : 'down'}>{fmtChange(effRow.changePct)}</span>
              )}
            </div>
            {selInfo.description && <div className="muted vn-desc">{selInfo.description}</div>}
            {effRow ? (
              <div className="oc-metrics vn-summary">
                <div>
                  <label>Giá khớp</label>
                  <b>{fmtPrice(effRow.close)}</b>
                </div>
                <div>
                  <label>Tham chiếu</label>
                  <b className="ref">{fmtPrice(effRow.prevClose)}</b>
                </div>
                {bands && (
                  <>
                    <div>
                      <label>Giá trần (±{bandPct}%)</label>
                      <b className="ceil">{fmtPrice(bands.ceil)}</b>
                    </div>
                    <div>
                      <label>Giá sàn (±{bandPct}%)</label>
                      <b className="floor">{fmtPrice(bands.floor)}</b>
                    </div>
                  </>
                )}
                <div>
                  <label>Khối lượng khớp</label>
                  <b>{fmtVol(effRow.volume)}</b>
                </div>
              </div>
            ) : (
              <div className="muted">Đang tải giá khớp cho {selected}…</div>
            )}
          </div>

          <div className="oc-card vn-profile">
            <div className="oc-card-head">
              <span className="oc-sym">HỒ SƠ & CHỈ SỐ CƠ BẢN</span>
            </div>
            {(() => {
              const prof = profiles[selected];
              if (!prof) {
                return (
                  <div className="muted">
                    {profileLoading ? 'Đang tải hồ sơ từ Vietstock…' : 'Chưa lấy được hồ sơ cho mã này.'}
                  </div>
                );
              }
              const rows: { label: string; value: string }[] = [];
              const push = (label: string, v: number | undefined, fmt: (n: number) => string = fmtRatio) => {
                if (v !== undefined) rows.push({ label, value: fmt(v) });
              };
              push('P/E', prof.pe);
              push('P/B', prof.pb);
              push('P/S', prof.ps);
              push('EPS (đ)', prof.eps, fmtDong);
              push('BVPS (đ)', prof.bvps, fmtDong);
              push('Cổ tức (đ/cp)', prof.dividend, fmtDong);
              push('Beta', prof.beta);
              push('Vốn hoá (tỷ ₫)', prof.marketCapBillion, (n) => fmtDong(n));
              if (prof.min52W !== undefined && prof.max52W !== undefined) {
                rows.push({ label: 'Dải 52 tuần (đ)', value: `${fmtDong(prof.min52W)} – ${fmtDong(prof.max52W)}` });
              }
              push('Sở hữu nước ngoài', prof.foreignOwnedPct, (n) => `${n.toFixed(1)}%`);
              push('Room ngoại còn', prof.foreignRoomPct, (n) => `${n.toFixed(1)}%`);
              push('Dư mua (best bid)', prof.outstandingBuy, fmtVol);
              push('Dư bán (best ask)', prof.outstandingSell, fmtVol);
              push('Khối ngoại mua hôm nay', prof.foreignBuyVolume, fmtVol);
              return (
                <>
                  <div className="oc-metrics vn-summary">
                    {rows.map((r) => (
                      <div key={r.label}>
                        <label>{r.label}</label>
                        <b>{r.value}</b>
                      </div>
                    ))}
                  </div>
                  {prof.updated && <div className="muted vn-profile-updated">Nguồn Vietstock · {prof.updated}</div>}
                </>
              );
            })()}
          </div>

          <div className="oc-card vn-financials">
            <div className="oc-card-head">
              <span className="oc-sym">BÁO CÁO TÀI CHÍNH THEO QUÝ</span>
            </div>
            <p className="muted vn-depth-note">
              Chưa có nguồn xác nhận: Vietstock tải BCTC qua streaming API (st-api) nên cần
              reverse-engineer endpoint (OC-1011). Trong lúc chờ, thẻ trên đã có EPS/BVPS/
              P/E/P/B mới nhất từ cùng nguồn Vietstock.
            </p>
          </div>

          <div className="oc-card vn-depth">
            <div className="oc-card-head">
              <span className="oc-sym">SỔ LỆNH 3 MỨC + KHỐI NGOẠI</span>
            </div>
            <p className="muted vn-depth-note">
              Dư mua/bán tại mức giá tốt nhất xem ở thẻ Hồ sơ & chỉ số (nguồn Vietstock).
              Sổ 3 mức đầy đủ và dòng tiền khối ngoại theo phiên vẫn chưa có nguồn realtime
              xác nhận (TCBS bị chặn IP, FireAnt cần tìm đúng endpoint — OC-1005).
            </p>
          </div>
        </aside>
      </div>
    </div>
  );
}
