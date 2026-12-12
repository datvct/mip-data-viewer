import { remember, suggestion, forget, restoreOriginal } from './correction-memory.js';
import { base64, downloadImage, processBackground, processImage } from './api.js';
import { prepareImage } from './image-source.js';
import { applyBrand } from './brand.js';
import { eraseBackgroundStroke } from './background-brush.js';
import { combineCrop, cropImage, mountCropSelection, mountResultCrop } from './crop.js';
import { attachBrandControls, createResultBrandCanvas, openResultBrandEditor } from './result-brand.js';

function sameSettings(left, right) {
  if (!left || !right) return left === right;
  return Object.keys(left).length === Object.keys(right).length &&
    Object.entries(left).every(([key, value]) => right[key] === value);
}

function sameBrand(left, right) {
  const leftLogos = left?.logos ?? [];
  const rightLogos = right?.logos ?? [];
  return leftLogos.length === rightLogos.length &&
    leftLogos.every((logo, index) => logo.id === rightLogos[index].id && logo.file === rightLogos[index].file &&
      sameSettings(logo.config, rightLogos[index].config)) &&
    sameSettings(left?.text, right?.text);
}

export function mountImageEditor($, {
  getEngine, getBrand, getDefaultBrand, getBrandLayers, updateBrandTransform, editResultBrand, finishResultBrandEdit,
  clearResultLogo, selectBrandLayer, selectBrandTab, removeBrandLayer, duplicateBrandLogo, replaceResultLogoFile,
  activeBrandLogoId, isBusy, isDisposed, setBusy,
}) {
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
  const action = $("correction-action");
  const rememberCorrection = $("remember-correction");
  const useCorrection = $("use-correction");
  let recommended;
  const brushApply = $("brush-apply");
  const backgroundBrush = $("background-brush-toggle");
  const effect = $("brush-effect");
  const maskView = $("mask-view");
  const dialog = $("mask-dialog");
  $("mask-close").onclick = () => dialog.close();
  dialog.onclose = () => { $("mask-preview").width = 0; };
  maskView.onclick = async () => {
    const current = backgroundResult;
    if (current?.background !== "transparent") return;
    try {
      const { image } = await cropImage(current.image, cropRegion);
      const bitmap = await createImageBitmap(image);
      try {
        if (current !== backgroundResult || isDisposed()) return;
        const canvas = $("mask-preview");
        canvas.width = bitmap.width;
        canvas.height = bitmap.height;
        const ctx = canvas.getContext("2d");
        ctx.drawImage(bitmap, 0, 0);
        ctx.globalCompositeOperation = "source-in";
        ctx.fillStyle = "white";
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        ctx.globalCompositeOperation = "destination-over";
        ctx.fillStyle = "black";
        ctx.fillRect(0, 0, canvas.width, canvas.height);
        dialog.showModal();
      } finally {
        bitmap.close();
      }
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  };
  const brushSize = $("background-brush-size");
  const review = $("review-regions");
  const reviewToggle = $("review-toggle");
  const dimensions = $("result-dimensions");
  let resultSize;
  const crop = mountResultCrop($, () => resultSize);
  const keep = mountCropSelection($, "keep");
  const brandToggle = $("result-brand-toggle");
  const brandCanvas = $("result-brand-canvas");
  const brandCopyButton = $("result-brand-copy");
  const clearLogoBackgroundButton = $("result-brand-clear-background");
  const resultFrame = $("result-frame");
  const logoSettingsToggle = $("result-logo-settings-toggle");
  const logoSettingsLabel = $("result-logo-settings-label");
  const logoSettings = $("result-logo-settings");
  const logoSettingsClose = $("result-logo-close");
  const applyLogo = $("result-logo-apply");
  const removeLogo = $("result-logo-remove");
  const keepBrand = $("result-keep-brand");
  const keepBrandKey = "mip-image-keep-brand";
  try {
    keepBrand.checked = localStorage.getItem(keepBrandKey) !== "false";
  } catch {
    // The checkbox can still be used for the current session.
  }
  keepBrand.addEventListener("change", () => {
    try {
      localStorage.setItem(keepBrandKey, String(keepBrand.checked));
    } catch {
      // The checkbox can still be used for the current session.
    }
  });

  let original;
  let result;
  let fullResult;
  let baseResult;
  let resultBrand;
  let resultLogoId = "";
  let lastResultBrand;
  let pendingResultUpdate;
  let waitingForDownload = false;
  let closeBrandEditor;
  let liveBrandPreview;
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

  function showImage(target, placeholder, image, readyURL) {
    const previous = target.src;
    if (image) target.src = readyURL ?? URL.createObjectURL(image);
    else target.removeAttribute("src");
    if (previous.startsWith("blob:")) URL.revokeObjectURL(previous);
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
    $("correction-controls").hidden = true;
    recommended = undefined;
    rememberCorrection.checked = false;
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
    const { image: output, region: alignedRegion } = await cropImage(image, region);
    const url = URL.createObjectURL(output);
    const nextImage = new Image();
    nextImage.src = url;
    try {
      await nextImage.decode();
    } catch (error) {
      URL.revokeObjectURL(url);
      throw error;
    }
    fullResult = image;
    result = output;
    cropRegion = alignedRegion;
    resultSize = { width: nextImage.naturalWidth, height: nextImage.naturalHeight };
    dimensions.textContent = `${resultSize.width} × ${resultSize.height} px`;
    dimensions.hidden = false;
    showImage(resultImage, $("result-placeholder"), result, url);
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
    resultLogoId = "";
    resultSize = undefined;
    dimensions.hidden = true;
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

  function currentResultBrand() {
    if (!baseResult) return;
    return logoSettings.hidden
      ? { brand: resultBrand, logoId: resultLogoId }
      : { brand: getBrand(), logoId: activeBrandLogoId() };
  }

  async function runSingle(source, mask, recovered) {
    if (isBusy()) return;
    const current = currentResultBrand();
    const previous = current ?? (logoSettings.hidden ? lastResultBrand : undefined);
    const { brand, logoId } = mask ? { brand: resultBrand, logoId: resultLogoId }
      : ((keepBrand.checked || source === original) && previous) || getDefaultBrand();
    if (operation.value === "brand" && !brand) {
      showLogoSettings();
      $("brand-tab-logo").click();
      $("brand-logo").focus();
      singleStatus.textContent = "Chọn logo hoặc nhập chữ để gắn vào ảnh.";
      return;
    }
    setBusy(true);
    try {
      if (typeof source === "string") {
        singleStatus.textContent = "Đang tải ảnh từ link…";
        const image = await downloadImage(source);
        const name = new URL(source).pathname.split("/").pop() || "anh";
        source = new File([image], name, { type: image.type });
      }
      if (source !== original) {
        singleStatus.textContent = "Đang đọc ảnh…";
        const image = await prepareImage(source);
        if (image !== source) source = new File([image], source.name, { type: image.type });
      }
      lastResultBrand = current ?? lastResultBrand;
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
      original = source;
      if (!mask) showImage(originalImage, $("original-placeholder"), original);
      let working = (mask && watermarkResult) || original;
      let feedback = "";
      if (usesWatermark() || mask) {
        singleStatus.textContent = "Đang xử lý ảnh và kiểm tra dấu còn sót…";
        const output = recovered
          ? { image: recovered, regions: reviewRegions, message: "Đã khôi phục vùng tô từ ảnh gốc." }
          : await processImage(working, { engine: getEngine(), mask });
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
        backgroundResult = { image: result, background, brand, source: working };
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
        resultLogoId = logoId;
      }
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }

  operation.addEventListener("change", () => {
    lastResultBrand = currentResultBrand() ?? lastResultBrand;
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
    if (!await closeBrandSettings()) return;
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
      $("correction-controls").hidden = false;
      action.value = "erase";
      action.options[1].disabled = !watermarkResult;
      useCorrection.hidden = true;
      try {
        recommended = suggestion(originalImage);
        useCorrection.hidden = !recommended || (recommended.action === "keep" && !watermarkResult);
      } catch {
        singleStatus.textContent = "Không đọc được mẫu đã lưu trên trình duyệt.";
      }
      if (watermarkResult) paintRegions(reviewRegions, null);
    }
  });
  backgroundBrush.addEventListener("click", async () => {
    if (!await closeBrandSettings()) return;
    keep.setActive(false);
    const wasActive = brushMode === "background";
    stopBrush();
    effect.value = "erase";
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

  effect.onchange = () => {
    const restore = effect.value === "restore";
    backgroundBrush.textContent = "Xong";
    singleStatus.textContent = restore
      ? "Tô vùng bị mất để lấy lại chi tiết trước khi tách nền."
      : "Tô vùng nền cần xóa.";
  };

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
      const restore = effect.value === "restore";
      const image = await eraseBackgroundStroke(current.image, brush,
        current.background, cropRegion, restore ? current.source : undefined);
      const branded = await applyBrand(image, current.brand);
      await publishResult(branded, cropRegion);
      baseResult = image;
      backgroundResult = { ...current, image };
      singleStatus.textContent = restore ? "Đã khôi phục vùng vừa tô." : "Đã xóa vùng vừa tô. Bạn có thể tô tiếp hoặc tải ảnh.";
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
  useCorrection.addEventListener("click", async () => {
    const sample = recommended;
    if (!sample || isBusy()) return;
    const preview = new Image();
    preview.src = sample.mask;
    try {
      await preview.decode();
      if (recommended !== sample || isBusy()) return;
      clearStroke();
      brush.getContext("2d").drawImage(preview, 0, 0, brush.width, brush.height);
      action.value = sample.action;
      brushApply.dataset.painted = "true";
      brushApply.disabled = false;
      singleStatus.textContent = "Kiểm tra vùng gợi ý và thao tác trước khi áp dụng.";
    } catch {
      singleStatus.textContent = "Không đọc được vùng tô đã lưu.";
    }
  });
  $("forget-corrections").addEventListener("click", () => {
    if (!confirm("Xóa tất cả mẫu vùng tô trên trình duyệt này?")) return;
    try {
      forget();
      recommended = undefined;
      useCorrection.hidden = true;
      singleStatus.textContent = "Đã xóa các mẫu vùng tô.";
    } catch {
      singleStatus.textContent = "Không xóa được mẫu trên trình duyệt này.";
    }
  });
  brushApply.addEventListener("click", async () => {
    if (!original || isBusy() || brushApply.disabled) return;
    const source = original;
    const previous = watermarkResult;
    const mode = action.value;
    const save = rememberCorrection.checked;
    const snapshot = document.createElement("canvas");
    snapshot.width = brush.width;
    snapshot.height = brush.height;
    snapshot.getContext("2d").drawImage(brush, 0, 0);
    try {
      const recovered = mode === "keep"
        ? await restoreOriginal(source, previous, snapshot) : undefined;
      const mask = await new Promise(resolve => snapshot.toBlob(resolve));
      if (!mask) throw new Error("Không đọc được vùng tô.");
      const encoded = await base64(mask, 512 * 1024);
      if (original !== source || isBusy() || brushMode !== "watermark") return;
      await runSingle(source, encoded, recovered);
      if (save && original === source && watermarkResult && watermarkResult !== previous) {
        try {
          const count = remember(originalImage, snapshot, mode);
          singleStatus.textContent += " Đã lưu mẫu trên máy này (" + count + ").";
        } catch {
          singleStatus.textContent += " Không lưu được mẫu. Kiểm tra dung lượng trình duyệt.";
        }
      }
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  });

  $("crop-start").addEventListener("click", async () => {
    if (!fullResult || !await closeBrandSettings()) return;
    keep.setActive(false);
    stopBrush();
    crop.setActive(true);
    $("crop-ratio").focus({ preventScroll: true });
    singleStatus.textContent = "Kéo để chọn vùng cắt. Kéo bên trong khung để di chuyển.";
  });
  $("crop-cancel").addEventListener("click", () => {
    crop.setActive(false);
    singleStatus.textContent = "Đã hủy chọn vùng cắt.";
  });
  function selectedCropRegion() {
    return crop.selection && combineCrop(cropRegion, crop.selection);
  }

  function updateCrop(region) {
    if (!fullResult || isBusy()) return false;
    return trackResultUpdate(renderCrop(region));
  }

  async function renderCrop(region) {
    if (!await closeBrandSettings() || isDisposed()) return false;
    stopBrush();
    crop.setActive(false);
    setBusy(true);
    try {
      await publishResult(fullResult, region);
      singleStatus.textContent = region ? "Đã cắt ảnh. Bạn có thể tải ảnh hoặc bỏ cắt." : "Đã khôi phục khung ảnh đầy đủ.";
      return true;
    } catch (error) {
      singleStatus.textContent = error.message;
      return false;
    } finally {
      setBusy(false);
    }
  }
  $("crop-apply").addEventListener("click", () => {
    const region = selectedCropRegion();
    if (region) void updateCrop(region);
  });
  $("crop-reset").addEventListener("click", () => void updateCrop(undefined));

  function setLogoSettingsOpen(open) {
    logoSettings.hidden = !open;
    logoSettingsToggle.setAttribute("aria-expanded", String(open));
    logoSettingsLabel.textContent = open ? "Tắt chỉnh logo" : "Chỉnh logo";
  }

  function stopBrandEditor() {
    if (!logoSettings.hidden && baseResult) resultLogoId = activeBrandLogoId();
    setLogoSettingsOpen(false);
    brandGeneration++;
    closeBrandEditor?.();
    closeBrandEditor = undefined;
    liveBrandPreview?.close();
    liveBrandPreview = undefined;
    finishResultBrandEdit();
    brandCanvas.hidden = true;
    brandToggle.setAttribute("aria-pressed", "false");
    brandToggle.textContent = "Kéo / xoay";
    resultFrame.classList.remove("is-brand-editing");
    updateRemoveLogoButton();
  }

  function closeBrandSettings() {
    if (isBusy()) return false;
    const draft = changedBrand();
    if (draft) {
      return commitBrand(draft.brand).then((saved) => {
        if (saved) stopBrandEditor();
        return saved;
      });
    }
    stopBrandEditor();
    return true;
  }

  function changedBrand() {
    if (logoSettings.hidden || !fullResult || !baseResult) return;
    const brand = getBrand();
    if (!sameBrand(brand, resultBrand)) return { brand };
  }

  function trackResultUpdate(task) {
    pendingResultUpdate = task;
    void task.then(() => {
      if (pendingResultUpdate === task) pendingResultUpdate = undefined;
    });
    return task;
  }

  function commitBrand(brand, message = "Đã cập nhật dấu thương hiệu trên ảnh tải xuống.") {
    return trackResultUpdate(renderBrand(brand, message));
  }

  function clearLogoBackground(brand, id, onUpdated) {
    const logo = brand?.logos?.find((layer) => layer.id === id);
    if (!logo || isBusy()) return;
    return trackResultUpdate(removeLogoBackground(brand, logo, onUpdated));
  }

  async function removeLogoBackground(brand, logo, onUpdated) {
    setBusy(true);
    singleStatus.textContent = "Đang tách nền logo…";
    try {
      const file = await processBackground(logo.file, "transparent", backgroundEngine.value);
      if (isDisposed()) return false;
      const logos = brand.logos.map((layer) => layer === logo ? { ...layer, file } : layer);
      await publishBrandedResult({ ...brand, logos });
      if (!isDisposed()) await onUpdated(file);
      singleStatus.textContent = "Đã xóa nền của logo trên ảnh kết quả.";
      return true;
    } catch (error) {
      singleStatus.textContent = error.message;
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function publishBrandedResult(brand) {
    const output = await applyBrand(baseResult, brand ?? {}, fullResult.type);
    await publishResult(output, cropRegion);
    resultBrand = brand;
    if (backgroundResult) backgroundResult = { ...backgroundResult, brand };
  }

  async function renderBrand(brand, message) {
    setBusy(true);
    try {
      await publishBrandedResult(brand);
      singleStatus.textContent = message;
      return true;
    } catch (error) {
      if (logoSettings.hidden) stopBrandEditor();
      singleStatus.textContent = error.message;
      return false;
    } finally {
      setBusy(false);
    }
  }

  downloadLink.addEventListener("click", async (event) => {
    const pending = pendingResultUpdate;
    if (!pending && !isBusy() && !waitingForDownload && !crop.active && !changedBrand()) return;
    event.preventDefault();
    if (waitingForDownload || (isBusy() && !pending)) return;
    waitingForDownload = true;
    downloadLink.setAttribute("aria-busy", "true");
    try {
      if (pending && !await pending) return;
      if (isDisposed() || isBusy()) return;
      if (crop.active) {
        const region = selectedCropRegion();
        if (!region) {
          singleStatus.textContent = "Chọn vùng cắt trước khi tải ảnh.";
          return;
        }
        if (!await updateCrop(region)) return;
      }
      const draft = changedBrand();
      if (draft && !await commitBrand(draft.brand)) return;
      if (isDisposed() || downloadLink.hidden || !downloadLink.hasAttribute("href")) return;
      const link = document.createElement("a");
      link.href = downloadLink.href;
      link.download = downloadLink.download;
      link.hidden = true;
      document.body.append(link);
      link.click();
      link.remove();
    } finally {
      waitingForDownload = false;
      downloadLink.removeAttribute("aria-busy");
    }
  });

  function showLogoSettings() {
    $("brand-panel").open = true;
    setLogoSettingsOpen(true);
    if (baseResult) {
      editResultBrand(resultBrand, resultLogoId);
      void startBrandPreview();
    }
  }

  async function startBrandPreview() {
    const version = brandGeneration;
    try {
      const view = await createResultBrandCanvas(brandCanvas, baseResult, cropRegion);
      if (version !== brandGeneration) {
        view.close();
        return;
      }
      brandCanvas.hidden = false;
      liveBrandPreview = attachBrandControls(brandCanvas, view, {
        getLayers: getBrandLayers, isBusy, onChange: updateBrandTransform, onSelect: selectBrandLayer,
        copyButton: brandCopyButton,
        clearBackgroundButton: clearLogoBackgroundButton,
        onClearBackground({ logo }) {
          return clearLogoBackground(getBrand(), logo.id, (file) => replaceResultLogoFile(logo.id, file));
        },
        onDuplicate(target, config) {
          const copy = duplicateBrandLogo(target, config);
          if (copy) void commitBrand(getBrand(), "Đã nhân đôi logo trên ảnh kết quả.");
          return copy;
        },
        onRemove(config) {
          if (removeBrandLayer(config)) void commitBrand(getBrand(), "Đã bỏ lớp đã chọn khỏi ảnh kết quả.");
        },
      });
      resultFrame.classList.add("is-brand-editing");
    } catch (error) {
      if (version === brandGeneration) $("brand-status").textContent = error.message;
    }
  }

  function updateBrandPreview() {
    liveBrandPreview?.refresh();
    updateRemoveLogoButton();
  }

  function updateRemoveLogoButton() {
    const hasLogo = logoSettings.hidden ? resultBrand?.logos?.length : activeBrandLogoId();
    removeLogo.hidden = !baseResult || !fullResult || !hasLogo;
  }

  logoSettingsToggle.addEventListener("click", () => {
    if (!logoSettings.hidden) {
      void closeBrandSettings();
      return;
    }
    if (isBusy()) return;
    stopBrandEditor();
    stopBrush();
    keep.setActive(false);
    crop.setActive(false);
    updateButtons();
    showLogoSettings();
    logoSettingsClose.focus({ preventScroll: true });
    logoSettingsClose.closest("header").scrollIntoView({ block: "nearest" });
  });
  logoSettingsClose.addEventListener("click", async () => {
    if (await closeBrandSettings()) logoSettingsToggle.focus({ preventScroll: true });
  });
  logoSettings.closest(".comparison").addEventListener("keydown", async (event) => {
    if (event.key !== "Escape" || (logoSettings.hidden && !closeBrandEditor)) return;
    event.stopPropagation();
    const focus = logoSettings.hidden ? brandToggle : logoSettingsToggle;
    if (await closeBrandSettings()) focus.focus({ preventScroll: true });
  });
  applyLogo.addEventListener("click", () => {
    if (isBusy() || !baseResult || !fullResult) return;
    const brand = getBrand();
    if (!brand && !resultBrand) {
      $("brand-status").textContent = "Chọn logo hoặc nhập chữ để gắn vào ảnh.";
      $("brand-tab-logo").click();
      $("brand-logo").focus();
      return;
    }
    void commitBrand(brand, "Đã cập nhật dấu thương hiệu trên ảnh kết quả và ảnh tải xuống.");
  });

  removeLogo.addEventListener("click", async () => {
    if (isBusy() || !baseResult || !fullResult) return;
    const brand = logoSettings.hidden ? resultBrand : getBrand();
    if (!brand?.logos?.length) return;
    const active = logoSettings.hidden ? resultLogoId : activeBrandLogoId();
    const logo = brand.logos.find((layer) => layer.id === active) ?? brand.logos.at(-1);
    stopBrush();
    crop.setActive(false);
    keep.setActive(false);
    if (logoSettings.hidden) stopBrandEditor();
    else clearResultLogo(logo.id);
    const logos = brand.logos.filter((layer) => layer.id !== logo.id);
    const withoutLogo = logos.length || brand.text ? { logos, text: brand.text } : undefined;
    if (await commitBrand(withoutLogo, "Đã bỏ logo khỏi ảnh kết quả và ảnh tải xuống.")) {
      logoSettingsToggle.focus({ preventScroll: true });
    }
  });

  async function startBrandEditor(hit) {
    if (!baseResult || !await closeBrandSettings() || !resultBrand) return;
    stopBrush();
    keep.setActive(false);
    crop.setActive(false);
    const version = ++brandGeneration;
    const draft = structuredClone(resultBrand);
    try {
      const close = await openResultBrandEditor(brandCanvas, baseResult, draft, cropRegion, {
        hit, isBusy, copyButton: brandCopyButton, clearBackgroundButton: clearLogoBackgroundButton,
        onClearBackground: clearLogoBackground,
        onChange: (brand) => void commitBrand(structuredClone(brand)),
        onSelect: (kind, id) => {
          if (version !== brandGeneration) return;
          selectBrandTab(kind);
          if (id) resultLogoId = id;
        },
        async onRemove(brand) {
          const saved = await commitBrand(structuredClone(brand), "Đã bỏ lớp đã chọn khỏi ảnh kết quả.");
          if (saved && !brand && version === brandGeneration) stopBrandEditor();
        },
      });
      if (!close) return;
      if (version !== brandGeneration) {
        close();
        return;
      }
      closeBrandEditor = close;
      brandCanvas.hidden = false;
      brandToggle.setAttribute("aria-pressed", "true");
      brandToggle.textContent = "Xong chỉnh";
      resultFrame.classList.add("is-brand-editing");
      if (hit) brandCanvas.focus({ preventScroll: true });
      singleStatus.textContent = "Chọn lớp để kéo, đổi cỡ, xoay hoặc gỡ. Logo có thể nhân đôi.";
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  }

  brandToggle.addEventListener("click", () => {
    if (closeBrandEditor) stopBrandEditor();
    else void startBrandEditor();
  });
  resultImage.addEventListener("click", (event) => {
    if (!logoSettings.hidden || brushMode || !$("crop-overlay").hidden || !$("keep-overlay").hidden) return;
    void startBrandEditor({ event, bounds: resultImage.getBoundingClientRect() });
  });

  $("keep-start").addEventListener("click", async () => {
    if (!original || !await closeBrandSettings()) return;
    const source = original;
    stopBrush();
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
      backgroundResult = { image, background, brand, source };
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
    maskView.hidden = !result || backgroundResult?.background !== "transparent";
    maskView.disabled = isBusy();
    backgroundBrush.disabled = !backgroundResult || !result;
    $("crop-start").disabled = !fullResult;
    $("crop-apply").disabled = !crop.selection;
    $("keep-start").disabled = !original;
    $("keep-apply").disabled = !keep.selection;
    brandToggle.hidden = !resultBrand || !baseResult;
    applyLogo.disabled = !baseResult || !fullResult;
    updateRemoveLogoButton();
    brushApply.disabled = brush.hidden || brushApply.dataset.painted !== "true";
  }

  function dispose() {
    stopBrandEditor();
    for (const image of [originalImage, resultImage]) {
      if (image.src.startsWith("blob:")) URL.revokeObjectURL(image.src);
    }
  }

  return { updateButtons, updateOperationControls, updateBrandPreview, stopBrush, closeBrandSettings, dispose };
}
