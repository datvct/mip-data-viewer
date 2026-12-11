import { DUP_LABEL, ISSUE_LABEL, KIND_LABEL, LANGS, img, langPill, priceHtml, renderMarkdown } from "./product-presentation.js";
import { $, $$ } from "../core/dom.js";
import { esc, fmt, host, safeUrl, when } from "../core/format.js";
import { api, send } from "../core/http.js";
import { getRoute, go, toHash } from "../core/router.js";
import { state } from "../core/state.js";

const JUNK = /(logo|icon|btn[-_]|button|sprite|banner|avatar|loading|placeholder|\/skins?\/|facebook|zalo|youtube|messenger|hotline|flag|cart|payment|blank\.gif|pixel|\.svg(\?|$))/i;

export const manufacturerSearchProviders = { google: "Google", openserp: "Google qua OpenSERP" };

function manufacturerLookup(product) {
  if (product.kind !== "product") return "";
  const query = product.manufacturer_search_query;
  if (!query) return "";
  const subject = query.replace(/ datasheet$/, "");
  const search = (q) => esc("https://www.google.com/search?" + new URLSearchParams({ q }));
  const reviewed = (product.reviewed_manufacturer_sources || []).filter(link => /^https:\/\//i.test(link.url));
  const sources = reviewed.filter(link => !link.kind);
  const distributor = reviewed.filter(link => link.kind === "distributor" || link.kind === "document");
  return `<section class="source-lookup" aria-label="Tra cứu nguồn hãng">
    <h3>Nguồn hãng</h3>
    <p class="muted">${esc(subject)}</p>
    <div class="d-actions">
      <a class="btn primary" href="${search(subject)}" target="_blank" rel="noopener noreferrer">Tìm trên Google ↗</a>
      <button class="btn" type="button" data-manufacturer-search>Tra cứu trong ứng dụng</button>
      <a class="btn" href="${search(`${subject} official product`)}" target="_blank" rel="noopener noreferrer">Tìm trang hãng ↗</a>
      <a class="btn" href="${search(`${subject} (datasheet OR manual OR downloads)`)}" target="_blank" rel="noopener noreferrer">Tìm tài liệu kỹ thuật ↗</a>
    </div>
    <form class="d-actions" data-manufacturer-page>
      <input name="page_url" type="url" aria-label="Link trang chứa tài liệu" placeholder="Dán link kết quả Google hoặc link tài liệu" required>
      <button class="btn" type="submit">Đọc tài liệu từ link</button>
    </form>
    <section class="source-reader" aria-label="Xem nội dung nguồn">
      <h4>Xem nội dung nguồn</h4>
      <div data-manufacturer-preview aria-live="polite"></div>
    </section>
    <h4>Liên kết trang đã lưu</h4>
    <div data-manufacturer-references aria-live="polite"></div>
    <div data-manufacturer-web-documents></div>
    ${sources.length ? `<h4>Nguồn hãng đã đối chiếu</h4><ul class="docs">${researchLinks(sources, true)}</ul>` : ""}
    ${distributor.length ? `<h4>Tài liệu từ nhà phân phối</h4><ul class="docs">${researchLinks(distributor, true)}</ul>` : ""}
    <div data-manufacturer-attachments></div>
    <div data-manufacturer-results aria-live="polite"></div>
  </section>`;
}

function researchLinks(links, canReadPage = false) {
  return links.filter(link => /^https?:\/\//i.test(link.url)).map(link =>
    `<li><a href="${esc(link.url)}" target="_blank" rel="noopener noreferrer">${esc(link.title)} ↗</a>
      ${/^https?:\/\//i.test(link.page_url || "") ?
        ` <a class="muted" href="${esc(link.page_url)}" target="_blank" rel="noopener noreferrer">Trang chứa tài liệu ↗</a>` : ""}
      ${link.kind === "drive" ? ` <span class="muted">Google Drive · Kiểm tra dòng thiết bị trong tài liệu</span>` : ""}
      ${canReadPage && !["document", "drive", "shared", "download"].includes(link.kind) && !/\.(?:pdf|docx?|xlsx?|pptx?|odt|ods)(?:[?#]|$)/i.test(link.url)
        ? ` <button type="button" class="btn source-read-button" data-read-source="${esc(link.url)}">Đọc nội dung</button>` : ""}</li>`
  ).join("");
}

function productDocuments(product) {
  const urls = product.manufacturer_attachment_urls ?? product.data?.metadata?.documentUrls;
  if (!Array.isArray(urls)) return [];
  return urls.slice(0, 20).flatMap(value => {
    if (typeof value !== "string" || !value.trim()) return [];
    try {
      const link = new URL(value, product.url);
      return /^https?:$/.test(link.protocol) && !link.username && !link.password ? [link] : [];
    } catch { return []; }
  });
}

function documentLinks(documents) {
  return documents.map(link => {
    let name = link.pathname.split("/").pop() || link.hostname;
    try { name = decodeURIComponent(name); } catch {}
    return `<li><a href="${esc(link.href)}" target="_blank" rel="noopener noreferrer">${esc(name)}</a></li>`;
  }).join("");
}

function researchLinksForPage(url) {
  if (!/^https?:\/\//i.test(url)) return "";
  return `<a href="${esc(url)}" target="_blank" rel="noopener noreferrer">Mở trang nguồn ↗</a>`;
}

function manufacturerPreview(status) {
  if (!status) return '<p class="muted">Chọn Đọc nội dung ở một kết quả hoặc dán link trang sản phẩm.</p>';
  if (status.pending) return '<p>Đang đọc nội dung và tìm tài liệu…</p>';
  if (status.error) return `<p>${esc(status.error)}</p>`;
  const pages = status.pages || [];
  const documents = status.documents || [];
  const driveOnly = !pages.length && documents.length > 0 && documents.every(link => link.kind === "drive");
  return `
    <p class="muted">${driveOnly ? "Mở tài liệu trong Google Drive" : pages.length ? `Đã đọc ${pages.length} trang` : documents.length ? "Mở tài liệu từ liên kết bên dưới" : "Chưa lấy được nội dung trang"} ·
      ${documents.length ? `Tìm thấy ${documents.length} liên kết tài liệu` : "Chưa lấy được link tài liệu"}</p>
    ${documents.length ? `<ul class="docs">${researchLinks(documents)}</ul>` : ""}
    ${pages.map((page, index) => `
      <details class="source-page" ${index === 0 ? "open" : ""}>
        <summary>${esc(page.title || page.url)}</summary>
        <p>${researchLinksForPage(page.url)}</p>
        <div class="source-page-text">${esc(page.text)}</div>
        ${page.truncated ? "<p class='muted'>Mở trang nguồn để đọc phần còn lại.</p>" : ""}
      </details>`).join("")}`;
}

function mountManufacturerLookup(panel, markup, item) {
  panel.innerHTML = markup;
  const button = panel.querySelector("[data-manufacturer-search]");
  const results = panel.querySelector("[data-manufacturer-results]");
  const preview = panel.querySelector("[data-manufacturer-preview]");
  const references = panel.querySelector("[data-manufacturer-references]");
  const webDocuments = panel.querySelector("[data-manufacturer-web-documents]");
  const attachments = panel.querySelector("[data-manufacturer-attachments]");
  const originalDocuments = productDocuments(item);
  const form = panel.querySelector("[data-manufacturer-page]");
  const render = () => {
    const search = item.manufacturerLookup;
    const reading = item.manufacturerPreview;
    const saved = item.manufacturer_references || [];
    const savedState = item.manufacturerSavedState || item.manufacturer_scan_reference?.state;
    const isAttachment = link => link.origin === "attachment" || (savedState === "attached" && !link.origin);
    const pageLinks = saved.filter(link => link.kind === "page");
    const documentLinksFromWeb = saved.filter(link => link.kind !== "page" && !isAttachment(link));
    const attached = saved.filter(isAttachment);
    const attachedURLs = new Set(attached.map(link => link.url));
    const originalLinks = originalDocuments.filter(link => !attachedURLs.has(link.href));
    button.disabled = Boolean(search?.pending || reading?.pending);
    form.querySelector("button").disabled = button.disabled;
    preview.innerHTML = manufacturerPreview(reading || (search?.lookup_state === "collected" ? search : null));
    references.innerHTML = pageLinks.length
      ? `${savedState === "page_pending" ? '<p class="muted">Đã lưu liên kết. Bạn có thể mở trang hoặc chọn Đọc nội dung.</p>' : ""}<ul class="docs">${researchLinks(pageLinks, true)}</ul>`
      : '<p class="muted">Chưa mở được trang web liên quan.</p>';
    webDocuments.innerHTML = documentLinksFromWeb.length
      ? `<h4>Tài liệu tìm được trên web</h4><ul class="docs">${researchLinks(documentLinksFromWeb)}</ul>`
      : "";
    attachments.innerHTML = attached.length || originalLinks.length
      ? `<h4>Tài liệu đính kèm</h4><ul class="docs">${researchLinks(attached)}${documentLinks(originalLinks)}</ul>`
      : "";
    const status = reading || search;
    const provider = manufacturerSearchProviders[status?.search_provider];
    const message = search?.pending ? "Đang tìm trên web…"
      : status?.error || status?.warning
        || (status?.lookup_state === "attached" ? `Đã tra cứu trên web. Hiện chỉ có tài liệu đính kèm. ${status.lookup_issue || ""}` : "")
        || (status?.lookup_state === "documents" ? "Đã lưu tài liệu. Chưa mở được trang web liên quan." : "")
        || status?.issue
        || (status?.saved && (provider
          ? `Đã lưu nguồn tìm qua ${provider}.`
          : "Đã lưu liên kết vào kết quả quét."))
        || "";
    results.textContent = message;
    for (const control of panel.querySelectorAll("[data-read-source]")) {
      control.disabled = button.disabled;
    }
  };
  const subscribe = (request) => void request.finally(() => {
    if (results.isConnected) render();
  });
  render();
  for (const status of [item.manufacturerLookup, item.manufacturerPreview]) {
    if (status?.pending) subscribe(status.pending);
  }

  const lookup = (pageUrl = "") => {
    if (item.manufacturerLookup?.pending || item.manufacturerPreview?.pending) return;
    const key = pageUrl ? "manufacturerPreview" : "manufacturerLookup";
    if (!pageUrl) item.manufacturerPreview = null;
    const query = new URLSearchParams({ site: item.site, id: String(item.id) });
    const pending = send("POST", "/api/item/manufacturer?" + query, { page_url: pageUrl })
      .then(data => {
        item[key] = data;
        if (data.saved) {
          item.manufacturer_references = data.manufacturer_references || [];
          item.manufacturerSavedState = data.state;
        }
      })
      .catch(error => { item[key] = { error: error.message }; });
    item[key] = { pending };
    render();
    if (pageUrl) preview.scrollIntoView({ block: "nearest" });
    subscribe(pending);
  };
  panel.querySelector(".source-lookup").addEventListener("click", event => {
    const control = event.target.closest("[data-read-source]");
    if (control) lookup(control.dataset.readSource);
  });
  button.addEventListener("click", () => lookup());
  form.addEventListener("submit", event => {
    event.preventDefault();
    lookup(form.elements.page_url.value.trim());
  });
}

function openItemAt(i) {
  const it = state.list[i];
  if (it) openItem(it.site, it.id, true);
}

async function openItem(site, id, push = true, selectedTab) {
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
  renderItem(d, selectedTab);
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

function renderItem(d, selectedTab) {
  const data = d.data || {};
  const md = data.metadata || {};
  const inline = (md.inlineImages || []).filter((x) => x && x.url);
  const allImgs = [...new Set([d.image, ...inline.map((x) => x.url), ...(data.imageUrls || [])].filter(Boolean))];
  const gallery = allImgs.filter((u, i) => (i === 0 && u === d.image) || !JUNK.test(u)).slice(0, 25);
  const docs = productDocuments(d);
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
  const resultURL = d.processed_image_url
    ? `/api/image/product-result?${new URLSearchParams({ site: d.site, id: String(d.id) })}`
    : '';
  if (resultURL) {
    facts.push(['Ảnh đã xử lý', '<button class="btn" type="button" id="seeProcessedImage">Xem ảnh</button>']);
  }
  if (d.removed_at) facts.push(['Đã gỡ khỏi web', esc(d.removed_at)]);

  const clean = d.clean || null;
  const hasClean = clean && (clean.text || (clean.specs || []).length);
  const manufacturer = manufacturerLookup(d);
  const tabs = [
    ['clean', 'Nội dung đã lọc', clean ? (clean.specs || []).length || '' : ''],
    ...(specHtml ? [['specs', 'Bảng thông số gốc', (md.tables || []).length]] : []),
    ['content', 'Toàn bộ trang', ''],
    ['live', 'Xem trang gốc', ''],
    ...(manufacturer ? [['manufacturer', 'Nguồn hãng', '']] : []),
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
          ${manufacturer ? '<button class="btn" type="button" id="seeManufacturer">Nguồn hãng</button>' : ''}
        </div>
        ${docs.length ? `<h4 style="margin:18px 0 0;font-size:14px">Tài liệu đính kèm (${docs.length})</h4><ul class="docs">${documentLinks(docs)}</ul>` : ''}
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
    if (k === 'manufacturer') mountManufacturerLookup(tb, manufacturer, d);
    if (k === 'images') {
      const processed = resultURL ? `<h4>Ảnh đã xử lý</h4>
        <figure class="img-result">
          <img src="${esc(resultURL)}" alt="Ảnh đã xử lý" loading="lazy">
          <figcaption><a class="btn" href="${esc(resultURL + '&download=1')}" download>Tải ảnh đã xử lý</a></figcaption>
        </figure>` : '';
      const originals = allImgs.length ? `<p class="muted">Ảnh gốc: ${allImgs.length} ảnh tìm thấy, kể cả ảnh giao diện như logo và nút bấm.</p><div class="imgwall">${allImgs.map((u) => `<figure><a href="${esc(safeUrl(u))}" target="_blank" rel="noopener">${img(u)}</a><figcaption title="${esc(u)}">${esc(String(u).split('/').pop())}</figcaption></figure>`).join('')}</div>` : '';
      tb.innerHTML = processed + originals || '<p class="muted">Không có ảnh.</p>';
    }
    if (k === 'text') tb.innerHTML = `<div class="rawbar">Văn bản thô bóc từ trang (${fmt((data.body || '').length)} ký tự)</div><pre class="raw">${esc(data.body || '')}</pre>${data.description ? `<h4>Mô tả</h4><pre class="raw">${esc(data.description)}</pre>` : ''}`;
    if (k === 'json') {
      const { markdown, ...rest } = md;
      tb.innerHTML = `<div class="rawbar">Toàn bộ dữ liệu crawler lưu cho trang này (trừ trường markdown, đã hiện ở tab “Toàn bộ trang”).</div><pre class="raw">${esc(JSON.stringify({ id: d.cid, url: d.url, crawler_fields: data.crawler, ...rest, imageUrls: data.imageUrls }, null, 2))}</pre>`;
    }
  };
  show(tabs.some(([key]) => key === selectedTab) ? selectedTab : first);
  $('#openCanon')?.addEventListener('click', (e) => { e.preventDefault(); openItem(d.site, d.dup_of, true); });
  $$('.tabs button', body).forEach((b) => b.addEventListener('click', () => show(b.dataset.t)));
  $('#seeLive').addEventListener('click', () => { show('live'); $('.tabs', body).scrollIntoView({ behavior: 'smooth', block: 'start' }); });
  $('#seeManufacturer', body)?.addEventListener('click', () => {
    show('manufacturer');
    const tab = $('[data-t="manufacturer"]', body);
    tab.focus({ preventScroll: true });
    tab.scrollIntoView({ behavior: 'smooth', block: 'start', inline: 'nearest' });
  });
  $('#seeProcessedImage', body)?.addEventListener('click', () => {
    show('images');
    $('.tabs', body).scrollIntoView({ behavior: 'smooth', block: 'start' });
  });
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

export { closeItem, openItem, openItemAt };
