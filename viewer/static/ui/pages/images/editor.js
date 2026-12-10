import { base64, downloadImage, processBackground, processImage } from './api.js';
import { applyBrand } from './brand.js';
import { eraseBackgroundStroke } from './background-brush.js';
import { combineCrop, cropImage, mountCropSelection } from './crop.js';
import { openResultBrandEditor } from './result-brand.js';

export function mountImageEditor($, { getEngine, getBrand, isBusy, setBusy }) {
  const engineControl = $("watermark-engine-control");
  const operation = $("image-operation");
  const backgroundEngine = $("background-engine");
  const backgroundControl = $("background-engine-control");
  const backgroundNote = $("background-engine-note");
  const combinedBackground = $("combined-background");
  const combinedBackgroundControl = $("combined-background-control");
  const singleStatus = $("single-status");
  const originalImage = $("original");
  const resultImage = $("result");
  const downloadLink = $("download");
  const brush = $("brush");
  const brushToggle = $("brush-toggle");
  const brushApply = $("brush-apply");
  const backgroundBrush = $("background-brush-toggle");
  const brushSize = $("background-brush-size");
  const review = $("review-regions");
  const reviewToggle = $("review-toggle");
  const crop = mountCropSelection($);
  const keep = mountCropSelection($, "keep");
  const brandToggle = $("result-brand-toggle");
  const brandCanvas = $("result-brand-canvas");

  let original;
  let result;
  let fullResult;
  let baseResult;
  let resultBrand;
  let closeBrandEditor;
  let brandGeneration = 0;
  let cropRegion;
  let watermarkResult;
  let backgroundResult;
  let brushMode;
  let strokePointer;
  let reviewRegions = [];

  function usesWatermark() {
    return operation.value === "watermark" || operation.value === "combined";
  }

  function updateOperationControls() {
    const singleActive = !$("single").hidden;
    const watermarkOperation = usesWatermark();
    engineControl.hidden = singleActive && !usesWatermark();
    backgroundControl.hidden = !singleActive || ["watermark", "brand"].includes(operation.value);
    const backgroundHint = backgroundEngine.selectedOptions[0]?.dataset.hint ?? "";
    backgroundNote.textContent = backgroundHint;
    backgroundNote.hidden = backgroundControl.hidden || !backgroundHint;
    combinedBackgroundControl.hidden = !singleActive || operation.value !== "combined";
    brushToggle.hidden = !watermarkOperation;
    backgroundBrush.hidden = backgroundControl.hidden;
    $("keep-controls").hidden = backgroundControl.hidden;
    reviewToggle.hidden = !watermarkOperation || !reviewRegions.length;
  }

  function showImage(target, placeholder, image) {
    if (target.src.startsWith("blob:")) URL.revokeObjectURL(target.src);
    target.removeAttribute("src");
    if (image) target.src = URL.createObjectURL(image);
    target.hidden = !image;
    placeholder.hidden = Boolean(image);
  }

  function paintRegions(regions, region = cropRegion) {
    review.replaceChildren();
    for (const [left, top, width, height] of regions) {
      const bounds = region ?? { left: 0, top: 0, right: 1, bottom: 1 };
      const fw = bounds.right - bounds.left;
      const fh = bounds.bottom - bounds.top;
      const x = Math.max(left / 1000, bounds.left);
      const y = Math.max(top / 1000, bounds.top);
      const right = Math.min((left + width) / 1000, bounds.right);
      const bottom = Math.min((top + height) / 1000, bounds.bottom);
      if (right <= x || bottom <= y) continue;
      const box = document.createElement("span");
      for (const [property, value] of Object.entries({
        left: (x - bounds.left) / fw, top: (y - bounds.top) / fh,
        width: (right - x) / fw, height: (bottom - y) / fh,
      })) {
        box.style[property] = `${value * 100}%`;
      }
      review.append(box);
    }
    review.hidden = reviewToggle.hidden = !review.childElementCount;
    reviewToggle.textContent = "Ẩn vùng nghi còn dấu";
  }

  function stopBrush() {
    const restorePreview = !brush.hidden && brushMode === "watermark";
    brushMode = strokePointer = undefined;
    brush.hidden = brushApply.hidden = true;
    $("background-brush-size-control").hidden = true;
    backgroundBrush.setAttribute("aria-pressed", "false");
    backgroundBrush.textContent = "Cọ xóa nền";
    brushApply.dataset.painted = "false";
    brushToggle.textContent = "Tô vùng còn sót";
    if (restorePreview && result) {
      showImage(resultImage, $("result-placeholder"), result);
      downloadLink.href = resultImage.src;
      paintRegions(reviewRegions);
    }
  }

  async function publishResult(image, region) {
    const output = await cropImage(image, region);
    fullResult = image;
    result = output;
    cropRegion = region;
    showImage(resultImage, $("result-placeholder"), result);
    downloadLink.href = resultImage.src;
    downloadLink.download = singleFilename(original.name);
    downloadLink.hidden = false;
    $("crop-reset").hidden = !cropRegion;
    paintRegions(reviewRegions);
  }

  function resetCrop() {
    crop.setActive(false);
    fullResult = cropRegion = undefined;
    baseResult = resultBrand = undefined;
    $("crop-reset").hidden = true;
  }

  function singleFilename(name) {
    const base = name.replace(/\.[^.]+$/, "");
    if (operation.value === "brand") return `${base}-logo.png`;
    if (operation.value === "white") return `${base}-nen-trang.png`;
    if (operation.value === "transparent" ||
        (operation.value === "combined" && combinedBackground.value === "transparent")) {
      return `${base}-trong-suot.png`;
    }
    if (operation.value === "combined") return `${base}-nen-trang.png`;
    return `${base}-da-xu-ly.webp`;
  }

  async function runSingle(source, mask) {
    if (isBusy()) return;
    const brand = mask ? resultBrand : getBrand();
    if (operation.value === "brand" && !brand) {
      $("brand-panel").open = true;
      $("brand-logo").focus();
      singleStatus.textContent = "Chọn logo hoặc nhập chữ để gắn vào ảnh.";
      return;
    }
    setBusy(true);
    try {
      stopBrandEditor();
      keep.setActive(false);
      if (!mask) {
        stopBrush();
        resetCrop();
        original = result = watermarkResult = undefined;
        backgroundResult = undefined;
        reviewRegions = [];
        downloadLink.hidden = true;
        downloadLink.removeAttribute("href");
        showImage(originalImage, $("original-placeholder"));
        showImage(resultImage, $("result-placeholder"));
        $("result-frame").classList.remove("is-transparent");
        paintRegions([]);
      }
      if (typeof source === "string") {
        singleStatus.textContent = "Đang tải ảnh từ link…";
        const image = await downloadImage(source);
        const name = new URL(source).pathname.split("/").pop() || "anh";
        source = new File([image], name, { type: image.type });
      }
      original = source;
      if (!mask) showImage(originalImage, $("original-placeholder"), original);
      let working = (mask && watermarkResult) || original;
      let feedback = "";
      if (usesWatermark() || mask) {
        singleStatus.textContent = "Đang xử lý ảnh và kiểm tra dấu còn sót…";
        const output = await processImage(working, { engine: getEngine(), mask });
        feedback = output.message;
        if (output.image) {
          working = output.image;
          watermarkResult = output.image;
          result = output.image;
          reviewRegions = output.regions;
          paintRegions(reviewRegions);
        } else if (operation.value === "watermark") {
          if (!brand) {
            singleStatus.textContent = feedback;
            return;
          }
          result = working;
        }
      } else {
        reviewRegions = [];
        paintRegions([]);
      }

      if (operation.value === "brand") {
        result = original;
        singleStatus.textContent = "";
      } else if (operation.value !== "watermark") {
        singleStatus.textContent = backgroundEngine.value === "opencv"
          ? "OpenCV đang tách nền…"
          : "Đang tách nền… Nếu dùng withoutBG, lần đầu có thể lâu hơn để nạp mô hình.";
        const background = operation.value === "combined" ? combinedBackground.value : operation.value;
        result = await processBackground(working, background, backgroundEngine.value);
        backgroundResult = { image: result, background, brand };
        const suffix = background === "transparent" ? "trong suốt" : "trắng";
        singleStatus.textContent = `Đã tách nền ${suffix}.${feedback ? ` ${feedback}` : ""}`;
        $("result-frame").classList.toggle("is-transparent", background === "transparent");
      } else {
        singleStatus.textContent = feedback;
        $("result-frame").classList.remove("is-transparent");
      }
      if (result) {
        const base = result;
        const image = await applyBrand(result, brand, operation.value === "watermark" ? "image/webp" : "image/png");
        if (brand) singleStatus.textContent = [singleStatus.textContent, "Đã gắn dấu thương hiệu."].filter(Boolean).join(" ");
        stopBrush();
        await publishResult(image, cropRegion);
        baseResult = base;
        resultBrand = brand;
      }
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }

  operation.addEventListener("change", () => {
    stopBrandEditor();
    keep.setActive(false);
    result = watermarkResult = undefined;
    backgroundResult = undefined;
    resetCrop();
    reviewRegions = [];
    stopBrush();
    paintRegions([]);
    downloadLink.hidden = true;
    downloadLink.removeAttribute("href");
    $("result-frame").classList.remove("is-transparent");
    showImage(resultImage, $("result-placeholder"));
    singleStatus.textContent = "";
    updateOperationControls();
    updateButtons();
  });
  backgroundEngine.addEventListener("change", updateOperationControls);
  const sourceForm = $("source-form");
  const sourceInput = $("source-url");
  sourceForm.addEventListener("submit", (event) => {
    event.preventDefault();
    void runSingle(sourceInput.value.trim());
  });
  sourceInput.addEventListener("paste", (event) => {
    if (isBusy()) return;
    const pasted = event.clipboardData?.getData("text/plain").trim();
    if (!pasted || pasted.length > sourceInput.maxLength || /\s/.test(pasted)) return;
    let url;
    try { url = new URL(pasted); } catch { return; }
    if (!["http:", "https:"].includes(url.protocol) || url.username || url.password) return;
    event.preventDefault();
    sourceInput.value = pasted;
    sourceForm.requestSubmit();
  });
  $("single-file").addEventListener("change", (event) => {
    const file = event.target.files[0];
    if (file) void runSingle(file);
  });
  $("reprocess").addEventListener("click", () => void runSingle(original));
  reviewToggle.addEventListener("click", () => {
    review.hidden = !review.hidden;
    reviewToggle.textContent = review.hidden ? "Hiện vùng nghi còn dấu" : "Ẩn vùng nghi còn dấu";
  });
  function startBrush(mode, target) {
    if (!target.naturalWidth || !target.naturalHeight) return false;
    const scale = Math.min(1, 640 / Math.max(target.naturalWidth, target.naturalHeight));
    brush.width = Math.max(1, Math.round(target.naturalWidth * scale));
    brush.height = Math.max(1, Math.round(target.naturalHeight * scale));
    target.parentElement.append(brush);
    brushMode = mode;
    brush.hidden = false;
    brushApply.hidden = mode !== "watermark";
    brushApply.disabled = true;
    return true;
  }

  brushToggle.addEventListener("click", async () => {
    stopBrandEditor();
    keep.setActive(false);
    const wasActive = brushMode === "watermark";
    stopBrush();
    if (wasActive) return;
    crop.setActive(false);
    const target = watermarkResult ? resultImage : originalImage;
    if (watermarkResult) showImage(resultImage, $("result-placeholder"), watermarkResult);
    try { await target.decode(); } catch { return; }
    if (!isBusy() && usesWatermark() && startBrush("watermark", target)) {
      brushToggle.textContent = "Hủy tô";
      if (watermarkResult) paintRegions(reviewRegions, null);
    }
  });
  backgroundBrush.addEventListener("click", async () => {
    stopBrandEditor();
    keep.setActive(false);
    const wasActive = brushMode === "background";
    stopBrush();
    if (wasActive || !backgroundResult) return;
    crop.setActive(false);
    const current = backgroundResult;
    try { await resultImage.decode(); } catch { return; }
    if (isBusy() || backgroundResult !== current || !startBrush("background", resultImage)) return;
    backgroundBrush.setAttribute("aria-pressed", "true");
    backgroundBrush.textContent = "Xong cọ xóa nền";
    $("background-brush-size-control").hidden = false;
    singleStatus.textContent = "Tô trên ảnh kết quả. Vùng tô sẽ được xóa khi thả cọ.";
  });

  let previousPoint;
  function paint(event, first) {
    if (!brushMode || isBusy() || (!first && strokePointer !== event.pointerId)) return;
    if (first) {
      if (event.button !== 0 || strokePointer !== undefined) return;
      strokePointer = event.pointerId;
      brush.setPointerCapture(event.pointerId);
      previousPoint = undefined;
    }
    const bounds = brush.getBoundingClientRect();
    const x = (event.clientX - bounds.left) * brush.width / bounds.width;
    const y = (event.clientY - bounds.top) * brush.height / bounds.height;
    const ctx = brush.getContext("2d");
    ctx.strokeStyle = "#0e7490";
    ctx.lineWidth = brushMode === "background"
      ? Number(brushSize.value) * brush.width / bounds.width
      : 22 * Math.max(brush.width, brush.height) / 640;
    ctx.lineCap = "round";
    ctx.beginPath();
    ctx.moveTo(...(previousPoint ?? [x + 0.01, y]));
    ctx.lineTo(x, y);
    ctx.stroke();
    previousPoint = [x, y];
    if (brushMode === "watermark") {
      brushApply.dataset.painted = "true";
      brushApply.disabled = false;
    }
  }
  brush.addEventListener("pointerdown", (event) => paint(event, true));
  brush.addEventListener("pointermove", (event) => paint(event, false));
  function clearStroke() {
    brush.getContext("2d").clearRect(0, 0, brush.width, brush.height);
  }

  async function finishStroke(event) {
    if (strokePointer !== event.pointerId) return;
    if (event.type === "pointerup") paint(event, false);
    strokePointer = undefined;
    if (brushMode !== "background") return;
    const current = backgroundResult;
    if (event.type !== "pointerup" || !current || isBusy()) {
      clearStroke();
      return;
    }
    setBusy(true);
    try {
      const image = await eraseBackgroundStroke(current.image, brush, current.background, cropRegion);
      const branded = await applyBrand(image, current.brand);
      await publishResult(branded, cropRegion);
      baseResult = image;
      backgroundResult = { ...current, image };
      singleStatus.textContent = "Đã xóa vùng vừa tô. Bạn có thể tô tiếp hoặc tải ảnh.";
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      clearStroke();
      setBusy(false);
    }
  }
  for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
    brush.addEventListener(event, finishStroke);
  }
  brushApply.addEventListener("click", () => brush.toBlob(async (mask) => {
    try {
      if (mask && original) await runSingle(original, await base64(mask, 512 * 1024));
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  }));

  $("crop-start").addEventListener("click", () => {
    if (!fullResult || isBusy()) return;
    stopBrandEditor();
    keep.setActive(false);
    stopBrush();
    crop.setActive(true);
    singleStatus.textContent = "Kéo trên ảnh kết quả để chọn vùng muốn giữ.";
  });
  $("crop-cancel").addEventListener("click", () => {
    crop.setActive(false);
    singleStatus.textContent = "Đã hủy chọn vùng cắt.";
  });
  async function updateCrop(region) {
    if (!fullResult || isBusy()) return;
    stopBrandEditor();
    stopBrush();
    crop.setActive(false);
    setBusy(true);
    try {
      await publishResult(fullResult, region);
      singleStatus.textContent = region ? "Đã cắt ảnh. Bạn có thể tải ảnh hoặc bỏ cắt." : "Đã khôi phục khung ảnh đầy đủ.";
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }
  $("crop-apply").addEventListener("click", () => {
    if (crop.selection) void updateCrop(combineCrop(cropRegion, crop.selection));
  });
  $("crop-reset").addEventListener("click", () => void updateCrop(undefined));

  function stopBrandEditor() {
    brandGeneration++;
    closeBrandEditor?.();
    closeBrandEditor = undefined;
    brandCanvas.hidden = true;
    brandToggle.setAttribute("aria-pressed", "false");
    brandToggle.textContent = "Di chuyển logo / chữ";
    $("result-frame").classList.remove("is-brand-editing");
  }

  async function commitBrand(brand) {
    setBusy(true);
    try {
      const output = await applyBrand(baseResult, brand, fullResult.type);
      await publishResult(output, cropRegion);
      resultBrand = brand;
      if (backgroundResult) backgroundResult = { ...backgroundResult, brand };
      singleStatus.textContent = "Đã cập nhật vị trí trên ảnh tải xuống.";
    } catch (error) {
      stopBrandEditor();
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }

  brandToggle.addEventListener("click", async () => {
    if (isBusy() || !baseResult || !resultBrand) return;
    if (closeBrandEditor) {
      stopBrandEditor();
      return;
    }
    stopBrush();
    keep.setActive(false);
    crop.setActive(false);
    const version = ++brandGeneration;
    const draft = structuredClone(resultBrand);
    try {
      const close = await openResultBrandEditor(brandCanvas, baseResult, draft, cropRegion, {
        isBusy, onChange: (brand) => void commitBrand(structuredClone(brand)),
      });
      if (version !== brandGeneration) {
        close();
        return;
      }
      closeBrandEditor = close;
      brandCanvas.hidden = false;
      brandToggle.setAttribute("aria-pressed", "true");
      brandToggle.textContent = "Xong di chuyển";
      $("result-frame").classList.add("is-brand-editing");
      singleStatus.textContent = "Kéo logo hoặc chữ ngay trên ảnh kết quả.";
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  });

  $("keep-start").addEventListener("click", async () => {
    if (!original || isBusy()) return;
    const source = original;
    stopBrush();
    stopBrandEditor();
    crop.setActive(false);
    try { await originalImage.decode(); } catch { return; }
    if (original !== source || isBusy() || backgroundControl.hidden) return;
    keep.setActive(true);
    singleStatus.textContent = "Khoanh sát vật cần giữ trên ảnh gốc, chừa tường và bóng bên ngoài.";
  });
  $("keep-cancel").addEventListener("click", () => {
    keep.setActive(false);
    singleStatus.textContent = "Đã hủy khoanh vùng.";
  });
  $("keep-apply").addEventListener("click", async () => {
    const region = keep.selection;
    if (!original || !region || isBusy()) return;
    const background = operation.value === "combined" ? combinedBackground.value : operation.value;
    const brand = resultBrand ?? getBrand();
    const source = operation.value === "combined" ? (watermarkResult ?? original) : original;
    keep.setActive(false);
    setBusy(true);
    try {
      singleStatus.textContent = "Đang tách nền quanh vật đã khoanh…";
      const image = await processBackground(source, background, "opencv",
        [region.left, region.top, region.right, region.bottom]);
      const output = await applyBrand(image, brand);
      await publishResult(output);
      backgroundResult = { image, background, brand };
      baseResult = image;
      resultBrand = brand;
      $("result-frame").classList.toggle("is-transparent", background === "transparent");
      singleStatus.textContent = "Đã tách nền theo vùng khoanh. Dùng cọ để xóa thêm nếu cần.";
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  });

  function updateButtons() {
    $("reprocess").disabled = !original;
    brushToggle.disabled = !original;
    backgroundBrush.disabled = !backgroundResult || !result;
    $("crop-start").disabled = !fullResult;
    $("crop-apply").disabled = !crop.selection;
    $("keep-start").disabled = !original;
    $("keep-apply").disabled = !keep.selection;
    brandToggle.hidden = !resultBrand || !baseResult;
    brushApply.disabled = brush.hidden || brushApply.dataset.painted !== "true";
  }

  function dispose() {
    stopBrandEditor();
    for (const image of [originalImage, resultImage]) {
      if (image.src.startsWith("blob:")) URL.revokeObjectURL(image.src);
    }
  }

  return { updateButtons, updateOperationControls, stopBrush, stopBrandEditor, dispose };
}
