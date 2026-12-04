#!/bin/sh
# Build file chạy crawl-viewer (cần Go + clang). Giao diện trong static/ được nhúng vào file chạy.
set -e
cd "$(dirname "$0")"
CGO_ENABLED=1 go build -tags sqlite_fts5 -trimpath -ldflags "-s -w" -o crawl-viewer .
echo "Đã build: $(pwd)/crawl-viewer"
