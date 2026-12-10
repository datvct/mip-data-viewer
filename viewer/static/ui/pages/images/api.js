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

async function getJSON(path) {
  const response = await fetch(path);
  const data = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(data.error ?? `Yêu cầu thất bại (HTTP ${response.status}).`);
  return data;
}

async function readBrowserImage(value) {
  try {
    const url = new URL(value);
    if (!/^https?:$/.test(url.protocol) || url.username || url.password) return;
    const response = await fetch(url, {
      mode: "cors", credentials: "omit", referrerPolicy: "no-referrer", redirect: "follow",
      signal: AbortSignal.timeout(7000),
    });
    const type = response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase();
    const length = Number(response.headers.get("content-length"));
    if (!response.ok || !response.body || !/^image\/(png|jpeg|webp)$/.test(type ?? "") ||
      (Number.isFinite(length) && length > 10 * 1024 * 1024)) {
      await response.body?.cancel();
      return;
    }
    let bytes = 0;
    const bounded = response.body.pipeThrough(new TransformStream({
      transform(chunk, controller) {
        bytes += chunk.byteLength;
        if (bytes > 10 * 1024 * 1024) throw new Error("Ảnh vượt quá 10 MB.");
        controller.enqueue(chunk);
      },
    }));
    const image = await new Response(bounded, { headers: { "Content-Type": type } }).blob();
    if (image.size) return image;
  } catch {
    // CORS and hotlink restrictions are handled by the local source proxy below.
  }
}

async function downloadImage(value) {
  const browserImage = await readBrowserImage(value);
  if (browserImage) return browserImage;
  const response = await post("/api/image/source", { url: value });
  return response.blob();
}

async function processImage(image, { engine, mask, template } = {}) {
  if (!/^image\/(png|jpeg|webp)$/.test(image.type)) throw new Error("Chọn ảnh PNG, JPEG hoặc WebP.");
  const request = { image: await base64(image, 10 * 1024 * 1024), engine, mask, template };
  const response = await post("/api/image/process", request);
  if (response.status === 204) return { message: "Chưa nhận diện được watermark." };
  const regions = JSON.parse(response.headers.get("X-Watermark-Regions") ?? "[]");
  const needsReview = response.headers.get("X-Watermark-Review") === "review";
  const borderOnly = response.headers.get("X-Watermark-Coverage") === "border";
  const message = needsReview ? "Cần xem lại các vùng được khoanh." : borderOnly
    ? "Đã xử lý dấu nhận diện ở mép ảnh. Hãy kiểm tra bề mặt sản phẩm."
    : "Đã xử lý ảnh. Hãy xem kết quả trước khi dùng.";
  const used = response.headers.get("X-Image-Engine");
  return { image: await response.blob(), regions, message: used ? `${message} Công cụ đã dùng ${used.replaceAll(",", " + ")}.` : message };
}

async function processBackground(image, background, engine, region) {
  const response = await post("/api/image/background", {
    image: await base64(image, 10 * 1024 * 1024),
    background, engine, region,
  });
  if (response.headers.get("content-type") !== "image/png") {
    throw new Error("Dịch vụ tách nền trả về định dạng không hợp lệ.");
  }
  return response.blob();
}

export { base64, downloadImage, getJSON, post, processBackground, processImage };
