import { $, $$, view } from "../core/dom.js";
import { esc } from "../core/format.js";
import { api, send } from "../core/http.js";
import { state } from "../core/state.js";

async function renderAccount() {
  if (state.me.role !== 'admin') { view.innerHTML = '<div class="empty"><b>Chỉ quản trị mới đổi được mật khẩu</b>Liên hệ người quản trị nếu cần đổi mật khẩu xem.</div>'; return; }
  view.innerHTML = `<div class="crumbs"><a href="#/">Tổng quan</a></div>
    <h1>Mật khẩu</h1>
    <p class="lede">Website có 2 mật khẩu. Ai nhập đúng thì được vào, và máy đó nhớ đăng nhập 7 ngày. Đổi mật khẩu nào thì mọi máy đang dùng mật khẩu đó bị đăng xuất và phải nhập lại.</p>
    <div class="acc-grid" id="accGrid"><p class="muted">Đang tải…</p></div>`;
  let d;
  try { d = await api('/api/users'); } catch (e) { $('#accGrid').innerHTML = `<p class="err">${esc(e.message)}</p>`; return; }
  const card = (role, title, desc, status) => `<section class="card"><h4>${title} ${status}</h4><p class="small muted">${desc}</p>
    <form class="imp-fields" data-role="${role}" autocomplete="off">
      <label>Mật khẩu ${role === 'admin' ? 'quản trị' : 'xem'} mới <small>(ít nhất 8 ký tự)</small><input type="password" name="pw" minlength="8" required autocomplete="new-password"></label>
      <label>Nhập lại<input type="password" name="pw2" required autocomplete="new-password"></label>
      <label>Mật khẩu quản trị hiện tại <small>(để xác nhận)</small><input type="password" name="cur" required autocomplete="current-password"></label>
      <p class="small" role="status"></p>
      <div class="acc-actions"><button class="btn primary">${role === 'viewer' && !d.viewer ? 'Bật mật khẩu xem' : 'Đổi mật khẩu'}</button>${role === 'viewer' && d.viewer ? '<button type="button" class="btn danger" id="viewerOff">Tắt mật khẩu xem</button>' : ''}</div>
    </form></section>`;
  $('#accGrid').innerHTML = card('viewer', 'Mật khẩu xem', 'Đưa cho nhân viên cần xem dữ liệu. Không vào được mục Nạp dữ liệu.', d.viewer ? '<span class="pill ok">Đang bật</span>' : '<span class="pill">Đang tắt</span>')
    + card('admin', 'Mật khẩu quản trị', 'Xem dữ liệu, nạp dữ liệu và đổi mật khẩu. Chỉ người phụ trách giữ.', '<span class="pill accent">Đang dùng</span>');
  $$('#accGrid form').forEach((f) => f.addEventListener('submit', async (e) => {
    e.preventDefault();
    const out = f.querySelector('[role=status]');
    const say = (t, ok) => { out.textContent = t; out.className = 'small ' + (ok ? 'ok-t' : 'err'); };
    if (f.pw.value !== f.pw2.value) return say('Hai lần nhập mật khẩu mới không khớp.');
    try {
      await send('POST', '/api/users', { role: f.dataset.role, password: f.pw.value, current: f.cur.value });
      f.reset();
      say(f.dataset.role === 'admin' ? 'Đã đổi mật khẩu quản trị. Máy này vẫn đăng nhập; các máy khác phải nhập mật khẩu mới.' : 'Đã lưu mật khẩu xem. Các máy dùng mật khẩu xem cũ phải nhập lại.', true);
      if (f.dataset.role === 'viewer') setTimeout(renderAccount, 1500);
    } catch (err) { say(err.message); }
  }));
  $('#viewerOff')?.addEventListener('click', async () => {
    if (!confirm('Tắt mật khẩu xem? Mọi người đang dùng mật khẩu xem sẽ bị đăng xuất, chỉ quản trị vào được website.')) return;
    try { await send('DELETE', '/api/users'); renderAccount(); } catch (e) { alert(e.message); }
  });
}

export { renderAccount };
