import { statusPill } from "../../components/crawl-status.js";
import { openItem, openItemAt } from "../../components/product-drawer.js";
import { SORTS, img, langPill, priceHtml } from "../../components/product-presentation.js";
import { $, $$ } from "../../core/dom.js";
import { esc, fmt, safeUrl } from "../../core/format.js";
import { api } from "../../core/http.js";
import { getRoute, patch, toHash } from "../../core/router.js";
import { state } from "../../core/state.js";

async function renderResults(r, params) {
  const res = $('#results');
  res.classList.add('loading');
  let d;
  try { d = await api('/api/items', params, 'items'); } catch (e) {
    if (e.name === 'AbortError') return;
    res.classList.remove('loading');
    res.innerHTML = `<p class="err">${esc(e.message)}</p>`; return;
  }
  state.list = d.items; state.total = d.total; state.listParams = params;
  res.classList.remove('loading');
  const kind = r.kind ?? 'product';
  const viewMode = r.view || 'grid';
  const multi = d.by_site.length > 1;
  const noun = { product: 'sản phẩm', page: 'bài viết', listing: 'trang danh mục' }[kind] || 'trang';
  const pages = Math.ceil(d.total / d.per);
  // chọn nhanh loại trang ngay trên kết quả (giống mục "Loại trang" ở cột bộ lọc)
  const kindSeg = [['product', 'Sản phẩm'], ['page', 'Bài viết'], ['listing', 'Danh mục'], ['all', 'Tất cả']];

  let h = `<div class="kindbar seg" role="group" aria-label="Loại trang">${kindSeg.map(([v, t]) =>
      `<button data-kind="${v}" class="${kind === v ? 'on' : ''}" aria-pressed="${kind === v}">${t}</button>`).join('')}</div>
    <div class="resbar">
      <div class="rescount"><b>${fmt(d.total)}</b> ${noun}${pages > 1 ? `<span class="muted">, trang ${fmt(params.page)}/${fmt(pages)}</span>` : ''}</div>
      <label class="sortsel">Sắp xếp <select id="sortSel">${SORTS.map(([v, t]) => `<option value="${v}" ${String(r.sort || '') === v ? 'selected' : ''}>${v === '' && r.q ? 'Liên quan nhất' : t}</option>`).join('')}</select></label>
      <div class="seg" role="group" aria-label="Kiểu hiển thị"><button data-view="grid" class="${viewMode === 'grid' ? 'on' : ''}">Lưới</button><button data-view="list" class="${viewMode === 'list' ? 'on' : ''}">Danh sách</button></div>
    </div>`;
  if (multi && d.total) h += `<div class="bysite">${d.by_site.filter((s) => s.n).map((s) => `<span class="pill">${esc(s.label)}: ${fmt(s.n)}</span>`).join('')}</div>`;
  if (!d.items.length) {
    h += `<div class="empty"><b>Không có ${noun} nào khớp</b>${kind === 'product' ? 'Thử bấm “Tất cả” hoặc “Bài viết” ở thanh phía trên, hoặc bỏ bớt bộ lọc đang chọn ở phía trên.' : 'Thử bỏ bớt bộ lọc hoặc đổi từ khoá.'}</div>`;
  } else if (viewMode === 'list') {
    h += `<div class="board list"><table class="rows"><thead><tr><th></th><th>Tên</th><th class="hide-sm">Mã hàng</th><th class="hide-sm">Hãng</th><th class="r">Giá</th></tr></thead><tbody>
      ${d.items.map((it, i) => `<tr class="link" data-i="${i}" tabindex="0"><td><div class="mini">${it.image ? img(it.image) : ''}</div></td>
        <td><div class="ttl">${esc(it.title || '(không có tiêu đề)')} ${it.dup_of ? '<span class="pill warn">Trùng</span>' : ''}${langPill(it.lang)}</div>
          <div class="sub">${esc(it.category || '')}${multi ? ` · ${esc(it.site)}` : ''}</div></td>
        <td class="hide-sm mono">${esc(it.sku || '')}</td><td class="hide-sm">${esc(it.brand || '')}</td>
        <td class="r">${priceHtml(it)}</td></tr>`).join('')}</tbody></table></div>`;
  } else {
    h += `<div class="grid">${d.items.map((it, i) => `<button class="tile" data-i="${i}">
      <div class="thumb">${img(it.image, it.title)}</div>
      <div class="tile-body"><div class="tile-title">${esc(it.title || '(không có tiêu đề)')}</div>
        ${it.sku ? `<div class="tile-meta mono">${esc(it.sku)}</div>` : ''}
        ${it.brand ? `<div class="tile-meta"><b>${esc(it.brand)}</b></div>` : ''}
        ${it.category ? `<div class="tile-meta" title="${esc(it.category)}">${esc(it.category.split(' › ').pop())}</div>` : ''}
        <div class="tile-foot">${priceHtml(it)}<span>${it.dup_of ? '<span class="pill warn">Trùng</span> ' : ''}${it.kind === 'junk' ? '<span class="pill bad">Rác</span> ' : ''}${langPill(it.lang)}</span></div>
        ${multi ? `<div class="tile-site">${esc(it.site)}</div>` : ''}</div></button>`).join('')}</div>`;
  }
  h += pager(params.page, pages);
  res.innerHTML = h;
  $$('[data-i]', res).forEach((el) => {
    el.addEventListener('click', () => openItemAt(+el.dataset.i));
    if (el.tagName === 'TR') el.addEventListener('keydown', (e) => { if (e.key === 'Enter') openItemAt(+el.dataset.i); });
  });
  $('#sortSel').addEventListener('change', (e) => patch({ sort: e.target.value }));
  $$('[data-kind]', res).forEach((b) => b.addEventListener('click', () => patch({ kind: b.dataset.kind === 'product' ? '' : b.dataset.kind, page: '' })));
  $$('[data-view]', res).forEach((b) => b.addEventListener('click', () => patch({ view: b.dataset.view === 'grid' ? '' : b.dataset.view, page: r.page })));
  bindPager(res);
  if (r.item && $('#drawer').hidden) openItem(...r.item.split('~'), false);
}

function pager(page, pages) {
  if (pages <= 1) return '';
  const nums = new Set([1, pages, page - 2, page - 1, page, page + 1, page + 2].filter((n) => n >= 1 && n <= pages));
  let h = `<nav class="pager" aria-label="Phân trang"><button data-p="${page - 1}" ${page <= 1 ? 'disabled' : ''}>‹ Trước</button>`;
  let last = 0;
  [...nums].sort((a, b) => a - b).forEach((n) => { if (n - last > 1) h += '<span class="muted">…</span>'; h += `<button data-p="${n}" class="${n === page ? 'on' : ''}">${fmt(n)}</button>`; last = n; });
  return h + `<button data-p="${page + 1}" ${page >= pages ? 'disabled' : ''}>Sau ›</button></nav>`;
}
function bindPager(root) {
  $$('.pager button[data-p]', root).forEach((b) => b.addEventListener('click', () => {
    patch({ page: b.dataset.p });
    $('.results-col')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
  }));
}

async function renderFailed(site, r) {
  const kind = r.fkind || 'url';
  const page = +r.page || 1;
  const res = $('#results');
  res.innerHTML = '<p class="muted">Đang tải…</p>';
  const d = await api('/api/failed', { site, kind, page });
  const seg = [['url', 'Trang'], ['sitemap', 'Sitemap'], ['asset', 'Tệp đính kèm']].map(([k, t]) => `<button class="${k === kind ? 'on' : ''}" data-k="${k}">${t}</button>`).join('');
  let h = `<div class="resbar"><a class="btn" href="#/?scope=${esc(r.scope)}">‹ Quay lại danh sách sản phẩm</a><div class="seg">${seg}</div><span class="muted">${fmt(d.total)} đường dẫn lỗi</span></div>`;
  if (!d.rows.length) h += '<div class="empty"><b>Không có lỗi</b>Mục này không có đường dẫn nào bị lỗi.</div>';
  else {
    h += `<div class="board"><table class="rows"><thead><tr><th>Đường dẫn</th><th>Trạng thái</th><th>Lý do</th></tr></thead><tbody>${d.rows.map((x) => `
      <tr><td style="max-width:420px;overflow-wrap:anywhere"><a href="${esc(safeUrl(x.url))}" target="_blank" rel="noopener">${esc(x.url)}</a></td>
      <td>${statusPill(x.status)}</td><td class="sub" style="overflow-wrap:anywhere">${esc((x.error || '').slice(0, 300))}</td></tr>`).join('')}</tbody></table></div>`;
    h += pager(page, Math.ceil(d.total / 100));
  }
  res.innerHTML = h;
  $$('.seg button', res).forEach((b) => b.addEventListener('click', () => patch({ fkind: b.dataset.k })));
  bindPager(res);
}

async function step(dir) {
  let i = state.openIndex + dir;
  if (i < 0 || i >= state.list.length) {
    const page = (state.listParams?.page || 1) + dir;
    if (page < 1 || !state.listParams) return;
    const params = { ...state.listParams, page };
    const d = await api('/api/items', params);
    if (!d.items.length) return;
    state.list = d.items; state.listParams = params; state.total = d.total;
    history.replaceState(null, '', toHash({ ...getRoute(), page }));
    i = dir > 0 ? 0 : d.items.length - 1;
    renderResults(getRoute(), params);
  }
  openItemAt(i);
}

export { renderFailed, renderResults, step };
