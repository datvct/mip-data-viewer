import asyncio
from contextlib import redirect_stdout
import json
import os
import re
import signal
import sys
import tempfile
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import ProxyHandler, Request, build_opener


MAX_SNAPSHOT_BYTES = 2 * 1024 * 1024
# Keep one extra character so the viewer can indicate truncation.
MAX_PREVIEW_CHARS = 12001
DOCUMENT_LABEL = re.compile(
    r"data[ -]?sheet|download|documents?|resources?|technical files?"
    r"|specifications?|tài liệu|tải xuống|thông số",
    re.IGNORECASE,
)
DOCUMENT_LINKS = (
    "a[href], iframe[src], embed[src], object[data], "
    "[data-download-url], [data-document-url], [data-pdf-url]"
)


def extract_text(html):
    from trafilatura import extract

    text = extract(
        html,
        output_format="txt",
        include_comments=False,
        include_tables=True,
        favor_recall=True,
        prune_xpath=["//nav", "//*[@role='navigation']"],
    )
    return (text or "")[:MAX_PREVIEW_CHARS]


def install_gateway(page_url, gateway, token):
    source = urlsplit(page_url)
    opener = build_opener(ProxyHandler({}))

    def read_resource(url):
        request = Request(
            f"{gateway}?{urlencode({'url': url})}",
            headers={"Authorization": token},
        )
        try:
            with opener.open(request, timeout=9) as response:
                return response.status, response.headers.get("Content-Type"), response.read()
        except HTTPError as error:
            error.close()
            return error.code, "text/plain", b""

    async def configure(page, *, context, **_):
        requests = 0
        navigated = False

        async def route_request(route):
            nonlocal requests, navigated
            request = route.request
            address = urlsplit(request.url)
            navigation = request.is_navigation_request()
            if (
                request.method != "GET"
                or (address.scheme, address.netloc.lower())
                != (source.scheme, source.netloc.lower())
                or request.resource_type in {"image", "font", "media"}
                or (navigation and (navigated or request.frame != page.main_frame))
                or requests >= 32
            ):
                await route.abort()
                return
            requests += 1
            if navigation:
                navigated = True
            try:
                status, content_type, body = await asyncio.to_thread(
                    read_resource, page_url if navigation else request.url
                )
                headers = {"Content-Type": content_type} if content_type else {}
                await route.fulfill(status=status, headers=headers, body=body)
            except (OSError, URLError):
                await route.abort()

        async def close_socket(socket):
            await socket.close()

        await context.route_web_socket("**/*", close_socket)
        await context.route("**/*", route_request)

    return configure


async def open_document_controls(page, snapshots):
    from playwright.async_api import TimeoutError

    # A paced asset queue may take longer than the usable document needs.
    try:
        await page.wait_for_load_state("domcontentloaded", timeout=6500)
    except TimeoutError:
        pass
    controls = page.get_by_role("tab", name=DOCUMENT_LABEL).and_(page.locator(
        '[role="tab"]:not(a[href]):not(form *), '
        'a[role="tab"][href^="#"]:not(form *)'
    )).or_(page.get_by_role("button", name=DOCUMENT_LABEL).and_(page.locator(
        "button[aria-controls]:not(form *), button[aria-expanded]:not(form *)"
    ))).or_(page.locator("details:not([open]) > summary").filter(has_text=DOCUMENT_LABEL))
    try:
        await controls.first.wait_for(state="visible", timeout=850)
    except TimeoutError:
        pass
    snapshots.append(await page.content())
    for index in range(min(await controls.count(), 3)):
        control = controls.nth(index)
        if (
            not await control.is_visible()
            or await control.get_attribute("aria-expanded", timeout=500) == "true"
            or await control.get_attribute("aria-selected", timeout=500) == "true"
        ):
            continue
        before = await page.locator(DOCUMENT_LINKS).evaluate_all(
            "elements => elements.map(element => element.outerHTML)"
        )
        try:
            await control.click(timeout=600)
            await page.wait_for_function(
                "({selector, before}) => { const previous = new Set(before); "
                "return [...document.querySelectorAll(selector)].some("
                "element => !previous.has(element.outerHTML)); }",
                arg={"selector": DOCUMENT_LINKS, "before": before},
                timeout=750,
            )
        except TimeoutError:
            pass
        snapshots.append(await page.content())


async def render(page_url, gateway, token, directory):
    from crawl4ai import AsyncWebCrawler, BrowserConfig, CacheMode, CrawlerRunConfig

    channel = os.getenv("MANUFACTURER_BROWSER_CHANNEL", "chromium")
    # Browser requests must go through the viewer's public-only resource gateway.
    browser = BrowserConfig(
        channel=channel,
        chrome_channel=channel,
        verbose=False,
        extra_args=[
            "--proxy-server=http://127.0.0.1:1",
            "--proxy-bypass-list=<-loopback>",
            "--disable-background-networking",
            "--disable-quic",
            "--disable-features=ServiceWorker,WebTransport",
        ],
    )
    config = CrawlerRunConfig(
        cache_mode=CacheMode.DISABLED,
        wait_until="commit",
        page_timeout=11000,
        body_visibility_timeout=1500,
        delay_before_return_html=0,
        verbose=False,
    )
    snapshots = []

    async def before_retrieve_html(page, **_):
        await open_document_controls(page, snapshots)

    task = asyncio.current_task()
    asyncio.get_running_loop().add_signal_handler(signal.SIGTERM, task.cancel)
    async with AsyncWebCrawler(config=browser, base_directory=directory) as crawler:
        crawler.crawler_strategy.set_hook(
            "on_page_context_created", install_gateway(page_url, gateway, token)
        )
        crawler.crawler_strategy.set_hook("before_retrieve_html", before_retrieve_html)
        result = await crawler.arun(page_url, config=config)
        if result.success and result.status_code == 200:
            snapshots.append(result.html)
    return list(dict.fromkeys(
        snapshot for snapshot in snapshots
        if snapshot and len(snapshot.encode()) <= MAX_SNAPSHOT_BYTES
    ))


def main():
    mode, *args = sys.argv[1:]
    with redirect_stdout(sys.stderr):
        if mode == "text":
            result = extract_text(sys.stdin.buffer.read())
        elif mode == "render":
            with tempfile.TemporaryDirectory(prefix="crawl4ai-") as directory:
                os.environ["CRAWL4_AI_BASE_DIRECTORY"] = directory
                result = asyncio.run(render(*args, directory))
        else:
            raise SystemExit("Unknown reader mode")
    json.dump(result, sys.stdout, ensure_ascii=True)


if __name__ == "__main__":
    main()
