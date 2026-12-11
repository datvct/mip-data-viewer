import { getJSON } from './api.js';
import { mountImageEditor } from './editor.js';
import { mountLocalBatch } from './local-batch.js';
import { mountProductBatch } from './product-batch.js';
import { imageToolsTemplate } from './template.js';
import { mountBrandLibrary } from './brand.js';

export function mountImages(host) {
  host.innerHTML = imageToolsTemplate;
  const root = host.querySelector(".mip-image-tools");
  const $ = (id) => root.querySelector("#" + id);
  const panels = root.querySelectorAll("[data-panel]");
  const brandPanel = $("brand-panel");
  const resultBrandSettings = $("result-logo-body");
  const batchPanel = $("batch");
  const engine = $("engine");
  const backgroundEngine = $("background-engine");
  let busy = false;
  let disposed = false;
  const brands = mountBrandLibrary($, () => busy, () => editor.updateBrandPreview());

  const controls = {
    getEngine: () => engine.value,
    isBusy: () => busy,
    isDisposed: () => disposed,
    setBusy,
    getBrand: brands.snapshot,
    getDefaultBrand: brands.defaultBrand,
    getBrandLayers: brands.layers,
    updateBrandTransform: brands.updateTransform,
    editResultBrand: brands.editResultBrand,
    finishResultBrandEdit: brands.finishResultBrandEdit,
    clearResultLogo: brands.clearResultLogo,
    selectBrandLayer: brands.selectLayer,
    selectBrandTab: brands.selectTab,
    removeBrandLayer: brands.removeSelectedLayer,
    duplicateBrandLogo: brands.duplicateSelectedLogo,
    replaceResultLogoFile: brands.replaceResultLogoFile,
    activeBrandLogoId: brands.activeLogoId,
  };
  const editor = mountImageEditor($, controls);
  const batch = mountLocalBatch($, controls);
  const products = mountProductBatch($, controls);

  function setBusy(value) {
    busy = value;
    for (const field of root.querySelectorAll("input, button, select")) {
      if (!field.matches("[data-product-preview]") && !field.closest("dialog")) field.disabled = value;
    }
    batch.updateButtons(value);
    if (!value) editor.updateButtons();
    products.updateProductControls();
  }

  async function loadProcessorEngines() {
    const capabilities = await getJSON("/api/image/capabilities").catch(() => null);
    if (disposed || !capabilities) return;
    for (const [select, presets] of [[engine, capabilities.watermark], [backgroundEngine, capabilities.background]]) {
      if (!Array.isArray(presets)) continue;
      for (const preset of presets) {
        if (typeof preset?.id !== "string" || !preset.id || typeof preset.label !== "string") continue;
        const option = new Option(preset.label, preset.id);
        if (typeof preset.hint === "string") option.dataset.hint = preset.hint;
        select.add(option);
      }
    }
    editor.updateOperationControls();
  }

  panels.forEach((button) => button.addEventListener("click", async () => {
    if (button.dataset.panel !== "single") {
      const closing = editor.closeBrandSettings();
      if (closing !== true && !await closing) return;
      editor.stopBrush();
    }
    for (const tab of panels) {
      const active = tab === button;
      tab.setAttribute("aria-pressed", String(active));
      $(tab.dataset.panel).hidden = !active;
    }
    if (button.dataset.panel === "batch" && brandPanel.parentElement !== batchPanel) {
      brandPanel.open = false;
      batchPanel.prepend(brandPanel);
    } else if (button.dataset.panel === "single" && brandPanel.parentElement !== resultBrandSettings) {
      resultBrandSettings.prepend(brandPanel);
    }
    editor.updateOperationControls();
    if (button.dataset.panel === "products") void products.loadProductSites();
  }));

  editor.updateOperationControls();
  products.updateProductControls();
  void loadProcessorEngines();

  return () => {
    disposed = true;
    editor.dispose();
    brands.dispose();
    products.dispose();
    batch.dispose();
  };
}
