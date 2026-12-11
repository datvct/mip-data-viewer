import { $ } from "../core/dom.js";
import { esc, fmt, host } from "../core/format.js";
import { getRoute } from "../core/router.js";
import { state } from "../core/state.js";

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
    <a class="t-all ${r.view === 'images' ? 'on' : ''}" href="#/?view=images"><span class="label">Xử lí ảnh sản phẩm</span></a>
    ${state.me?.role === 'admin' ? `<a class="t-all ${r.view === 'manufacturer' ? 'on' : ''}" href="#/?view=manufacturer"><span class="label">Tìm nguồn hãng</span></a>` : ''}
    ${state.me?.role === 'admin' ? `<a class="t-all ${r.view === 'catalog' ? 'on' : ''}" href="#/?view=catalog"><span class="label">Tiến độ catalog</span></a>
    <a class="t-all ${r.view === 'catalog-preview' ? 'on' : ''}" href="#/?view=catalog-preview"><span class="label">Xem trước catalog</span></a>` : ''}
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

export { renderTree, scopeInfo };
