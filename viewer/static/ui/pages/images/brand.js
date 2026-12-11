import { downloadImage } from './api.js';
import { prepareImage } from './image-source.js';

const defaults = { x: 100, y: 100, size: 25, opacity: 100, angle: 0 };
const fields = Object.keys(defaults);
const textStorage = "mip-brand-text";
const textDefaults = {
  ...defaults, x: 50, size: 35, enabled: false, content: "",
  color: "#17252b", font: "sans-serif", bold: true, outline: false,
};

export function makeTextLayer(text) {
  const layer = document.createElement("canvas");
  const context = layer.getContext("2d");
  const fontSize = 192;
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

function newLogoId() {
  // getRandomValues is available on LAN addresses served over HTTP.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join("");
}

export function copyLogoLayer(logo, config) {
  const name = logo.name.endsWith(" (bản sao)") ? logo.name : `${logo.name} (bản sao)`;
  return { ...logo, id: newLogoId(), name, config };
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

export function drawLogo(canvas, image, config, imageSize = canvas) {
  const context = canvas.getContext("2d");
  const { x, y, width, height, angle } = layerGeometry(imageSize, image, config);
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
  for (const logo of brand.logos ?? []) {
    const mark = await createImageBitmap(logo.file);
    try {
      drawLogo(canvas, mark, logo.config);
    } finally {
      mark.close();
    }
  }
  if (brand.text) drawLogo(canvas, makeTextLayer(brand.text), brand.text);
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

export function mountBrandLibrary($, isBusy, onPreview) {
  const panel = $("brand-panel");
  const tabs = panel.querySelectorAll("[data-brand-tab]");
  const select = $("brand-logo");
  const activeSelect = $("brand-active-logo");
  const layerCount = $("brand-layer-count");
  const preview = $("brand-preview");
  const position = $("brand-position");
  const status = $("brand-status");
  const logoCount = $("brand-logo-count");
  const logoCard = $("brand-logo-card");
  const logos = new Map();
  const bitmapCache = new Map();
  const savedSelection = { logos: new Map(), activeId: "" };
  let selection = savedSelection;
  const database = Promise.resolve().then(openLibrary);
  let disposed = false;
  let textLayer;
  let textKey;
  let frame = 0;
  let drag;
  let loadingFromURL = false;
  let uploadQueue = Promise.resolve();

  function current() {
    return selection.logos.get(selection.activeId);
  }
  const cloneLogo = (logo) => ({ ...logo, config: { ...logo.config } });
  const savedText = { ...textDefaults };
  try {
    Object.assign(savedText, JSON.parse(localStorage.getItem(textStorage)) ?? {});
  } catch {
    // The editor can still use text for the current session.
  }
  let text = savedText;
  function snapshotBrand(source, sourceText) {
    const activeLogos = Array.from(source.logos.values(), cloneLogo);
    const content = sourceText.content.trim();
    const activeText = sourceText.enabled && content ? { ...sourceText, content } : undefined;
    return (activeLogos.length || activeText) ? { logos: activeLogos, text: activeText } : undefined;
  }
  const field = (name) => $("brand-" + name);
  const numericFields = fields.flatMap((name) => [field(name), field("text-" + name)]);
  const numbers = new Map(numericFields.map((input) => [input, $(input.id + "-number")]));
  const report = (error) => {
    if (!disposed) status.textContent = error?.message || "Không thể truy cập thư viện logo.";
  };
  function selectTab(kind) {
    if (panel.dataset.activeLayer === kind) return;
    panel.dataset.activeLayer = kind;
    for (const tab of tabs) tab.setAttribute("aria-pressed", String(tab.dataset.brandTab === kind));
  }

  for (const tab of tabs) {
    tab.addEventListener("click", () => selectTab(tab.dataset.brandTab));
  }

  function layers() {
    const result = [];
    for (const logo of selection.logos.values()) {
      const image = bitmapCache.get(logo.id)?.bitmap;
      if (image) result.push({ image, config: logo.config, logo, kind: "logo" });
    }
    if (text.enabled && text.content.trim() && textLayer) {
      result.push({ image: textLayer, config: text, kind: "text" });
    }
    return result;
  }

  function paint() {
    frame = 0;
    const brandLayers = layers();
    preview.getContext("2d").clearRect(0, 0, preview.width, preview.height);
    for (const { image, config } of brandLayers) drawLogo(preview, image, config);
    onPreview(brandLayers);
  }

  function schedulePaint() {
    if (!frame) frame = requestAnimationFrame(paint);
  }

  function syncPosition(logo) {
    const config = logo?.config ?? text;
    const prefix = logo ? "" : "text-";
    for (const axis of ["x", "y"]) setNumericField(field(prefix + axis), config[axis]);
    if (!logo) return;
    const preset = `${config.x},${config.y}`;
    position.value = Array.from(position.options).some((option) => option.value === preset) ? preset : "";
  }

  function syncAngle(input, angle) {
    input.querySelector("[data-custom-angle]")?.remove();
    if (![0, -35, 35].includes(angle)) {
      const option = new Option(`${angle}°`, angle);
      option.dataset.customAngle = "";
      input.add(option);
    }
    setNumericField(input, angle);
  }

  function syncNumber(input) {
    numbers.get(input).value = Math.round(Number(input.value));
  }

  function setNumericField(input, value) {
    input.value = value;
    syncNumber(input);
  }

  function syncLayerOptions() {
    const activeLogos = [...selection.logos.values()];
    if (activeSelect.options.length !== activeLogos.length ||
      activeLogos.some((logo, index) => activeSelect.options[index].value !== logo.id)) {
      activeSelect.replaceChildren(...activeLogos.map((logo) => new Option(logo.name, logo.id)));
    }
    activeSelect.value = selection.activeId;
    layerCount.textContent = `(${activeLogos.length})`;
  }

  function syncBitmaps() {
    for (const [id, entry] of bitmapCache) {
      if (selection.logos.get(id)?.file === entry.file) continue;
      entry.bitmap?.close();
      bitmapCache.delete(id);
    }
    return Promise.all(Array.from(selection.logos.values(), (logo) => {
      const cached = bitmapCache.get(logo.id);
      if (cached) return cached.ready;
      const entry = { file: logo.file };
      entry.ready = createImageBitmap(logo.file).then((bitmap) => {
        if (disposed || bitmapCache.get(logo.id) !== entry) {
          bitmap.close();
          return;
        }
        entry.bitmap = bitmap;
        schedulePaint();
      }).catch((error) => {
        if (bitmapCache.get(logo.id) !== entry) return;
        bitmapCache.delete(logo.id);
        throw error;
      });
      bitmapCache.set(logo.id, entry);
      return entry.ready;
    }));
  }

  async function render() {
    const logo = current();
    syncLayerOptions();
    $("brand-options").hidden = !logo;
    $("brand-delete").hidden = !logo || !logos.has(logo.id);
    $("brand-text-options").hidden = !text.enabled;
    const content = text.enabled ? text.content.trim() : "";
    preview.hidden = !selection.logos.size && !content;
    if (content) {
      const { color, font, bold, outline } = text;
      const key = JSON.stringify([content, color, font, bold, outline]);
      if (key !== textKey) {
        textLayer = makeTextLayer({ ...text, content });
        textKey = key;
      }
    }
    if (logo) {
      for (const name of fields) {
        if (name !== "angle") setNumericField(field(name), logo.config[name]);
      }
      syncAngle(field("angle"), logo.config.angle);
      syncPosition(logo);
    }
    syncAngle(field("text-angle"), text.angle);
    schedulePaint();
    return syncBitmaps();
  }

  function addOption(logo) {
    logos.set(logo.id, logo);
    select.add(new Option(logo.name, logo.id));
    logoCount.textContent = `(${logos.size})`;
  }

  async function save(config, logo = current()) {
    if (!logo || isBusy()) return;
    Object.assign(logo.config, config);
    void render().catch(report);
    if (selection !== savedSelection) return;
    const record = cloneLogo(logo);
    logos.set(logo.id, record);
    const db = await database;
    await access(db, "readwrite", (store) => store.put(record));
  }

  function addLayer(id) {
    const saved = logos.get(id);
    if (!saved) return;
    if (!selection.logos.has(id)) {
      const logo = cloneLogo(saved);
      const occupied = [...selection.logos.values()].map(({ config }) => `${config.x},${config.y}`);
      if (occupied.includes(`${logo.config.x},${logo.config.y}`)) {
        const next = ["0,100", "100,0", "0,0", "50,50", "50,0", "50,100", "0,50", "100,50"]
          .find((value) => !occupied.includes(value));
        if (next) [logo.config.x, logo.config.y] = next.split(",").map(Number);
      }
      selection.logos.set(id, logo);
    }
    selection.activeId = id;
  }

  function removeLayer(id, from = selection) {
    const removed = from.logos.delete(id);
    if (removed && from.activeId === id) from.activeId = [...from.logos.keys()].at(-1) ?? "";
    return removed;
  }

  database.then(async (db) => {
    const records = await access(db, "readonly", (store) => store.getAll());
    if (disposed) return;
    for (const logo of records) if (!logos.has(logo.id)) addOption(logo);
  }).catch(report);

  async function importLogo(file, targetSelection) {
    const image = await prepareImage(file, { logo: true });
    const logo = { id: newLogoId(), name: file.name, file: image, config: { ...defaults } };
    const db = await database;
    if (disposed) return false;
    await access(db, "readwrite", (store) => store.add(logo));
    if (disposed) return false;
    addOption(logo);
    if (selection === targetSelection) addLayer(logo.id);
    return true;
  }

  async function importLogoFiles(files, targetSelection) {
    if (disposed) return;
    status.textContent = `Đang lưu ${files.length} logo…`;
    let added = 0;
    const errors = [];
    for (const file of files) {
      if (disposed) return;
      try {
        if (await importLogo(file, targetSelection)) added++;
      } catch (error) {
        errors.push(`${file.name}: ${error.message}`);
      }
    }
    if (disposed) return;
    status.textContent = [`Đã lưu ${added}/${files.length} logo.`, ...errors].join(" ");
    void render().catch(report);
  }

  function queueLogoFiles(files) {
    if (!files.length || isBusy()) return;
    const batch = Array.from(files);
    const targetSelection = selection;
    uploadQueue = uploadQueue.then(() => importLogoFiles(batch, targetSelection)).catch(report);
  }

  $("brand-files").addEventListener("change", (event) => {
    queueLogoFiles(event.target.files);
    event.target.value = "";
  });

  logoCard.addEventListener("dragover", (event) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    const ready = !isBusy();
    event.dataTransfer.dropEffect = ready ? "copy" : "none";
    logoCard.classList.toggle("is-logo-drop-target", ready);
  });
  logoCard.addEventListener("dragleave", (event) => {
    if (!logoCard.contains(event.relatedTarget)) logoCard.classList.remove("is-logo-drop-target");
  });
  logoCard.addEventListener("drop", (event) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    logoCard.classList.remove("is-logo-drop-target");
    queueLogoFiles(event.dataTransfer.files);
  });

  const logoURL = $("brand-url");
  const logoURLSubmit = $("brand-url-submit");
  $("brand-url-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    if (isBusy() || loadingFromURL) return;
    const value = logoURL.value.trim();
    const targetSelection = selection;
    loadingFromURL = true;
    logoURLSubmit.disabled = true;
    status.textContent = "Đang tải logo từ link…";
    try {
      const url = new URL(value);
      if (!/^https?:$/.test(url.protocol) || url.username || url.password) {
        throw new Error("Dán link ảnh HTTP hoặc HTTPS công khai.");
      }
      const image = await downloadImage(url.href);
      const name = url.pathname.split("/").at(-1) || `Logo từ ${url.hostname}`;
      if (!await importLogo(new File([image], name, { type: image.type }), targetSelection)) return;
      if (logoURL.value.trim() === value) logoURL.value = "";
      await render();
      if (!disposed) status.textContent = `Đã lưu logo ${name}.`;
    } catch (error) {
      report(error);
    } finally {
      loadingFromURL = false;
      logoURLSubmit.disabled = isBusy();
    }
  });

  select.addEventListener("change", () => {
    addLayer(select.value);
    select.value = "";
    void render().catch(report);
  });
  activeSelect.addEventListener("change", () => {
    selection.activeId = activeSelect.value;
    void render().catch(report);
  });
  $("brand-layer-remove").addEventListener("click", () => clearResultLogo(selection.activeId));
  $("brand-delete").addEventListener("click", async () => {
    const logo = current();
    if (!logo || !logos.has(logo.id) || !window.confirm(`Xóa logo “${logo.name}” khỏi thư viện?`)) return;
    try {
      const db = await database;
      await access(db, "readwrite", (store) => store.delete(logo.id));
      logos.delete(logo.id);
      logoCount.textContent = `(${logos.size})`;
      removeLayer(logo.id);
      removeLayer(logo.id, savedSelection);
      Array.from(select.options).find((option) => option.value === logo.id)?.remove();
      await render();
    } catch (error) { report(error); }
  });

  for (const name of fields) {
    if (field(name).type === "range") {
      field(name).addEventListener("input", (event) => {
        const logo = current();
        if (!logo || isBusy()) return;
        logo.config[name] = Number(event.target.value);
        schedulePaint();
      });
    }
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

  function syncTextInputs() {
    for (const [name, input] of Object.entries(textInputs)) {
      if (input.type === "checkbox") input.checked = text[name];
      else if (name === "angle") syncAngle(input, text.angle);
      else if (numbers.has(input)) setNumericField(input, text[name]);
      else input.value = text[name];
    }
  }

  function editResultBrand(brand, activeId) {
    const currentLogos = brand?.logos ?? [];
    selection = {
      logos: new Map(currentLogos.map((logo) => [logo.id, cloneLogo(logo)])),
      activeId: currentLogos.some((logo) => logo.id === activeId) ? activeId : currentLogos.at(-1)?.id ?? "",
    };
    select.value = "";
    text = { ...savedText, ...brand?.text, enabled: Boolean(brand?.text) };
    syncTextInputs();
    void render().catch(report);
  }

  function finishResultBrandEdit() {
    if (selection === savedSelection) return;
    selection = savedSelection;
    select.value = "";
    text = savedText;
    syncTextInputs();
    void render().catch(report);
  }

  function clearResultLogo(id) {
    if (removeLayer(id)) void render().catch(report);
  }

  function selectLayer(config) {
    if (config === text) {
      selectTab("text");
      return;
    }
    const logo = [...selection.logos.values()].find((layer) => layer.config === config);
    if (!logo) return;
    selectTab("logo");
    if (selection.activeId === logo.id) return;
    selection.activeId = logo.id;
    void render().catch(report);
  }

  function removeSelectedLayer(config) {
    if (config === text) {
      text.enabled = false;
      syncTextInputs();
    } else {
      const logo = [...selection.logos.values()].find((layer) => layer.config === config);
      if (!logo || !removeLayer(logo.id)) return false;
    }
    void render().catch(report);
    return true;
  }

  function duplicateSelectedLogo(target, config) {
    if (selection === savedSelection) return;
    const logo = [...selection.logos.values()].find((layer) => layer.config === target);
    if (!logo) return;
    const copy = copyLogoLayer(logo, config);
    selection.logos.set(copy.id, copy);
    selection.activeId = copy.id;
    void render().catch(report);
    return copy.config;
  }

  function replaceResultLogoFile(id, file) {
    const logo = selection.logos.get(id);
    if (!logo || selection === savedSelection) return;
    logo.file = file;
    void render().catch(report);
  }

  function persistTextDefaults() {
    try {
      localStorage.setItem(textStorage, JSON.stringify(savedText));
    } catch {
      report(new Error("Không thể lưu cấu hình chữ trên trình duyệt này."));
    }
  }

  function saveText() {
    if (selection === savedSelection) persistTextDefaults();
  }

  function updateTransform(target, config) {
    if (target === text) {
      Object.assign(text, config);
      for (const name of ["x", "y", "size"]) setNumericField(field("text-" + name), text[name]);
      saveText();
      void render().catch(report);
    } else {
      const logo = [...selection.logos.values()].find((layer) => layer.config === target);
      if (logo) void save(config, logo).catch(report);
    }
  }
  for (const [name, input] of Object.entries(textInputs)) {
    input.addEventListener("input", () => {
      text[name] = input.type === "checkbox" ? input.checked
        : fields.includes(name) ? Number(input.value) : input.value;
      if (name === "enabled") {
        // The switch also controls new images. Other result edits stay with that image.
        savedText.enabled = text.enabled;
        persistTextDefaults();
      } else {
        saveText();
      }
      void render().catch(report);
    });
  }
  for (const [input, number] of numbers) {
    input.addEventListener("input", () => syncNumber(input));
    number.addEventListener("change", () => {
      if (!Number.isFinite(number.valueAsNumber) || isBusy()) {
        syncNumber(input);
        return;
      }
      const value = Math.round(Math.max(Number(number.min), Math.min(Number(number.max), number.valueAsNumber)));
      if (input.type === "select-one") syncAngle(input, value);
      else setNumericField(input, value);
      input.dispatchEvent(new Event("input"));
      input.dispatchEvent(new Event("change"));
    });
    number.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        number.blur();
      }
    });
  }
  syncTextInputs();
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
    selectLayer(layer.config);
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
      void save(config, logo).catch(report);
    } else {
      saveText();
    }
  }
  for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
    preview.addEventListener(event, finishDrag);
  }

  return {
    snapshot: () => snapshotBrand(selection, text),
    defaultBrand: () => ({ brand: snapshotBrand(savedSelection, savedText), logoId: savedSelection.activeId }),
    layers,
    updateTransform,
    editResultBrand,
    finishResultBrandEdit,
    clearResultLogo,
    selectLayer,
    selectTab,
    removeSelectedLayer,
    duplicateSelectedLogo,
    replaceResultLogoFile,
    activeLogoId: () => selection.activeId,
    dispose() {
      disposed = true;
      cancelAnimationFrame(frame);
      for (const { bitmap } of bitmapCache.values()) bitmap?.close();
      bitmapCache.clear();
      void database.then((db) => db.close()).catch(() => {});
    },
  };
}
