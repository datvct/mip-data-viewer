'use strict';
/* Website xem dữ liệu crawl – giao diện nhúng trong crawl-viewer (main.go) */

const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const view = $('#view');
const state = { overview: null, siteCache: {}, list: [], listParams: null, total: 0, facetOpen: {}, facetQ: {} };

/* ---------- tiện ích ---------- */
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const nf = new Intl.NumberFormat('vi-VN');
const fmt = (n) => (n == null ? '—' : nf.format(n));
const short = (n) => (n >= 1e6 ? (n / 1e6).toFixed(n >= 1e7 ? 0 : 1).replace('.', ',') + ' tr' : n >= 1e4 ? Math.round(n / 1e3) + ' N' : fmt(n));
const safeUrl = (u) => (/^https?:\/\//i.test(u || '') || /^\/media\//.test(u || '') ? u : '#');
const host = (u) => { try { return new URL(u).host; } catch { return u; } };
const fold = (s) => (s || '').toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/đ/g, 'd');
const when = (s) => (s ? String(s).replace('T', ' ').replace(/(\.\d+)?(Z|[+-]\d\d:?\d\d)$/, '') : '—');
const debounce = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };

const controllers = {};
function toLogin() {
  try { sessionStorage.setItem('after-login', '/' + location.hash); } catch {}
  location.replace('/login');
}
// gửi JSON (POST/DELETE) – dùng cho tài khoản, nạp dữ liệu
async function send(method, path, body) {
  const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
  const d = await r.json().catch(() => ({}));
  if (r.status === 401 && d.login) toLogin();
  if (!r.ok) throw new Error(d.error || `Lỗi ${r.status}`);
  return d;
}

async function api(path, params = {}, slot) {
  if (slot) { controllers[slot]?.abort(); controllers[slot] = new AbortController(); }
  const qs = new URLSearchParams(Object.entries(params).filter(([, v]) => v !== undefined && v !== null && v !== ''));
  const r = await fetch(`${path}?${qs}`, { signal: slot ? controllers[slot].signal : undefined });
  const data = await r.json();
  if (r.status === 401 && data.login) toLogin();
  if (!r.ok) throw new Error(data.error || `Lỗi ${r.status}`);
  return data;
}

function priceHtml(it, cls = 'price') {
  if (it.price != null) {
    const cur = it.currency === 'VND' || !it.currency ? '₫' : ` ${esc(it.currency)}`;
    return `<span class="${cls}">${fmt(it.price)}${cur}</span>`;
  }
  if (it.price_raw != null) return `<span class="${cls} contact">Liên hệ</span>`;
  return `<span class="${cls} contact">Chưa có giá</span>`;
}

const IMG_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2" fill="none" stroke="currentColor" stroke-width="1.6"/><circle cx="9" cy="10" r="2" fill="currentColor"/><path d="m4 18 5-5 4 4 3-3 4 4" fill="none" stroke="currentColor" stroke-width="1.6"/></svg>';
function img(src, alt = '') {
  if (!src) return `<div class="noimg">${IMG_ICON}<span>Không có ảnh</span></div>`;
  return `<img src="${esc(safeUrl(src))}" alt="${esc(alt)}" loading="lazy" referrerpolicy="no-referrer" onerror="this.replaceWith(Object.assign(document.createElement('div'),{className:'noimg',innerHTML:'${IMG_ICON.replace(/"/g, '&quot;')}<span>Ảnh lỗi</span>'}))">`;
}

const LANGS = { vi: 'Tiếng Việt', en: 'Tiếng Anh', ko: 'Tiếng Hàn', ja: 'Tiếng Nhật', zh: 'Tiếng Trung', de: 'Tiếng Đức', fr: 'Tiếng Pháp', th: 'Tiếng Thái' };
const ISSUE_LABEL = { no_image: 'Thiếu ảnh', no_sku: 'Thiếu mã hàng', no_brand: 'Thiếu hãng', no_category: 'Thiếu danh mục', thin: 'Nội dung quá ngắn', no_title: 'Không có tiêu đề gốc' };
const DUP_LABEL = { 'bản dịch': 'Bản dịch của trang tiếng Việt', 'trùng đường dẫn': 'Trùng đường dẫn', 'trùng nội dung': 'Nội dung giống hệt trang khác' };
const KIND_LABEL = { product: 'Sản phẩm', listing: 'Trang danh mục', page: 'Bài viết & trang khác', junk: 'Trang rác' };
const SORTS = [['', 'Mặc định'], ['title', 'Tên A → Z'], ['price_asc', 'Giá thấp → cao (chỉ SP có giá)'], ['price_desc', 'Giá cao → thấp (chỉ SP có giá)'], ['new', 'Cào gần nhất']];
const langPill = (l) => (l && l !== 'vi' ? `<span class="pill" title="${esc(LANGS[l] || l)}">${esc((l || '').toUpperCase())}</span>` : '');

function statusPill(s) {
  if (!s) return '';
  const map = { SUCCEEDED: ['ok', 'Cào xong'], FAILED: ['bad', 'Cào dừng giữa chừng'], RUNNING: ['warn', 'Đang cào'], PENDING: ['warn', 'Chờ cào'] };
  const [c, t] = map[s] || ['', s];
  return `<span class="pill ${c}">${t}</span>`;
}

function crawlBar(us) {
  if (!us || !Object.keys(us).length) return '';
  const ok = us.SUCCEEDED || 0, bad = us.FAILED || 0, skip = us.SKIPPED || 0;
  const total = Object.values(us).reduce((a, b) => a + b, 0) || 1;
  const pct = (n) => (n / total * 100).toFixed(2) + '%';
  const rest = total - ok - bad - skip;
  const title = `Thành công ${fmt(ok)}, lỗi ${fmt(bad)}, bỏ qua ${fmt(skip)}, chưa cào ${fmt(rest)}`;
  return `<div class="cbar" title="${title}" role="img" aria-label="${title}"><i class="ok" style="width:${pct(ok)}"></i><i class="bad" style="width:${pct(bad)}"></i><i class="skip" style="width:${pct(skip)}"></i></div>`;
}
function crawlLegend(us) {
  const ok = us.SUCCEEDED || 0, bad = us.FAILED || 0, skip = us.SKIPPED || 0;
  const total = Object.values(us).reduce((a, b) => a + b, 0);
  const rest = total - ok - bad - skip;
  return `<div class="legend">
    <span><i style="background:var(--ok)"></i>Tải thành công ${fmt(ok)}</span>
    <span><i style="background:var(--bad)"></i>Lỗi ${fmt(bad)}</span>
    ${skip ? `<span><i style="background:var(--warn)"></i>Bỏ qua ${fmt(skip)}</span>` : ''}
    ${rest ? `<span><i style="background:var(--idle)"></i>Chưa cào ${fmt(rest)}</span>` : ''}
    <span>trên ${fmt(total)} đường dẫn</span></div>`;
}

/* ---------- route ---------- */
const FILTER_KEYS = ['q', 'kind', 'cat', 'catg', 'brand', 'lang', 'issue', 'img', 'price', 'specs', 'dup', 'onlydup', 'sort', 'page'];
function getRoute() {
  const h = location.hash.replace(/^#\/?/, '');
  const [, qs = ''] = h.split('?');
  return Object.fromEntries(new URLSearchParams(qs));
}
const toHash = (p) => '#/?' + new URLSearchParams(Object.entries(p).filter(([, v]) => v !== undefined && v !== null && v !== '' && v !== false)).toString();
function go(params) { location.hash = toHash(params); }
function patch(p) { const r = { ...getRoute(), ...p }; if (!('page' in p)) r.page = ''; go(r); }

/* ---------- thanh bên ---------- */
function scopeInfo(scope) {
  const ov = state.overview;
  if (!scope || scope === 'all') return { title: 'Tất cả website', crumbs: [] };
  for (const g of ov.groups) {
    if (g.scope === scope) return { title: g.name, group: g, crumbs: [] };
    for (const m of g.members) {
      if (m.scope === scope || (scope.startsWith('site:') && m.site === scope.slice(5) && !m.filter)) {
        return { title: m.unit, member: m, group: g, crumbs: [{ scope: g.scope, name: g.name }], site: m.site };
      }
    }
  }
  if (scope.startsWith('site:')) return { title: scope.slice(5), site: scope.slice(5), crumbs: [] };
  return { title: scope, crumbs: [] };
}

function renderTree() {
  const ov = state.overview;
  const r = getRoute();
  const cur = r.view ? '' : r.scope || 'all';
  const home = !r.scope && !r.q && !r.view;
  let h = `<a class="t-all ${home ? 'on' : ''}" href="#/"><span class="label">Tổng quan</span></a>
    ${state.me?.role === 'admin' ? '' : '<!--'}<a class="t-all t-import ${r.view === 'import' ? 'on' : ''}" href="#/?view=import"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 4v11m0 0-4-4m4 4 4-4M5 19h14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg><span class="label">Nạp dữ liệu</span></a>${state.me?.role === 'admin' ? '' : '-->'}
    <a class="t-all ${cur === 'all' && !home ? 'on' : ''}" href="#/?scope=all"><span class="label">Tất cả sản phẩm</span><span class="count">${fmt(ov.totals.product)}</span></a>`;
  for (const g of ov.groups) {
    const n = g.members.filter((m) => m.ready).reduce((a, m) => a + (m.n_filtered ?? m.stats.n_product), 0);
    h += `<a class="t-group ${cur === g.scope ? 'on' : ''}" href="#/?scope=${g.scope}"><span class="label">${esc(g.name)}</span><span class="count">${n ? fmt(n) : ''}</span></a>`;
    for (const m of g.members) {
      if (!m.ready) {
        h += `<span class="t-item missing" title="Chưa có dữ liệu cho ${esc(host(m.url))}"><span class="dot none"></span><span class="label">${esc(m.unit)}</span><span class="count">chưa cào</span></span>`;
        continue;
      }
      const st = m.stats.job_status;
      const dot = !st || st === 'SUCCEEDED' ? '' : st === 'FAILED' ? 'bad' : 'warn';
      h += `<a class="t-item ${cur === m.scope ? 'on' : ''}" href="#/?scope=${m.scope}" title="${esc(host(m.url))}"><span class="dot ${dot}"></span><span class="label">${esc(m.unit)}</span><span class="count">${fmt(m.n_filtered ?? m.stats.n_product)}</span></a>`;
    }
  }
  $('#tree').innerHTML = h;

  const sel = $('#searchScope');
  const opts = [['all', 'Mọi website']];
  for (const g of ov.groups) {
    opts.push([g.scope, g.name]);
    for (const m of g.members) if (m.ready) opts.push([m.scope, '  ' + m.unit]);
  }
  sel.innerHTML = opts.map(([v, t]) => `<option value="${esc(v)}">${esc(t)}</option>`).join('');
  sel.value = opts.some(([v]) => v === cur) ? cur : 'all';
}

/* ---------- tổng quan ---------- */
const pct = (a, n) => (n ? (a / n) * 100 : 0);
const pctTxt = (p) => (p >= 99.95 ? '100%' : p > 0 && p < 0.1 ? '<0,1%' : p.toFixed(p >= 10 ? 0 : 1).replace('.', ',') + '%');
const FIELDS = [['img', 'Ảnh'], ['sku', 'Mã hàng'], ['brand', 'Hãng'], ['cat', 'Danh mục'], ['price', 'Giá']];

// ô phần trăm: màu theo mức đầy đủ, rê chuột thấy số chính xác
function fullCell(full, k) {
  if (!full || !full.n) return '<td class="r pc hide-md"><span class="pc0">—</span></td>';
  const p = pct(full[k], full.n);
  const cls = p >= 90 ? 'hi' : p >= 50 ? 'mid' : p > 0 ? 'lo' : 'none';
  return `<td class="r pc hide-md" title="${fmt(full[k])} / ${fmt(full.n)} sản phẩm có ${FIELDS.find(([x]) => x === k)[1].toLowerCase()}"><span class="pcv ${cls}">${p > 0 ? pctTxt(p) : '—'}</span></td>`;
}

function renderHome() {
  const ov = state.overview;
  const t = ov.totals;
  const missing = [];
  ov.groups.forEach((g) => g.members.forEach((m) => { if (!m.ready) missing.push(m.unit); }));
  const nGroups = ov.groups.filter((g) => g.scope !== 'ungrouped').length;
  const other = t.visible - t.product;            // trang danh mục, bài viết… vẫn xem được
  const hidden = t.content - t.visible;           // trùng lặp, bản dịch, rác
  const seg = (n, cls, label) => (n > 0 ? `<i class="${cls}" style="width:${Math.max(0.6, pct(n, t.content))}%" title="${label}: ${fmt(n)} trang"></i>` : '');
  const f = t.full || {};

  let h = `<h1>Tổng quan dữ liệu</h1>
    <p class="lede">Số liệu dưới đây tính trên dữ liệu đang hiển thị: đã bỏ trang trùng lặp, bản dịch và trang rác. Bấm vào một dòng để xem sản phẩm của website đó.</p>
    <section class="ov-hero">
      <div class="ov-main">
        <div class="ov-big num">${fmt(t.product)}</div>
        <div class="ov-big-label">sản phẩm từ <b>${fmt(t.sites)}</b> website, chia trong <b>${fmt(nGroups)}</b> nhóm ngành</div>
        <div class="ov-comp" aria-label="Thành phần các trang đã cào">
          <div class="ov-bar">${seg(t.product, 'p', 'Sản phẩm')}${seg(other, 'o', 'Trang danh mục, bài viết')}${seg(hidden, 'h', 'Trùng lặp, bản dịch, rác (đã ẩn)')}</div>
          <ul class="ov-legend">
            <li><i class="p"></i>Sản phẩm <b class="num">${fmt(t.product)}</b></li>
            <li><i class="o"></i>Trang danh mục, bài viết <b class="num">${fmt(other)}</b></li>
            <li><i class="h"></i>Trùng lặp, bản dịch, rác (đã ẩn) <b class="num">${fmt(hidden)}</b></li>
          </ul>
          <p class="ov-note">Tổng cộng đã cào <b class="num">${fmt(t.content)}</b> trang.${missing.length ? ` ${missing.length} đơn vị chưa có dữ liệu: ${missing.map(esc).join(', ')}.` : ''}</p>
        </div>
      </div>
      <div class="ov-full">
        <h3>Sản phẩm có đủ thông tin</h3>
        ${FIELDS.map(([k, label]) => {
          const p = pct(f[k] || 0, f.n || 0);
          return `<div class="meter" title="${fmt(f[k] || 0)} / ${fmt(f.n || 0)} sản phẩm">
            <span class="m-label">${label}</span><span class="m-track"><i class="${p >= 90 ? 'hi' : p >= 50 ? 'mid' : 'lo'}" style="width:${p}%"></i></span>
            <span class="m-val num"><b>${pctTxt(p)}</b> <small>${fmt(f[k] || 0)}</small></span></div>`;
        }).join('')}
        <p class="ov-note">Giá thấp vì phần lớn website ghi “Liên hệ” thay cho giá.</p>
      </div>
    </section>`;

  for (const g of ov.groups) {
    const ready = g.members.filter((m) => m.ready);
    const nProd = ready.reduce((a, m) => a + (m.n_filtered ?? m.stats.n_product), 0);
    const maxN = Math.max(1, ...ready.map((m) => m.n_filtered ?? m.stats.n_product));
    h += `<section class="board"><div class="board-head"><div class="bh-title"><h3><a href="#/?scope=${g.scope}">${esc(g.name)}</a></h3>
        <span class="bh-meta"><b class="num">${fmt(nProd)}</b> sản phẩm · ${ready.length}/${g.members.length} website có dữ liệu</span></div>
      <a class="btn" href="#/?scope=${g.scope}">Xem sản phẩm của nhóm</a></div>
      <table class="rows ov-rows"><thead><tr><th>Đơn vị</th><th class="r">Sản phẩm</th>${FIELDS.map(([, l]) => `<th class="r hide-md">${l}</th>`).join('')}<th class="hide-sm">Tình trạng cào</th></tr></thead><tbody>`;
    for (const m of g.members) {
      if (!m.ready) {
        h += `<tr class="missing"><td><div class="unit">${esc(m.unit)}</div><div class="sub">${esc(host(m.url))}</div></td><td class="r"><span class="pc0">Chưa có</span></td>${FIELDS.map(() => '<td class="r hide-md"></td>').join('')}<td class="hide-sm"><span class="pill">Chưa cào</span></td></tr>`;
        continue;
      }
      const s = m.stats;
      const n = m.n_filtered ?? s.n_product;
      const hid = (s.n_content || 0) - (s.n_visible || 0);
      const isJsonl = !s.url_status || !Object.keys(s.url_status).length;
      const sub = m.n_filtered != null ? `Chỉ tính sản phẩm có chữ “khí” hoặc “gas” · cả website có ${fmt(s.n_product)}`
        : `${esc(m.note || host(s.sources?.[0] || m.url))} · đã cào ${fmt(s.n_content)} trang${hid ? `, ẩn ${fmt(hid)} trùng/rác` : ''}`;
      h += `<tr class="link" data-scope="${m.scope}" tabindex="0"><td><div class="unit">${esc(m.unit)}</div><div class="sub">${sub}</div></td>
        <td class="r nprod"><b class="num">${fmt(n)}</b><span class="nbar"><i style="width:${Math.max(1.5, pct(n, maxN))}%"></i></span></td>
        ${FIELDS.map(([k]) => fullCell(m.full, k)).join('')}
        <td class="hide-sm">${isJsonl ? '<span class="pill ok">Đủ dữ liệu</span>' : statusPill(s.job_status)}${isJsonl ? '' : `<div class="crawlmini">${crawlBar(s.url_status)}</div>`}</td></tr>`;
    }
    h += '</tbody></table></section>';
  }
  h += `<p class="ov-note foot">Dấu “—” nghĩa là website không có thông tin đó. Một website có thể nằm trong nhiều nhóm ngành (ví dụ Emin, PNTech, Semiki), nên cộng số của các nhóm sẽ lớn hơn tổng ${fmt(t.product)} sản phẩm ở đầu trang. Phần trăm ở mỗi cột là tỉ lệ sản phẩm của website đó có thông tin tương ứng; rê chuột để xem số chính xác.</p>`;
  view.innerHTML = h;
  $$('tr.link', view).forEach((tr) => {
    tr.addEventListener('click', () => go({ scope: tr.dataset.scope }));
    tr.addEventListener('keydown', (e) => { if (e.key === 'Enter') go({ scope: tr.dataset.scope }); });
  });
}

/* ---------- trang duyệt ---------- */
async function siteDetail(site) {
  if (!state.siteCache[site]) state.siteCache[site] = await api('/api/site', { site });
  return state.siteCache[site];
}

function siteInfoHtml(info, sd) {
  const job = (sd.jobs || []).slice(-1)[0] || {};
  const us = sd.url_status || {};
  const q = sd.quality || {};
  const dups = q.dups || {};
  const nJunk = (q.kinds_all || {}).junk || 0;
  const failedN = (sd.failed || []).reduce((a, f) => a + f.n, 0);
  const isJsonl = sd.source_format === 'products.jsonl';
  const issueRows = Object.entries(q.issues || {}).filter(([, n]) => n).map(([k, n]) =>
    `<li><a href="#" data-issue="${k}">${ISSUE_LABEL[k] || k}</a><span class="num">${fmt(n)}</span></li>`).join('');
  const nHidden = (sd.n_content || 0) - (sd.n_visible || 0);
  return `<details class="siteinfo-wrap" ${state.infoOpen ? 'open' : ''}>
    <summary><span class="sum-title">Thông tin website và chất lượng dữ liệu</span>
      <span class="sum-meta">${isJsonl ? 'Dữ liệu sản phẩm có cấu trúc' : `${statusPill(job.status)} ${fmt(sd.n_content)} trang đã cào`}${nHidden ? `, ${fmt(nHidden)} trang trùng/rác đã ẩn` : ''}</span></summary>
    <div class="siteinfo">
      <div class="card"><h4>${isJsonl ? 'Nguồn dữ liệu' : 'Tiến độ cào'}</h4>
        ${isJsonl ? `<p class="qtext">Nạp từ <span class="mono">products.jsonl</span>, ${fmt(sd.n_content)} sản phẩm, ảnh lấy từ thư mục đã tải về.</p>` : crawlBar(us) + crawlLegend(us)}
        ${info.member?.note ? `<p class="muted" style="margin:10px 0 0;font-size:13.5px">${esc(info.member.note)}</p>` : ''}
        <dl class="kv" style="margin-top:12px">
          <dt>Website</dt><dd>${(sd.sources || []).map((s) => `<a href="${esc(safeUrl(s.url))}" target="_blank" rel="noopener">${esc(host(s.url))}</a>`).join(', ')}</dd>
          ${job.startedAt ? `<dt>Bắt đầu cào</dt><dd class="num">${esc(job.startedAt)}</dd><dt>Kết thúc</dt><dd class="num">${esc(job.completedAt || '—')}</dd>` : ''}
          <dt>Nạp vào web</dt><dd class="num">${esc(sd.imported_at)}</dd></dl>
        ${failedN ? `<p style="margin:10px 0 0"><a href="#" data-tab="failed">Xem ${fmt(failedN)} đường dẫn lỗi khi cào</a></p>` : ''}
      </div>
      <div class="card"><h4>Chất lượng dữ liệu</h4>
        <div class="qlabel">Đã ẩn vì trùng lặp hoặc rác</div>
        <ul class="qlist">${Object.entries(dups).map(([k, n]) => `<li><a href="#" data-dup="${esc(k)}">${esc(DUP_LABEL[k] || k)}</a><span class="num">${fmt(n)}</span></li>`).join('')}
          ${nJunk ? `<li><a href="#" data-junk="1">Trang rác (giỏ hàng, đăng nhập, tìm kiếm, 404…)</a><span class="num">${fmt(nJunk)}</span></li>` : ''}
          ${!Object.keys(dups).length && !nJunk ? '<li class="muted">Không có</li>' : ''}</ul>
        <div class="qlabel">Sản phẩm còn thiếu thông tin</div>
        <ul class="qlist">${issueRows || '<li class="muted">Không thiếu mục nào</li>'}</ul>
        ${q.title_suffixes?.length ? `<div class="qlabel">Đã cắt đuôi tiêu đề</div><p class="qtext mono">${q.title_suffixes.map(esc).join('<br>')}</p>` : ''}
      </div>
    </div></details>`;
}

// đường dẫn website hiện ngay dưới tên, để biết đang xem website nào
function siteLinkHtml(info) {
  const url = info.member?.url;
  if (!url) return '';
  let shown = url;
  try { const u = new URL(url); shown = u.host.replace(/^www\./, '') + decodeURI(u.pathname + u.search).replace(/\/$/, ''); } catch {}
  return `<div class="sitelink">
    <a class="sitelink-url" href="${esc(safeUrl(url))}" target="_blank" rel="noopener" title="Mở ${esc(url)} trong tab mới">
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10 14a5 5 0 0 0 7.07 0l3-3a5 5 0 0 0-7.07-7.07l-1 1M14 10a5 5 0 0 0-7.07 0l-3 3a5 5 0 0 0 7.07 7.07l1-1" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
      <span>${esc(shown)}</span><span class="ext">↗</span></a>
    <button class="linkbtn" type="button" data-copy="${esc(url)}">Sao chép</button>
    ${info.member.site && host(url).replace(/^www\./, '') !== info.member.site.replace(/-products$/, '').replace(/^www\./, '') ? `<span class="muted">· dữ liệu: <span class="mono">${esc(info.member.site)}</span></span>` : ''}
  </div>`;
}

function canRename(scope, info) {
  if (state.me?.role !== 'admin') return false;
  return info.member ? /^(member|site):/.test(info.member.scope) : /^group:\d+$/.test(scope);
}

function openRename(scope, info) {
  const box = $('#renameBox');
  if (box.innerHTML) { box.innerHTML = ''; return; }
  const target = info.member ? info.member.scope : scope;
  const isGroup = target.startsWith('group:');
  box.innerHTML = `<form class="renameform" id="renameForm">
    <label>${isGroup ? 'Tên nhóm' : 'Tên hiển thị'}<input name="unit" required maxlength="120" value="${esc(info.title)}"></label>
    ${isGroup ? '' : `<label>Đường dẫn website<input name="url" maxlength="500" placeholder="https://…" value="${esc(info.member?.url || '')}"></label>`}
    <div class="renameact"><button class="btn primary" type="submit">Lưu</button><button class="btn ghost" type="button" id="renameCancel">Huỷ</button><span class="err" id="renameErr"></span></div>
  </form>`;
  const f = $('#renameForm');
  f.unit.focus(); f.unit.select();
  $('#renameCancel').addEventListener('click', () => { box.innerHTML = ''; });
  f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const btn = f.querySelector('[type=submit]'); btn.disabled = true;
    try {
      await send('POST', '/api/import/rename', { scope: target, unit: f.unit.value, url: f.url ? f.url.value : '' });
      state.overview = await api('/api/overview');
      state.renderedScope = null;
      render();
    } catch (err) { $('#renameErr').textContent = err.message; btn.disabled = false; }
  });
}

async function renderBrowse(r) {
  const scope = r.scope || 'all';
  const info = scopeInfo(scope);
  const site = info.site;
  const sameScope = state.renderedScope === scope && $('#results') && r.tab !== 'failed' && state.renderedTab !== 'failed';
  state.renderedScope = scope; state.renderedTab = r.tab || '';

  if (!sameScope) {
    state.facetQ = {}; state.facetOpen = {}; state.catOpen = new Set();
    let head = `<div class="crumbs"><a href="#/">Tổng quan</a>${info.crumbs.map((c) => ` <span>›</span> <a href="#/?scope=${c.scope}">${esc(c.name)}</a>`).join('')}</div>
      <div class="titlerow"><h1>${esc(info.title)}</h1>${canRename(scope, info) ? '<button class="btn ghost sm" id="renameBtn" title="Đổi tên hiển thị và đường dẫn website">✎ Đổi tên</button>' : ''}</div>
      ${siteLinkHtml(info)}<div id="renameBox"></div>`;
    if (info.group && !info.member) head += `<p class="lede">${info.group.members.filter((m) => m.ready).length} website có dữ liệu, ${info.group.members.filter((m) => !m.ready).length} chưa có. Kết quả gộp tất cả website trong nhóm.</p>`;
    view.innerHTML = `${head}<div id="sitebox"></div>
      <div class="browse">
        <aside class="filters" id="filters" aria-label="Bộ lọc"><div class="filters-head"><b>Bộ lọc</b><span class="fbadge" id="fCount" hidden></span><span class="grow"></span><button class="linkbtn" id="clearAll" hidden>Xoá tất cả</button></div><div id="facetBody"><p class="muted">Đang tải bộ lọc…</p></div></aside>
        <section class="results-col"><button class="btn ftoggle" id="ftoggle" aria-controls="filters" aria-expanded="false">Bộ lọc</button><div id="activeBar"></div><div id="results"><p class="muted">Đang tải…</p></div></section>
      </div>`;
    $('#clearAll').addEventListener('click', () => go({ scope }));
    $('#renameBtn')?.addEventListener('click', () => openRename(scope, info));
    $('.sitelink [data-copy]')?.addEventListener('click', async (e) => {
      try { await navigator.clipboard.writeText(e.target.dataset.copy); e.target.textContent = 'Đã sao chép'; } catch { e.target.textContent = 'Không sao chép được'; }
    });
    $('#ftoggle').addEventListener('click', () => {
      const open = $('#filters').classList.toggle('open');
      $('#ftoggle').setAttribute('aria-expanded', open);
      if (open) $('#filters').scrollIntoView({ behavior: 'smooth', block: 'start' });
    });
    state.currentSite = null;
    if (site) {
      try {
        const sd = await siteDetail(site);
        state.currentSite = sd;
        $('#sitebox').innerHTML = siteInfoHtml(info, sd);
        bindSiteInfo(scope);
      } catch (e) { $('#sitebox').innerHTML = `<p class="err">${esc(e.message)}</p>`; }
    }
  }
  if (r.tab === 'failed' && site) {
    $('.browse').innerHTML = '<div id="results" style="grid-column:1/-1"></div>';
    return renderFailed(site, r);
  }
  const params = itemParams(r);
  renderActiveBar(r);
  renderFacets(r, params);
  return renderResults(r, params);
}

function bindSiteInfo(scope) {
  const box = $('#sitebox');
  box.querySelector('details')?.addEventListener('toggle', (e) => { state.infoOpen = e.target.open; });
  const reset = { scope, tab: '' };
  $$('[data-issue]', box).forEach((a) => a.addEventListener('click', (e) => { e.preventDefault(); go({ ...reset, issue: a.dataset.issue }); }));
  $$('[data-dup]', box).forEach((a) => a.addEventListener('click', (e) => { e.preventDefault(); go({ ...reset, dup: '1', onlydup: '1', kind: 'all' }); }));
  $$('[data-junk]', box).forEach((a) => a.addEventListener('click', (e) => { e.preventDefault(); go({ ...reset, dup: '1', kind: 'junk' }); }));
  $$('[data-tab]', box).forEach((a) => a.addEventListener('click', (e) => { e.preventDefault(); go({ scope, tab: a.dataset.tab }); }));
}

function itemParams(r) {
  const kind = r.kind ?? 'product';
  return { scope: r.scope || 'all', q: r.q, kind: kind === 'all' ? '' : kind, category: r.cat, catp: r.catg, brand: r.brand, img: r.img, price: r.price,
    specs: r.specs, sort: r.sort, lang: r.lang, issue: r.issue, dup: r.dup, onlydup: r.onlydup, page: +r.page || 1, per: 48 };
}

/* ---------- thanh bộ lọc đang chọn ---------- */
function renderActiveBar(r) {
  const chips = [];
  const add = (key, label) => chips.push(`<button class="achip" data-k="${key}" title="Bỏ bộ lọc này">${label}<span aria-hidden="true">✕</span></button>`);
  if (r.q) add('q', `Từ khoá: <b>${esc(r.q)}</b>`);
  if (r.cat) add('cat', `Danh mục: <b>${esc(r.cat.split(' › ').pop())}</b>`);
  if (r.catg) add('catg', `Danh mục: <b>${esc(r.catg.split(' › ').pop())}</b> (cả nhánh)`);
  if (r.brand) add('brand', `Hãng: <b>${esc(r.brand)}</b>`);
  if (r.lang) add('lang', `Ngôn ngữ: <b>${esc(LANGS[r.lang] || r.lang)}</b>`);
  if (r.issue) add('issue', `<b>${esc(ISSUE_LABEL[r.issue] || r.issue)}</b>`);
  if (r.img) add('img', 'Có ảnh');
  if (r.price) add('price', 'Có giá');
  if (r.specs) add('specs', 'Có thông số');
  if (r.onlydup) add('onlydup', 'Chỉ trang trùng');
  else if (r.dup) add('dup', 'Gồm cả trang trùng & rác');
  $('#ftoggle').textContent = chips.length ? `Bộ lọc (${chips.length} đang bật)` : 'Bộ lọc';
  $('#fCount').hidden = $('#clearAll').hidden = !chips.length;
  $('#fCount').textContent = chips.length;
  $('#filters')?.classList.remove('open');
  $('#activeBar').innerHTML = chips.length ? `<div class="activebar">${chips.join('')}</div>` : '';
  $$('.achip', $('#activeBar')).forEach((b) => b.addEventListener('click', () => {
    const k = b.dataset.k;
    patch(k === 'onlydup' ? { onlydup: '', dup: '' } : { [k]: '' });
  }));
}

/* ---------- cột bộ lọc ---------- */
// Khối nào đang thu gọn (nhớ giữa các lần mở web). Mặc định chỉ mở Danh mục và Thương hiệu.
const FDEFAULT_CLOSED = ['kind', 'quick', 'lang', 'issue'];
let fClosed = new Set(FDEFAULT_CLOSED);
try { const v = JSON.parse(localStorage.getItem('fclosed-v3') || 'null'); if (Array.isArray(v)) fClosed = new Set(v); } catch {}
const saveClosed = () => { try { localStorage.setItem('fclosed-v3', JSON.stringify([...fClosed])); } catch {} };
const CHEV = '<svg class="chev" viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
const CARET = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 6 6-6 6" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg>';
const SEARCH_ICO = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="7" fill="none" stroke="currentColor" stroke-width="2"/><path d="m20 20-4-4" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>';

// Một khối lọc: bấm tiêu đề để thu gọn/mở. Khi thu gọn vẫn thấy giá trị đang chọn ở bên phải tiêu đề.
function fblock(id, title, summary, inner, active) {
  const closed = fClosed.has(id);
  return `<section class="fblock ${closed ? 'closed' : ''} ${active ? 'active' : ''}" data-b="${id}" id="fb-${id}">
    <button class="fhead" aria-expanded="${!closed}"><span class="fname">${title}</span><span class="fsum">${summary || ''}</span>${CHEV}</button>
    <div class="fbody">${inner}</div></section>`;
}
function bindBlock(el) {
  el.querySelector('.fhead').addEventListener('click', () => {
    const id = el.dataset.b;
    const closed = el.classList.toggle('closed');
    el.querySelector('.fhead').setAttribute('aria-expanded', !closed);
    closed ? fClosed.add(id) : fClosed.delete(id);
    saveClosed();
  });
}

async function renderFacets(r, params) {
  const box = $('#facetBody');
  if (!box) return;
  const kind = r.kind ?? 'product';
  const q = state.currentSite?.quality || {};
  const kinds = [['product', 'Sản phẩm', q.kinds?.product], ['listing', 'Trang danh mục', q.kinds?.listing], ['page', 'Bài viết', q.kinds?.page], ['all', 'Tất cả']];
  if (kind === 'junk') kinds.push(['junk', 'Trang rác']);
  const langList = Object.entries(q.langs || {}).filter(([l]) => l !== '?').sort((a, b) => b[1] - a[1]);
  const langs = [['', 'Tất cả'], ...(langList.length ? langList.map(([l, n]) => [l, LANGS[l] || l, n]) : Object.entries(LANGS).slice(0, 4).map(([l, t]) => [l, t]))];
  const issues = [['', 'Không lọc'], ...Object.entries(ISSUE_LABEL).map(([k, t]) => [k, t, q.issues?.[k]]).filter(([, , n]) => n == null || n > 0)];

  // danh sách chọn một (ô tròn), dùng chung cho Loại trang / Ngôn ngữ / Soi dữ liệu thiếu
  const radios = (key, rows, current) => `<ul class="flist">${rows.map(([v, t, n]) => {
    const on = String(current || '') === v;
    return `<li><button class="fopt ${on ? 'on' : ''}" data-set="${key}" data-v="${esc(v)}" aria-pressed="${on}"><i class="fdot" aria-hidden="true"></i><span class="ft">${esc(t)}</span>${n != null ? `<span class="fc">${fmt(n)}</span>` : ''}</button></li>`;
  }).join('')}</ul>`;
  const toggles = [['img', 'Có ảnh'], ['price', 'Có giá'], ['specs', 'Có bảng thông số']];
  const nOn = toggles.filter(([k]) => r[k] === '1');
  const kindName = kinds.find(([v]) => v === kind)?.[1] || kind;
  const loadingList = '<div class="fskel"><i></i><i></i><i></i><i></i><i></i></div>';

  // giữ danh mục/hãng cũ trong lúc tải để cột không bị giật
  const prevCat = $('#fb-category .fbody')?.innerHTML, prevBrand = $('#fb-brand .fbody')?.innerHTML;
  box.innerHTML = [
    fblock('kind', 'Loại trang', esc(kindName), radios('kind', kinds, kind), kind !== 'product'),
    fblock('category', 'Danh mục', '', prevCat || loadingList, r.cat || r.catg),
    fblock('brand', 'Thương hiệu', '', prevBrand || loadingList, r.brand),
    fblock('quick', 'Chỉ hiện', nOn.map(([, t]) => t).join(', '), `<div class="fswitches">${toggles.map(([k, t]) =>
      `<label class="fswitch"><input type="checkbox" data-chk="${k}" ${r[k] === '1' ? 'checked' : ''}><i aria-hidden="true"></i>${t}</label>`).join('')}</div>`, nOn.length),
    fblock('lang', 'Ngôn ngữ', r.lang ? esc(LANGS[r.lang] || r.lang) : '', radios('lang', langs, r.lang), r.lang),
    fblock('issue', 'Soi dữ liệu thiếu', r.issue ? esc(ISSUE_LABEL[r.issue] || r.issue) : (r.dup ? 'Gồm trang trùng' : ''), radios('issue', issues, r.issue)
      + `<label class="fswitch fsep"><input type="checkbox" id="dupChk" ${r.dup === '1' ? 'checked' : ''}><i aria-hidden="true"></i>Hiện cả trang trùng & rác</label>`, r.issue || r.dup),
  ].join('');
  if (prevCat) $('#fb-category').classList.add('loading');
  if (prevBrand) $('#fb-brand').classList.add('loading');
  $$('.fblock', box).forEach(bindBlock);
  $$('[data-set]', box).forEach((b) => b.addEventListener('click', () => {
    const k = b.dataset.set, v = b.dataset.v;
    patch({ [k]: k === 'kind' && v === 'product' ? '' : v });
  }));
  $$('[data-chk]', box).forEach((c) => c.addEventListener('change', () => patch({ [c.dataset.chk]: c.checked ? '1' : '' })));
  $('#dupChk').addEventListener('change', (e) => patch(e.target.checked ? { dup: '1' } : { dup: '', onlydup: '' }));

  let f;
  try { f = await api('/api/facets', { ...params, page: '', per: '', sort: '' }, 'facets'); } catch (e) {
    if (e.name === 'AbortError') return;
    $('#fb-category .fbody').innerHTML = `<p class="err small">${esc(e.message)}</p>`; return;
  }
  categoryTree(f.categories, f.n_categories, r);
  facetList('brand', 'thương hiệu', 'brand', f.brands, f.n_brands, r.brand);
}

// đặt số lượng vào tiêu đề khối (vd "Danh mục 599")
function setHeadCount(el, n, selectedText) {
  el.classList.remove('loading');
  el.querySelector('.fsum').innerHTML = selectedText ? esc(selectedText) : n ? `<span class="fc">${fmt(n)}</span>` : '';
}

// ô tìm nhanh trong khối; giữ con trỏ khi vẽ lại
function bindFacetSearch(body, id, draw) {
  const inp = body.querySelector('.fsearch input');
  if (!inp) return;
  inp.addEventListener('input', debounce(() => {
    state.facetQ[id] = inp.value;
    const pos = inp.selectionStart;
    draw();
    const again = body.querySelector('.fsearch input');
    again.focus(); again.setSelectionRange(pos, pos);
  }, 150));
}
const searchBox = (id, title) => `<div class="fsearch">${SEARCH_ICO}<input type="search" placeholder="Tìm ${title}…" value="${esc(state.facetQ[id] || '')}" aria-label="Tìm ${title}"></div>`;

/* Danh mục dạng cây: "Thiết bị đo › Đồng hồ vạn năng" → nút cha "Thiết bị đo" chứa con "Đồng hồ vạn năng".
   Bấm tên nút cha = lọc cả nhánh (catg); bấm nút lá = lọc đúng danh mục đó (cat). */
function categoryTree(rows, total, r) {
  const el = $('#fb-category');
  if (!el) return;
  const body = el.querySelector('.fbody');
  const selected = r.catg || r.cat || '';
  setHeadCount(el, total, '');
  // dựng cây
  const root = { kids: new Map(), n: 0 };
  for (const x of rows) {
    const parts = x.name.split(/\s›\s/);
    let node = root, path = '';
    parts.forEach((p, i) => {
      path = path ? `${path} › ${p}` : p;
      if (!node.kids.has(p)) node.kids.set(p, { name: p, path, kids: new Map(), n: 0, self: 0 });
      node = node.kids.get(p);
      node.n += x.n;
      if (i === parts.length - 1) node.self += x.n;
    });
  }
  const sortKids = (n) => [...n.kids.values()].sort((a, b) => b.n - a.n);
  // mở sẵn đường dẫn tới danh mục đang chọn
  state.catOpen = state.catOpen || new Set();
  if (selected) selected.split(/\s›\s/).reduce((acc, p) => { const path = acc ? `${acc} › ${p}` : p; state.catOpen.add(path); return path; }, '');

  const nodeHtml = (n, depth) => {
    const hasKids = n.kids.size > 0;
    const open = state.catOpen.has(n.path);
    const on = n.path === selected;
    const inBranch = !on && selected.startsWith(n.path + ' › ');
    const kids = hasKids && open ? sortKids(n).slice(0, state.facetOpen['cat:' + n.path] ? 200 : 12) : [];
    const more = hasKids && open && n.kids.size > 12 ? `<li><button class="fmore sub" data-kmore="${esc(n.path)}">${state.facetOpen['cat:' + n.path] ? 'Thu gọn' : `Xem thêm ${fmt(n.kids.size - 12)} mục`}</button></li>` : '';
    return `<li class="tnode d${Math.min(depth, 3)}">
      <div class="trow ${on ? 'on' : ''} ${inBranch ? 'branch' : ''}">
        ${hasKids ? `<button class="tcaret ${open ? 'open' : ''}" data-toggle="${esc(n.path)}" aria-label="${open ? 'Thu gọn' : 'Mở'} ${esc(n.name)}" aria-expanded="${open}">${CARET}</button>` : '<span class="tcaret none"></span>'}
        <button class="tname" data-cpick="${esc(n.path)}" data-leaf="${hasKids ? '' : '1'}" title="${esc(n.path)}"><span class="ft">${esc(n.name)}</span><span class="fc">${fmt(n.n)}</span></button>
      </div>
      ${kids.length ? `<ul class="tkids">${kids.map((k) => nodeHtml(k, depth + 1)).join('')}${more}</ul>` : ''}</li>`;
  };

  const draw = () => {
    const qv = fold(state.facetQ.category || '');
    const top = sortKids(root);
    let list;
    if (qv) {
      // khi tìm: hiện phẳng các danh mục khớp, kèm đường dẫn cha
      const hits = rows.filter((x) => fold(x.name).includes(qv)).slice(0, 80);
      list = hits.length ? `<ul class="flist">${hits.map((x) => {
        const parts = x.name.split(/\s›\s/); const last = parts.pop();
        return `<li><button class="fopt ${x.name === selected ? 'on' : ''}" data-cpick="${esc(x.name)}" data-leaf="1" title="${esc(x.name)}"><span class="ft">${esc(last)}${parts.length ? `<small>${esc(parts.join(' › '))}</small>` : ''}</span><span class="fc">${fmt(x.n)}</span></button></li>`;
      }).join('')}</ul>` : `<p class="fempty">Không có danh mục nào khớp “${esc(state.facetQ.category)}”.</p>`;
    } else {
      const shown = top.slice(0, state.facetOpen.category ? 300 : 8);
      list = top.length ? `<ul class="tree-f">${shown.map((n) => nodeHtml(n, 0)).join('')}</ul>
        ${top.length > 8 ? `<button class="fmore" data-more>${state.facetOpen.category ? 'Thu gọn' : `Xem thêm ${fmt(top.length - 8)} danh mục`}${CHEV}</button>` : ''}`
        : '<p class="fempty">Website này không có thông tin danh mục.</p>';
    }
    const selParts = selected ? selected.split(/\s›\s/) : [];
    body.innerHTML = `
      ${selected ? `<button class="fsel" data-clear title="Bỏ chọn danh mục"><span class="ft">${esc(selParts[selParts.length - 1])}${r.catg ? ' <em>(cả nhánh)</em>' : ''}${selParts.length > 1 ? `<small>${esc(selParts.slice(0, -1).join(' › '))}</small>` : ''}</span><span class="x" aria-hidden="true">✕</span></button>` : ''}
      ${rows.length > 8 ? searchBox('category', 'danh mục') : ''}
      ${list}
      ${total > rows.length ? `<p class="fempty">Đang dựng cây từ ${fmt(rows.length)}/${fmt(total)} danh mục nhiều trang nhất. Gõ vào ô tìm để thấy các mục khác.</p>` : ''}`;
    if (state.facetOpen.category) body.querySelector('[data-more]')?.classList.add('up');
    $$('[data-toggle]', body).forEach((b) => b.addEventListener('click', () => {
      const p = b.dataset.toggle;
      state.catOpen.has(p) ? state.catOpen.delete(p) : state.catOpen.add(p);
      draw();
    }));
    $$('[data-kmore]', body).forEach((b) => b.addEventListener('click', () => { const k = 'cat:' + b.dataset.kmore; state.facetOpen[k] = !state.facetOpen[k]; draw(); }));
    $$('[data-cpick]', body).forEach((b) => b.addEventListener('click', () => {
      const p = b.dataset.cpick;
      state.facetQ.category = '';
      if (p === selected) return patch({ cat: '', catg: '' });
      patch(b.dataset.leaf ? { cat: p, catg: '' } : { catg: p, cat: '' });
    }));
    body.querySelector('[data-clear]')?.addEventListener('click', () => patch({ cat: '', catg: '' }));
    body.querySelector('[data-more]')?.addEventListener('click', () => { state.facetOpen.category = !state.facetOpen.category; draw(); });
    bindFacetSearch(body, 'category', draw);
  };
  draw();
}

function facetList(id, title, key, rows, total, selected) {
  const el = $(`#fb-${id}`);
  if (!el) return;
  setHeadCount(el, total, '');
  const body = el.querySelector('.fbody');
  const draw = () => {
    const qv = fold(state.facetQ[id] || '');
    const list = qv ? rows.filter((x) => fold(x.name).includes(qv)) : rows;
    const shown = list.slice(0, qv || state.facetOpen[id] ? 80 : 8);
    body.innerHTML = `
      ${selected ? `<button class="fsel" data-clear title="Bỏ chọn"><span class="ft">${esc(selected)}</span><span class="x" aria-hidden="true">✕</span></button>` : ''}
      ${rows.length > 8 ? searchBox(id, title) : ''}
      ${rows.length ? `<ul class="flist ${state.facetOpen[id] || qv ? 'tall' : ''}">${shown.map((x) => `<li><button class="fopt ${x.name === selected ? 'on' : ''}" data-pick="${esc(x.name)}" title="${esc(x.name)}"><i class="fdot" aria-hidden="true"></i><span class="ft">${esc(x.name)}</span><span class="fc">${fmt(x.n)}</span></button></li>`).join('')}</ul>`
        : `<p class="fempty">Website này không có thông tin ${title}.</p>`}
      ${qv && !list.length ? `<p class="fempty">Không có ${title} nào khớp “${esc(state.facetQ[id])}”.</p>` : ''}
      ${!qv && list.length > 8 ? `<button class="fmore ${state.facetOpen[id] ? 'up' : ''}" data-more>${state.facetOpen[id] ? 'Thu gọn' : `Xem thêm ${fmt(Math.min(list.length, 80) - 8)} ${title}`}${CHEV}</button>` : ''}
      ${total > rows.length && (state.facetOpen[id] || qv) ? `<p class="fempty">Đang hiện ${fmt(rows.length)}/${fmt(total)} ${title} nhiều sản phẩm nhất. Gõ vào ô tìm để thấy các mục khác.</p>` : ''}`;
    $$('[data-pick]', body).forEach((b) => b.addEventListener('click', () => { state.facetQ[id] = ''; patch({ [key]: b.dataset.pick === selected ? '' : b.dataset.pick }); }));
    body.querySelector('[data-clear]')?.addEventListener('click', () => patch({ [key]: '' }));
    body.querySelector('[data-more]')?.addEventListener('click', () => { state.facetOpen[id] = !state.facetOpen[id]; draw(); });
    bindFacetSearch(body, id, draw);
  };
  draw();
}

/* ---------- kết quả ---------- */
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

/* ---------- chi tiết ---------- */
const JUNK = /(logo|icon|btn[-_]|button|sprite|banner|avatar|loading|placeholder|\/skins?\/|facebook|zalo|youtube|messenger|hotline|flag|cart|payment|blank\.gif|pixel|\.svg(\?|$))/i;

function openItemAt(i) {
  const it = state.list[i];
  if (it) openItem(it.site, it.id, true);
}

async function openItem(site, id, push = true) {
  state.openIndex = state.list.findIndex((x) => x.site === site && String(x.id) === String(id));
  if (push) history.replaceState(null, '', toHash({ ...getRoute(), item: `${site}~${id}` }));
  $('#drawer').hidden = false; $('#scrim').hidden = false;
  document.body.style.overflow = 'hidden';
  const body = $('#drawerBody');
  body.innerHTML = '<p class="muted">Đang tải…</p>';
  $('#prevBtn').disabled = state.openIndex <= 0 && +(state.listParams?.page || 1) <= 1;
  $('#nextBtn').disabled = state.openIndex < 0 || (state.openIndex >= state.list.length - 1 && (state.listParams?.page || 1) * 48 >= state.total);
  const pos = state.openIndex >= 0 ? ((state.listParams?.page || 1) - 1) * 48 + state.openIndex + 1 : 0;
  $('#navPos').textContent = pos ? `${fmt(pos)} / ${fmt(state.total)}` : '';
  $('#urlChip').hidden = true;
  let d;
  try { d = await api('/api/item', { site, id }, 'item'); } catch (e) {
    if (e.name === 'AbortError') return;
    body.innerHTML = `<p class="err">${esc(e.message)}</p>`; return;
  }
  renderItem(d);
  body.scrollTop = 0;
  $('#closeBtn').focus({ preventScroll: true });
}

function closeItem() {
  if ($('#drawer').hidden) return;
  $('#drawer').hidden = true; $('#scrim').hidden = true;
  document.body.style.overflow = '';
  const r = getRoute();
  if (r.item) { delete r.item; history.replaceState(null, '', toHash(r)); }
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

// tab "Xem trang gốc": nhúng thẳng website gốc vào khung. Khung được tải ngay;
// song song hỏi máy chủ xem website có chặn nhúng không, nếu chặn thì thay bằng nút mở tab mới.
function liveFrame(d, tb) {
  const url = safeUrl(d.url);
  tb.innerHTML = `<div class="livebar"><span class="liveurl" title="${esc(d.url)}">${esc(d.url)}</span>
      <button class="btn" id="reloadLive">Tải lại</button><a class="btn primary" href="${esc(url)}" target="_blank" rel="noopener">Mở trong tab mới ↗</a></div>
    <div class="liveframe"><div class="livewait">Đang tải ${esc(host(d.url))}… Website gốc có thể tải chậm vài giây.</div>
    <iframe src="${esc(url)}" title="Trang gốc" referrerpolicy="no-referrer" sandbox="allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox allow-forms"></iframe></div>`;
  const f = tb.querySelector('iframe');
  f.addEventListener('load', () => tb.querySelector('.livewait')?.remove());
  $('#reloadLive', tb).addEventListener('click', () => { f.src = url; });
  api('/api/frame', { site: d.site, id: d.id }, 'frame').then((info) => {
    if (info.embeddable || !f.isConnected) return;
    tb.querySelector('.liveframe').outerHTML = `<div class="liveframe blocked"><div><b>Website này không cho xem lồng trong trang khác</b>
      <p>${esc(info.reason || '')}. Bấm nút bên dưới để mở trang gốc trong tab mới của trình duyệt.</p>
      <a class="btn primary" href="${esc(url)}" target="_blank" rel="noopener">Mở ${esc(host(d.url))} ↗</a></div></div>`;
    $('#reloadLive', tb)?.remove();
  }).catch(() => {});
}

function specTables(md) {
  let h = '';
  for (const t of md.tables || []) {
    const rows = t.rows || [];
    if (!rows.length) continue;
    h += `<div class="spec-wrap"><table class="spec">${t.caption ? `<caption>${esc(t.caption)}</caption>` : ''}${rows.map((row) => `<tr>${(row.cells || []).map((c) => {
      const tag = row.head || c.header ? 'th' : 'td';
      return `<${tag}${c.colSpan > 1 ? ` colspan="${+c.colSpan}"` : ''}${c.rowSpan > 1 ? ` rowspan="${+c.rowSpan}"` : ''}>${esc(c.text)}</${tag}>`;
    }).join('')}</tr>`).join('')}</table></div>`;
  }
  return h;
}

function renderMarkdown(md) {
  if (!md) return '<p class="muted">Không có nội dung dạng văn bản.</p>';
  if (window.marked && window.DOMPurify) {
    const html = window.marked.parse(md, { breaks: true, gfm: true });
    const clean = window.DOMPurify.sanitize(html, { FORBID_TAGS: ['style', 'form', 'input', 'iframe'] });
    return `<div class="prose">${clean}</div>`;
  }
  return `<pre class="raw">${esc(md)}</pre>`;
}

function cleanHtml(clean) {
  if (!clean) return '<p class="muted">Chưa có nội dung đã lọc cho trang này.</p>';
  const sp = clean.specs || [];
  const paras = (clean.text || '').split('\n').filter(Boolean);
  const isHead = (p) => (p.length < 90 && !/[.;,:]$/.test(p) && p === p.toUpperCase() && /[A-ZĐÂĂÊÔƠƯ]/.test(p))
    || (p.length < 70 && /^(#+\s|giới thiệu|tính năng|đặc điểm|ứng dụng|thông số|mô tả|tổng quan|features|specifications|description|overview|applications)/i.test(p));
  const para = (p) => {
    if (/^\|.*\|$/.test(p)) return '';
    if (isHead(p)) return `<h4>${esc(p.replace(/^#+\s*/, ''))}</h4>`;
    if (/^[•·*\-–]\s/.test(p)) return `<li>${esc(p.replace(/^[•·*\-–]\s*/, ''))}</li>`;
    return `<p>${esc(p)}</p>`;
  };
  const body = paras.map(para).join('').replace(/(<li>.*?<\/li>)+/g, (m) => `<ul>${m}</ul>`);
  const note = clean.start === 'dữ liệu có cấu trúc' ? 'Dữ liệu sản phẩm có cấu trúc do bộ cào xuất ra.'
    : `Đã bỏ menu, chân trang, thông tin liên hệ và sản phẩm liên quan. Giữ ${fmt(clean.kept_lines || 0)}/${fmt(clean.total_lines || 0)} dòng của trang gốc.${clean.cut ? ` Cắt từ mục “${esc(clean.cut.slice(0, 60))}” trở xuống.` : ''}`;
  return `<div class="rawbar">${note}</div>
    ${sp.length ? `<h3 class="sec">Thông số kỹ thuật</h3><div class="spec-wrap"><table class="spec">${sp.map(([a, b]) => `<tr><td>${esc(a)}</td><td>${esc(b)}</td></tr>`).join('')}</table></div>` : ''}
    ${paras.length ? `<h3 class="sec">Mô tả</h3><div class="prose clean">${body}</div>` : ''}
    ${!sp.length && !paras.length ? '<div class="empty"><b>Trang không có nội dung chính</b>Sau khi lọc, trang này không còn thông số hay mô tả nào. Website gốc có thể chưa cập nhật nội dung (ví dụ chỉ ghi “Nội dung đang cập nhật”).</div>' : ''}`;
}

function renderItem(d) {
  const data = d.data || {};
  const md = data.metadata || {};
  const inline = (md.inlineImages || []).filter((x) => x && x.url);
  const allImgs = [...new Set([d.image, ...inline.map((x) => x.url), ...(data.imageUrls || [])].filter(Boolean))];
  const gallery = allImgs.filter((u, i) => (i === 0 && u === d.image) || !JUNK.test(u)).slice(0, 25);
  const docs = md.documentUrls || [];
  const specHtml = specTables(md);
  const priceRaw = d.price_raw != null ? `<small>Giá gốc trên web: ${esc(d.price_raw)}</small>` : '';
  const SRC = { 'nội dung': 'lấy từ nội dung trang', 'đường dẫn': 'lấy từ đường dẫn trang', 'suy từ tên': 'suy từ tên sản phẩm', breadcrumb: 'lấy từ đường dẫn điều hướng', 'hãng của website': 'theo hãng sở hữu website' };
  const src = (s) => (s && SRC[s] ? ` <span class="src" title="Crawler không ghi trường này; hệ thống tự ${SRC[s]}">${SRC[s]}</span>` : '');
  const facts = [
    ['Mã hàng', d.sku ? `<span class="mono">${esc(d.sku)}</span>${src(d.sku_src)}` : '—'],
    ['Thương hiệu', d.brand ? `<a href="#" data-brand="${esc(d.brand)}">${esc(d.brand)}</a>${src(d.brand_src)}` : '—'],
    ['Danh mục', d.category ? `<a href="#" data-cat="${esc(d.category)}">${esc(d.category)}</a>${src(d.cat_src)}` : '—'],
    ['Loại trang', esc(KIND_LABEL[d.kind] || d.kind)],
    ['Ngôn ngữ', esc(LANGS[d.lang] || d.lang || '—')],
    ['Website', esc(d.site)],
    ['Ngày cào', `<span class="num">${esc(when(d.crawled_at))}</span>`],
  ];
  if (d.removed_at) facts.push(['Đã gỡ khỏi web', esc(d.removed_at)]);

  const clean = d.clean || null;
  const hasClean = clean && (clean.text || (clean.specs || []).length);
  const tabs = [
    ['clean', 'Nội dung đã lọc', clean ? (clean.specs || []).length || '' : ''],
    ...(specHtml ? [['specs', 'Bảng thông số gốc', (md.tables || []).length]] : []),
    ['content', 'Toàn bộ trang', ''],
    ['live', 'Xem trang gốc', ''],
    ['images', 'Hình ảnh', allImgs.length],
    ['text', 'Văn bản gốc', ''],
    ['json', 'Dữ liệu JSON', ''],
  ];
  const first = hasClean ? 'clean' : specHtml ? 'specs' : 'content';
  const issues = (d.issues || '').split(',').filter(Boolean);
  const dupBanner = d.dup_of ? `<div class="banner warn">Trang này đã bị ẩn vì <b>${esc((DUP_LABEL[d.dup_reason] || d.dup_reason || 'trùng lặp').toLowerCase())}</b>: ${esc(d.dup_title || '')}.
      <a href="#" id="openCanon">Mở trang gốc trong dữ liệu</a></div>` : d.kind === 'junk' ? '<div class="banner bad">Trang này được xếp vào loại <b>trang rác</b> (giỏ hàng, đăng nhập, tìm kiếm, trang lỗi…) nên bị ẩn khỏi danh sách.</div>' : '';

  const chip = $('#urlChip');
  chip.href = safeUrl(d.url); chip.hidden = !d.url;
  try { const u = new URL(d.url); $('#urlText').innerHTML = `<b>${esc(u.host.replace(/^www\./, ''))}</b>${esc(decodeURI(u.pathname + u.search))}`; } catch { $('#urlText').textContent = d.url || ''; }
  $('#drawerBody').innerHTML = `${dupBanner}
    <div class="d-head">
      <div class="gallery">
        <div class="main-img" id="mainImg">${img(gallery[0], d.title)}</div>
        ${gallery.length > 1 ? `<div class="thumbs">${gallery.slice(0, 12).map((u, i) => `<button data-src="${esc(u)}" class="${i ? '' : 'on'}" aria-label="Ảnh ${i + 1}">${img(u)}</button>`).join('')}</div>` : ''}
      </div>
      <div>
        <div class="d-pills"><span class="pill ${d.kind === 'product' ? 'accent' : ''}">${esc(KIND_LABEL[d.kind] || d.kind)}</span> ${langPill(d.lang)}
        ${issues.map((k) => `<span class="pill warn">${esc(ISSUE_LABEL[k] || k)}</span>`).join(' ')}</div>
        <h2 class="d-title">${esc(d.title || '(không có tiêu đề)')}</h2>
        <div class="d-price">${priceHtml(d, '')}${priceRaw}</div>
        <dl class="kv">${facts.map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join('')}</dl>
        <div class="d-actions">
          <button class="btn primary" id="seeLive">Xem trang gốc tại đây</button>
          <a class="btn" href="${esc(safeUrl(d.url))}" target="_blank" rel="noopener">Mở tab mới ↗</a>
          <button class="btn" id="copyUrl">Sao chép đường dẫn</button>
        </div>
        ${docs.length ? `<h4 style="margin:18px 0 0;font-size:14px">Tài liệu đính kèm (${docs.length})</h4><ul class="docs">${docs.slice(0, 20).map((u) => `<li><a href="${esc(safeUrl(u))}" target="_blank" rel="noopener">${esc(decodeURIComponent(String(u).split('/').pop() || u))}</a></li>`).join('')}</ul>` : ''}
      </div>
    </div>
    <div class="tabs" role="tablist">${tabs.map(([k, t, n]) => `<button role="tab" data-t="${k}" class="${k === first ? 'on' : ''}${k === 'live' ? ' live' : ''}">${k === 'live' ? '<i class="livedot" aria-hidden="true"></i>' : ''}${t}${n ? `<span class="n">${n}</span>` : ''}</button>`).join('')}</div>
    <div id="tabBody"></div>`;

  const body = $('#drawerBody');
  const show = (k) => {
    $$('.tabs button', body).forEach((b) => b.classList.toggle('on', b.dataset.t === k));
    const tb = $('#tabBody');
    if (k === 'clean') tb.innerHTML = cleanHtml(clean);
    if (k === 'specs') tb.innerHTML = specHtml;
    if (k === 'content') tb.innerHTML = renderMarkdown(md.markdown || data.body);
    if (k === 'live') liveFrame(d, tb);
    if (k === 'images') tb.innerHTML = allImgs.length ? `<p class="muted">Toàn bộ ${allImgs.length} ảnh tìm thấy, kể cả ảnh giao diện như logo, nút bấm.</p><div class="imgwall">${allImgs.map((u) => `<figure><a href="${esc(safeUrl(u))}" target="_blank" rel="noopener">${img(u)}</a><figcaption title="${esc(u)}">${esc(String(u).split('/').pop())}</figcaption></figure>`).join('')}</div>` : '<p class="muted">Không có ảnh.</p>';
    if (k === 'text') tb.innerHTML = `<div class="rawbar">Văn bản thô bóc từ trang (${fmt((data.body || '').length)} ký tự)</div><pre class="raw">${esc(data.body || '')}</pre>${data.description ? `<h4>Mô tả</h4><pre class="raw">${esc(data.description)}</pre>` : ''}`;
    if (k === 'json') {
      const { markdown, ...rest } = md;
      tb.innerHTML = `<div class="rawbar">Toàn bộ dữ liệu crawler lưu cho trang này (trừ trường markdown, đã hiện ở tab “Toàn bộ trang”).</div><pre class="raw">${esc(JSON.stringify({ id: d.cid, url: d.url, crawler_fields: data.crawler, ...rest, imageUrls: data.imageUrls }, null, 2))}</pre>`;
    }
  };
  show(first);
  $('#openCanon')?.addEventListener('click', (e) => { e.preventDefault(); openItem(d.site, d.dup_of, true); });
  $$('.tabs button', body).forEach((b) => b.addEventListener('click', () => show(b.dataset.t)));
  $('#seeLive').addEventListener('click', () => { show('live'); $('.tabs', body).scrollIntoView({ behavior: 'smooth', block: 'start' }); });
  $$('.thumbs button', body).forEach((b) => b.addEventListener('click', () => {
    $('#mainImg').innerHTML = img(b.dataset.src, d.title);
    $$('.thumbs button', body).forEach((x) => x.classList.toggle('on', x === b));
  }));
  $('#copyUrl').addEventListener('click', async (e) => {
    try { await navigator.clipboard.writeText(d.url); e.target.textContent = 'Đã sao chép'; } catch { e.target.textContent = 'Không sao chép được'; }
  });
  $$('[data-cat],[data-brand]', body).forEach((a) => a.addEventListener('click', (e) => {
    e.preventDefault(); closeItem();
    const r = getRoute();
    go({ scope: r.scope?.startsWith('member:') ? r.scope : `site:${d.site}`, cat: a.dataset.cat, brand: a.dataset.brand });
  }));
}


/* ---------- nạp dữ liệu ---------- */
const mb = (n) => (n >= 1 << 30 ? (n / (1 << 30)).toFixed(1).replace('.', ',') + ' GB' : n >= 1 << 20 ? (n / (1 << 20)).toFixed(1).replace('.', ',') + ' MB' : Math.max(1, Math.round(n / 1024)) + ' KB');
let importPoll = null;

async function renderImport() {
  clearTimeout(importPoll);
  view.innerHTML = `<div class="crumbs"><a href="#/">Tổng quan</a></div>
    <h1>Nạp dữ liệu</h1>
    <p class="lede">Tải lên file dump xuất từ MIP (<span class="mono">tên-website.dump.sql.gz</span>). Website tự lưu file vào thư mục DUM_MIP, đọc toàn bộ trang, lọc nội dung chính, tìm trang trùng, chuẩn hoá mã hàng, hãng và danh mục, rồi hiện lên mục tương ứng. File lớn (vài trăm MB) mất vài phút.</p>
    <div class="imp-grid">
      <section class="card imp-up" id="impUp">
        <h4>Tải file mới</h4>
        <label class="drop" id="drop" tabindex="0">
          <input type="file" id="impFile" accept=".gz" hidden>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V5m0 0-4 4m4-4 4 4M5 19h14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
          <b id="dropName">Kéo thả file .dump.sql.gz vào đây</b>
          <span id="dropHint">hoặc bấm để chọn file trên máy</span>
        </label>
        <div class="imp-fields" id="impFields" hidden>
          <label>Tên website <small>(tên thư mục trong DUM_MIP)</small><input id="impFolder" placeholder="vd: advantech.com" autocomplete="off"></label>
          <label>Nhóm ngành<select id="impGroup"><option value="">Chưa xếp nhóm (để sau)</option></select></label>
          <label id="impUnitWrap">Tên hiển thị trên thanh bên<input id="impUnit" placeholder="vd: Advantech" autocomplete="off"></label>
          <p class="imp-warn" id="impWarn" hidden></p>
          <button class="btn primary" id="impGo">Tải lên và xử lý</button>
        </div>
        <div id="impProgress"></div>
      </section>
      <section class="card imp-job" id="impJob"><h4>Tiến trình</h4><p class="muted small">Chưa có lượt xử lý nào. Tải file lên hoặc bấm “Nạp lại” ở bảng bên dưới.</p></section>
    </div>
    <h2>Các file trong DUM_MIP</h2>
    <div id="impList"><p class="muted">Đang đọc…</p></div>`;
  let st;
  try { st = await api('/api/import/status'); } catch (e) {
    $('#impList').innerHTML = `<div class="empty"><b>Không mở được mục nạp dữ liệu</b>${esc(e.message)}</div>`;
    $('#impUp').hidden = true; return;
  }
  state.importStatus = st;
  $('#impGroup').innerHTML += st.groups.map((g, i) => `<option value="${i}">${esc(g)}</option>`).join('');
  drawSources(st);
  const last = st.jobs[st.jobs.length - 1];
  if (last) watchJob(last.id);

  const pick = (f) => {
    if (!f) return;
    state.importFile = f;
    const ok = /\.dump\.sql\.gz$/i.test(f.name);
    $('#dropName').textContent = f.name;
    $('#dropHint').textContent = ok ? mb(f.size) : 'Chỉ nhận file .dump.sql.gz xuất từ MIP';
    $('#drop').classList.toggle('bad', !ok);
    $('#impFields').hidden = !ok;
    if (!ok) return;
    const key = f.name.replace(/\.dump\.sql\.gz$/i, '').toLowerCase();
    const ex = st.sources.find((x) => x.key === key);
    $('#impFolder').value = ex ? ex.folder : key.replace(/^www\./, '');
    $('#impUnit').value = '';
    if (ex?.group) { $('#impGroup').value = ''; $('#impGroup').disabled = true; }
    else $('#impGroup').disabled = false;
    $('#impUnitWrap').hidden = !!ex?.group;
    const w = $('#impWarn');
    w.hidden = !ex;
    if (ex) w.innerHTML = `Đã có dữ liệu <b>${esc(key)}</b>${ex.group ? ` trong nhóm “${esc(ex.group)}”` : ''}. File mới sẽ <b>thay thế</b> bản cũ (${mb(ex.size)}).`;
    if (f.size * 12 + 2 * (1 << 30) > st.free) {
      w.hidden = false;
      w.innerHTML += ` Ổ đĩa chỉ còn ${mb(st.free)}, có thể không đủ chỗ để xử lý file này.`;
    }
  };
  const drop = $('#drop');
  drop.addEventListener('click', (e) => { if (e.target.tagName !== 'INPUT') { e.preventDefault(); $('#impFile').click(); } });
  drop.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#impFile').click(); } });
  $('#impFile').addEventListener('change', (e) => pick(e.target.files[0]));
  ['dragenter', 'dragover'].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.add('over'); }));
  ['dragleave', 'drop'].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.remove('over'); }));
  drop.addEventListener('drop', (e) => pick(e.dataTransfer.files[0]));
  $('#impGo').addEventListener('click', upload);
}

function drawSources(st) {
  const rows = [...st.sources].sort((a, b) => b.mtime - a.mtime);
  $('#impList').innerHTML = `<div class="board"><table class="rows"><thead><tr><th>Website</th><th class="hide-sm">File</th><th class="r">Dung lượng</th><th class="hide-sm">Ngày file</th><th>Trạng thái</th><th></th></tr></thead><tbody>
    ${rows.map((x) => `<tr><td><div class="unit">${x.imported ? `<a href="#/?scope=site:${esc(x.key)}">${esc(x.key)}</a>` : esc(x.key)}</div><div class="sub">${esc(x.group || 'Chưa xếp nhóm')}</div></td>
      <td class="hide-sm mono sub">${esc(x.folder)}/${esc(x.file)}</td><td class="r num">${mb(x.size)}</td>
      <td class="hide-sm num sub">${esc(new Date(x.mtime * 1000).toLocaleString('vi-VN'))}</td>
      <td>${x.fresh ? '<span class="pill ok">Đã nạp</span>' : x.imported ? '<span class="pill warn">Có file mới chưa nạp</span>' : '<span class="pill">Chưa nạp</span>'}</td>
      <td class="r"><button class="btn" data-run="${esc(x.folder)}" data-force="${x.fresh ? 1 : ''}">${x.fresh ? 'Nạp lại' : 'Nạp ngay'}</button></td></tr>`).join('')}
    </tbody></table></div>
    <p class="muted small">Ổ đĩa còn trống ${mb(st.free)}. “Nạp lại” xử lý lại từ đầu file đang có, dùng khi quy tắc lọc thay đổi.</p>`;
  $$('[data-run]').forEach((b) => b.addEventListener('click', async () => {
    try {
      const j = await send('POST', `/api/import/run?folder=${encodeURIComponent(b.dataset.run)}${b.dataset.force ? '&force=1' : ''}`);
      watchJob(j.id);
      $('#impJob').scrollIntoView({ behavior: 'smooth', block: 'center' });
    } catch (e) { alert(e.message); }
  }));
}

function upload() {
  const f = state.importFile;
  const folder = $('#impFolder').value.trim().toLowerCase();
  if (!f || !folder) { $('#impFolder').focus(); return; }
  const qs = new URLSearchParams({ folder, name: f.name, group: $('#impGroup').value, unit: $('#impUnit').value.trim() });
  if ($('#impGroup').value === '') qs.delete('group');
  const xhr = new XMLHttpRequest();
  xhr.open('PUT', '/api/import/upload?' + qs);
  $('#impGo').disabled = true;
  const bar = $('#impProgress');
  bar.innerHTML = '<div class="pbar"><i style="width:0%"></i></div><p class="small muted" id="upTxt">Đang tải lên…</p>';
  xhr.upload.onprogress = (e) => {
    if (!e.lengthComputable) return;
    const p = Math.round((e.loaded / e.total) * 100);
    bar.querySelector('i').style.width = p + '%';
    $('#upTxt').textContent = `Đang tải lên ${p}% (${mb(e.loaded)} / ${mb(e.total)})`;
  };
  xhr.onload = () => {
    let d = {};
    try { d = JSON.parse(xhr.responseText); } catch {}
    $('#impGo').disabled = false;
    if (xhr.status !== 200) { bar.innerHTML = `<p class="err small">${esc(d.error || 'Lỗi ' + xhr.status)}</p>`; return; }
    bar.innerHTML = '<p class="small ok-t">Đã tải lên xong. Đang xử lý ở khung Tiến trình.</p>';
    $('#impFields').hidden = true;
    watchJob(d.id);
  };
  xhr.onerror = () => { $('#impGo').disabled = false; bar.innerHTML = '<p class="err small">Mất kết nối với máy chủ khi đang tải lên.</p>'; };
  xhr.send(f);
}

async function watchJob(id) {
  clearTimeout(importPoll);
  if (getRoute().view !== 'import') return;
  let j;
  try { j = await api('/api/import/job', { id }); } catch { return; }
  const box = $('#impJob');
  if (!box) return;
  const secs = Math.round(((j.state === 'running' ? Date.now() : new Date(j.finished)) - new Date(j.started)) / 1000);
  j.log = j.log || [];
  const done = j.log.filter((l) => /^✔/.test(l));
  box.innerHTML = `<h4>Tiến trình <span class="pill ${j.state === 'ok' ? 'ok' : j.state === 'error' ? 'bad' : 'accent'}">${j.state === 'running' ? 'Đang chạy' : j.state === 'ok' ? 'Xong' : 'Lỗi'}</span></h4>
    <p class="jobline"><b>${esc(j.folder)}</b>${j.file ? ` · ${esc(j.file)}` : ''}</p>
    <p class="jobstage">${j.state === 'running' ? '<i class="spin" aria-hidden="true"></i>' : ''}${esc(j.stage)} <span class="muted num">(${Math.floor(secs / 60)} phút ${secs % 60} giây)</span></p>
    ${j.state === 'ok' ? `<p class="small">${done.map((l) => esc(l)).join('<br>') || 'File không đổi so với lần nạp trước, không cần xử lý lại.'}</p>
      <p><a class="btn primary" href="#/?scope=site:${esc(done.length ? done[0].replace(/^✔\s*([^:]+):.*/, '$1') : j.folder)}">Xem dữ liệu</a></p>` : ''}
    <details class="joblog" ${j.state === 'error' ? 'open' : ''}><summary>Nhật ký xử lý (${j.log.length} dòng)</summary><pre class="raw">${esc(j.log.join('\n'))}</pre></details>`;
  const pre = box.querySelector('pre'); if (pre) pre.scrollTop = pre.scrollHeight;
  if (j.state === 'running') importPoll = setTimeout(() => watchJob(id), 1000);
  else if (!state.jobSeen?.[id]) {
    state.jobSeen = { ...(state.jobSeen || {}), [id]: 1 };
    state.overview = null; state.siteCache = {};
    try { state.overview = await api('/api/overview'); renderTree(); const st = await api('/api/import/status'); drawSources(st); } catch {}
  }
}


/* ---------- mật khẩu (chỉ quản trị) ---------- */
async function renderAccount() {
  if (state.me.role !== 'admin') { view.innerHTML = '<div class="empty"><b>Chỉ quản trị mới đổi được mật khẩu</b>Liên hệ người quản trị nếu cần đổi mật khẩu xem.</div>'; return; }
  view.innerHTML = `<div class="crumbs"><a href="#/">Tổng quan</a></div>
    <h1>Mật khẩu</h1>
    <p class="lede">Website có 2 mật khẩu. Ai nhập đúng thì được vào, và máy đó nhớ đăng nhập 7 ngày. Đổi mật khẩu nào thì mọi máy đang dùng mật khẩu đó bị đăng xuất và phải nhập lại.</p>
    <div class="acc-grid" id="accGrid"><p class="muted">Đang tải…</p></div>`;
  let d;
  try { d = await api('/api/users'); } catch (e) { $('#accGrid').innerHTML = `<p class="err">${esc(e.message)}</p>`; return; }
  const card = (role, title, desc, status) => `<section class="card"><h4>${title} ${status}</h4><p class="small muted">${desc}</p>
    <form class="imp-fields" data-role="${role}" autocomplete="off">
      <label>Mật khẩu ${role === 'admin' ? 'quản trị' : 'xem'} mới <small>(ít nhất 8 ký tự)</small><input type="password" name="pw" minlength="8" required autocomplete="new-password"></label>
      <label>Nhập lại<input type="password" name="pw2" required autocomplete="new-password"></label>
      <label>Mật khẩu quản trị hiện tại <small>(để xác nhận)</small><input type="password" name="cur" required autocomplete="current-password"></label>
      <p class="small" role="status"></p>
      <div class="acc-actions"><button class="btn primary">${role === 'viewer' && !d.viewer ? 'Bật mật khẩu xem' : 'Đổi mật khẩu'}</button>${role === 'viewer' && d.viewer ? '<button type="button" class="btn danger" id="viewerOff">Tắt mật khẩu xem</button>' : ''}</div>
    </form></section>`;
  $('#accGrid').innerHTML = card('viewer', 'Mật khẩu xem', 'Đưa cho nhân viên cần xem dữ liệu. Không vào được mục Nạp dữ liệu.', d.viewer ? '<span class="pill ok">Đang bật</span>' : '<span class="pill">Đang tắt</span>')
    + card('admin', 'Mật khẩu quản trị', 'Xem dữ liệu, nạp dữ liệu và đổi mật khẩu. Chỉ người phụ trách giữ.', '<span class="pill accent">Đang dùng</span>');
  $$('#accGrid form').forEach((f) => f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const out = f.querySelector('[role=status]');
    const say = (t, ok) => { out.textContent = t; out.className = 'small ' + (ok ? 'ok-t' : 'err'); };
    if (f.pw.value !== f.pw2.value) return say('Hai lần nhập mật khẩu mới không khớp.');
    try {
      await send('POST', '/api/users', { role: f.dataset.role, password: f.pw.value, current: f.cur.value });
      f.reset();
      say(f.dataset.role === 'admin' ? 'Đã đổi mật khẩu quản trị. Máy này vẫn đăng nhập; các máy khác phải nhập mật khẩu mới.' : 'Đã lưu mật khẩu xem. Các máy dùng mật khẩu xem cũ phải nhập lại.', true);
      if (f.dataset.role === 'viewer') setTimeout(renderAccount, 1500);
    } catch (err) { say(err.message); }
  }));
  $('#viewerOff')?.addEventListener('click', async () => {
    if (!confirm('Tắt mật khẩu xem? Mọi người đang dùng mật khẩu xem sẽ bị đăng xuất, chỉ quản trị vào được website.')) return;
    try { await send('DELETE', '/api/users'); renderAccount(); } catch (e) { alert(e.message); }
  });
}

/* ---------- khung ---------- */
async function render() {
  if (!state.me) {
    try { state.me = await api('/api/me'); } catch { return; }
    $('#userMenu').hidden = false;
    $('#userName').textContent = $('#userName2').textContent = state.me.name;
    $('#userRole').textContent = state.me.role === 'admin' ? 'Xem, nạp dữ liệu, đổi mật khẩu' : 'Chỉ xem dữ liệu';
    $('#accLink').hidden = state.me.role !== 'admin';
  }
  if (!state.overview) {
    try { state.overview = await api('/api/overview'); } catch (e) {
      view.innerHTML = `<div class="empty"><b>Chưa đọc được dữ liệu</b>${esc(e.message)}. Hãy chạy <span class="mono">python3 viewer/importer.py</span> rồi tải lại trang.</div>`; return;
    }
  }
  const r = getRoute();
  renderTree();
  if (document.activeElement !== $('#q')) $('#q').value = r.q || '';
  $('#rail').classList.remove('open');
  if (!r.item) closeItem();
  if (r.view === 'import' && state.me.role === 'admin') { state.renderedScope = null; return renderImport(); }
  if (r.view === 'account') { state.renderedScope = null; return renderAccount(); }
  if (!r.scope && !r.q) { state.renderedScope = null; return renderHome(); }
  return renderBrowse(r);
}

const liveSearch = debounce(() => {
  const q = $('#q').value.trim();
  const r = getRoute();
  if (q === (r.q || '')) return;
  const scope = $('#searchScope').value || r.scope || 'all';
  go({ ...Object.fromEntries(Object.entries(r).filter(([k]) => !FILTER_KEYS.includes(k) || ['kind', 'lang', 'dup'].includes(k))), scope, q });
}, 450);
$('#q').addEventListener('input', liveSearch);
$('#searchForm').addEventListener('submit', (e) => { e.preventDefault(); liveSearch(); });
$('#searchScope').addEventListener('change', () => { const q = $('#q').value.trim(); go({ scope: $('#searchScope').value, q }); });
$('#closeBtn').addEventListener('click', closeItem);
$('#fullBtn').addEventListener('click', () => {
  const full = $('#drawer').classList.toggle('full');
  $('#fullBtn').title = full ? 'Thu nhỏ lại' : 'Phóng to toàn màn hình';
  try { localStorage.setItem('modal-full', full ? '1' : ''); } catch {}
});
try { if (localStorage.getItem('modal-full')) $('#drawer').classList.add('full'); } catch {}
$('#scrim').addEventListener('click', closeItem);
$('#prevBtn').addEventListener('click', () => step(-1));
$('#nextBtn').addEventListener('click', () => step(1));
$('#railToggle').addEventListener('click', () => $('#rail').classList.toggle('open'));
document.addEventListener('keydown', (e) => {
  const typing = /INPUT|SELECT|TEXTAREA/.test(document.activeElement?.tagName || '');
  if ($('#drawer').hidden) {
    if (e.key === '/' && !typing) { e.preventDefault(); $('#q').focus(); }
    return;
  }
  if (e.key === 'Escape') closeItem();
  if (!typing && e.key === 'ArrowRight') step(1);
  if (!typing && e.key === 'ArrowLeft') step(-1);
});
$('#userBtn').addEventListener('click', (e) => {
  e.stopPropagation();
  const open = $('#userPop').hidden;
  $('#userPop').hidden = !open; $('#userBtn').setAttribute('aria-expanded', open);
});
document.addEventListener('click', (e) => { if (!e.target.closest('#userMenu')) $('#userPop').hidden = true; });
$('#userPop').addEventListener('click', (e) => { if (e.target.tagName === 'A') $('#userPop').hidden = true; });
$('#logoutBtn').addEventListener('click', async () => { try { await send('POST', '/api/logout'); } catch {} location.replace('/login'); });
$('#themeBtn').addEventListener('click', () => {
  const dark = document.documentElement.dataset.theme === 'dark';
  document.documentElement.dataset.theme = dark ? 'light' : 'dark';
  try { localStorage.setItem('theme-v2', document.documentElement.dataset.theme); } catch {}
});
try { const t = localStorage.getItem('theme-v2'); if (t) document.documentElement.dataset.theme = t; } catch {}
window.addEventListener('hashchange', () => render());
render();

/* ---------- tên tab trình duyệt theo trang đang xem ---------- */
{
  const BASE_TITLE = 'Dữ liệu crawl';
  const setTitle = () => {
    const h = view.querySelector('h1');
    const t = h ? h.textContent.trim() : '';
    const nt = t && t !== 'Tổng quan dữ liệu' ? `${t} · ${BASE_TITLE}` : BASE_TITLE;
    if (document.title !== nt) document.title = nt;
  };
  new MutationObserver(setTitle).observe(view, { childList: true, subtree: true });
}
