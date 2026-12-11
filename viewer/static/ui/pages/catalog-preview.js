import { img, renderMarkdown } from "../components/product-presentation.js";
import { $, view } from "../core/dom.js";
import { esc, fmt, safeUrl } from "../core/format.js";
import { api, send } from "../core/http.js";
import { toHash } from "../core/router.js";

const previewAPI = '/api/catalog/preview';
const statusNames = {
  ready: 'Đạt', review: 'Cần kiểm tra', pending: 'Đang chờ', error: 'Lỗi',
  no_match: 'Không nhận diện dấu', missing: 'Thiếu ảnh',
};

function statusBadge(label, status) {
  const tone = ['ready', 'review', 'error'].includes(status) ? status : 'neutral';
  return `<span class="preview-badge ${tone}">${label} · ${statusNames[status] || 'Chưa xử lý'}</span>`;
}

function sourceImage(value, base) {
  if (typeof value !== 'string' || !value.trim()) return '';
  if (value.startsWith('/media/')) return value;
  try {
    const url = new URL(value, base);
    return /^https?:$/.test(url.protocol) ? url.href : '';
  } catch {
    return '';
  }
}

function processedImage(item, site, image) {
  if (image ? !image.processed_image_url : !item.processed_image) return '';
  const params = new URLSearchParams({ site, id: item.source_id });
  if (image?.id) params.set('image', image.id);
  return '/api/image/product-result?' + params;
}

function imageTile(url, label, missing = 'Chưa có ảnh') {
  const frame = url
    ? `<a href="${esc(url)}" target="_blank" rel="noopener noreferrer" class="preview-image">${img(url, label)}</a>`
    : `<div class="preview-image preview-image-empty muted">${esc(missing)}</div>`;
  return `<figure>${frame}<figcaption>${esc(label)}</figcaption></figure>`;
}

function documentName(url) {
  try {
    const parsed = new URL(url);
    if (parsed.hostname === 'drive.google.com' && (parsed.pathname.startsWith('/file/d/') || parsed.pathname === '/open')) {
      return 'Tài liệu trên Google Drive';
    }
    const name = parsed.pathname.split('/').filter(Boolean).at(-1);
    return name ? decodeURIComponent(name) : parsed.hostname;
  } catch {
    return url;
  }
}

function productPreview(item, site) {
  const originals = [...new Set(
    [item.original_image, ...(item.source_images || [])].map(url => sourceImage(url, item.source_url)).filter(Boolean),
  )];
  const [first, ...gallery] = originals;
  const album = item.image_gallery || [];
  const completedImages = album.filter(image => image.status === 'ready').length;
  const notes = item.review_notes || [];
  const category = item.category_path?.map(node => node.name).filter(Boolean).join(' › ') || item.category;
  const details = item.product_details || [];
  const summary = details.map(field => [field.name, field.value]);
  if (item.sku && !details.some(field => field.key === 'model' && field.value === item.sku)) {
    summary.push(['Mã hàng', item.sku]);
  }
  if (item.brand && !details.some(field => field.key === 'manufacturer' && field.value === item.brand)) {
    summary.push(['Thương hiệu', item.brand]);
  }
  summary.push(['Danh mục', category]);
  const specs = item.specifications || [];
  const documents = (item.document_urls || []).filter(url => /^https?:\/\//i.test(url));
  const manufacturerSources = (item.manufacturer_sources || []).filter(url => /^https?:\/\//i.test(url));
  const documentLinks = new Map((item.manufacturer_references || [])
    .filter(ref => ref.download_page)
    .map(ref => [ref.url, '/api/catalog/document?' + new URLSearchParams({ site, id: item.id, url: ref.url })]));
  const documentTitles = new Map((item.manufacturer_references || []).filter(ref => ref.title).map(ref => [ref.url, ref.title]));
  const documentLink = url => `<a href="${esc(documentLinks.get(url) || url)}" target="_blank" rel="noopener noreferrer">${esc(documentTitles.get(url) || documentName(url))}</a>`;
  const manufacturerReferences = (item.manufacturer_references || []).filter(ref =>
    manufacturerSources.includes(ref.url) && ref.specifications?.length);
  const parts = item.product_parts || [];
  const partLabels = { component: 'Linh kiện', included_accessory: 'Đi kèm', optional_accessory: 'Tùy chọn', accessory: 'Phụ kiện' };
  return `
    <header class="preview-product-head">
      <div class="preview-badges">${statusBadge('Nội dung', item.content_status)}
        ${statusBadge('Ảnh', item.image_status)}</div>
      <h2 tabindex="-1" data-preview-title>${esc(item.title || item.original_title)}</h2>
      <dl class="preview-facts">${summary.map(([label, value]) =>
        `<div><dt>${label}</dt><dd>${esc(value || '—')}</dd></div>`).join('')}</dl>
      ${item.short_description ? `<p class="preview-summary">${esc(item.short_description)}</p>` : ''}
      ${item.source_url ? `<a href="${esc(safeUrl(item.source_url))}" target="_blank" rel="noopener noreferrer">Trang gốc · ${esc(site)} ↗</a>` : ''}
    </header>
    ${notes.length || item.content_error || item.image_error ? `<section class="preview-section preview-notes">
      <h3>Ghi chú kiểm tra</h3>
      <ul>${[...notes, item.content_error, item.image_error].filter(Boolean).map(note => `<li>${esc(note)}</li>`).join('')}</ul>
    </section>` : ''}
    <section class="preview-section">
      <div class="preview-section-heading">
        <h3>Hình ảnh ${album.length ? `<span class="small muted">${fmt(completedImages)}/${fmt(album.length)} đã lưu</span>` : ''}</h3>
        <button type="button" class="btn" data-preview-process-images>Xử lý ảnh sản phẩm này</button>
      </div>
      <p class="small" data-preview-image-feedback role="status" hidden></p>
      ${album.length ? album.map((image, index) => `<div class="preview-image-pair preview-album-pair">
        ${imageTile(sourceImage(image.source_url, item.source_url), index === 0 ? 'Ảnh chính · Gốc' : `Ảnh ${index + 1} · Gốc`)}
        ${imageTile(processedImage(item, site, image), index === 0 ? 'Ảnh chính · Kết quả' : `Ảnh ${index + 1} · Kết quả`,
          image.error || statusNames[image.status] || 'Chưa có kết quả')}
      </div>`).join('') : `<div class="preview-image-pair">
        ${imageTile(first, 'Ảnh gốc')}
        ${imageTile(processedImage(item, site), 'Ảnh đã xử lý', statusNames[item.image_status] || 'Chưa có kết quả')}
      </div>
      ${gallery.length ? `<div class="preview-gallery">${gallery.map((url, i) => imageTile(url, `Ảnh nguồn ${i + 2}`)).join('')}</div>` : ''}`}
    </section>
    <section class="preview-section">
      <div class="preview-section-heading">
        <h3>Nội dung đã xử lý</h3>
        <button type="button" class="btn" data-preview-process-content>Tìm tài liệu hãng và biên tập</button>
      </div>
      <p class="small" data-preview-content-feedback role="status" hidden></p>
      ${item.description ? renderMarkdown(item.description) : '<p class="muted">Chưa có mô tả đã xử lý.</p>'}
      ${item.original_description ? `<details class="preview-original">
        <summary>Đối chiếu nội dung gốc</summary><p>${esc(item.original_title)}</p><pre>${esc(item.original_description)}</pre>
      </details>` : ''}
    </section>
    <section class="preview-section">
      <h3>Xem trước kết quả tìm kiếm</h3>
      ${item.seo_title || item.meta_description ? `<div class="preview-serp">
        <div class="small muted">${esc(site)}${category ? ' · ' + esc(category) : ''}</div>
        <div class="preview-serp-title">${esc(item.seo_title || 'Chưa có tiêu đề SEO')}</div>
        <p>${esc(item.meta_description || 'Chưa có mô tả SEO.')}</p>
        <div class="small muted">Tiêu đề SEO ${fmt(Array.from(item.seo_title || '').length)} ký tự · Mô tả SEO ${fmt(Array.from(item.meta_description || '').length)} ký tự</div>
      </div>` : '<p class="muted">Chưa có tiêu đề và mô tả SEO.</p>'}
    </section>
    <section class="preview-section">
      <h3>Thông số kỹ thuật <span class="small muted">${fmt(specs.length)}</span></h3>
      ${specs.length ? `<table class="preview-specs" aria-label="Thông số kỹ thuật">
        <thead><tr><th scope="col">Thông số</th><th scope="col">Giá trị</th></tr></thead>
        <tbody>${specs.map(spec => `<tr><th scope="row">${esc(spec.name)}</th><td>${esc(spec.value)}</td></tr>`).join('')}</tbody>
      </table>` : '<p class="muted">Chưa trích xuất được thông số từ nguồn.</p>'}
    </section>
    ${manufacturerReferences.length ? `<section class="preview-section">
      <h3>Thông số từ tài liệu hãng</h3>
      ${manufacturerReferences.map(ref => `<details>
        <summary>${esc(ref.title || documentName(ref.url))} · ${fmt(ref.specifications.length)} thông số</summary>
        <table class="preview-specs">
          <thead><tr><th scope="col">Thông số</th><th scope="col">Giá trị</th><th scope="col">Phạm vi áp dụng</th></tr></thead>
          <tbody>${ref.specifications.map(spec => `<tr><th scope="row">${esc(spec.name)}</th><td>${esc(spec.value)}</td><td>${esc(spec.context)}</td></tr>`).join('')}</tbody>
        </table>
        <p><a href="${esc(ref.url)}" target="_blank" rel="noopener noreferrer">Mở tài liệu hãng</a></p>
      </details>`).join('')}
    </section>` : ''}
    ${parts.length ? `<section class="preview-section">
      <h3>Linh kiện và phụ kiện</h3>
      <ul>${parts.map(part => `<li><strong>${esc(part.name)}</strong> · ${esc(partLabels[part.kind])}${part.details ? `<div>${esc(part.details)}</div>` : ''}</li>`).join('')}</ul>
    </section>` : ''}
    ${manufacturerSources.length ? `<section class="preview-section">
      <h3>Nguồn chính hãng</h3>
      <ul>${manufacturerSources.map(url => `<li>${documentLink(url)}</li>`).join('')}</ul>
    </section>` : ''}
    ${documents.length ? `<section class="preview-section">
      <h3>Tài liệu đính kèm <span class="small muted">(${fmt(documents.length)})</span></h3>
      <ul>${documents.map(url => `<li>${documentLink(url)}</li>`).join('')}</ul>
    </section>` : ''}`;
}

export async function renderCatalogPreview(route) {
  view.innerHTML = `<div class="catalog-preview">
    <header class="preview-header">
      <div><h1>Xem trước catalog</h1><p class="muted">Duyệt nội dung, ảnh và thông số đã lưu theo sản phẩm.</p></div>
      <a class="btn" data-preview-progress href="#/?view=catalog">Tiến độ catalog</a>
    </header>
    <form class="preview-controls" role="search" aria-label="Tìm sản phẩm trong catalog">
      <label>Website<select name="site" disabled></select></label>
      <label>Trạng thái<select name="status">
        <option value="">Tất cả kết quả</option><option value="ready">Đủ nội dung và ảnh</option>
        <option value="review">Cần kiểm tra</option>
      </select></label>
      <label class="preview-query">Tên hoặc mã hàng<input type="search" name="q" maxlength="160"></label>
      <button type="submit" class="btn primary">Tìm</button>
      <button type="button" class="btn" data-preview-refresh>Cập nhật</button>
    </form>
    <div class="preview-layout">
      <section class="preview-list" aria-label="Danh sách sản phẩm">
        <header><h2>Sản phẩm</h2><span data-preview-count class="small muted" aria-live="polite"></span></header>
        <div class="preview-list-rows" data-preview-list><p class="muted">Đang tải…</p></div>
        <nav class="preview-pager" aria-label="Phân trang sản phẩm" hidden>
          <button class="btn" type="button" data-preview-page="-1">Trước</button>
          <span class="small" data-preview-page-label></span>
          <button class="btn" type="button" data-preview-page="1">Sau</button>
        </nav>
      </section>
      <article class="preview-detail" data-preview-detail aria-label="Chi tiết sản phẩm"></article>
    </div>
  </div>`;
  const panel = view.firstElementChild;
  const get = selector => $(selector, panel);
  const form = get('form');
  const { site, status, q } = form.elements;
  const list = get('[data-preview-list]');
  const detail = get('[data-preview-detail]');
  const count = get('[data-preview-count]');
  const pager = get('.preview-pager');
  const errorMessage = error => `<p class="preview-error" role="status">${esc(error.message)}</p>`;
  let page = Math.max(1, Number(route.page) || 1);
  let requested = route.catalogItem || '';
  let listVersion = 0;
  let detailVersion = 0;
  let search = route.catalogQuery || '';
  q.value = search;
  status.value = ['ready', 'review'].includes(route.catalogStatus) ? route.catalogStatus : '';

  function setURL(id) {
    history.replaceState(null, '', toHash({
      view: 'catalog-preview', catalogSite: site.value, catalogStatus: status.value,
      catalogQuery: search, page: page > 1 ? page : '', catalogItem: id,
    }));
    get('[data-preview-progress]').href = toHash({ view: 'catalog', catalogSite: site.value });
  }

  async function selectProduct(id, focus = false) {
    const version = ++detailVersion;
    requested = String(id || '');
    setURL(requested);
    for (const button of list.querySelectorAll('[data-preview-id]')) {
      if (button.dataset.previewId === requested) button.setAttribute('aria-current', 'true');
      else button.removeAttribute('aria-current');
    }
    detail.innerHTML = requested ? '<p class="muted" role="status">Đang tải sản phẩm…</p>' : '';
    if (!requested) return;
    try {
      const product = await api(previewAPI, { site: site.value, id: requested }, 'catalogPreviewItem');
      if (!panel.isConnected || version !== detailVersion) return;
      detail.innerHTML = productPreview(product, site.value);
      if (focus) get('[data-preview-title]').focus();
    } catch (error) {
      if (panel.isConnected && version === detailVersion && error.name !== 'AbortError') detail.innerHTML = errorMessage(error);
    }
  }

  async function refresh() {
    const version = ++listVersion;
    ++detailVersion;
    const current = () => panel.isConnected && version === listVersion;
    list.innerHTML = '<p class="muted" role="status">Đang tải…</p>';
    detail.replaceChildren();
    count.textContent = '';
    pager.hidden = true;
    try {
      const result = await api(previewAPI, { site: site.value, status: status.value, q: search, page }, 'catalogPreviewList');
      if (!current()) return;
      page = result.page;
      count.textContent = fmt(result.total) + ' kết quả';
      list.innerHTML = result.items.map(item => {
        const thumbnail = processedImage(item, site.value) || sourceImage(item.original_image, item.source_url);
        return `<button type="button" class="preview-row" data-preview-id="${esc(item.id)}">
          <span class="preview-thumb">${thumbnail ? img(thumbnail) : '—'}</span>
          <span><strong>${esc(item.title || 'Sản phẩm #' + item.source_id)}</strong>
          <small>${esc([item.sku, item.brand].filter(Boolean).join(' · '))}</small></span>
        </button>`;
      }).join('') || '<p class="muted">Chưa có sản phẩm khớp bộ lọc.</p>';
      pager.hidden = result.pages <= 1;
      get('[data-preview-page="-1"]').disabled = page <= 1;
      get('[data-preview-page="1"]').disabled = page >= result.pages;
      get('[data-preview-page-label]').textContent = `${fmt(page)} / ${fmt(result.pages)}`;
      await selectProduct(requested || result.items[0]?.id);
    } catch (error) {
      if (current() && error.name !== 'AbortError') list.innerHTML = errorMessage(error);
    }
  }

  function reset() {
    page = 1;
    requested = '';
    search = q.value.trim();
    void refresh();
  }
  form.addEventListener('submit', event => { event.preventDefault(); if (site.value) reset(); });
  for (const control of [site, status]) control.addEventListener('change', reset);
  get('[data-preview-refresh]').addEventListener('click', () => { if (site.value) void refresh(); });
  pager.addEventListener('click', event => {
    const button = event.target.closest('[data-preview-page]');
    if (!button) return;
    page += Number(button.dataset.previewPage);
    requested = '';
    void refresh();
  });
  list.addEventListener('click', event => {
    const button = event.target.closest('[data-preview-id]');
    if (button) void selectProduct(button.dataset.previewId, true);
  });
  detail.addEventListener('click', async event => {
    const button = event.target.closest('[data-preview-process-images], [data-preview-process-content]');
    if (!button || button.disabled) return;
    const content = button.hasAttribute('data-preview-process-content');
    const id = requested;
    const name = site.value;
    const feedback = get(content ? '[data-preview-content-feedback]' : '[data-preview-image-feedback]');
    button.disabled = true;
    feedback.hidden = false;
    feedback.textContent = content ? 'Đang đưa nội dung vào hàng đợi…' : 'Đang đưa ảnh vào hàng đợi…';
    try {
      const endpoint = content ? '/api/catalog/process-product-content' : '/api/catalog/process-product-images';
      await send('POST', endpoint, { site: name, id: Number(id) });
      feedback.textContent = content ? 'Đang tìm nguồn hãng và biên tập nội dung…' : 'Đang xử lý từng ảnh. Bạn có thể rời trang và quay lại xem kết quả.';
      while (button.isConnected) {
        const data = await api('/api/catalog/status', { site: name });
        if (!(content ? data.content_running : data.image_running)) {
          if (content && data.progress?.content?.error) throw new Error(data.progress.content.error);
          if (button.isConnected) await selectProduct(id);
          return;
        }
        await new Promise(resolve => setTimeout(resolve, 2000));
      }
    } catch (error) {
      if (button.isConnected) {
        button.disabled = false;
        feedback.textContent = error.message;
      }
    }
  });

  try {
    const { sites } = await api('/api/catalog/sites', {}, 'catalogPreviewSites');
    if (!panel.isConnected) return;
    if (!sites.length) {
      list.innerHTML = '<p class="muted">Chưa có catalog. Mở Tiến độ catalog để xử lý sản phẩm.</p>';
      return;
    }
    site.replaceChildren(...sites.map(name => new Option(name, name)));
    site.disabled = false;
    site.value = sites.includes(route.catalogSite) ? route.catalogSite : sites[0];
    if (route.catalogSite && site.value !== route.catalogSite) requested = '';
    await refresh();
  } catch (error) {
    if (panel.isConnected && error.name !== 'AbortError') list.innerHTML = errorMessage(error);
  }
}
