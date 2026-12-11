# Website xem dữ liệu crawl. Build: docker compose build   (xem DEPLOY.md)

# --- bước 1: build file chạy Go (cần cgo cho SQLite/FTS5) ---
FROM golang:1.24-bookworm AS build
WORKDIR /src
ARG GOPROXY="https://proxy.golang.org|direct"
COPY viewer/go.mod viewer/go.sum ./
RUN go mod download
COPY viewer/ ./
RUN CGO_ENABLED=1 go build -tags sqlite_fts5 -trimpath -ldflags "-s -w" -o /out/crawl-viewer .

# --- bước 2: ảnh chạy: file chạy + python3 cho mục "Nạp dữ liệu" ---
FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends python3 python3-venv ca-certificates tzdata poppler-utils \
 && rm -rf /var/lib/apt/lists/*
ENV TZ=Asia/Ho_Chi_Minh
WORKDIR /app/viewer
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/playwright
COPY viewer/manufacturer-browser/requirements.txt ./manufacturer-browser/
RUN python3 -m venv manufacturer-browser/.venv \
 && manufacturer-browser/.venv/bin/python -m pip install --no-cache-dir -r manufacturer-browser/requirements.txt \
 && manufacturer-browser/.venv/bin/python -m playwright install --with-deps --no-shell chromium \
 && rm -rf /var/lib/apt/lists/*
COPY viewer/manufacturer-browser/reader.py ./manufacturer-browser/
COPY viewer/importer.py viewer/normalize.py viewer/quality.py viewer/site_defaults.json viewer/groups.json ./
COPY --from=build /out/crawl-viewer ./crawl-viewer
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh && mkdir -p /app/viewer/data/sites /app/DUM_MIP

# dữ liệu đã nạp + mật khẩu, và các file dump: gắn từ máy chủ để không mất khi build lại
VOLUME ["/app/viewer/data", "/app/DUM_MIP"]
EXPOSE 8765
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s \
  CMD python3 -c "import urllib.request,sys; r=urllib.request.urlopen('http://127.0.0.1:8765/login'); sys.exit(r.status!=200)"
ENTRYPOINT ["docker-entrypoint.sh"]
