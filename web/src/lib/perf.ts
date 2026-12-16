import type { Ticker } from './types';

/**
 * % thay đổi so với close tham chiếu. `null` khi cặp chưa đủ lịch sử cho kỳ hạn
 * đó — UI phải hiện "—" chứ không phải 0%.
 */
export function pctFromRef(t: Ticker | undefined, ref: number | undefined): number | null {
  if (!t || !ref || ref <= 0 || t.last <= 0) return null;
  return (t.last / ref - 1) * 100;
}

/** Nhãn cột kỳ hạn: "24h" hoặc key do backend trả (7d/30d/…). */
export function periodColumnLabel(period: string): string {
  return period === '24h' ? '24h' : period;
}
