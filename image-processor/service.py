"""HTTP entry point for db-crawl's image processor."""

import json
import logging
import os
from http.server import HTTPServer

from server import Handler


# The viewer shows these engines. The image handlers validate requests and
# select defaults based on model availability.
CAPABILITIES = {
    "watermark": [
        {"id": "opencv", "label": "OpenCV (cục bộ)"},
        {"id": "hybrid", "label": "Tự động · OpenCV + LaMa"},
        {"id": "lama", "label": "LaMa qua Simple LaMa"},
        {"id": "iopaint", "label": "LaMa qua IOPaint"},
    ],
    "background": [
        {"id": "opencv", "label": "OpenCV (cục bộ)"},
        {
            "id": "withoutbg",
            "label": "withoutBG v4 · cục bộ",
            "hint": "Tách nền bằng mô hình chạy trên máy. Lần đầu có thể cần chờ nạp trọng số.",
        },
    ],
}


class ServiceHandler(Handler):
    def do_GET(self):
        if self.path == "/capabilities":
            self.reply(200, json.dumps(CAPABILITIES, ensure_ascii=False).encode("utf-8"))
        else:
            super().do_GET()


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    host = os.environ.get("IMAGE_PROCESSOR_HOST", "127.0.0.1")
    port = int(os.environ.get("IMAGE_PROCESSOR_PORT", "8789"))
    with HTTPServer((host, port), ServiceHandler) as server:
        server.serve_forever()
