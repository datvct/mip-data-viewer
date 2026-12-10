import { scopeInfo } from "../../components/sidebar.js";
import { $, view } from "../../core/dom.js";
import { esc } from "../../core/format.js";
import { go } from "../../core/router.js";
import { state } from "../../core/state.js";
import { renderActiveBar, renderFacets } from "./filters.js";
import { renderFailed, renderResults } from "./results.js";
import { bindSiteInfo, canRename, openRename, siteDetail, siteInfoHtml, siteLinkHtml } from "./site-info.js";

async function renderBrowse(r, refresh) {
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
    $('#renameBtn')?.addEventListener('click', () => openRename(scope, info, refresh));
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

function itemParams(r) {
  const kind = r.kind ?? 'product';
  return { scope: r.scope || 'all', q: r.q, kind: kind === 'all' ? '' : kind, category: r.cat, catp: r.catg, brand: r.brand, img: r.img, price: r.price,
    specs: r.specs, sort: r.sort, lang: r.lang, issue: r.issue, dup: r.dup, onlydup: r.onlydup, page: +r.page || 1, per: 48 };
}

export { renderBrowse };
