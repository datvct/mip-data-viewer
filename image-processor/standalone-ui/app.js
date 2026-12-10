const $ = (id) => document.getElementById(id);
const panels = document.querySelectorAll("[data-panel]");
const engine = $("engine");
const singleStatus = $("single-status");
const originalImage = $("original");
const resultImage = $("result");
const downloadLink = $("download");
const brush = $("brush");
const brushToggle = $("brush-toggle");
const brushApply = $("brush-apply");
const review = $("review-regions");
const reviewToggle = $("review-toggle");
const stopButton = $("stop");
const batchResults = $("batch-results");
const batchUrls = [];
let original;
let result;
let busy = false;
let stop = false;

function setBusy(value) {
  busy = value;
  for (const field of document.querySelectorAll("main input, main button, main select")) field.disabled = value;
  if (busy) stopButton.disabled = $("batch").hidden;
  else {
    stopButton.disabled = true;
    $("reprocess").disabled = !original;
    brushToggle.disabled = !original;
    brushApply.disabled = brush.hidden || brushApply.dataset.painted !== "true";
  }
}

function base64(blob, limit) {
  if (blob.size > limit) throw new Error(`Tệp vượt quá ${limit / 1024} KB.`);
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result.split(",")[1]);
    reader.onerror = () => reject(new Error("Không đọc được tệp ảnh."));
    reader.readAsDataURL(blob);
  });
}

async function post(path, data) {
  const response = await fetch(path, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data),
  });
  if (!response.ok) {
    const problem = await response.json().catch(() => null);
    throw new Error(problem?.error ?? `Yêu cầu thất bại (HTTP ${response.status}).`);
  }
  return response;
}

async function processImage(image, { mask, template } = {}) {
  if (!/^image\/(png|jpeg|webp)$/.test(image.type)) throw new Error("Chọn ảnh PNG, JPEG hoặc WebP.");
  const request = { image: await base64(image, 10 * 1024 * 1024), engine: engine.value, mask, template };
  const response = await post("/inpaint", request);
  if (response.status === 204) return { message: "Chưa nhận diện được watermark." };
  const regions = JSON.parse(response.headers.get("X-Watermark-Regions") ?? "[]");
  const status = response.headers.get("X-Watermark-Review");
  const message = status === "review" ? "Vùng khoanh có thể còn dấu hoặc mất chi tiết thiết bị."
    : status === "clear" ? "Đã kiểm tra 3 lượt. Chưa phát hiện dấu còn sót hoặc chi tiết bị mất."
    : "Chưa hoàn tất 3 lượt kiểm tra.";
  const used = response.headers.get("X-Image-Engine");
  return { image: await response.blob(), regions, message: used ? `${message} Công cụ đã dùng ${used.replaceAll(",", " + ")}.` : message };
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
  brush.hidden = brushApply.hidden = true;
  brushApply.dataset.painted = "false";
  brushToggle.textContent = "Tô vùng còn sót";
}

function filename(name) {
  return `${name.replace(/\.[^.]+$/, "")}-da-xu-ly.webp`;
}

async function runSingle(source, mask) {
  if (busy) return;
  setBusy(true);
  try {
    if (!mask) {
      stopBrush();
      original = result = undefined;
      downloadLink.hidden = true;
      downloadLink.removeAttribute("href");
      showImage(originalImage, $("original-placeholder"));
      showImage(resultImage, $("result-placeholder"));
      paintRegions([]);
    }
    if (typeof source === "string") {
      singleStatus.textContent = "Đang tải ảnh từ link…";
      const response = await post("/source", { url: source });
      const image = await response.blob();
      const name = new URL(source).pathname.split("/").pop() || "anh";
      source = new File([image], name, { type: image.type });
    }
    original = source;
    if (!mask) showImage(originalImage, $("original-placeholder"), original);
    singleStatus.textContent = "Đang xử lý ảnh…";
    const output = await processImage((mask && result) || original, { mask });
    singleStatus.textContent = output.message;
    if (output.image) {
      result = output.image;
      showImage(resultImage, $("result-placeholder"), result);
      downloadLink.href = resultImage.src;
      downloadLink.download = filename(original.name);
      downloadLink.hidden = false;
      stopBrush();
      paintRegions(output.regions);
    }
  } catch (error) {
    singleStatus.textContent = error.message;
  } finally {
    setBusy(false);
  }
}

panels.forEach((button) => button.addEventListener("click", () => {
  for (const tab of panels) {
    const active = tab === button;
    tab.setAttribute("aria-pressed", String(active));
    $(tab.dataset.panel).hidden = !active;
  }
}));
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
  const target = result ? resultImage : originalImage;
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
  if (busy || (!first && !brush.hasPointerCapture(event.pointerId))) return;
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

stopButton.addEventListener("click", () => { stop = true; stopButton.disabled = true; });
$("batch-form").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (busy) return;
  setBusy(true);
  stop = false;
  for (const url of batchUrls.splice(0)) URL.revokeObjectURL(url);
  batchResults.replaceChildren();
  const status = $("batch-status");
  const files = Array.from($("batch-files").files);
  const templateFile = $("template").files[0];
  let processed = 0;
  try {
    const template = templateFile && await base64(templateFile, 512 * 1024);
    for (const file of files) {
      if (stop) break;
      status.textContent = `Đang xử lý ${++processed}/${files.length} · ${file.name}`;
      const item = document.createElement("li");
      try {
        const output = await processImage(file, { template });
        item.textContent = `${file.name} · ${output.message}`;
        if (output.image) {
          const link = document.createElement("a");
          link.className = "button";
          link.href = URL.createObjectURL(output.image);
          batchUrls.push(link.href);
          link.download = filename(file.name);
          link.textContent = "Tải ảnh";
          item.append(link);
        }
      } catch (error) {
        item.textContent = `${file.name} · ${error.message}`;
      }
      batchResults.append(item);
    }
    status.textContent = `${stop ? "Đã dừng" : "Hoàn tất"} · Đã thử ${processed}/${files.length} ảnh.`;
  } catch (error) {
    status.textContent = error.message;
  } finally {
    setBusy(false);
  }
});
