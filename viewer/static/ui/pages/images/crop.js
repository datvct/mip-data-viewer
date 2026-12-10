export async function cropImage(source, region) {
  if (!region) return source;
  const image = await createImageBitmap(source);
  try {
    const left = Math.min(image.width - 1, Math.round(region.left * image.width));
    const top = Math.min(image.height - 1, Math.round(region.top * image.height));
    const width = Math.max(1, Math.round(region.right * image.width) - left);
    const height = Math.max(1, Math.round(region.bottom * image.height) - top);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    canvas.getContext("2d").drawImage(image, left, top, width, height, 0, 0, width, height);
    const type = source.type === "image/webp" ? "image/webp" : "image/png";
    return await new Promise((resolve, reject) => {
      canvas.toBlob((blob) => {
        if (blob?.type === type) resolve(blob);
        else reject(new Error("Không thể xuất ảnh đã cắt."));
      }, type, .95);
    });
  } finally {
    image.close();
  }
}

export function combineCrop(previous, next) {
  if (!previous) return next;
  const width = previous.right - previous.left;
  const height = previous.bottom - previous.top;
  return {
    left: previous.left + next.left * width,
    right: previous.left + next.right * width,
    top: previous.top + next.top * height,
    bottom: previous.top + next.bottom * height,
  };
}

export function mountCropSelection($, prefix = "crop") {
  const overlay = $(prefix + "-overlay");
  const box = $(prefix + "-box");
  const apply = $(prefix + "-apply");
  let start;
  let pointer;
  let selection;
  let valid = false;

  function point(event) {
    const bounds = overlay.getBoundingClientRect();
    const clamp = (value) => Math.max(0, Math.min(1, value));
    return {
      x: clamp((event.clientX - bounds.left) / bounds.width),
      y: clamp((event.clientY - bounds.top) / bounds.height),
    };
  }

  function update(end) {
    selection = {
      left: Math.min(start.x, end.x), right: Math.max(start.x, end.x),
      top: Math.min(start.y, end.y), bottom: Math.max(start.y, end.y),
    };
    const width = selection.right - selection.left;
    const height = selection.bottom - selection.top;
    box.hidden = width === 0 || height === 0;
    box.style.left = `${selection.left * 100}%`;
    box.style.top = `${selection.top * 100}%`;
    box.style.width = `${width * 100}%`;
    box.style.height = `${height * 100}%`;
    valid = width * overlay.clientWidth >= 4 && height * overlay.clientHeight >= 4;
    apply.disabled = !valid;
  }

  function clear() {
    pointer = start = selection = undefined;
    valid = false;
    box.hidden = true;
    apply.disabled = true;
  }

  overlay.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || pointer !== undefined) return;
    pointer = event.pointerId;
    overlay.setPointerCapture(pointer);
    start = point(event);
    update(start);
  });
  overlay.addEventListener("pointermove", (event) => {
    if (pointer === event.pointerId) update(point(event));
  });
  overlay.addEventListener("pointerup", (event) => {
    if (pointer !== event.pointerId) return;
    update(point(event));
    pointer = undefined;
  });
  for (const event of ["pointercancel", "lostpointercapture"]) {
    overlay.addEventListener(event, (event) => {
      if (pointer === event.pointerId) clear();
    });
  }

  return {
    get active() { return !overlay.hidden; },
    get selection() { return valid ? selection : undefined; },
    setActive(active) {
      clear();
      overlay.hidden = apply.hidden = $(prefix + "-cancel").hidden = !active;
      $(prefix + "-start").hidden = active;
    },
  };
}
