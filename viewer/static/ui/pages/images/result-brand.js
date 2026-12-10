import { drawLogo, hitBrandLayer, makeTextLayer } from './brand.js';

export async function openResultBrandEditor(canvas, source, brand, crop, { isBusy, onChange }) {
  const base = await createImageBitmap(source);
  let logo;
  try {
    if (brand.logo) logo = await createImageBitmap(brand.logo.file);
  } catch (error) {
    base.close();
    throw error;
  }
  const work = document.createElement("canvas");
  const scale = Math.min(1, 1000 / Math.max(base.width, base.height));
  work.width = Math.max(1, Math.round(base.width * scale));
  work.height = Math.max(1, Math.round(base.height * scale));
  const left = (crop?.left ?? 0) * work.width;
  const top = (crop?.top ?? 0) * work.height;
  const width = (crop ? crop.right - crop.left : 1) * work.width;
  const height = (crop ? crop.bottom - crop.top : 1) * work.height;
  canvas.width = Math.max(1, Math.round(width));
  canvas.height = Math.max(1, Math.round(height));
  const layers = [];
  if (logo) layers.push({ image: logo, config: brand.logo.config });
  if (brand.text) layers.push({ image: makeTextLayer(work, brand.text), config: brand.text });
  const events = new AbortController();
  const options = { signal: events.signal };
  let frame = 0;
  let drag;

  function paint() {
    frame = 0;
    const context = work.getContext("2d");
    context.clearRect(0, 0, work.width, work.height);
    context.drawImage(base, 0, 0, work.width, work.height);
    for (const layer of layers) drawLogo(work, layer.image, layer.config);
    const output = canvas.getContext("2d");
    output.clearRect(0, 0, canvas.width, canvas.height);
    output.drawImage(work, left, top, width, height, 0, 0, canvas.width, canvas.height);
  }

  function point(event) {
    const bounds = canvas.getBoundingClientRect();
    return {
      x: left + (event.clientX - bounds.left) * width / bounds.width,
      y: top + (event.clientY - bounds.top) * height / bounds.height,
    };
  }

  function move(event) {
    if (drag?.id !== event.pointerId) return;
    const current = point(event);
    const { start, geometry, config, x, y } = drag;
    const adjust = (value, delta, span) => span
      ? Math.max(0, Math.min(100, value + 100 * delta / span)) : value;
    config.x = adjust(x, current.x - start.x, geometry.travelX);
    config.y = adjust(y, current.y - start.y, geometry.travelY);
    if (!frame) frame = requestAnimationFrame(paint);
  }

  canvas.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || drag || isBusy()) return;
    const start = point(event);
    const layer = hitBrandLayer(work, layers, start);
    if (!layer) return;
    drag = { ...layer, start, id: event.pointerId, x: layer.config.x, y: layer.config.y };
    canvas.setPointerCapture(event.pointerId);
    canvas.classList.add("is-dragging");
  }, options);
  canvas.addEventListener("pointermove", move, options);
  for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) {
    canvas.addEventListener(name, (event) => {
      if (drag?.id !== event.pointerId) return;
      if (name === "pointerup") move(event);
      const { config, x, y } = drag;
      const changed = config.x !== x || config.y !== y;
      drag = undefined;
      canvas.classList.remove("is-dragging");
      if (name === "pointerup" && changed) onChange(brand);
      else {
        Object.assign(config, { x, y });
        if (!frame) frame = requestAnimationFrame(paint);
      }
    }, options);
  }
  paint();

  return () => {
    events.abort();
    cancelAnimationFrame(frame);
    canvas.classList.remove("is-dragging");
    logo?.close();
    base.close();
  };
}
