import { crawlBar, crawlLegend, statusPill } from "../../components/crawl-status.js";
import { DUP_LABEL, ISSUE_LABEL } from "../../components/product-presentation.js";
import { $, $$ } from "../../core/dom.js";
import { esc, fmt, host, safeUrl } from "../../core/format.js";
import { api, send } from "../../core/http.js";
import { go } from "../../core/router.js";
import { state } from "../../core/state.js";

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

function openRename(scope, info, refresh) {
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
      refresh();
    } catch (err) { $('#renameErr').textContent = err.message; btn.disabled = false; }
  });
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

export { bindSiteInfo, canRename, openRename, siteDetail, siteInfoHtml, siteLinkHtml };
