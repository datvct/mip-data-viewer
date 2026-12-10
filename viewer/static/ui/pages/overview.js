import { crawlBar, statusPill } from "../components/crawl-status.js";
import { $$, view } from "../core/dom.js";
import { esc, fmt, host } from "../core/format.js";
import { go } from "../core/router.js";
import { state } from "../core/state.js";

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

export { renderHome };
