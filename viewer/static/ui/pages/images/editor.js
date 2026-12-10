import { base64, downloadImage, processBackground, processImage } from './api.js';
import { applyBrand } from './brand.js';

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
  const review = $("review-regions");
  const reviewToggle = $("review-toggle");

  let original;
  let result;
  let watermarkResult;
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
    reviewToggle.hidden = !watermarkOperation || !reviewRegions.length;
  }

  function showImage(target, placeholder, image) {
    if (target.src.startsWith("blob:")) URL.revokeObjectURL(target.src);
    target.removeAttribute("src");
    if (image) target.src = URL.createObjectURL(image);
    target.hidden = !image;
    placeholder.hidden = Boolean(image);
  }

  function paintRegions(regions) {
    review.replaceChildren();
    for (const [x, y, width, height] of regions) {
      const box = document.createElement("span");
      for (const [property, value] of Object.entries({ left: x, top: y, width, height })) {
        box.style[property] = `${value / 10}%`;
      }
      review.append(box);
    }
    review.hidden = reviewToggle.hidden = !regions.length;
    reviewToggle.textContent = "Ẩn vùng nghi còn dấu";
  }

  function stopBrush() {
    const wasVisible = !brush.hidden;
    brush.hidden = brushApply.hidden = true;
    brushApply.dataset.painted = "false";
    brushToggle.textContent = "Tô vùng còn sót";
    if (wasVisible && result) {
      showImage(resultImage, $("result-placeholder"), result);
      downloadLink.href = resultImage.src;
    }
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
    const brand = getBrand();
    if (operation.value === "brand" && !brand) {
      $("brand-panel").open = true;
      $("brand-logo").focus();
      singleStatus.textContent = "Chọn logo hoặc nhập chữ để gắn vào ảnh.";
      return;
    }
    setBusy(true);
    try {
      if (!mask) {
        stopBrush();
        original = result = watermarkResult = undefined;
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
        singleStatus.textContent = "Đang tách nền…";
        const background = operation.value === "combined" ? combinedBackground.value : operation.value;
        result = await processBackground(working, background, backgroundEngine.value);
        const suffix = background === "transparent" ? "trong suốt" : "trắng";
        singleStatus.textContent = `Đã tách nền ${suffix}.${feedback ? ` ${feedback}` : ""}`;
        $("result-frame").classList.toggle("is-transparent", background === "transparent");
      } else {
        singleStatus.textContent = feedback;
        $("result-frame").classList.remove("is-transparent");
      }
      if (result) {
        result = await applyBrand(result, brand, operation.value === "watermark" ? "image/webp" : "image/png");
        if (brand) singleStatus.textContent = [singleStatus.textContent, "Đã gắn dấu thương hiệu."].filter(Boolean).join(" ");
        showImage(resultImage, $("result-placeholder"), result);
        downloadLink.href = resultImage.src;
        downloadLink.download = singleFilename(original.name);
        downloadLink.hidden = false;
        stopBrush();
        paintRegions(reviewRegions);
      }
    } catch (error) {
      singleStatus.textContent = error.message;
    } finally {
      setBusy(false);
    }
  }

  operation.addEventListener("change", () => {
    result = watermarkResult = undefined;
    reviewRegions = [];
    stopBrush();
    paintRegions([]);
    downloadLink.hidden = true;
    downloadLink.removeAttribute("href");
    $("result-frame").classList.remove("is-transparent");
    showImage(resultImage, $("result-placeholder"));
    singleStatus.textContent = "";
    updateOperationControls();
  });
  backgroundEngine.addEventListener("change", updateOperationControls);
  $("source-form").addEventListener("submit", (event) => {
    event.preventDefault();
    void runSingle($("source-url").value.trim());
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
  brushToggle.addEventListener("click", () => {
    if (!brush.hidden) return stopBrush();
    const target = watermarkResult ? resultImage : originalImage;
    if (watermarkResult) showImage(resultImage, $("result-placeholder"), watermarkResult);
    if (!target.naturalWidth) return;
    const scale = Math.min(1, 640 / Math.max(target.naturalWidth, target.naturalHeight));
    brush.width = Math.max(1, Math.round(target.naturalWidth * scale));
    brush.height = Math.max(1, Math.round(target.naturalHeight * scale));
    target.parentElement.append(brush);
    brush.hidden = brushApply.hidden = false;
    brushApply.disabled = true;
    brushToggle.textContent = "Hủy tô";
  });

  let previousPoint;
  function paint(event, first) {
    if (isBusy() || (!first && !brush.hasPointerCapture(event.pointerId))) return;
    if (first) {
      if (event.button !== 0) return;
      brush.setPointerCapture(event.pointerId);
      previousPoint = undefined;
    }
    const bounds = brush.getBoundingClientRect();
    const x = (event.clientX - bounds.left) * brush.width / bounds.width;
    const y = (event.clientY - bounds.top) * brush.height / bounds.height;
    const ctx = brush.getContext("2d");
    ctx.strokeStyle = "#0e7490";
    ctx.lineWidth = 22 * Math.max(brush.width, brush.height) / 640;
    ctx.lineCap = "round";
    ctx.beginPath();
    ctx.moveTo(...(previousPoint ?? [x + 0.01, y]));
    ctx.lineTo(x, y);
    ctx.stroke();
    previousPoint = [x, y];
    brushApply.dataset.painted = "true";
    brushApply.disabled = false;
  }
  brush.addEventListener("pointerdown", (event) => paint(event, true));
  brush.addEventListener("pointermove", (event) => paint(event, false));
  brushApply.addEventListener("click", () => brush.toBlob(async (mask) => {
    try {
      if (mask && original) await runSingle(original, await base64(mask, 512 * 1024));
    } catch (error) {
      singleStatus.textContent = error.message;
    }
  }));

  function updateButtons() {
    $("reprocess").disabled = !original;
    brushToggle.disabled = !original;
    brushApply.disabled = brush.hidden || brushApply.dataset.painted !== "true";
  }

  function dispose() {
    for (const image of [originalImage, resultImage]) {
      if (image.src.startsWith("blob:")) URL.revokeObjectURL(image.src);
    }
  }

  return { updateButtons, updateOperationControls, stopBrush, dispose };
}
