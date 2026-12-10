const controllers = {};
function toLogin() {
  try { sessionStorage.setItem('after-login', '/' + location.hash); } catch {}
  location.replace('/login');
}
// gửi JSON (POST/DELETE) – dùng cho tài khoản, nạp dữ liệu
async function send(method, path, body) {
  const r = await fetch(path, { method, headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
  const d = await r.json().catch(() => ({}));
  if (r.status === 401 && d.login) toLogin();
  if (!r.ok) throw new Error(d.error || `Lỗi ${r.status}`);
  return d;
}

async function api(path, params = {}, slot) {
  if (slot) { controllers[slot]?.abort(); controllers[slot] = new AbortController(); }
  const qs = new URLSearchParams(Object.entries(params).filter(([, v]) => v !== undefined && v !== null && v !== ''));
  const r = await fetch(`${path}?${qs}`, { signal: slot ? controllers[slot].signal : undefined });
  const data = await r.json();
  if (r.status === 401 && data.login) toLogin();
  if (!r.ok) throw new Error(data.error || `Lỗi ${r.status}`);
  return data;
}

export { api, send };
