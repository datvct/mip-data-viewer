import { esc, fmt, safeUrl } from "../core/format.js";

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

function renderMarkdown(md) {
  if (!md) return '<p class="muted">Không có nội dung dạng văn bản.</p>';
  // Preserve code, links and explicit Markdown strikethrough.
  const text = md.replace(/(`+)[\s\S]*?\1|https?:\/\/[^\s<>()]+|(?<=\]\()[^\s)]+|(?<=\d(?:[ \t]*[a-zµμ℃°Ω%]{1,8})?)([ \t]*~[ \t]*)(?=[+−-]?\d)/gi,
    (match, _code, rangeSeparator) => rangeSeparator ? '–' : match);
  if (window.marked && window.DOMPurify) {
    const html = window.marked.parse(text, { breaks: true, gfm: true });
    const clean = window.DOMPurify.sanitize(html, { FORBID_TAGS: ['style', 'form', 'input', 'iframe'] });
    return `<div class="prose">${clean}</div>`;
  }
  return `<pre class="raw">${esc(text)}</pre>`;
}

const LANGS = { vi: 'Tiếng Việt', en: 'Tiếng Anh', ko: 'Tiếng Hàn', ja: 'Tiếng Nhật', zh: 'Tiếng Trung', de: 'Tiếng Đức', fr: 'Tiếng Pháp', th: 'Tiếng Thái' };
const ISSUE_LABEL = { no_image: 'Thiếu ảnh', no_sku: 'Thiếu mã hàng', no_brand: 'Thiếu hãng', no_category: 'Thiếu danh mục', thin: 'Nội dung quá ngắn', no_title: 'Không có tiêu đề gốc' };
const DUP_LABEL = { 'bản dịch': 'Bản dịch của trang tiếng Việt', 'trùng đường dẫn': 'Trùng đường dẫn', 'trùng nội dung': 'Nội dung giống hệt trang khác' };
const KIND_LABEL = { product: 'Sản phẩm', listing: 'Trang danh mục', page: 'Bài viết & trang khác', junk: 'Trang rác' };
const SORTS = [['', 'Mặc định'], ['title', 'Tên A → Z'], ['price_asc', 'Giá thấp → cao (chỉ SP có giá)'], ['price_desc', 'Giá cao → thấp (chỉ SP có giá)'], ['new', 'Cào gần nhất']];
const langPill = (l) => (l && l !== 'vi' ? `<span class="pill" title="${esc(LANGS[l] || l)}">${esc((l || '').toUpperCase())}</span>` : '');

export { DUP_LABEL, ISSUE_LABEL, KIND_LABEL, LANGS, SORTS, img, langPill, priceHtml, renderMarkdown };
