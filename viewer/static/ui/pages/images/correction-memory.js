// Nearest-neighbor matching on small grayscale image patches under the brush.
// Store only painted positions, their features and the mask in this browser.
const key = "watermark-corrections-v1";
const side = 64;

function thumbnail(image) {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = side;
  const ctx = canvas.getContext("2d");
  ctx.drawImage(image, 0, 0, side, side);
  return ctx.getImageData(0, 0, side, side).data;
}

function light(data, i) {
  return (data[i*4] + 2*data[i*4+1] + data[i*4+2]) >> 2;
}

function samples() {
  return JSON.parse(localStorage.getItem(key) || "[]");
}

export function remember(image, brush, action) {
  const pixels = thumbnail(image);
  const mask = thumbnail(brush);
  const features = [];
  for (let i = 0; i < side * side; ++i) {
    if (mask[i*4+3]) features.push([i, light(pixels, i)]);
  }
  if (!features.length) throw new Error("Hãy tô vùng cần lưu.");
  const sample = {
    features, action, ratio: brush.width / brush.height, mask: brush.toDataURL(),
  };
  const list = samples().filter(item => item.mask !== sample.mask ||
    JSON.stringify(item.features) !== JSON.stringify(features));
  list.unshift(sample);
  localStorage.setItem(key, JSON.stringify(list));
  return list.length;
}

export function closest(list, pixels, ratio) {
  let best;
  let distance = 14;
  for (const item of list) {
    if (Math.abs(item.ratio / ratio - 1) > .04) continue;
    let sum = 0;
    for (const [i, value] of item.features) {
      sum += (light(pixels, i) - value) ** 2;
    }
    const score = Math.sqrt(sum / item.features.length);
    if (score < distance) {
      best = item;
      distance = score;
    }
  }
  return best;
}

export function suggestion(image) {
  const list = samples();
  if (!list.length) return null;
  return closest(list, thumbnail(image), image.naturalWidth / image.naturalHeight);
}

export function forget() {
  localStorage.removeItem(key);
}

export async function restoreOriginal(source, current, mask) {
  const before = await createImageBitmap(source);
  try {
    const after = await createImageBitmap(current);
    try {
      const canvas = document.createElement("canvas");
      canvas.width = after.width;
      canvas.height = after.height;
      const ctx = canvas.getContext("2d");
      ctx.drawImage(mask, 0, 0, canvas.width, canvas.height);
      ctx.globalCompositeOperation = "source-in";
      ctx.drawImage(before, 0, 0, canvas.width, canvas.height);
      ctx.globalCompositeOperation = "destination-over";
      ctx.drawImage(after, 0, 0);
      return await new Promise((resolve, reject) => canvas.toBlob(blob =>
        blob ? resolve(blob) : reject(new Error("Không thể khôi phục vùng tô."))));
    } finally {
      after.close();
    }
  } finally {
    before.close();
  }
}
