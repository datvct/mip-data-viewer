import { chromium } from "playwright";

const [pageURL, gateway, token] = process.argv.slice(2);
const url = new URL(pageURL).href;
const origin = new URL(url).origin;
const documentLabel = /data[ -]?sheet|download|documents?|resources?|technical files?|tài liệu|tải xuống/i;
const documentSelector = "a[href], iframe[src], embed[src], object[data], [data-download-url], [data-document-url], [data-pdf-url]";

const browser = await chromium.launch({
  proxy: { server: "http://127.0.0.1:1", bypass: "<-loopback>" }
});
try {
  const context = await browser.newContext({ serviceWorkers: "block", acceptDownloads: false });
  const page = await context.newPage();
  let requests = 0;
  await context.routeWebSocket("**/*", socket => socket.close());
  await context.route("**/*", async route => {
    const request = route.request();
    if (request.method() !== "GET" || new URL(request.url()).origin !== origin ||
        ["image", "font", "media"].includes(request.resourceType()) ||
        (request.isNavigationRequest() && request.url() !== url) || ++requests > 32) {
      return route.abort();
    }
    try {
      const resource = new URL(gateway);
      resource.searchParams.set("url", request.isNavigationRequest() ? pageURL : request.url());
      const response = await fetch(resource, {
        headers: { Authorization: token },
        signal: AbortSignal.timeout(4000)
      });
      await route.fulfill({
        status: response.status,
        contentType: response.headers.get("content-type") ?? undefined,
        body: Buffer.from(await response.arrayBuffer())
      });
    } catch {
      await route.abort().catch(() => {});
    }
  });

  const navigation = await page.goto(url, { waitUntil: "domcontentloaded", timeout: 4500 });
  if (!navigation?.ok()) throw new Error("Product page navigation failed");
  const controls = page.getByRole("tab", { name: documentLabel })
    .and(page.locator('[role="tab"]:not(a[href]):not(form *), a[role="tab"][href^="#"]:not(form *)'))
    .or(page.getByRole("button", { name: documentLabel })
      .and(page.locator("button[aria-controls]:not(form *), button[aria-expanded]:not(form *)")))
    .or(page.locator("details:not([open]) > summary").filter({ hasText: documentLabel }));

  // Allow asynchronously rendered document controls to appear before inspecting them.
  await controls.first().waitFor({ state: "visible", timeout: 850 }).catch(() => {});
  const count = Math.min(await controls.count(), 3);
  const snapshots = [await page.content()];
  for (let index = 0; index < count; index++) {
    const control = controls.nth(index);
    if (!await control.isVisible() || await control.getAttribute("aria-expanded") === "true" ||
        await control.getAttribute("aria-selected") === "true") continue;
    const before = await page.locator(documentSelector).evaluateAll(elements => elements.map(element => element.outerHTML));
    await control.click({ timeout: 600 }).catch(() => {});
    await page.waitForFunction(({ selector, before }) => {
      const previous = new Set(before);
      return [...document.querySelectorAll(selector)].some(element => !previous.has(element.outerHTML));
    }, { selector: documentSelector, before }, { timeout: 750 }).catch(() => {});
    snapshots.push(await page.content());
  }
  const bounded = snapshots.filter(html => Buffer.byteLength(html) <= 2 * 1024 * 1024);
  process.stdout.write(JSON.stringify(bounded));
} finally {
  await browser.close();
}
