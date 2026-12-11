import { closeItem } from "./ui/components/product-drawer.js";
import { bindPageTitle, bindShell } from "./ui/components/shell.js";
import { renderTree } from "./ui/components/sidebar.js";
import { $, view } from "./ui/core/dom.js";
import { esc } from "./ui/core/format.js";
import { api } from "./ui/core/http.js";
import { getRoute } from "./ui/core/router.js";
import { state } from "./ui/core/state.js";
import { renderAccount } from "./ui/pages/account.js";
import { renderBrowse } from "./ui/pages/browse/index.js";
import { renderManufacturerScan } from "./ui/pages/manufacturer-scan.js";
import { renderCatalogProgress } from "./ui/pages/catalog.js";
import { renderCatalogPreview } from "./ui/pages/catalog-preview.js";
import { mountImages } from "./ui/pages/images/index.js";
import { renderImport } from "./ui/pages/imports.js";
import { renderHome } from "./ui/pages/overview.js";

let imageWorkspace;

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
  if (!r.item) closeItem();
  if (r.view === 'images') {
    state.renderedScope = null;
    $('#rail').classList.remove('open');
    view.classList.add('image-tools-view');
    if (!imageWorkspace) {
      imageWorkspace = document.createElement('div');
      mountImages(imageWorkspace);
    }
    if (view.firstElementChild !== imageWorkspace) view.replaceChildren(imageWorkspace);
    return;
  }
  view.classList.remove('image-tools-view');
  if (document.activeElement !== $('#q')) $('#q').value = r.q || '';
  $('#rail').classList.remove('open');
  if (r.view === 'manufacturer' && state.me.role === 'admin') { state.renderedScope = null; return renderManufacturerScan(r); }
  if (r.view === 'catalog' && state.me.role === 'admin') { state.renderedScope = null; return renderCatalogProgress(r); }
  if (r.view === 'catalog-preview' && state.me.role === 'admin') { state.renderedScope = null; return renderCatalogPreview(r); }
  if (r.view === 'import' && state.me.role === 'admin') { state.renderedScope = null; return renderImport(); }
  if (r.view === 'account') { state.renderedScope = null; return renderAccount(); }
  if (!r.scope && !r.q) { state.renderedScope = null; return renderHome(); }
  return renderBrowse(r, render);
}

bindShell(render);
bindPageTitle();
render();
