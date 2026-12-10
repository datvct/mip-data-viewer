import { renderTree } from "../components/sidebar.js";
import { $, $$, view } from "../core/dom.js";
import { esc } from "../core/format.js";
import { api, send } from "../core/http.js";
import { getRoute } from "../core/router.js";
import { state } from "../core/state.js";

const mb = (n) => (n >= 1 << 30 ? (n / (1 << 30)).toFixed(1).replace('.', ',') + ' GB' : n >= 1 << 20 ? (n / (1 << 20)).toFixed(1).replace('.', ',') + ' MB' : Math.max(1, Math.round(n / 1024)) + ' KB');
let importPoll = null;

async function renderImport() {
  clearTimeout(importPoll);
  view.innerHTML = `<div class="crumbs"><a href="#/">Tổng quan</a></div>
    <h1>Nạp dữ liệu</h1>
    <p class="lede">Tải lên file dump xuất từ MIP (<span class="mono">tên-website.dump.sql.gz</span>). Website tự lưu file vào thư mục DUM_MIP, đọc toàn bộ trang, lọc nội dung chính, tìm trang trùng, chuẩn hoá mã hàng, hãng và danh mục, rồi hiện lên mục tương ứng. File lớn (vài trăm MB) mất vài phút.</p>
    <div class="imp-grid">
      <section class="card imp-up" id="impUp">
        <h4>Tải file mới</h4>
        <label class="drop" id="drop" tabindex="0">
          <input type="file" id="impFile" accept=".gz" hidden>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 16V5m0 0-4 4m4-4 4 4M5 19h14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
          <b id="dropName">Kéo thả file .dump.sql.gz vào đây</b>
          <span id="dropHint">hoặc bấm để chọn file trên máy</span>
        </label>
        <div class="imp-fields" id="impFields" hidden>
          <label>Tên website <small>(tên thư mục trong DUM_MIP)</small><input id="impFolder" placeholder="vd: advantech.com" autocomplete="off"></label>
          <label>Nhóm ngành<select id="impGroup"><option value="">Chưa xếp nhóm (để sau)</option></select></label>
          <label id="impUnitWrap">Tên hiển thị trên thanh bên<input id="impUnit" placeholder="vd: Advantech" autocomplete="off"></label>
          <p class="imp-warn" id="impWarn" hidden></p>
          <button class="btn primary" id="impGo">Tải lên và xử lý</button>
        </div>
        <div id="impProgress"></div>
      </section>
      <section class="card imp-job" id="impJob"><h4>Tiến trình</h4><p class="muted small">Chưa có lượt xử lý nào. Tải file lên hoặc bấm “Nạp lại” ở bảng bên dưới.</p></section>
    </div>
    <h2>Các file trong DUM_MIP</h2>
    <div id="impList"><p class="muted">Đang đọc…</p></div>`;
  let st;
  try { st = await api('/api/import/status'); } catch (e) {
    $('#impList').innerHTML = `<div class="empty"><b>Không mở được mục nạp dữ liệu</b>${esc(e.message)}</div>`;
    $('#impUp').hidden = true; return;
  }
  state.importStatus = st;
  $('#impGroup').innerHTML += st.groups.map((g, i) => `<option value="${i}">${esc(g)}</option>`).join('');
  drawSources(st);
  const last = st.jobs[st.jobs.length - 1];
  if (last) watchJob(last.id);

  const pick = (f) => {
    if (!f) return;
    state.importFile = f;
    const ok = /\.dump\.sql\.gz$/i.test(f.name);
    $('#dropName').textContent = f.name;
    $('#dropHint').textContent = ok ? mb(f.size) : 'Chỉ nhận file .dump.sql.gz xuất từ MIP';
    $('#drop').classList.toggle('bad', !ok);
    $('#impFields').hidden = !ok;
    if (!ok) return;
    const key = f.name.replace(/\.dump\.sql\.gz$/i, '').toLowerCase();
    const ex = st.sources.find((x) => x.key === key);
    $('#impFolder').value = ex ? ex.folder : key.replace(/^www\./, '');
    $('#impUnit').value = '';
    if (ex?.group) { $('#impGroup').value = ''; $('#impGroup').disabled = true; }
    else $('#impGroup').disabled = false;
    $('#impUnitWrap').hidden = !!ex?.group;
    const w = $('#impWarn');
    w.hidden = !ex;
    if (ex) w.innerHTML = `Đã có dữ liệu <b>${esc(key)}</b>${ex.group ? ` trong nhóm “${esc(ex.group)}”` : ''}. File mới sẽ <b>thay thế</b> bản cũ (${mb(ex.size)}).`;
    if (Number.isFinite(st.free) && f.size * 12 + 2 * (1 << 30) > st.free) {
      w.hidden = false;
      w.innerHTML += ` Ổ đĩa chỉ còn ${mb(st.free)}, có thể không đủ chỗ để xử lý file này.`;
    }
  };
  const drop = $('#drop');
  drop.addEventListener('click', (e) => { if (e.target.tagName !== 'INPUT') { e.preventDefault(); $('#impFile').click(); } });
  drop.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); $('#impFile').click(); } });
  $('#impFile').addEventListener('change', (e) => pick(e.target.files[0]));
  ['dragenter', 'dragover'].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.add('over'); }));
  ['dragleave', 'drop'].forEach((t) => drop.addEventListener(t, (e) => { e.preventDefault(); drop.classList.remove('over'); }));
  drop.addEventListener('drop', (e) => pick(e.dataTransfer.files[0]));
  $('#impGo').addEventListener('click', upload);
}

function drawSources(st) {
  const rows = [...st.sources].sort((a, b) => b.mtime - a.mtime);
  $('#impList').innerHTML = `<div class="board"><table class="rows"><thead><tr><th>Website</th><th class="hide-sm">File</th><th class="r">Dung lượng</th><th class="hide-sm">Ngày file</th><th>Trạng thái</th><th></th></tr></thead><tbody>
    ${rows.map((x) => `<tr><td><div class="unit">${x.imported ? `<a href="#/?scope=site:${esc(x.key)}">${esc(x.key)}</a>` : esc(x.key)}</div><div class="sub">${esc(x.group || 'Chưa xếp nhóm')}</div></td>
      <td class="hide-sm mono sub">${esc(x.folder)}/${esc(x.file)}</td><td class="r num">${mb(x.size)}</td>
      <td class="hide-sm num sub">${esc(new Date(x.mtime * 1000).toLocaleString('vi-VN'))}</td>
      <td>${x.fresh ? '<span class="pill ok">Đã nạp</span>' : x.imported ? '<span class="pill warn">Có file mới chưa nạp</span>' : '<span class="pill">Chưa nạp</span>'}</td>
      <td class="r"><button class="btn" data-run="${esc(x.folder)}" data-force="${x.fresh ? 1 : ''}">${x.fresh ? 'Nạp lại' : 'Nạp ngay'}</button></td></tr>`).join('')}
    </tbody></table></div>
    <p class="muted small">${Number.isFinite(st.free) ? `Ổ đĩa còn trống ${mb(st.free)}.` : 'Chưa đo được dung lượng ổ lưu file dump.'} “Nạp lại” xử lý lại từ đầu file đang có, dùng khi quy tắc lọc thay đổi.</p>`;
  $$('[data-run]').forEach((b) => b.addEventListener('click', async () => {
    try {
      const j = await send('POST', `/api/import/run?folder=${encodeURIComponent(b.dataset.run)}${b.dataset.force ? '&force=1' : ''}`);
      watchJob(j.id);
      $('#impJob').scrollIntoView({ behavior: 'smooth', block: 'center' });
    } catch (e) { alert(e.message); }
  }));
}

function upload() {
  const f = state.importFile;
  const folder = $('#impFolder').value.trim().toLowerCase();
  if (!f || !folder) { $('#impFolder').focus(); return; }
  const qs = new URLSearchParams({ folder, name: f.name, group: $('#impGroup').value, unit: $('#impUnit').value.trim() });
  if ($('#impGroup').value === '') qs.delete('group');
  const xhr = new XMLHttpRequest();
  xhr.open('PUT', '/api/import/upload?' + qs);
  $('#impGo').disabled = true;
  const bar = $('#impProgress');
  bar.innerHTML = '<div class="pbar"><i style="width:0%"></i></div><p class="small muted" id="upTxt">Đang tải lên…</p>';
  xhr.upload.onprogress = (e) => {
    if (!e.lengthComputable) return;
    const p = Math.round((e.loaded / e.total) * 100);
    bar.querySelector('i').style.width = p + '%';
    $('#upTxt').textContent = `Đang tải lên ${p}% (${mb(e.loaded)} / ${mb(e.total)})`;
  };
  xhr.onload = () => {
    let d = {};
    try { d = JSON.parse(xhr.responseText); } catch {}
    $('#impGo').disabled = false;
    if (xhr.status !== 200) { bar.innerHTML = `<p class="err small">${esc(d.error || 'Lỗi ' + xhr.status)}</p>`; return; }
    bar.innerHTML = '<p class="small ok-t">Đã tải lên xong. Đang xử lý ở khung Tiến trình.</p>';
    $('#impFields').hidden = true;
    watchJob(d.id);
  };
  xhr.onerror = () => { $('#impGo').disabled = false; bar.innerHTML = '<p class="err small">Mất kết nối với máy chủ khi đang tải lên.</p>'; };
  xhr.send(f);
}

async function watchJob(id) {
  clearTimeout(importPoll);
  if (getRoute().view !== 'import') return;
  let j;
  try { j = await api('/api/import/job', { id }); } catch { return; }
  const box = $('#impJob');
  if (!box) return;
  const secs = Math.round(((j.state === 'running' ? Date.now() : new Date(j.finished)) - new Date(j.started)) / 1000);
  j.log = j.log || [];
  const done = j.log.filter((l) => /^✔/.test(l));
  box.innerHTML = `<h4>Tiến trình <span class="pill ${j.state === 'ok' ? 'ok' : j.state === 'error' ? 'bad' : 'accent'}">${j.state === 'running' ? 'Đang chạy' : j.state === 'ok' ? 'Xong' : 'Lỗi'}</span></h4>
    <p class="jobline"><b>${esc(j.folder)}</b>${j.file ? ` · ${esc(j.file)}` : ''}</p>
    <p class="jobstage">${j.state === 'running' ? '<i class="spin" aria-hidden="true"></i>' : ''}${esc(j.stage)} <span class="muted num">(${Math.floor(secs / 60)} phút ${secs % 60} giây)</span></p>
    ${j.state === 'ok' ? `<p class="small">${done.map((l) => esc(l)).join('<br>') || 'File không đổi so với lần nạp trước, không cần xử lý lại.'}</p>
      <p><a class="btn primary" href="#/?scope=site:${esc(done.length ? done[0].replace(/^✔\s*([^:]+):.*/, '$1') : j.folder)}">Xem dữ liệu</a></p>` : ''}
    <details class="joblog" ${j.state === 'error' ? 'open' : ''}><summary>Nhật ký xử lý (${j.log.length} dòng)</summary><pre class="raw">${esc(j.log.join('\n'))}</pre></details>`;
  const pre = box.querySelector('pre'); if (pre) pre.scrollTop = pre.scrollHeight;
  if (j.state === 'running') importPoll = setTimeout(() => watchJob(id), 1000);
  else if (!state.jobSeen?.[id]) {
    state.jobSeen = { ...(state.jobSeen || {}), [id]: 1 };
    state.overview = null; state.siteCache = {};
    try { state.overview = await api('/api/overview'); renderTree(); const st = await api('/api/import/status'); drawSources(st); } catch {}
  }
}

export { renderImport };
