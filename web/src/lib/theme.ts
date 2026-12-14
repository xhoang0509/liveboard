export type ThemePref = 'dark' | 'light' | 'system';
export type ResolvedTheme = 'dark' | 'light';

const KEY = 'liveboard-theme';

export function loadThemePref(): ThemePref {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw === 'dark' || raw === 'light' || raw === 'system') return raw;
  } catch {
    /* localStorage khóa: mặc định dark */
  }
  return 'dark';
}

export function saveThemePref(pref: ThemePref): void {
  try {
    localStorage.setItem(KEY, pref);
  } catch {
    /* bỏ qua */
  }
}

export function resolveTheme(pref: ThemePref): ResolvedTheme {
  if (pref === 'system') {
    return window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
  }
  return pref;
}

/** Áp theme đã phân giải lên <html> để CSS variables đổi theo. */
export function applyTheme(pref: ThemePref): ResolvedTheme {
  const resolved = resolveTheme(pref);
  const root = document.documentElement;
  root.dataset.theme = resolved;
  root.dataset.themePref = pref;
  root.style.colorScheme = resolved;
  return resolved;
}

/** Nghe thay đổi của hệ điều hành khi pref = system. Trả hàm huỷ đăng ký. */
export function onSystemThemeChange(cb: () => void): () => void {
  const mq = window.matchMedia('(prefers-color-scheme: light)');
  mq.addEventListener('change', cb);
  return () => mq.removeEventListener('change', cb);
}

export function nextThemePref(pref: ThemePref): ThemePref {
  if (pref === 'dark') return 'light';
  if (pref === 'light') return 'system';
  return 'dark';
}
