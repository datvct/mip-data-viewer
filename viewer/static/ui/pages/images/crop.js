export function cropRectangle(image, region) {
  if (!region) return { left: 0, top: 0, width: image.width, height: image.height };
  const left = Math.min(image.width - 1, Math.round(region.left * image.width));
  const top = Math.min(image.height - 1, Math.round(region.top * image.height));
  const width = Math.max(1, Math.round(region.right * image.width) - left);
  const height = Math.max(1, Math.round(region.bottom * image.height) - top);
  return { left, top, width, height };
}

function rectangleRegion(size, { left, top, width, height }) {
  return {
    left: left / size.width, top: top / size.height,
    right: (left + width) / size.width, bottom: (top + height) / size.height,
  };
}

export async function cropImage(source, region) {
  if (!region) return { image: source };
  const image = await createImageBitmap(source);
  try {
    const { left, top, width, height } = cropRectangle(image, region);
    const canvas = document.createElement("canvas");
    canvas.width = width;
    canvas.height = height;
    canvas.getContext("2d").drawImage(image, left, top, width, height, 0, 0, width, height);
    const type = source.type === "image/webp" ? "image/webp" : "image/png";
    const blob = await new Promise((resolve, reject) => {
      canvas.toBlob((blob) => {
        if (blob?.type === type) resolve(blob);
        else reject(new Error("Không thể xuất ảnh đã cắt."));
      }, type, .95);
    });
    return { image: blob, region: rectangleRegion(image, { left, top, width, height }) };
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

const clamp = (value, low, high) => Math.max(low, Math.min(high, value));

function between(start, end) {
  return {
    left: Math.min(start.x, end.x), right: Math.max(start.x, end.x),
    top: Math.min(start.y, end.y), bottom: Math.max(start.y, end.y),
  };
}

export function mountCropSelection($, prefix = "crop", {
  constrain = between, onSelection = () => {}, moveSelection, moveGrip, resizeSelection,
} = {}) {
  const overlay = $(prefix + "-overlay");
  const box = $(prefix + "-box");
  const apply = $(prefix + "-apply");
  let start;
  let pointer;
  let drag;
  let selection;
  let valid = false;

  function canMove() {
    return Boolean(moveSelection && valid &&
      (selection.right - selection.left < 1 || selection.bottom - selection.top < 1));
  }

  function point(event, unclamped = false) {
    const bounds = overlay.getBoundingClientRect();
    const x = (event.clientX - bounds.left) / bounds.width;
    const y = (event.clientY - bounds.top) / bounds.height;
    return unclamped ? { x, y } : { x: clamp(x, 0, 1), y: clamp(y, 0, 1) };
  }

  function show(region, exact = false) {
    selection = region;
    const width = selection.right - selection.left;
    const height = selection.bottom - selection.top;
    box.hidden = width === 0 || height === 0;
    box.style.left = `${selection.left * 100}%`;
    box.style.top = `${selection.top * 100}%`;
    box.style.width = `${width * 100}%`;
    box.style.height = `${height * 100}%`;
    valid = width > 0 && height > 0 &&
      (exact || (width * overlay.clientWidth >= 4 && height * overlay.clientHeight >= 4));
    overlay.classList.toggle("has-movable-crop", canMove());
    overlay.classList.toggle("has-resizable-crop", Boolean(resizeSelection && valid));
    apply.disabled = !valid;
    onSelection(valid ? selection : undefined);
  }

  function update(event) {
    const end = point(event, Boolean(drag?.corner));
    if (!drag) {
      show(constrain(start, end));
      return;
    }
    const dx = end.x - start.x;
    const dy = end.y - start.y;
    const region = drag.corner
      ? resizeSelection(drag.region, drag.corner, dx, dy)
      : moveSelection(drag.region, dx, dy);
    show(region, true);
  }

  function endDrag() {
    pointer = drag = undefined;
    overlay.classList.remove("is-moving-crop");
  }

  function clear() {
    endDrag();
    start = selection = undefined;
    valid = false;
    overlay.classList.remove("has-movable-crop", "has-resizable-crop");
    box.hidden = true;
    apply.disabled = true;
    onSelection(undefined);
  }

  overlay.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || pointer !== undefined) return;
    pointer = event.pointerId;
    overlay.setPointerCapture(pointer);
    start = point(event);
    const handle = event.target.closest("[data-crop-corner]");
    if (resizeSelection && valid && handle) {
      drag = { region: selection, corner: handle.dataset.cropCorner };
      handle.focus({ preventScroll: true });
      return;
    }
    if (canMove() && (box.contains(event.target) ||
      (start.x >= selection.left && start.x <= selection.right &&
        start.y >= selection.top && start.y <= selection.bottom))) {
      drag = { region: selection };
      overlay.classList.add("is-moving-crop");
      moveGrip?.focus({ preventScroll: true });
      return;
    }
    show(constrain(start, start));
  });
  overlay.addEventListener("pointermove", (event) => {
    if (pointer === event.pointerId) update(event);
  });
  overlay.addEventListener("pointerup", (event) => {
    if (pointer !== event.pointerId) return;
    update(event);
    endDrag();
  });
  for (const event of ["pointercancel", "lostpointercapture"]) {
    overlay.addEventListener(event, (event) => {
      if (pointer !== event.pointerId) return;
      if (drag) {
        show(drag.region, true);
        endDrag();
      } else {
        clear();
      }
    });
  }

  return {
    get active() { return !overlay.hidden; },
    get selection() { return valid ? selection : undefined; },
    setSelection(region) {
      if (region) show(region, true);
      else clear();
    },
    setActive(active) {
      clear();
      overlay.hidden = apply.hidden = $(prefix + "-cancel").hidden = !active;
      $(prefix + "-start").hidden = active;
    },
  };
}

function fitRatio(width, height, [horizontal, vertical]) {
  const scale = Math.min(width / horizontal, height / vertical);
  const multiplier = scale >= 1 ? Math.floor(scale) : scale;
  return {
    width: Math.max(1, Math.round(horizontal * multiplier)),
    height: Math.max(1, Math.round(vertical * multiplier)),
  };
}

function ratioSelection(size, start, end, ratio) {
  if (!ratio) return between(start, end);
  const x = Math.round(start.x * size.width);
  const y = Math.round(start.y * size.height);
  const dx = Math.round(end.x * size.width) - x;
  const dy = Math.round(end.y * size.height) - y;
  if (!dx && !dy) return between(start, start);
  const scale = Math.max(Math.abs(dx) / ratio[0], Math.abs(dy) / ratio[1]);
  const width = Math.min(scale * ratio[0], dx < 0 ? x : size.width - x);
  const height = Math.min(scale * ratio[1], dy < 0 ? y : size.height - y);
  if (width < 1 || height < 1) return between(start, start);
  const fitted = fitRatio(width, height, ratio);
  return rectangleRegion(size, {
    ...fitted,
    left: dx < 0 ? x - fitted.width : x,
    top: dy < 0 ? y - fitted.height : y,
  });
}

function shiftCrop(size, region, dx, dy) {
  const rect = cropRectangle(size, region);
  return rectangleRegion(size, {
    ...rect,
    left: clamp(rect.left + dx, 0, size.width - rect.width),
    top: clamp(rect.top + dy, 0, size.height - rect.height),
  });
}

function resizeCrop(size, region, corner, dx, dy, ratio) {
  const rect = cropRectangle(size, region);
  const fromLeft = corner.endsWith("w");
  const fromTop = corner.startsWith("n");
  const anchorX = fromLeft ? rect.left + rect.width : rect.left;
  const anchorY = fromTop ? rect.top + rect.height : rect.top;
  const maxWidth = fromLeft ? anchorX : size.width - anchorX;
  const maxHeight = fromTop ? anchorY : size.height - anchorY;
  const widthChange = fromLeft ? -dx : dx;
  const heightChange = fromTop ? -dy : dy;
  let width = clamp(rect.width + widthChange, 1, maxWidth);
  let height = clamp(rect.height + heightChange, 1, maxHeight);
  if (ratio) {
    const [horizontal, vertical] = ratio;
    const scale = Math.abs(widthChange / horizontal) >= Math.abs(heightChange / vertical)
      ? (rect.width + widthChange) / horizontal
      : (rect.height + heightChange) / vertical;
    const maxScale = Math.min(maxWidth / horizontal, maxHeight / vertical);
    const units = Math.min(Math.max(1, Math.round(scale)), Math.floor(maxScale) || maxScale);
    width = clamp(Math.round(horizontal * units), 1, maxWidth);
    height = clamp(Math.round(vertical * units), 1, maxHeight);
  }
  return rectangleRegion(size, {
    width, height,
    left: fromLeft ? anchorX - width : anchorX,
    top: fromTop ? anchorY - height : anchorY,
  });
}

const arrowDirections = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };

export function mountResultCrop($, getSize) {
  const controls = $("crop-settings");
  const ratioInput = $("crop-ratio");
  const widthInput = $("crop-width");
  const heightInput = $("crop-height");
  const moveGrip = $("crop-move");
  const ratio = () => ratioInput.value ? ratioInput.value.split(":").map(Number) : undefined;
  const selection = mountCropSelection($, "crop", {
    moveGrip,
    moveSelection(region, dx, dy) {
      const size = getSize();
      return shiftCrop(size, region, Math.round(dx * size.width), Math.round(dy * size.height));
    },
    resizeSelection(region, corner, dx, dy) {
      const size = getSize();
      return resizeCrop(size, region, corner, Math.round(dx * size.width), Math.round(dy * size.height), ratio());
    },
    constrain: (start, end) => ratioSelection(getSize(), start, end, ratio()),
    onSelection(region) {
      const size = getSize();
      if (!size || controls.hidden) return;
      const { width, height } = cropRectangle(size, region);
      if (widthInput.value !== String(width)) widthInput.value = width;
      if (heightInput.value !== String(height)) heightInput.value = height;
    },
  });

  $("crop-box").addEventListener("keydown", (event) => {
    const direction = arrowDirections[event.key];
    const corner = event.target.dataset.cropCorner;
    const size = getSize();
    if (!direction || !size || !selection.active || !selection.selection ||
      (!corner && event.target !== moveGrip)) return;
    event.preventDefault();
    const step = event.shiftKey ? 10 : 1;
    const preset = corner ? ratio() : undefined;
    const [horizontal, vertical] = preset || [1, 1];
    const dx = direction[0] * step * horizontal;
    const dy = direction[1] * step * vertical;
    selection.setSelection(corner
      ? resizeCrop(size, selection.selection, corner, dx, dy, preset)
      : shiftCrop(size, selection.selection, dx, dy));
  });

  function centerSelection(width, height) {
    const size = getSize();
    const current = cropRectangle(size, selection.selection);
    selection.setSelection(rectangleRegion(size, {
      width, height,
      left: clamp(Math.round(current.left + (current.width - width) / 2), 0, size.width - width),
      top: clamp(Math.round(current.top + (current.height - height) / 2), 0, size.height - height),
    }));
  }

  ratioInput.addEventListener("change", () => {
    const size = getSize();
    const preset = ratio();
    if (!size || !selection.active) return;
    if (preset) {
      const { width, height } = fitRatio(size.width, size.height, preset);
      centerSelection(width, height);
    } else {
      selection.setSelection(undefined);
    }
  });

  for (const input of [widthInput, heightInput]) {
    input.addEventListener("input", () => {
      const size = getSize();
      if (!size || !selection.active || !widthInput.validity.valid || !heightInput.validity.valid) return;
      const width = widthInput.valueAsNumber;
      const height = heightInput.valueAsNumber;
      if (!Number.isInteger(width) || !Number.isInteger(height)) return;
      ratioInput.value = "";
      centerSelection(width, height);
    });
    input.addEventListener("change", () => {
      const size = getSize();
      if (!size || !selection.active) return;
      const current = cropRectangle(size, selection.selection);
      const pixels = (field, maximum, fallback) => Number.isFinite(field.valueAsNumber)
        ? clamp(Math.round(field.valueAsNumber), 1, maximum) : fallback;
      ratioInput.value = "";
      centerSelection(pixels(widthInput, size.width, current.width), pixels(heightInput, size.height, current.height));
    });
    input.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        input.blur();
      }
    });
  }

  return {
    get active() { return selection.active; },
    get selection() { return selection.selection; },
    setActive(active) {
      controls.hidden = !active;
      if (active) {
        const size = getSize();
        ratioInput.value = "";
        widthInput.max = size.width;
        heightInput.max = size.height;
      }
      selection.setActive(active);
    },
  };
}
