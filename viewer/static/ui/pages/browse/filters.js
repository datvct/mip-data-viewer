import { ISSUE_LABEL, LANGS } from "../../components/product-presentation.js";
import { $, $$ } from "../../core/dom.js";
import { debounce, esc, fmt, fold } from "../../core/format.js";
import { api } from "../../core/http.js";
import { patch } from "../../core/router.js";
import { state } from "../../core/state.js";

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

export { renderActiveBar, renderFacets };
