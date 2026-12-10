import { openItem } from "../components/product-drawer.js";
import { $, view } from "../core/dom.js";
import { esc, fmt } from "../core/format.js";
import { api, send } from "../core/http.js";
import { getRoute, toHash } from "../core/router.js";
import { productBatchProgress } from "./images/product-batch.js";

const catalogStageLabels = {
  empty: ['neutral', 'Chưa có sản phẩm'],
  waiting: ['warn', 'Đang chờ'],
  recent: ['accent', 'n8n hoạt động gần đây'],
  queued: ['warn', 'Chờ lượt xử lý'],
  running: ['accent', 'Đang xử lý'],
  pausing: ['warn', 'Đang tạm dừng'],
  paused: ['neutral', 'Đã tạm dừng'],
  blocked: ['bad', 'Cần xử lý lỗi'],
  complete: ['ok', 'Hoàn tất'],
  attention: ['warn', 'Đã chạy xong · còn mục cần xem lại'],
};
const catalogPercent = (n) => n.toLocaleString('vi-VN', { maximumFractionDigits: 1 }) + '%';
const catalogTimestamp = (value) => new Date(value).toLocaleString('vi-VN');

function catalogTaskCard(title, task, progress, { running, available, busy, canStart }) {
  const [tone, label] = catalogStageLabels[progress.state] || catalogStageLabels.waiting;
  const counters = [
    ['Đạt', progress.ready, 'ok-t'], ['Chờ', progress.pending, ''], ['Cần xem lại', progress.review, ''],
    ['Lỗi', progress.errors, 'err'],
  ];
  if (progress.no_match) counters.push(['Không nhận diện dấu', progress.no_match, '']);
  if (progress.missing) counters.push(['Thiếu ảnh', progress.missing, '']);
  const taskLabel = task === 'image' ? 'xử lý ảnh' : 'chuẩn hóa nội dung';
  const retryReview = task === 'content' && progress.review > 0 && progress.pending === 0;
  const retryNoMatch = task === 'image' && progress.no_match > 0 && progress.pending === 0;
  const hasWork = progress.pending > 0 || progress.errors > 0 || progress.state === 'empty' || retryReview || retryNoMatch;
  let action = '';
  if (running) {
    action = `<button type="button" class="btn catalog-pause" data-catalog-action="pause" data-task="${task}"
      aria-label="Tạm dừng ${taskLabel}" ${busy || progress.state === 'pausing' ? 'disabled' : ''}>
      ${progress.state === 'pausing' ? 'Đang tạm dừng…' : 'Tạm dừng'}</button>`;
  } else if (hasWork) {
    const label = retryReview ? 'Viết lại mục cần xem lại' : progress.state === 'blocked' ? 'Thử lại' :
      progress.state === 'paused' || progress.done > 0 && progress.pending > 0 ? 'Tiếp tục' :
      retryNoMatch ? 'Kiểm tra lại ảnh chưa lưu' : progress.errors > 0 ? 'Chạy lại mục lỗi' : 'Bắt đầu';
    action = `<button type="button" class="btn ${progress.state === 'blocked' ? '' : 'primary'}"
      data-catalog-action="start" data-task="${task}" aria-label="${label} ${taskLabel}"
      ${retryReview ? 'data-retry-review' : ''}
      ${busy || !available || !canStart ? 'disabled' : ''}>${label}</button>`;
  }
  return `<section class="card catalog-task" data-catalog-stage="${task}">
    <header><h2>${esc(title)}</h2><span class="pill ${tone}">${esc(label)}</span></header>
    ${progress.engine === 'hybrid' ? '<p class="small muted">Công cụ ảnh · Tự động (OpenCV + LaMa)</p>' : ''}
    <div class="catalog-task-count"><strong>${catalogPercent(progress.percent)}</strong><span>${fmt(progress.done)} / ${fmt(progress.total)} đã có kết quả</span></div>
    <progress max="${Math.max(1, progress.total)}" value="${progress.done}" aria-label="Tiến độ ${esc(title)}"></progress>
    <dl class="catalog-task-counters">${counters.map(([label, count, color]) => `<div><dt>${label}</dt><dd class="${color}">${fmt(count)}</dd></div>`).join('')}</dl>
    ${progress.current_item ? `<p class="small">Đang làm: <b>${esc(progress.current_item)}</b></p>` : ''}
    ${progress.error ? `<p class="catalog-error">${esc(progress.error)}</p>` : ''}
    ${progress.activity_at ? `<p class="small">Hoạt động gần nhất: ${esc(catalogTimestamp(progress.activity_at))}</p>` : ''}
    ${action ? `<footer class="catalog-task-actions">${action}
      ${progress.state === 'pausing' ? '<small>Đang lưu kết quả của tác vụ hiện tại.</small>' : ''}
      </footer>` : ''}
  </section>`;
}

function catalogIssueRows(items) {
  const statusNames = { review: 'Cần xem lại', error: 'Lỗi', missing: 'Thiếu ảnh', no_match: 'Không nhận diện dấu' };
  return items.map(item => {
    const badge = (label, key) => statusNames[key] ? `<span class="pill ${key === 'error' ? 'bad' : 'warn'}">${label}: ${statusNames[key]}</span>` : '';
    const notes = [...(item.review_notes || []), item.content_error, item.image_error, item.website_note].filter(Boolean);
    return `<li><div>
      <button type="button" class="linkbtn catalog-source-link" data-catalog-source="${esc(item.source_id)}">${esc(item.title || 'Sản phẩm #' + item.source_id)}</button>
      ${item.sku ? `<span class="mono muted">${esc(item.sku)}</span>` : ''}
      <div class="catalog-issue-badges">${badge('Nội dung', item.content_status)} ${badge('Ảnh', item.image_status)}</div>
      ${notes.map(note => `<p class="small">${esc(note)}</p>`).join('')}
    </div></li>`;
  }).join('');
}

function renderCatalogProgress(r) {
  view.innerHTML = `<div id="catalogDashboard" class="catalog-dashboard">
    <header class="catalog-header">
      <h1>Tiến độ catalog sản phẩm</h1>
      <div class="catalog-toolbar">
        <label for="catalogSite">Website <select id="catalogSite" disabled></select></label>
        <button type="button" class="btn primary" id="catalogStart" data-catalog-action="start" data-task="all" disabled>Chạy cả hai</button>
        <button type="button" class="btn" id="catalogRefresh">Cập nhật</button>
        <a class="btn" id="catalogPreviewLink" href="#/?view=catalog-preview">Xem trước kết quả</a>
        <a class="btn" href="#/?view=images">Batch ảnh riêng</a>
      </div>
      <p class="small muted" id="catalogSync"></p>
    </header>
    <p class="small" id="catalogSetup" hidden>Để bật chuẩn hóa nội dung, điền Production URL vào <code>CATALOG_N8N_WEBHOOK_URL</code>, đồng bộ <code>CATALOG_N8N_TOKEN</code> với n8n rồi khởi động lại viewer.</p>
    <p class="small" id="catalogFeedback" role="status"></p>
    <p class="small muted" id="catalogManualImages" hidden></p>
    <div id="catalogOverview"></div>
    <section class="card catalog-issues" id="catalogIssues" hidden>
      <header><h2>Cần kiểm tra</h2><span class="small muted" id="catalogIssueCount"></span></header>
      <ul id="catalogIssueRows"></ul>
      <div class="catalog-pager">
        <button type="button" class="btn sm" id="catalogIssuePrev">Trang trước</button>
        <span class="small" id="catalogIssuePage"></span>
        <button type="button" class="btn sm" id="catalogIssueNext">Trang sau</button>
      </div>
    </section>
  </div>`;
  const panel = $('#catalogDashboard');
  const el = id => $('#' + id, panel);
  const select = el('catalogSite');
  let site = r.catalogSite || '';
  let issuePage = 1;
  let generation = 0;
  let timer;
  let sitesKey;
  let busy = false;
  let actionFeedback = '';
  const update = (id, html) => {
    const node = el(id);
    if (node.lastCatalogHTML !== html) {
      node.innerHTML = html;
      node.lastCatalogHTML = html;
    }
  };
  const refresh = async (manual = false) => {
    clearTimeout(timer);
    if (!panel.isConnected) return;
    const current = ++generation;
    const live = () => panel.isConnected && current === generation;
    if (manual) el('catalogSync').textContent = 'Đang cập nhật…';
    try {
      const { sites, sources, dispatch_configured: configured } = await api('/api/catalog/sites', {}, 'catalogSites');
      if (!live()) return;
      const choices = [...new Set([...sites, ...(sources || [])])].sort();
      const key = choices.join('\n');
      if (key !== sitesKey) {
        select.replaceChildren(...choices.map(name => new Option(name, name)));
        sitesKey = key;
      }
      select.disabled = busy || !choices.length;
      if (!choices.includes(site)) site = sites[0] || choices[0] || '';
      select.value = site;
      el('catalogPreviewLink').href = toHash({ view: 'catalog-preview', catalogSite: site });
      const manualImages = el('catalogManualImages');
      const hasManualImages = Boolean(site && productBatchProgress.site === site);
      manualImages.hidden = !hasManualImages;
      if (hasManualImages) {
        manualImages.textContent = `Batch ảnh theo website · ${fmt(productBatchProgress.done)} / ${fmt(productBatchProgress.total)} · ${productBatchProgress.status}`;
      }
      const start = el('catalogStart');
      const canStart = sources?.includes(site);
      start.disabled = busy || !configured || !canStart;
      el('catalogSetup').hidden = !!configured || !canStart;
      const opts = (available, running) => ({ available, running, busy, canStart });
      const empty = { state: 'empty', percent: 0, total: 0, done: 0, pending: 0, errors: 0, ready: 0, review: 0 };
      if (!sites.includes(site)) {
        el('catalogIssues').hidden = true;
        el('catalogSync').textContent = '';
        if (!busy) el('catalogFeedback').textContent = actionFeedback;
        update('catalogOverview', site
          ? `<div class="catalog-task-grid">${catalogTaskCard('Chuẩn hóa nội dung', 'content', empty, opts(configured, false))}${catalogTaskCard('Xử lý ảnh', 'image', empty, opts(true, false))}</div>`
          : '<div class="empty"><b>Chưa có website</b>Nạp dữ liệu website để bắt đầu.</div>');
        return;
      }
      const data = await api('/api/catalog/status', { site }, 'catalogStatus');
      if (!live()) return;
      const { content, images, overall } = data.progress;
      start.disabled ||= data.content_running || data.image_running;
      update('catalogOverview', `<div class="catalog-kpis">
        <section class="card"><span>Tiến độ chung</span><strong>${catalogPercent(overall.percent)}</strong><small>${fmt(overall.done)} / ${fmt(overall.total)} tác vụ đã có kết quả</small></section>
        <section class="card"><span>Sẵn sàng cho website</span><strong>${fmt(data.website_ready ?? data.publishable)}</strong><small>${fmt(data.publishable)} sản phẩm đã đủ nội dung và ảnh</small></section>
        <section class="card"><span>Cần kiểm tra</span><strong>${fmt(data.issue_products)}</strong><small>sản phẩm có lỗi hoặc cần xem lại</small></section>
      </div>
      <div class="catalog-task-grid">${catalogTaskCard('Chuẩn hóa nội dung', 'content', content, opts(configured, data.content_running))}${catalogTaskCard('Xử lý ảnh', 'image', images, opts(true, data.image_running))}</div>
      <p class="small muted">Tiến độ tính cả mục có lỗi hoặc cần xem lại. Số Đạt cho biết kết quả đã qua bước kiểm tra của từng tác vụ.</p>`);
      el('catalogIssues').hidden = !data.issue_products;
      if (data.issue_products) {
        const issueData = await api('/api/catalog/issues', { site, page: issuePage }, 'catalogIssues');
        if (!live()) return;
        if (!issueData.items.length && issuePage > 1) {
          issuePage = 1;
          return void refresh();
        }
        update('catalogIssueRows', catalogIssueRows(issueData.items));
        el('catalogIssueCount').textContent = `${fmt(data.issue_products)} sản phẩm`;
        el('catalogIssuePage').textContent = `Trang ${fmt(issueData.page)}`;
        el('catalogIssuePrev').disabled = issuePage <= 1;
        el('catalogIssueNext').disabled = !issueData.has_next;
      }
      el('catalogSync').textContent = 'Cập nhật ' + new Date().toLocaleTimeString('vi-VN');
      if (!busy) el('catalogFeedback').textContent = actionFeedback;
    } catch (error) {
      if (live() && error.name !== 'AbortError') {
        el('catalogFeedback').textContent = error.message + ' · Sẽ tự thử lại.';
      }
    } finally {
      if (live()) timer = setTimeout(() => refresh(), document.hidden ? 15000 : 4000);
    }
  };
  select.addEventListener('change', () => {
    site = select.value;
    issuePage = 1;
    actionFeedback = '';
    el('catalogIssues').hidden = true;
    update('catalogOverview', '');
    history.replaceState(null, '', toHash({ ...getRoute(), catalogSite: site }));
    void refresh(true);
  });
  el('catalogRefresh').addEventListener('click', () => void refresh(true));
  panel.addEventListener('click', async event => {
    const button = event.target.closest('[data-catalog-action]');
    if (!button || busy || button.disabled || !site) return;
    const { catalogAction, task } = button.dataset;
    const title = { all: 'nội dung và ảnh', content: 'nội dung', image: 'ảnh' }[task];
    const pausing = catalogAction === 'pause';
    busy = true;
    actionFeedback = '';
    panel.querySelectorAll('[data-catalog-action]').forEach(control => { control.disabled = true; });
    el('catalogOverview').lastCatalogHTML = null;
    select.disabled = true;
    el('catalogFeedback').textContent = pausing ? 'Đang gửi yêu cầu tạm dừng…' : 'Đang đưa tác vụ vào hàng đợi…';
    try {
      if (pausing) {
        const { active } = await send('POST', '/api/catalog/pause', { site, task });
        actionFeedback = active ? `Đã yêu cầu tạm dừng ${title}.` : 'Tác vụ đã kết thúc hoặc đã dừng.';
      } else {
        await send('POST', '/api/catalog/dispatch', { site, task, retry_review: button.hasAttribute('data-retry-review') });
        actionFeedback = `Đã đưa ${title} của ${site} vào hàng đợi.`;
      }
    } catch (error) {
      actionFeedback = error.message;
    } finally {
      busy = false;
      await refresh();
    }
  });
  el('catalogIssuePrev').addEventListener('click', () => { issuePage--; void refresh(); });
  el('catalogIssueNext').addEventListener('click', () => { issuePage++; void refresh(); });
  el('catalogIssueRows').addEventListener('click', event => {
    const item = event.target.closest('[data-catalog-source]');
    if (item) openItem(site, Number(item.dataset.catalogSource));
  });
  void refresh();
}

export { renderCatalogProgress };
