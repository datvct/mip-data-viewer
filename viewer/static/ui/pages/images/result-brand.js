import { copyLogoLayer, drawLogo, hitBrandLayer, layerGeometry, makeTextLayer } from './brand.js';
import { cropRectangle } from './crop.js';

const corners = [[-1, -1], [1, -1], [1, 1], [-1, 1]];
const clamp = (value, min, max) => Math.max(min, Math.min(max, value));

function transformPoint(geometry, x, y) {
  const { angle } = geometry;
  return {
    x: geometry.x + x * Math.cos(angle) - y * Math.sin(angle),
    y: geometry.y + x * Math.sin(angle) + y * Math.cos(angle),
  };
}

function handles(geometry, unit, bounds) {
  const halfWidth = geometry.width / 2;
  const halfHeight = geometry.height / 2;
  const insetX = Math.min(13 * unit, (bounds.right - bounds.left) / 2);
  const insetY = Math.min(13 * unit, (bounds.bottom - bounds.top) / 2);
  const inBounds = ({ x, y }) => ({
    x: clamp(x, bounds.left + insetX, bounds.right - insetX),
    y: clamp(y, bounds.top + insetY, bounds.bottom - insetY),
  });
  const rotate = inBounds(transformPoint(geometry, 0, -halfHeight - 25 * unit));
  const resize = corners.map(([x, y]) => transformPoint(geometry, x * halfWidth, y * halfHeight));
  const candidates = [
    [halfWidth + 18 * unit, -halfHeight - 12 * unit],
    [halfWidth + 24 * unit, 0],
    [-halfWidth - 18 * unit, -halfHeight - 12 * unit],
    [-halfWidth - 24 * unit, 0],
    [0, halfHeight + 25 * unit],
  ].map(([x, y]) => inBounds(transformPoint(geometry, x, y)));
  const gap = (point) => Math.min(...[rotate, ...resize].map((handle) =>
    Math.hypot(point.x - handle.x, point.y - handle.y)));
  const remove = candidates.find((point) => gap(point) >= 23 * unit) ??
    candidates.reduce((best, point) => gap(point) > gap(best) ? point : best);
  const adjacent = [[0, -28], [0, 28], [-28, 0], [28, 0]]
    .map(([x, y]) => inBounds({ x: remove.x + x * unit, y: remove.y + y * unit }));
  const separate = (point, handle) => !handle ||
    Math.hypot(point.x - handle.x, point.y - handle.y) >= 26 * unit;
  const copy = [...adjacent, ...candidates].find((point) =>
    gap(point) >= 23 * unit && separate(point, remove));
  const column = [-56, 56].map((offset) => inBounds({ x: remove.x, y: remove.y + offset * unit }));
  const clearBackground = [...adjacent.slice(0, 2), ...column, ...adjacent.slice(2), ...candidates].find((point) =>
    gap(point) >= 23 * unit && separate(point, remove) && separate(point, copy));
  return { rotate, corners: resize, remove, copy, clearBackground };
}

function drawSelection(context, geometry, unit, bounds) {
  const points = handles(geometry, unit, bounds);
  context.strokeStyle = "#087e78";
  context.fillStyle = "#fff";
  context.lineWidth = 1.6 * unit;
  context.beginPath();
  for (const point of points.corners) context.lineTo(point.x, point.y);
  context.closePath();
  const top = transformPoint(geometry, 0, -geometry.height / 2);
  context.moveTo(top.x, top.y);
  context.lineTo(points.rotate.x, points.rotate.y);
  context.stroke();
  for (const { x, y } of points.corners) {
    context.beginPath();
    context.rect(x - 4 * unit, y - 4 * unit, 8 * unit, 8 * unit);
    context.fill();
    context.stroke();
  }
  const { x, y } = points.rotate;
  context.beginPath();
  context.arc(x, y, 9 * unit, 0, 2 * Math.PI);
  context.fill();
  context.stroke();
  context.beginPath();
  context.arc(x, y, 4.3 * unit, -.8, 4.35);
  context.stroke();
  context.beginPath();
  context.moveTo(x + 3 * unit, y - 6 * unit);
  context.lineTo(x + 5 * unit, y - 2 * unit);
  context.lineTo(x + unit, y - 2 * unit);
  context.stroke();

  const close = points.remove;
  context.fillStyle = "#fff";
  context.strokeStyle = "#edc2c2";
  context.lineWidth = unit;
  context.beginPath();
  context.arc(close.x, close.y, 11.5 * unit, 0, 2 * Math.PI);
  context.fill();
  context.stroke();
  const arm = 3.5 * unit;
  context.strokeStyle = "#c62828";
  context.lineWidth = 2 * unit;
  context.lineCap = "round";
  context.beginPath();
  context.moveTo(close.x - arm, close.y - arm);
  context.lineTo(close.x + arm, close.y + arm);
  context.moveTo(close.x + arm, close.y - arm);
  context.lineTo(close.x - arm, close.y + arm);
  context.stroke();
  return points;
}

function positionAt(canvas, image, config, point) {
  const geometry = layerGeometry(canvas, image, config);
  const shift = (value, delta, travel) => travel
    ? clamp(value + delta * 100 / travel, 0, 100) : value;
  config.x = shift(config.x, point.x - geometry.x, geometry.travelX);
  config.y = shift(config.y, point.y - geometry.y, geometry.travelY);
  return config;
}

function transformLayer(canvas, drag, point) {
  const { original, geometry, image, start, mode, corner } = drag;
  const config = { ...original };
  if (mode === "rotate") {
    const direction = ({ x, y }) => Math.atan2(y - geometry.y, x - geometry.x);
    const delta = (direction(point) - direction(start)) * 180 / Math.PI;
    config.angle = Math.round(((original.angle + delta + 540) % 360) - 180);
    return positionAt(canvas, image, config, geometry);
  }
  if (mode === "resize") {
    const [horizontal, vertical] = corners[corner];
    const fixed = transformPoint(geometry, -horizontal * geometry.width / 2, -vertical * geometry.height / 2);
    const moving = transformPoint(geometry, horizontal * geometry.width / 2, vertical * geometry.height / 2);
    const dx = moving.x - fixed.x;
    const dy = moving.y - fixed.y;
    const ratio = 1 + ((point.x - start.x) * dx + (point.y - start.y) * dy) / (dx * dx + dy * dy);
    const limit = drag.kind === "text" ? 95 : 80;
    config.size = clamp(Math.round(geometry.width * 100 / canvas.width * ratio), 5, limit);
    const resized = layerGeometry(canvas, image, config);
    const scale = resized.width / geometry.width;
    return positionAt(canvas, image, config, { x: fixed.x + dx * scale / 2, y: fixed.y + dy * scale / 2 });
  }
  return positionAt(canvas, image, config, {
    x: geometry.x + point.x - start.x,
    y: geometry.y + point.y - start.y,
  });
}

export async function createResultBrandCanvas(canvas, source, crop) {
  const base = await createImageBitmap(source);
  const background = document.createElement("canvas");
  const scale = Math.min(1, 1000 / Math.max(base.width, base.height));
  const { left, top, width, height } = cropRectangle(base, crop);
  const imageSize = { width: base.width, height: base.height };
  const displayWidth = Math.max(1, Math.round(width * scale));
  const displayHeight = Math.max(1, Math.round(height * scale));
  background.width = displayWidth;
  background.height = displayHeight;
  try {
    background.getContext("2d").drawImage(base, left, top, width, height, 0, 0, displayWidth, displayHeight);
  } finally {
    base.close();
  }
  const output = canvas.getContext("2d");
  const bounds = { left, top, right: left + width, bottom: top + height };
  const unit = (rect) => width / (rect.width || displayWidth);

  function paint(layers, selected, rect) {
    if (canvas.width !== displayWidth) canvas.width = displayWidth;
    if (canvas.height !== displayHeight) canvas.height = displayHeight;
    output.clearRect(0, 0, displayWidth, displayHeight);
    output.drawImage(background, 0, 0);
    output.save();
    output.scale(displayWidth / width, displayHeight / height);
    output.translate(-left, -top);
    for (const layer of layers) drawLogo(canvas, layer.image, layer.config, imageSize);
    const points = selected && drawSelection(output, selected, unit(rect), bounds);
    output.restore();
    return points;
  }

  function point(event, rect = canvas.getBoundingClientRect()) {
    return {
      x: left + (event.clientX - rect.left) * width / rect.width,
      y: top + (event.clientY - rect.top) * height / rect.height,
    };
  }

  return { imageSize, bounds, unit, paint, point, close: () => { background.width = 0; } };
}

export function attachBrandControls(canvas, view, {
  initialPoint, getLayers, isBusy, onChange, onSelect, onRemove, copyButton, onDuplicate,
  clearBackgroundButton, onClearBackground,
}) {
  const events = new AbortController();
  const options = { signal: events.signal };
  let selected = initialPoint && hitBrandLayer(view.imageSize, getLayers(), initialPoint)?.config;
  let drag;
  let frame = 0;

  function paint() {
    frame = 0;
    const rect = canvas.getBoundingClientRect();
    if (drag?.pointer && rect.width && rect.height) updateDrag(rect);
    const layers = getLayers().map((layer) => (
      layer.config === drag?.target ? { ...layer, config: drag.config } : layer
    ));
    const active = layers.find((layer) => layer.config === (drag?.config ?? selected));
    const points = view.paint(layers, active && layerGeometry(view.imageSize, active.image, active.config), rect);
    const actions = active?.kind === "logo" && !drag ? points : undefined;
    positionButton(copyButton, actions?.copy);
    positionButton(clearBackgroundButton, actions?.clearBackground);
  }

  function positionButton(button, point) {
    button.hidden = !point;
    if (!point) return;
    const { left, top, right, bottom } = view.bounds;
    button.style.left = `${100 * (point.x - left) / (right - left)}%`;
    button.style.top = `${100 * (point.y - top) / (bottom - top)}%`;
  }

  function schedulePaint() {
    if (!frame) frame = requestAnimationFrame(paint);
  }

  function updateDrag(rect) {
    const point = view.point(drag.pointer, rect);
    if (Math.hypot(point.x - drag.start.x, point.y - drag.start.y) < 2 * view.unit(rect)) {
      drag.config = drag.original;
    } else {
      drag.config = transformLayer(view.imageSize, drag, point);
    }
  }

  function move(event) {
    if (!drag) {
      const rect = canvas.getBoundingClientRect();
      const target = targetAt(view.point(event, rect), view.unit(rect));
      const cursors = { rotate: "crosshair", resize: "nwse-resize", move: "grab", remove: "pointer" };
      const cursor = cursors[target?.mode] ?? "default";
      if (canvas.style.cursor !== cursor) canvas.style.cursor = cursor;
      return;
    }
    if (drag.id !== event.pointerId || drag.mode === "remove") return;
    drag.pointer = event;
    schedulePaint();
  }

  function targetAt(point, unit) {
    const current = getLayers().find((layer) => layer.config === selected);
    if (current) {
      const geometry = layerGeometry(view.imageSize, current.image, current.config);
      const points = handles(geometry, unit, view.bounds);
      const near = (handle) => Math.hypot(point.x - handle.x, point.y - handle.y) <= 11 * unit;
      if (Math.hypot(point.x - points.remove.x, point.y - points.remove.y) <= 12 * unit) {
        return { ...current, geometry, mode: "remove" };
      }
      if (near(points.rotate)) return { ...current, geometry, mode: "rotate" };
      const corner = points.corners.findIndex(near);
      if (corner !== -1) return { ...current, geometry, mode: "resize", corner };
    }
    const layer = hitBrandLayer(view.imageSize, getLayers(), point);
    return layer && { ...layer, mode: "move" };
  }

  canvas.addEventListener("pointerdown", (event) => {
    if (event.button !== 0 || drag || isBusy()) return;
    const rect = canvas.getBoundingClientRect();
    const start = view.point(event, rect);
    const target = targetAt(start, view.unit(rect));
    selected = target?.config;
    if (selected) onSelect?.(selected);
    schedulePaint();
    if (!target) return;
    canvas.focus({ preventScroll: true });
    const original = { ...selected };
    drag = { ...target, target: selected, start, id: event.pointerId, original, config: original };
    canvas.setPointerCapture(event.pointerId);
    canvas.classList.add("is-dragging");
    if (target.mode === "move") canvas.style.cursor = "grabbing";
  }, options);
  function removeSelected() {
    if (!selected || isBusy() || !getLayers().some((layer) => layer.config === selected)) return;
    const target = selected;
    selected = undefined;
    onRemove(target);
    schedulePaint();
  }
  copyButton.addEventListener("click", () => {
    if (drag || isBusy()) return;
    const layer = getLayers().find((candidate) => candidate.config === selected);
    if (layer?.kind !== "logo") return;
    const { x, y } = layerGeometry(view.imageSize, layer.image, layer.config);
    const { left, right, top, bottom } = view.bounds;
    const step = 22 * view.unit(canvas.getBoundingClientRect());
    const config = positionAt(view.imageSize, layer.image, { ...layer.config }, {
      x: x + (x > (left + right) / 2 ? -step : step),
      y: y + (y > (top + bottom) / 2 ? -step : step),
    });
    selected = onDuplicate(layer.config, config) ?? selected;
    canvas.focus({ preventScroll: true });
    schedulePaint();
  }, options);
  clearBackgroundButton.addEventListener("click", async () => {
    if (drag || isBusy()) return;
    const layer = getLayers().find((candidate) => candidate.config === selected);
    if (layer?.kind !== "logo") return;
    await onClearBackground(layer);
    if (!events.signal.aborted) schedulePaint();
  }, options);
  canvas.addEventListener("keydown", (event) => {
    if (event.key !== "Delete" && event.key !== "Backspace") return;
    if (!selected || drag || isBusy()) return;
    event.preventDefault();
    removeSelected();
  }, options);
  canvas.addEventListener("pointermove", move, options);
  for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) {
    canvas.addEventListener(name, (event) => {
      if (drag?.id !== event.pointerId) return;
      if (drag.mode === "remove") {
        drag = undefined;
        canvas.classList.remove("is-dragging");
        if (name === "pointerup") {
          const rect = canvas.getBoundingClientRect();
          if (targetAt(view.point(event, rect), view.unit(rect))?.mode === "remove") removeSelected();
        }
        return;
      }
      if (name === "pointerup") {
        const rect = canvas.getBoundingClientRect();
        drag.pointer = event;
        if (rect.width && rect.height) updateDrag(rect);
      }
      const { target, config, original } = drag;
      drag = undefined;
      canvas.classList.remove("is-dragging");
      canvas.style.removeProperty("cursor");
      const changed = ["x", "y", "size", "angle"].some((field) => config[field] !== original[field]);
      if (name === "pointerup" && changed) onChange(target, config);
      schedulePaint();
    }, options);
  }
  paint();
  if (selected) {
    onSelect?.(selected);
    schedulePaint();
  }

  return {
    refresh: schedulePaint,
    close() {
      events.abort();
      cancelAnimationFrame(frame);
      copyButton.hidden = true;
      clearBackgroundButton.hidden = true;
      canvas.classList.remove("is-dragging");
      canvas.style.removeProperty("cursor");
      view.close();
    },
  };
}

export async function openResultBrandEditor(canvas, source, brand, crop, {
  isBusy, onChange, onSelect, onRemove, copyButton, clearBackgroundButton, onClearBackground, hit,
}) {
  const view = await createResultBrandCanvas(canvas, source, crop);
  const bitmaps = new Set();
  try {
    const layers = [];
    for (const logo of brand.logos ?? []) {
      const image = await createImageBitmap(logo.file);
      bitmaps.add(image);
      layers.push({ image, config: logo.config, id: logo.id, kind: "logo" });
    }
    if (brand.text) layers.push({ image: makeTextLayer(brand.text), config: brand.text, kind: "text" });
    const initialPoint = hit && view.point(hit.event, hit.bounds);
    if (initialPoint && !hitBrandLayer(view.imageSize, layers, initialPoint)) {
      for (const bitmap of bitmaps) bitmap.close();
      view.close();
      return;
    }
    const controls = attachBrandControls(canvas, view, {
      initialPoint, isBusy, copyButton, clearBackgroundButton, getLayers: () => layers,
      onSelect(target) {
        const layer = layers.find((layer) => layer.config === target);
        if (layer) onSelect?.(layer.kind, layer.id);
      },
      onChange(target, config) {
        Object.assign(target, config);
        onChange(brand);
      },
      onDuplicate(target, config) {
        const layer = layers.find((entry) => entry.config === target);
        const logo = brand.logos.find((entry) => entry.id === layer.id);
        const copy = copyLogoLayer(logo, config);
        brand.logos.push(copy);
        layers.splice(brand.logos.length - 1, 0, { ...layer, id: copy.id, config });
        onSelect?.("logo", copy.id);
        onChange(brand);
        return config;
      },
      onClearBackground(layer) {
        return onClearBackground(brand, layer.id, async (file) => {
          const image = await createImageBitmap(file);
          if (!layers.includes(layer)) {
            image.close();
            return;
          }
          const previous = layer.image;
          layer.image = image;
          bitmaps.add(image);
          brand.logos.find((logo) => logo.id === layer.id).file = file;
          if (!layers.some((logo) => logo.image === previous)) {
            bitmaps.delete(previous);
            previous.close();
          }
        });
      },
      onRemove(target) {
        const index = layers.findIndex((layer) => layer.config === target);
        if (index === -1) return;
        const [removed] = layers.splice(index, 1);
        if (removed.kind === "logo") {
          brand.logos = brand.logos.filter((logo) => logo.id !== removed.id);
          if (!layers.some((layer) => layer.image === removed.image)) {
            bitmaps.delete(removed.image);
            removed.image.close();
          }
        } else {
          brand.text = undefined;
        }
        onRemove(layers.length ? brand : undefined);
      },
    });
    return () => {
      controls.close();
      layers.length = 0;
      for (const bitmap of bitmaps) bitmap.close();
    };
  } catch (error) {
    for (const bitmap of bitmaps) bitmap.close();
    view.close();
    throw error;
  }
}
