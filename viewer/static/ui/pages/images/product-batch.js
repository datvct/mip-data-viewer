import { getJSON, post } from './api.js';

export const productBatchProgress = { site: "", done: 0, total: 0, status: "" };

export function mountProductBatch($, { getEngine, isBusy, setBusy, isDisposed }) {
  let productBatchRunning = false;
  let stopProductBatch = false;
  let productPage = 1;
  let productTotal = 0;
  const productPerPage = 24;
  let productAdmin = false;
  let productSitesLoaded = false;
  let productPageLoading = false;

  const productRunStatus = new Map();

  const productCards = new Map();

  function previewURL(value) {
    if (!value) return "";
    if (value.startsWith("/media/")) return value;
    try {
      const url = new URL(value);
      if (url.protocol === "https:" || url.protocol === "http:") return url.href;
    } catch {}
    return "";
  }

  function productResultURL(item, download = false, image) {
    const params = new URLSearchParams({ site: item.site, id: String(item.id) });
    if (download) params.set("download", "1");
    if (image?.id) params.set("image", image.id);
    return `/api/image/product-result?${params}`;
  }

  function productImageFigure(label, source, { empty, fallback, lazy = true }) {
    const figure = document.createElement("figure");
    const caption = document.createElement("figcaption");
    caption.textContent = label;
    const frame = document.createElement("div");
    frame.className = "product-image-frame";
    const placeholder = document.createElement("span");
    placeholder.textContent = empty;
    frame.append(placeholder);
    if (source) {
      const image = document.createElement("img");
      image.alt = label;
      image.loading = lazy ? "lazy" : "eager";
      image.decoding = "async";
      image.referrerPolicy = "no-referrer";
      image.addEventListener("load", () => {
        placeholder.hidden = true;
        image.classList.add("is-loaded");
      });
      image.addEventListener("error", () => {
        if (fallback) {
          image.src = fallback;
          fallback = "";
        } else {
          placeholder.textContent = "Không tải được ảnh";
          placeholder.hidden = false;
          image.hidden = true;
        }
      });
      placeholder.textContent = "Đang tải ảnh…";
      frame.append(image);
      image.src = source;
    }
    figure.append(frame, caption);
    return figure;
  }

  function productAfterFigure(item, lazy = true) {
    const publicURL = previewURL(item.processed_image_url);
    const savedURL = item.processed_image_url ? productResultURL(item) : "";
    return productImageFigure("Ảnh sau xử lý", savedURL, {
      empty: "Chưa có kết quả", fallback: publicURL, lazy,
    });
  }

  function openProductComparison(item) {
    const dialog = $("product-image-dialog");
    $("product-image-title").textContent = item.title || `Sản phẩm #${item.id}`;
    const gallery = item.image_gallery || [];
    const comparisons = gallery.length ? gallery.flatMap((image, index) => [
      productImageFigure(`Ảnh ${index + 1} · Gốc`, previewURL(image.source_url), { empty: "Chưa có ảnh gốc", lazy: false }),
      productImageFigure(`Ảnh ${index + 1} · Kết quả`, image.processed_image_url ? productResultURL(item, false, image) : "", {
        empty: image.error || (image.status === "no_match" ? "Không nhận diện dấu" : "Chưa có kết quả"),
        fallback: previewURL(image.processed_image_url), lazy: false,
      }),
    ]) : [
      productImageFigure("Ảnh gốc", previewURL(item.source_url), { empty: "Chưa có ảnh gốc", lazy: false }),
      productAfterFigure(item, false),
    ];
    $("product-image-comparison").replaceChildren(...comparisons);
    $("product-result-download").href = productResultURL(item, true);
    $("product-result-download").hidden = !item.processed_image_url;
    dialog.showModal();
  }

  function updateProductCard(item, resultChanged = false) {
    const key = `${item.site}:${item.id}`;
    const card = productCards.get(key);
    if (!card) return;
    const current = productRunStatus.get(key);
    card.status.dataset.state = item.processed ? "saved" : current?.state || "pending";
    const album = item.image_gallery || [];
    const saved = album.filter(image => image.status === "ready").length;
    card.status.textContent = current?.label || (album.length ? `${saved}/${album.length} ảnh đã lưu` : "Chưa xử lý");
    card.compare.hidden = !album.length && !item.processed_image_url;
    if (resultChanged) {
      const updated = productAfterFigure(item);
      card.after.replaceWith(updated);
      card.after = updated;
      card.row.parentElement.prepend(card.row);
    }
  }

  function renderProductRows(items, emptyText = "Website này chưa có sản phẩm kèm ảnh.") {
    const list = $("product-batch-list");
    productCards.clear();
    if (!items.length) {
      const empty = document.createElement("p");
      empty.className = "product-empty";
      empty.textContent = emptyText;
      list.replaceChildren(empty);
      return;
    }

    const grid = document.createElement("ul");
    grid.className = "product-grid";
    for (const item of items) {
      const row = document.createElement("li");
      row.className = "product-card";
      const name = document.createElement("h3");
      name.className = "product-name";
      name.textContent = item.title || `Sản phẩm #${item.id}`;
      const pair = document.createElement("div");
      pair.className = "product-image-pair";
      const after = productAfterFigure(item);
      pair.append(
        productImageFigure("Ảnh gốc", previewURL(item.source_url), { empty: "Chưa có ảnh gốc" }),
        after,
      );
      const footer = document.createElement("div");
      footer.className = "product-card-footer";
      const status = document.createElement("span");
      status.className = "product-state";
      const compare = document.createElement("button");
      compare.dataset.productPreview = "";
      compare.type = "button";
      compare.textContent = "So sánh";
      compare.setAttribute("aria-label", `So sánh ảnh của ${name.textContent}`);
      compare.addEventListener("click", () => openProductComparison(item));
      footer.append(status, compare);
      row.append(name, pair, footer);
      grid.append(row);
      productCards.set(`${item.site}:${item.id}`, { row, status, compare, after });
      updateProductCard(item);
    }
    list.replaceChildren(grid);
  }

  function updateProductControls() {
    const disabled = isBusy() || productPageLoading;
    const selected = Boolean($("product-site").value);
    $("product-site").disabled = disabled || !productSitesLoaded;
    $("refresh-product-site").disabled = disabled || !selected;
    $("process-product-site").disabled = disabled || !selected || !productAdmin || productTotal === 0;
    $("product-page-prev").disabled = disabled || productPage <= 1;
    $("product-page-next").disabled = disabled || productPage * productPerPage >= productTotal;
    $("stop-product-site").hidden = !productBatchRunning;
    $("stop-product-site").disabled = !productBatchRunning || stopProductBatch;
  }

  function fetchProductPage(site, page, order = "processed") {
    const params = new URLSearchParams({ site, page: String(page), per: String(productPerPage), order });
    return getJSON(`/api/image/products?${params}`);
  }

  function showProductPage(data) {
    productPage = data.page;
    productTotal = data.total;
    renderProductRows(data.items);
    const pages = Math.max(1, Math.ceil(productTotal / productPerPage));
    $("product-page-label").textContent = `Trang ${productPage} / ${pages} · ${productTotal.toLocaleString("vi-VN")} sản phẩm có ảnh`;
  }

  async function loadProductPage(page) {
    const site = $("product-site").value;
    productPage = 1;
    productTotal = 0;
    if (!site) renderProductRows([], "Chọn website để xem ảnh sản phẩm.");
    else renderProductRows([], "Đang tải sản phẩm…");
    $("product-page-label").textContent = "";
    $("product-batch-status").textContent = site ? "Đang tải sản phẩm…" : "";
    productPageLoading = true;
    updateProductControls();
    try {
      if (site) {
        showProductPage(await fetchProductPage(site, page));
        $("product-batch-status").textContent = productAdmin ? "" : "Chỉ tài khoản quản trị được xử lý và lưu ảnh lên MinIO.";
      }
    } catch (error) {
      $("product-batch-status").textContent = error.message;
      renderProductRows([], "Không tải được danh sách sản phẩm.");
    } finally {
      productPageLoading = false;
      updateProductControls();
    }
  }

  async function loadProductSites() {
    if (productSitesLoaded || productPageLoading) return;
    const select = $("product-site");
    productPageLoading = true;
    updateProductControls();
    try {
      const [data, me] = await Promise.all([getJSON("/api/image/sites"), getJSON("/api/me")]);
      productAdmin = me.role === "admin";
      select.replaceChildren(new Option(data.sites.length ? "Chọn website đã nạp dữ liệu" : "Chưa có website nào", ""));
      for (const site of data.sites) select.add(new Option(site, site));
      productSitesLoaded = data.sites.length > 0;
      $("product-batch-status").textContent = "";
    } catch (error) {
      $("product-batch-status").textContent = error.message;
    } finally {
      productPageLoading = false;
      updateProductControls();
    }
  }

  async function processProductSite() {
    const site = $("product-site").value;
    if (isBusy() || productPageLoading || !productAdmin || !site || !productTotal) return;
    const selectedEngine = getEngine();
    productBatchRunning = true;
    stopProductBatch = false;
    productRunStatus.clear();
    setBusy(true);
    let saved = 0, existing = 0, review = 0, failed = 0, completed = 0;
    let batchError = "";
    const status = $("product-batch-status");
    const progress = $("product-progress");
    const updateProgress = () => {
      progress.max = Math.max(1, productTotal);
      progress.value = completed;
      $("product-progress-count").textContent = `${completed.toLocaleString("vi-VN")} / ${productTotal.toLocaleString("vi-VN")}`;
      $("product-count-saved").textContent = saved.toLocaleString("vi-VN");
      $("product-count-existing").textContent = existing.toLocaleString("vi-VN");
      $("product-count-review").textContent = review.toLocaleString("vi-VN");
      $("product-count-failed").textContent = failed.toLocaleString("vi-VN");
      Object.assign(productBatchProgress, { site, done: completed, total: productTotal });
    };
    $("product-run-summary").hidden = false;
    updateProgress();
    productBatchProgress.status = "Đang xử lý";
    status.textContent = `Đang xử lý ${site}. Bạn có thể chuyển mục trong viewer và quay lại xem tiến độ.`;
    try {
      for (let page = 1; page <= Math.ceil(productTotal / productPerPage) && !stopProductBatch; page++) {
        // Keep the worklist in ID order while results are being saved.
        const data = await fetchProductPage(site, page, "id");
        showProductPage(data);
        for (const item of data.items) {
          if (stopProductBatch) break;
          if (item.processed) {
            existing++;
            completed++;
            updateProgress();
            continue;
          }
          const key = `${site}:${item.id}`;
          productRunStatus.set(key, { state: "working", label: "Đang xử lý…" });
          updateProductCard(item);
          try {
            const response = await post("/api/image/process-product", {
              site, id: item.id, engine: selectedEngine,
            }, { backgroundJob: true });
            const result = await response.json();
            item.image_gallery = result.images || item.image_gallery;
            item.processed_image_url = result.url || "";
            if (result.saved) {
              if (result.skipped) existing++;
              else saved++;
              item.processed = true;
            } else if (result.status === "error") {
              failed++;
              productRunStatus.set(key, { state: "error", label: result.error || "Một số ảnh chưa xử lý được" });
            } else if (result.needs_review) {
              review++;
              productRunStatus.set(key, { state: "review", label: "Nghi còn watermark · chưa lưu" });
            } else {
              review++;
              productRunStatus.set(key, { state: "review", label: result.no_match ? "Không tìm thấy dấu" : "Đã bỏ qua" });
            }
          } catch (error) {
            failed++;
            productRunStatus.set(key, { state: "error", label: error.message });
          }
          completed++;
          if (!isDisposed()) {
            if (item.processed) productRunStatus.delete(key);
            updateProductCard(item, Boolean(item.processed_image_url));
            updateProgress();
          }
        }
      }
    } catch (error) {
      batchError = error.message;
    } finally {
      productBatchRunning = false;
      if (!isDisposed()) {
        updateProductControls();
        const outcome = batchError ? `Đã dừng do lỗi tải danh sách. ${batchError}` :
          stopProductBatch ? "Đã dừng sau ảnh hiện tại." : "Hoàn tất lượt xử lý.";
        productBatchProgress.status = outcome;
        status.textContent = `${site} · ${outcome}`;
        try {
          const preview = await fetchProductPage(site, 1);
          if (!isDisposed()) showProductPage(preview);
        } catch {
          if (!isDisposed()) status.textContent += " Chưa tải lại được danh sách xem trước.";
        } finally {
          if (!isDisposed()) setBusy(false);
        }
      }
    }
  }

  $("product-site").addEventListener("change", () => {
    const site = $("product-site").value;
    $("image-catalog-link").href = site ? `#/?view=catalog&catalogSite=${encodeURIComponent(site)}` : "#/?view=catalog";
    $("product-run-summary").hidden = true;
    void loadProductPage(1);
  });
  $("product-image-dialog").addEventListener("close", () => $("product-image-comparison").replaceChildren());
  $("refresh-product-site").addEventListener("click", () => void loadProductPage(productPage));
  $("product-page-prev").addEventListener("click", () => void loadProductPage(productPage - 1));
  $("product-page-next").addEventListener("click", () => void loadProductPage(productPage + 1));
  $("process-product-site").addEventListener("click", () => void processProductSite());
  $("stop-product-site").addEventListener("click", () => {
    stopProductBatch = true;
    productBatchProgress.status = "Đang dừng sau ảnh hiện tại";
    updateProductControls();
    $("product-batch-status").textContent = "Đang dừng sau ảnh hiện tại…";
  });

  function dispose() {
    stopProductBatch = true;
  }

  return { loadProductSites, updateProductControls, dispose };
}
