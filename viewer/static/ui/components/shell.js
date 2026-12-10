import { closeItem } from "./product-drawer.js";
import { $, view } from "../core/dom.js";
import { debounce } from "../core/format.js";
import { send } from "../core/http.js";
import { FILTER_KEYS, getRoute, go } from "../core/router.js";
import { step } from "../pages/browse/results.js";

function bindShell(render) {
  const liveSearch = debounce(() => {
    const q = $('#q').value.trim();
    const r = getRoute();
    if (q === (r.q || '')) return;
    const scope = $('#searchScope').value || r.scope || 'all';
    go({ ...Object.fromEntries(Object.entries(r).filter(([k]) => !FILTER_KEYS.includes(k) || ['kind', 'lang', 'dup'].includes(k))), scope, q });
  }, 450);
  $('#q').addEventListener('input', liveSearch);
  $('#searchForm').addEventListener('submit', (e) => { e.preventDefault(); liveSearch(); });
  $('#searchScope').addEventListener('change', () => { const q = $('#q').value.trim(); go({ scope: $('#searchScope').value, q }); });
  $('#closeBtn').addEventListener('click', closeItem);
  $('#fullBtn').addEventListener('click', () => {
    const full = $('#drawer').classList.toggle('full');
    $('#fullBtn').title = full ? 'Thu nhỏ lại' : 'Phóng to toàn màn hình';
    try { localStorage.setItem('modal-full', full ? '1' : ''); } catch {}
  });
  try { if (localStorage.getItem('modal-full')) $('#drawer').classList.add('full'); } catch {}
  $('#scrim').addEventListener('click', closeItem);
  $('#prevBtn').addEventListener('click', () => step(-1));
  $('#nextBtn').addEventListener('click', () => step(1));
  $('#railToggle').addEventListener('click', () => $('#rail').classList.toggle('open'));
  document.addEventListener('keydown', (e) => {
    const typing = /INPUT|SELECT|TEXTAREA/.test(document.activeElement?.tagName || '');
    if ($('#drawer').hidden) {
      if (e.key === '/' && !typing) { e.preventDefault(); $('#q').focus(); }
      return;
    }
    if (e.key === 'Escape') closeItem();
    if (!typing && e.key === 'ArrowRight') step(1);
    if (!typing && e.key === 'ArrowLeft') step(-1);
  });
  $('#userBtn').addEventListener('click', (e) => {
    e.stopPropagation();
    const open = $('#userPop').hidden;
    $('#userPop').hidden = !open; $('#userBtn').setAttribute('aria-expanded', open);
  });
  document.addEventListener('click', (e) => { if (!e.target.closest('#userMenu')) $('#userPop').hidden = true; });
  $('#userPop').addEventListener('click', (e) => { if (e.target.tagName === 'A') $('#userPop').hidden = true; });
  $('#logoutBtn').addEventListener('click', async () => { try { await send('POST', '/api/logout'); } catch {} location.replace('/login'); });
  $('#themeBtn').addEventListener('click', () => {
    const dark = document.documentElement.dataset.theme === 'dark';
    document.documentElement.dataset.theme = dark ? 'light' : 'dark';
    try { localStorage.setItem('theme-v2', document.documentElement.dataset.theme); } catch {}
  });
  try { const t = localStorage.getItem('theme-v2'); if (t) document.documentElement.dataset.theme = t; } catch {}
  window.addEventListener('hashchange', () => render());
}

function bindPageTitle() {
  const BASE_TITLE = 'Dữ liệu crawl';
  const setTitle = () => {
    const h = view.querySelector('h1');
    const t = h ? h.textContent.trim() : '';
    const nt = t && t !== 'Tổng quan dữ liệu' ? `${t} · ${BASE_TITLE}` : BASE_TITLE;
    if (document.title !== nt) document.title = nt;
  };
  new MutationObserver(setTitle).observe(view, { childList: true, subtree: true });
}

export { bindPageTitle, bindShell };
