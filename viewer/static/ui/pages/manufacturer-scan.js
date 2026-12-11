import { view } from "../core/dom.js";
import { api, send } from "../core/http.js";
import { esc, fmt } from "../core/format.js";
import { toHash } from "../core/router.js";
import { manufacturerSearchProviders, openItem } from "../components/product-drawer.js";
import { img } from "../components/product-presentation.js";

const endpoint = "/api/manufacturer/batch";
const statusLabels = {
  idle: "Chưa chạy", running: "Đang quét", stopping: "Đang dừng",
  paused: "Đã tạm dừng", done: "Đã quét hết lượt",
};
const resultStates = {
  found: { label: "Đã mở được trang", style: "accent" },
  attached: { label: "Chỉ có tài liệu đính kèm", style: "warn" },
  documents: { label: "Có tài liệu · Chưa có trang", style: "warn" },
  page_pending: { label: "Đã lưu link trang", style: "accent" },
  missing: { label: "Chưa tìm ra", style: "" },
  retry: { label: "Cần thử lại", style: "warn" },
};

function resultRow(item) {
  const pageCount = item.sources?.length || 0;
  const documentCount = item.documents?.length || 0;
  const collected = item.state === "collected" || item.state === "verified";
  const found = collected && pageCount > 0;
  const status = resultStates[found ? "found" : collected ? "documents" : item.state] || resultStates.retry;
  const provider = manufacturerSearchProviders[item.search_provider];
  const counts = found ? `${fmt(pageCount)} trang · ${fmt(documentCount)} tài liệu${provider ? ` · ${provider}` : ""}`
    : item.state === "page_pending" && pageCount ? `${fmt(pageCount)} link trang · ${fmt(documentCount)} tài liệu`
    : documentCount ? `${fmt(documentCount)} tài liệu` : "";
  return `<li class="scan-result">
    <div class="scan-result-image">${img(item.image)}</div>
    <div class="scan-result-content">
      <div class="scan-result-heading">
        <button type="button" class="linkbtn catalog-source-link" data-product="${esc(item.id)}">${esc(item.title || item.url)}</button>
        <span class="pill ${status.style}">${status.label}</span>
      </div>
      <p class="small muted">${esc(item.query || [item.brand, item.model].filter(Boolean).join(" · "))}</p>
      ${counts ? `<p class="small">${esc(counts)}</p>` : ""}
      ${!found && item.issue ? `<p class="small muted">${esc(item.issue)}</p>` : ""}
    </div>
  </li>`;
}

export async function renderManufacturerScan(route) {
  const panel = document.createElement("div");
  panel.className = "catalog-dashboard manufacturer-scan";
  panel.innerHTML = `
    <header class="catalog-header">
      <h1>Tìm nguồn hãng</h1>
      <div class="catalog-toolbar">
        <label>Website <select data-site disabled></select></label>
        <button class="btn primary" type="button" data-start disabled>Bắt đầu</button>
        <button class="btn" type="button" data-pause disabled>Tạm dừng</button>
        <button class="btn" type="button" data-retry disabled>Tìm lại nguồn</button>
      </div>
      <div class="catalog-toolbar scan-secondary">
        <a class="btn" data-products hidden>Xem sản phẩm</a>
        <a class="btn" data-dump download hidden>Tải dump SQL (.gz)</a>
        <button class="btn danger" type="button" data-reset disabled>Xóa kết quả tra cứu</button>
      </div>
    </header>
    <section class="card catalog-task">
      <header><h2>Tiến độ tra cứu</h2><span class="muted" data-status>Đang tải…</span></header>
      <div class="catalog-task-count"><strong data-count>—</strong><span>đã tra cứu</span></div>
      <progress aria-label="Tiến độ tra cứu" max="1" value="0"></progress>
      <dl class="catalog-task-counters">
        <div><dt>Đã mở được trang</dt><dd data-found>0</dd></div>
        <div><dt>Đã lưu link trang</dt><dd data-pending>0</dd></div>
        <div><dt>Chỉ có tài liệu</dt><dd data-attached>0</dd></div>
        <div><dt>Chưa tìm ra</dt><dd data-missing>0</dd></div>
        <div><dt>Cần thử lại</dt><dd data-failed>0</dd></div>
        <div><dt>Chưa quét</dt><dd data-remaining>0</dd></div>
      </dl>
      <p class="small" data-current hidden></p>
      <p class="small muted" data-pass-progress hidden></p>
      <p class="catalog-error" role="status" data-message hidden></p>
    </section>
    <section class="card catalog-issues">
      <header>
        <h2>Kết quả đã lưu</h2>
        <label class="scan-filter">Trạng thái
          <select data-filter>
            <option value="">Tất cả</option>
            <option value="found">Đã mở được trang</option>
            <option value="attached">Chỉ có tài liệu đính kèm</option>
            <option value="documents">Có tài liệu · Chưa có trang</option>
            <option value="page_pending">Đã lưu link trang</option>
            <option value="missing">Chưa tìm ra</option>
            <option value="retry">Cần thử lại</option>
          </select>
        </label>
      </header>
      <ul data-rows></ul>
      <p class="muted" data-empty>Chưa có kết quả đã lưu.</p>
      <div class="catalog-pager" data-pager hidden>
        <button class="btn" type="button" data-prev>Trang trước</button>
        <button class="btn" type="button" data-next>Trang tiếp</button>
      </div>
    </section>`;
  view.replaceChildren(panel);
  const el = key => panel.querySelector(`[data-${key}]`);
  const site = el("site");
  const filter = el("filter");
  let generation = 0;
  let rowRequest = 0;
  let timer;
  let cursor = 0;
  let nextCursor = 0;
  let previous = [];
  let loadedSite;
  let lastRows = "";
  let inAction = false;
  let rowsInFlight = false;

  function message(text) {
    el("message").textContent = text || "";
    el("message").hidden = !text;
  }

  function draw(job) {
    const active = ["running", "stopping"].includes(job.status);
    const retryPass = job.pass_kind === "retry" && job.status === "paused";
    el("status").textContent = job.status === "done" && job.pass_kind === "retry"
      ? "Đã hoàn tất lượt tìm lại" : statusLabels[job.status] || job.status;
    el("count").textContent = `${fmt(job.done)} / ${fmt(job.total)}`;
    el("found").textContent = fmt(job.found ?? job.verified);
    el("attached").textContent = fmt((job.attached || 0) + (job.documents_only || 0));
    el("missing").textContent = fmt(job.missing);
    el("pending").textContent = fmt(job.pages_pending || 0);
    el("failed").textContent = fmt(job.retry || 0);
    el("remaining").textContent = fmt(Math.max(0, job.total - job.done));
    const progress = panel.querySelector("progress");
    progress.max = job.total || 1;
    progress.value = job.done;
    el("start").disabled = active || !job.total || job.done >= job.total;
    el("start").textContent = job.status === "paused" && !retryPass ? "Tiếp tục" : "Bắt đầu";
    el("pause").disabled = job.status !== "running";
    el("retry").disabled = active || !(job.missing || job.retry || job.attached || job.documents_only || job.pages_pending);
    el("retry").textContent = retryPass ? "Tiếp tục tìm lại" : "Tìm lại nguồn";
    el("reset").disabled = active || (!job.done && job.status === "idle");
    el("current").hidden = !active || !job.current?.length;
    el("current").textContent = active ? job.current?.join(" · ") || "" : "";
    el("pass-progress").hidden = job.pass_kind !== "retry";
    el("pass-progress").textContent = `Đã tra cứu lại ${fmt(job.pass_done || 0)} sản phẩm trong lượt này.`;
    message(job.message);
  }

  function loadRows() {
    const request = ++rowRequest;
    const selected = site.value;
    rowsInFlight = true;
    return api(endpoint, { site: selected, results: 1, filter: filter.value, before: cursor || "" }).then(result => {
      if (!panel.isConnected || request !== rowRequest) return;
      nextCursor = result.next;
      const markup = result.items.map(resultRow).join("");
      if (lastRows !== markup) {
        el("rows").innerHTML = markup;
        lastRows = markup;
      }
      el("empty").hidden = Boolean(result.items.length);
      el("empty").textContent = "Chưa có kết quả đã lưu cho bộ lọc này.";
      el("pager").hidden = !cursor && !nextCursor;
      el("prev").disabled = !previous.length;
      el("next").disabled = !nextCursor;
    }).catch(error => {
      if (panel.isConnected && request === rowRequest) {
        el("empty").textContent = error.message;
        el("empty").hidden = false;
      }
    }).finally(() => {
      if (request === rowRequest) rowsInFlight = false;
    });
  }

  async function update(action) {
    if (!panel.isConnected || !site.value || inAction) return;
    window.clearTimeout(timer);
    const request = ++generation;
    const selected = site.value;
    let pollDelay = 3000;
    if (action) {
      inAction = true;
      site.disabled = true;
      for (const key of ["start", "pause", "retry", "reset"]) el(key).disabled = true;
    }
    try {
      const job = action
        ? await send("POST", endpoint + "?" + new URLSearchParams({ site: selected }), { action })
        : await api(endpoint, { site: selected });
      if (!panel.isConnected || request !== generation) return;
      if (action === "reset" || selected !== loadedSite) {
        cursor = 0;
        previous = [];
        loadedSite = selected;
      }
      draw(job);
      el("products").href = toHash({ scope: "site:" + selected });
      el("dump").href = endpoint + "?" + new URLSearchParams({ site: selected, dump: 1 });
      el("products").hidden = el("dump").hidden = false;
      if (action || !rowsInFlight) void loadRows();
      pollDelay = job.status === "running" || job.status === "stopping" ? 1800 : 6000;
    } catch (error) {
      if (panel.isConnected && request === generation) {
        message(error.message);
        if (action) {
          const job = await api(endpoint, { site: selected }).catch(() => null);
          if (job && panel.isConnected && request === generation) {
            draw(job);
            message(error.message);
          }
        }
      }
    } finally {
      if (action) {
        site.disabled = false;
        inAction = false;
      }
      if (panel.isConnected && request === generation) timer = window.setTimeout(update, pollDelay);
    }
  }

  for (const action of ["start", "pause", "retry"]) el(action).addEventListener("click", () => update(action));
  el("reset").addEventListener("click", () => {
    if (window.confirm(`Xóa toàn bộ tiến độ và kết quả quét nguồn hãng của ${site.value}?`)) void update("reset");
  });
  site.addEventListener("change", () => {
    rowRequest++;
    rowsInFlight = false;
    for (const key of ["start", "pause", "retry", "reset"]) el(key).disabled = true;
    el("rows").replaceChildren();
    lastRows = "";
    history.replaceState(null, "", toHash({ view: "manufacturer", site: site.value }));
    void update();
  });
  filter.addEventListener("change", () => { cursor = 0; previous = []; void loadRows(); });
  el("prev").addEventListener("click", () => { cursor = previous.pop() || 0; void loadRows(); });
  el("next").addEventListener("click", () => { if (nextCursor) { previous.push(cursor); cursor = nextCursor; void loadRows(); } });
  el("rows").addEventListener("click", event => {
    const product = event.target.closest("[data-product]");
    if (product) void openItem(site.value, product.dataset.product, false, "manufacturer");
  });

  try {
    const { sites } = await api(endpoint);
    if (!panel.isConnected) return;
    if (!sites.length) {
      el("status").textContent = "Chưa có website đã nạp dữ liệu";
      return;
    }
    site.innerHTML = sites.map(name => `<option value="${esc(name)}">${esc(name)}</option>`).join("");
    site.value = sites.includes(route.site) ? route.site : sites.includes("lidinco.com") ? "lidinco.com" : sites[0];
    site.disabled = false;
    await update();
  } catch (error) {
    if (panel.isConnected) message(error.message);
  }
}
