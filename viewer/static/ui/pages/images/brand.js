const defaults = { x: 100, y: 100, size: 25, opacity: 100, angle: 0 };
const fields = Object.keys(defaults);
const textStorage = "mip-brand-text";
const textDefaults = {
  ...defaults, x: 50, size: 35, enabled: false, content: "",
  color: "#17252b", font: "sans-serif", bold: true, outline: false,
};

export function makeTextLayer(canvas, text) {
  const layer = document.createElement("canvas");
  const context = layer.getContext("2d");
  const fontSize = Math.max(72, Math.min(256, Math.ceil(canvas.width / 8)));
  const font = `${text.bold ? "700" : "400"} ${fontSize}px ${text.font}`;
  context.font = font;
  const metrics = context.measureText(text.content);
  const padding = Math.ceil(fontSize * .10);
  const left = Math.max(0, metrics.actualBoundingBoxLeft);
  const right = Math.max(metrics.width, metrics.actualBoundingBoxRight);
  const ascent = Math.ceil(metrics.actualBoundingBoxAscent);
  const descent = Math.ceil(metrics.actualBoundingBoxDescent);
  layer.width = Math.ceil(left + right) + 2 * padding;
  layer.height = ascent + descent + 2 * padding;
  context.font = font;
  context.fillStyle = text.color;
  if (text.outline) {
    const rgb = text.color.slice(1).match(/../g).map((hex) => parseInt(hex, 16));
    const brightness = .299 * rgb[0] + .587 * rgb[1] + .114 * rgb[2];
    context.strokeStyle = brightness > 140 ? "#111111" : "#ffffff";
    context.lineWidth = fontSize * .065;
    context.lineJoin = "round";
    context.strokeText(text.content, padding + left, padding + ascent);
  }
  context.fillText(text.content, padding + left, padding + ascent);
  return layer;
}

function openLibrary() {
  return new Promise((resolve, reject) => {
    const request = indexedDB.open("mip-brand-library", 1);
    request.onupgradeneeded = () => request.result.createObjectStore("logos", { keyPath: "id" });
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}

function access(database, mode, operation) {
  return new Promise((resolve, reject) => {
    const transaction = database.transaction("logos", mode);
    const request = operation(transaction.objectStore("logos"));
    transaction.oncomplete = () => resolve(request.result);
    transaction.onabort = () => reject(transaction.error);
  });
}

export function layerGeometry(canvas, image, config) {
  const angle = config.angle * Math.PI / 180;
  const cos = Math.abs(Math.cos(angle));
  const sin = Math.abs(Math.sin(angle));
  const ratio = image.height / image.width;
  const margin = Math.min(canvas.width, canvas.height) * .035;
  const availableWidth = canvas.width - 2 * margin;
  const availableHeight = canvas.height - 2 * margin;
  const width = Math.min(
    canvas.width * config.size / 100,
    availableWidth / (cos + sin * ratio),
    availableHeight / (sin + cos * ratio),
  );
  const height = width * ratio;
  const boxWidth = width * cos + height * sin;
  const boxHeight = width * sin + height * cos;
  const travelX = Math.max(0, availableWidth - boxWidth);
  const travelY = Math.max(0, availableHeight - boxHeight);
  return {
    angle, width, height, travelX, travelY,
    x: margin + boxWidth / 2 + travelX * config.x / 100,
    y: margin + boxHeight / 2 + travelY * config.y / 100,
  };
}

export function drawLogo(canvas, image, config) {
  const context = canvas.getContext("2d");
  const { x, y, width, height, angle } = layerGeometry(canvas, image, config);
  context.save();
  context.translate(x, y);
  context.rotate(angle);
  context.globalAlpha = config.opacity / 100;
  context.drawImage(image, -width / 2, -height / 2, width, height);
  context.restore();
}

export function hitBrandLayer(canvas, layers, point) {
  for (const layer of [...layers].reverse()) {
    const geometry = layerGeometry(canvas, layer.image, layer.config);
    const { angle, x, y, width, height } = geometry;
    const dx = point.x - x;
    const dy = point.y - y;
    const localX = dx * Math.cos(angle) + dy * Math.sin(angle);
    const localY = dy * Math.cos(angle) - dx * Math.sin(angle);
    if (Math.abs(localX) <= width / 2 + 5 && Math.abs(localY) <= height / 2 + 5) {
      return { ...layer, geometry };
    }
  }
}

async function drawBrand(canvas, brand) {
  if (brand.logo) {
    const mark = await createImageBitmap(brand.logo.file);
    try {
      drawLogo(canvas, mark, brand.logo.config);
    } finally {
      mark.close();
    }
  }
  if (brand.text) drawLogo(canvas, makeTextLayer(canvas, brand.text), brand.text);
}

export async function applyBrand(source, brand, type = "image/png") {
  if (!brand) return source;
  const image = await createImageBitmap(source);
  try {
    const canvas = document.createElement("canvas");
    canvas.width = image.width;
    canvas.height = image.height;
    canvas.getContext("2d").drawImage(image, 0, 0);
    await drawBrand(canvas, brand);
    return await new Promise((resolve, reject) => {
      canvas.toBlob((blob) => {
        if (blob?.type === type) resolve(blob);
        else reject(new Error("Không thể xuất ảnh đã gắn dấu thương hiệu."));
      }, type, .94);
    });
  } finally {
    image.close();
  }
}

export function mountBrandLibrary($, isBusy) {
  const select = $("brand-logo");
  const preview = $("brand-preview");
  const position = $("brand-position");
  const status = $("brand-status");
  const logos = new Map();
  const database = Promise.resolve().then(openLibrary);
  let generation = 0;
  let disposed = false;
  let logoBitmap;
  let logoFile;
  let textLayer;
  let textKey;
  let frame = 0;
  let drag;

  const current = () => logos.get(select.value);
  const logoSnapshot = () => {
    const logo = current();
    return logo && { ...logo, config: { ...logo.config } };
  };
  const text = { ...textDefaults };
  try {
    Object.assign(text, JSON.parse(localStorage.getItem(textStorage)) ?? {});
  } catch {
    // The editor can still use text for the current session.
  }
  const snapshot = () => {
    const logo = logoSnapshot();
    const content = text.content.trim();
    const activeText = text.enabled && content ? { ...text, content } : undefined;
    return (logo || activeText) ? { logo, text: activeText } : undefined;
  };
  const field = (name) => $("brand-" + name);
  const report = (error) => {
    if (!disposed) status.textContent = error?.message || "Không thể truy cập thư viện logo.";
  };

  function layers() {
    const result = [];
    const logo = current();
    if (logo && logo.file === logoFile && logoBitmap) {
      result.push({ image: logoBitmap, config: logo.config, logo });
    }
    if (text.enabled && text.content.trim() && textLayer) {
      result.push({ image: textLayer, config: text });
    }
    return result;
  }

  function paint() {
    frame = 0;
    preview.getContext("2d").clearRect(0, 0, preview.width, preview.height);
    for (const { image, config } of layers()) drawLogo(preview, image, config);
  }

  function schedulePaint() {
    if (!frame) frame = requestAnimationFrame(paint);
  }

  function syncPosition(logo) {
    const config = logo?.config ?? text;
    const prefix = logo ? "" : "text-";
    for (const axis of ["x", "y"]) field(prefix + axis).value = config[axis];
    if (!logo) return;
    const preset = `${config.x},${config.y}`;
    position.value = Array.from(position.options).some((option) => option.value === preset) ? preset : "";
  }

  async function render() {
    const version = ++generation;
    const brand = snapshot();
    const logo = brand?.logo;
    $("brand-options").hidden = $("brand-delete").hidden = !logo;
    $("brand-text-options").hidden = !text.enabled;
    preview.hidden = !brand;
    if (brand?.text) {
      const { content, color, font, bold, outline } = brand.text;
      const key = JSON.stringify([content, color, font, bold, outline]);
      if (key !== textKey) {
        textLayer = makeTextLayer(preview, brand.text);
        textKey = key;
      }
    }
    if (logo) {
      for (const name of fields) field(name).value = logo.config[name];
      syncPosition(logo);
    }
    schedulePaint();
    if (logo?.file === logoFile) return;
    logoBitmap?.close();
    logoBitmap = logoFile = undefined;
    if (!logo) return;
    const bitmap = await createImageBitmap(logo.file);
    if (disposed || version !== generation) {
      bitmap.close();
      return;
    }
    logoBitmap = bitmap;
    logoFile = logo.file;
    schedulePaint();
  }

  function addOption(logo) {
    logos.set(logo.id, logo);
    select.add(new Option(logo.name, logo.id));
  }

  async function save(config) {
    const logo = current();
    if (!logo || isBusy()) return;
    Object.assign(logo.config, config);
    void render().catch(report);
    const record = logoSnapshot();
    const db = await database;
    await access(db, "readwrite", (store) => store.put(record));
  }

  database.then(async (db) => {
    const records = await access(db, "readonly", (store) => store.getAll());
    if (disposed) return;
    for (const logo of records) if (!logos.has(logo.id)) addOption(logo);
  }).catch(report);

  $("brand-files").addEventListener("change", async (event) => {
    const files = Array.from(event.target.files);
    event.target.value = "";
    let added = 0;
    const errors = [];
    for (const file of files) {
      if (disposed) return;
      try {
        if (!/^image\/(png|jpeg|webp)$/.test(file.type)) throw new Error("Định dạng không được hỗ trợ.");
        const bitmap = await createImageBitmap(file);
        bitmap.close();
        const logo = { id: crypto.randomUUID(), name: file.name, file, config: { ...defaults } };
        const db = await database;
        await access(db, "readwrite", (store) => store.add(logo));
        if (disposed) return;
        addOption(logo);
        select.value = logo.id;
        added++;
      } catch (error) {
        errors.push(`${file.name}: ${error.message}`);
      }
    }
    status.textContent = [`Đã lưu ${added}/${files.length} logo.`, ...errors].join(" ");
    void render().catch(report);
  });

  select.addEventListener("change", () => void render().catch(report));
  $("brand-delete").addEventListener("click", async () => {
    const logo = current();
    if (!logo || !window.confirm(`Xóa logo “${logo.name}” khỏi thư viện?`)) return;
    try {
      const db = await database;
      await access(db, "readwrite", (store) => store.delete(logo.id));
      logos.delete(logo.id);
      Array.from(select.options).find((option) => option.value === logo.id)?.remove();
      await render();
    } catch (error) { report(error); }
  });

  for (const name of fields) {
    field(name).addEventListener("change", () => {
      void save({ [name]: Number(field(name).value) }).catch(report);
    });
  }
  const textInputs = {
    content: $("brand-text"), enabled: $("brand-text-enabled"),
    color: $("brand-text-color"), font: $("brand-text-font"),
    bold: $("brand-text-bold"), outline: $("brand-text-outline"),
    ...Object.fromEntries(fields.map((name) => [name, $("brand-text-" + name)])),
  };
  function saveText() {
    try {
      localStorage.setItem(textStorage, JSON.stringify(text));
    } catch {
      report(new Error("Không thể lưu cấu hình chữ trên trình duyệt này."));
    }
  }
  for (const [name, input] of Object.entries(textInputs)) {
    if (input.type === "checkbox") input.checked = text[name];
    else input.value = text[name];
    input.addEventListener("input", () => {
      text[name] = input.type === "checkbox" ? input.checked
        : fields.includes(name) ? Number(input.value) : input.value;
      saveText();
      void render().catch(report);
    });
  }
  void render().catch(report);
  position.addEventListener("change", () => {
    if (!position.value) return;
    const [x, y] = position.value.split(",").map(Number);
    void save({ x, y }).catch(report);
  });
  function pointerPosition(event) {
    const bounds = preview.getBoundingClientRect();
    return {
      x: (event.clientX - bounds.left) * preview.width / bounds.width,
      y: (event.clientY - bounds.top) * preview.height / bounds.height,
    };
  }

  preview.addEventListener("pointerdown", (event) => {
    if (drag || event.button !== 0 || isBusy()) return;
    const point = pointerPosition(event);
    const layer = hitBrandLayer(preview, layers(), point);
    if (!layer) return;
    drag = {
      ...layer, start: point, pointerId: event.pointerId,
      x: layer.config.x, y: layer.config.y,
    };
    preview.setPointerCapture(event.pointerId);
    preview.classList.add("is-dragging");
  });
  preview.addEventListener("pointermove", (event) => {
    if (drag?.pointerId !== event.pointerId) return;
    const point = pointerPosition(event);
    const next = (start, delta, travel) => travel
      ? Math.min(100, Math.max(0, start + delta * 100 / travel)) : start;
    drag.config.x = next(drag.x, point.x - drag.start.x, drag.geometry.travelX);
    drag.config.y = next(drag.y, point.y - drag.start.y, drag.geometry.travelY);
    schedulePaint();
  });
  function finishDrag(event) {
    if (drag?.pointerId !== event.pointerId) return;
    const { logo, config, x, y } = drag;
    drag = undefined;
    preview.classList.remove("is-dragging");
    const canceled = event.type !== "pointerup";
    config.x = canceled ? x : Math.round(config.x);
    config.y = canceled ? y : Math.round(config.y);
    syncPosition(logo);
    schedulePaint();
    if (canceled) return;
    if (logo) {
      const record = { ...logo, config: { ...config } };
      void database.then((db) => access(db, "readwrite", (store) => store.put(record))).catch(report);
    } else {
      saveText();
    }
  }
  for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
    preview.addEventListener(event, finishDrag);
  }

  return {
    snapshot,
    dispose() {
      disposed = true;
      cancelAnimationFrame(frame);
      logoBitmap?.close();
      void database.then((db) => db.close()).catch(() => {});
    },
  };
}
