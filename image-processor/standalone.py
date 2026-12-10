"""Serve the standalone image workspace on the local machine."""

import argparse
import http.client
import ipaddress
import json
from pathlib import Path
import socket
import time
from urllib.parse import quote, urljoin, urlsplit

from server import HTTPServer, Handler


ASSETS = Path(__file__).resolve().with_name("standalone-ui")
MAX_IMAGE_BYTES = 10 * 1024 * 1024
STATIC = {
    "/": ("index.html", "text/html; charset=utf-8"),
    "/app.js": ("app.js", "text/javascript; charset=utf-8"),
    "/style.css": ("style.css", "text/css; charset=utf-8"),
}


def image_type(body):
    if body.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if body.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if body.startswith(b"RIFF") and body[8:12] == b"WEBP":
        return "image/webp"
    raise ValueError("Dán link trực tiếp đến ảnh PNG, JPEG hoặc WebP.")


def public_target(value):
    url = urlsplit(value)
    if not url.hostname or url.scheme not in ("http", "https") or url.username is not None:
        raise ValueError("Nhập link ảnh HTTP hoặc HTTPS công khai.")
    port = 443 if url.scheme == "https" else 80
    if url.port not in (None, port):
        raise ValueError("Link ảnh phải dùng cổng HTTP hoặc HTTPS mặc định.")
    addresses = socket.getaddrinfo(url.hostname, port, type=socket.SOCK_STREAM)
    for _, _, _, _, address in addresses:
        ip = ipaddress.ip_address(address[0])
        if isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped:
            ip = ip.ipv4_mapped
        if not ip.is_global or ip.is_multicast:
            raise ValueError("Link ảnh phải trỏ tới một địa chỉ công khai.")
    return url, addresses[0][4][0], port


def download_image(value):
    deadline = time.monotonic() + 25
    for _ in range(5):
        url, address, port = public_target(value)
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError
        connection_type = http.client.HTTPSConnection if url.scheme == "https" else http.client.HTTPConnection
        connection = connection_type(url.hostname, port, timeout=remaining)
        # Connect to the resolved public IP while keeping the original TLS host.
        connection._create_connection = lambda _, *args: socket.create_connection((address, port), *args)
        try:
            path = quote(url.path or "/", safe="/%:@!$&'()*+,;=-._~")
            if url.query:
                path += "?" + quote(url.query, safe="%/:@!$&'()*+,;=?-._~")
            connection.request("GET", path, headers={
                "Accept": "image/png, image/jpeg, image/webp",
                "User-Agent": "ResearchFlow-Image-Processor",
            })
            response = connection.getresponse()
            location = response.getheader("Location")
            if response.status in (301, 302, 303, 307, 308) and location:
                value = urljoin(value, location)
                if url.scheme == "https" and urlsplit(value).scheme != "https":
                    raise ValueError("Link HTTPS chuyển hướng sang kết nối không mã hóa.")
                continue
            if response.status != 200:
                raise ValueError(f"Tải ảnh không thành công (HTTP {response.status}).")
            body = bytearray()
            while time.monotonic() < deadline:
                chunk = response.read1(64 * 1024)
                if not chunk:
                    return bytes(body), image_type(body)
                body.extend(chunk)
                if len(body) > MAX_IMAGE_BYTES:
                    raise ValueError("Ảnh tải từ link vượt quá 10 MB.")
            raise TimeoutError
        finally:
            connection.close()
    raise ValueError("Link ảnh chuyển hướng quá nhiều lần.")


class StandaloneHandler(Handler):
    """Serve the browser UI and delegate image processing to the MIP engine."""

    def allowed_request(self):
        host = f"127.0.0.1:{self.server.server_port}"
        return self.headers.get("Host") == host and self.headers.get("Origin") in (None, f"http://{host}")

    def end_headers(self):
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
        super().end_headers()

    def do_GET(self):
        if not self.allowed_request():
            return self.reply(403)
        asset = STATIC.get(self.path)
        if asset:
            return self.reply(200, (ASSETS / asset[0]).read_bytes(), asset[1])
        super().do_GET()

    def do_POST(self):
        if not self.allowed_request():
            return self.reply(403)
        if self.headers.get_content_type() != "application/json":
            return self.reply(415)
        if self.path != "/source":
            return super().do_POST()
        try:
            length = int(self.headers.get("Content-Length", "0"))
            if not 0 < length <= 6000:
                raise ValueError("Link ảnh không hợp lệ.")
            payload = json.loads(self.rfile.read(length))
            value = payload.get("url") if isinstance(payload, dict) else None
            if not isinstance(value, str) or not 0 < len(value) <= 5000:
                raise ValueError("Link ảnh không hợp lệ.")
            body, mime = download_image(value)
        except ValueError as error:
            return self.reply(422, json.dumps({"error": str(error)}).encode())
        except TimeoutError:
            return self.reply(422, json.dumps({"error": "Hết thời gian tải ảnh. Hãy thử lại hoặc chọn tệp từ máy."}).encode())
        except (OSError, http.client.HTTPException):
            return self.reply(422, json.dumps({"error": "Chưa tải được ảnh. Bạn có thể chọn ảnh từ máy."}).encode())
        self.reply(200, body, mime)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8791)
    args = parser.parse_args()
    with HTTPServer(("127.0.0.1", args.port), StandaloneHandler) as server:
        print(f"Mở http://127.0.0.1:{server.server_port}", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass


if __name__ == "__main__":
    main()
