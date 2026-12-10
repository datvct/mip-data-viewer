import { fmt } from "../core/format.js";

function statusPill(s) {
  if (!s) return '';
  const map = { SUCCEEDED: ['ok', 'Cào xong'], FAILED: ['bad', 'Cào dừng giữa chừng'], RUNNING: ['warn', 'Đang cào'], PENDING: ['warn', 'Chờ cào'] };
  const [c, t] = map[s] || ['', s];
  return `<span class="pill ${c}">${t}</span>`;
}

function crawlBar(us) {
  if (!us || !Object.keys(us).length) return '';
  const ok = us.SUCCEEDED || 0, bad = us.FAILED || 0, skip = us.SKIPPED || 0;
  const total = Object.values(us).reduce((a, b) => a + b, 0) || 1;
  const pct = (n) => (n / total * 100).toFixed(2) + '%';
  const rest = total - ok - bad - skip;
  const title = `Thành công ${fmt(ok)}, lỗi ${fmt(bad)}, bỏ qua ${fmt(skip)}, chưa cào ${fmt(rest)}`;
  return `<div class="cbar" title="${title}" role="img" aria-label="${title}"><i class="ok" style="width:${pct(ok)}"></i><i class="bad" style="width:${pct(bad)}"></i><i class="skip" style="width:${pct(skip)}"></i></div>`;
}
function crawlLegend(us) {
  const ok = us.SUCCEEDED || 0, bad = us.FAILED || 0, skip = us.SKIPPED || 0;
  const total = Object.values(us).reduce((a, b) => a + b, 0);
  const rest = total - ok - bad - skip;
  return `<div class="legend">
    <span><i style="background:var(--ok)"></i>Tải thành công ${fmt(ok)}</span>
    <span><i style="background:var(--bad)"></i>Lỗi ${fmt(bad)}</span>
    ${skip ? `<span><i style="background:var(--warn)"></i>Bỏ qua ${fmt(skip)}</span>` : ''}
    ${rest ? `<span><i style="background:var(--idle)"></i>Chưa cào ${fmt(rest)}</span>` : ''}
    <span>trên ${fmt(total)} đường dẫn</span></div>`;
}

export { crawlBar, crawlLegend, statusPill };
