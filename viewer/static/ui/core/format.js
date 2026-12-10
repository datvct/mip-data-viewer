const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const nf = new Intl.NumberFormat('vi-VN');
const fmt = (n) => (n == null ? '—' : nf.format(n));
const short = (n) => (n >= 1e6 ? (n / 1e6).toFixed(n >= 1e7 ? 0 : 1).replace('.', ',') + ' tr' : n >= 1e4 ? Math.round(n / 1e3) + ' N' : fmt(n));
const safeUrl = (u) => (/^https?:\/\//i.test(u || '') || /^\/(?:media\/|api\/image\/product-result\?)/.test(u || '') ? u : '#');
const host = (u) => { try { return new URL(u).host; } catch { return u; } };
const fold = (s) => (s || '').toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/đ/g, 'd');
const when = (s) => (s ? String(s).replace('T', ' ').replace(/(\.\d+)?(Z|[+-]\d\d:?\d\d)$/, '') : '—');
const debounce = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };

export { debounce, esc, fmt, fold, host, safeUrl, when };
