import { base64, processImage } from './api.js';
import { applyBrand } from './brand.js';
import { prepareImage } from './image-source.js';

export function mountLocalBatch($, { getEngine, getBrand, isBusy, setBusy }) {
  const stopButton = $("stop");
  const batchResults = $("batch-results");
  const batchUrls = [];
  const operation = $("batch-operation");
  operation.addEventListener("change", () => {
    $("template").closest("label").hidden = operation.value === "brand";
  });

  let stop = false;

  function filename(name) {
    return `${name.replace(/\.[^.]+$/, "")}-da-xu-ly.webp`;
  }

  stopButton.addEventListener("click", () => { stop = true; stopButton.disabled = true; });
  $("batch-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    if (isBusy()) return;
    const brand = getBrand();
    const brandOnly = operation.value === "brand";
    const status = $("batch-status");
    if (brandOnly && !brand) {
      $("brand-panel").open = true;
      $("brand-logo").focus();
      status.textContent = "Chọn logo hoặc nhập chữ để gắn vào lô ảnh.";
      return;
    }
    setBusy(true);
    stop = false;
    for (const url of batchUrls.splice(0)) URL.revokeObjectURL(url);
    batchResults.replaceChildren();
    const files = Array.from($("batch-files").files);
    const templateFile = !brandOnly && $("template").files[0];
    let processed = 0;
    try {
      const template = templateFile && await base64(templateFile, 512 * 1024);
      for (const file of files) {
        if (stop) break;
        status.textContent = `Đang xử lý ${++processed}/${files.length} · ${file.name}`;
        const item = document.createElement("li");
        try {
          const imageSource = await prepareImage(file);
          const output = brandOnly ? { image: imageSource }
            : await processImage(imageSource, { engine: getEngine(), template });
          item.textContent = output.message ? `${file.name} · ${output.message}` : file.name;
          if (output.image || brand) {
            const image = await applyBrand(output.image ?? imageSource, brand, "image/webp");
            if (brand) item.textContent += " Đã gắn dấu thương hiệu.";
            const link = document.createElement("a");
            link.className = "button";
            link.href = URL.createObjectURL(image);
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

  function updateButtons(busy) {
    stopButton.disabled = !busy || $("batch").hidden;
  }

  function dispose() {
    stop = true;
    for (const url of batchUrls.splice(0)) URL.revokeObjectURL(url);
  }

  return { updateButtons, dispose };
}
