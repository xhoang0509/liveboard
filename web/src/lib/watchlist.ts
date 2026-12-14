const KEY = 'liveboard-watchlist';

export interface Watchlist {
  /** tên nhóm -> danh sách symbol (vd "BTCUSDT") */
  groups: Record<string, string[]>;
}

export function loadWatchlist(): Watchlist {
  try {
    const raw = localStorage.getItem(KEY);
    if (!raw) return { groups: { Watchlist: [] } };
    const parsed = JSON.parse(raw) as Partial<Watchlist>;
    const groups: Record<string, string[]> = {};
    for (const [name, syms] of Object.entries(parsed.groups ?? {})) {
      if (Array.isArray(syms)) {
        groups[name] = syms.filter((s) => typeof s === 'string' && s.length > 0);
      }
    }
    if (Object.keys(groups).length === 0) groups.Watchlist = [];
    return { groups };
  } catch {
    return { groups: { Watchlist: [] } };
  }
}

export function saveWatchlist(wl: Watchlist): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(wl));
  } catch {
    /* localStorage đầy/khóa: bỏ qua, watchlist chỉ là tiện ích cục bộ */
  }
}

export function allPinned(wl: Watchlist): string[] {
  return Object.values(wl.groups).flat();
}

export function groupOf(wl: Watchlist, sym: string): string | null {
  for (const [name, syms] of Object.entries(wl.groups)) {
    if (syms.includes(sym)) return name;
  }
  return null;
}

/** Ghim vào nhóm đầu tiên nếu chưa ghim; đã ghim ở bất kỳ nhóm nào thì gỡ. */
export function togglePin(wl: Watchlist, sym: string): Watchlist {
  const groups: Record<string, string[]> = {};
  for (const [name, syms] of Object.entries(wl.groups)) {
    groups[name] = syms.filter((s) => s !== sym);
  }
  if (groupOf(wl, sym) === null) {
    const first = Object.keys(groups)[0] ?? 'Watchlist';
    groups[first] = [sym, ...(groups[first] ?? [])];
  }
  return { groups };
}
