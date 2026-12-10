import { base64, processImage } from './api.js';

export function mountLocalBatch($, { getEngine, isBusy, setBusy }) {
  const stopButton = $("stop");
  const batchResults = $("batch-results");
  const batchUrls = [];

  let stop = false;

  function filename(name) {
    return `${name.replace(/\.[^.]+$/, "")}-da-xu-ly.webp`;
  }

  stopButton.addEventListener("click", () => { stop = true; stopButton.disabled = true; });
  $("batch-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    if (isBusy()) return;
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
          const output = await processImage(file, { engine: getEngine(), template });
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

  function updateButtons(busy) {
    stopButton.disabled = !busy || $("batch").hidden;
  }

  function dispose() {
    stop = true;
    for (const url of batchUrls.splice(0)) URL.revokeObjectURL(url);
  }

  return { updateButtons, dispose };
}
