#!/bin/sh
# Start the viewer and its local services from one terminal.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
if [ -f "$ROOT/.env" ]; then
  set -a
  . "$ROOT/.env"
  set +a
fi
VIEWER_DIR="$ROOT/viewer"
IMAGE_DIR="$ROOT/image-processor"
LOCAL_TOOLS_DIR="$ROOT/.local-tools"
DATA_DIR=${VIEWER_DATA_DIR:-$VIEWER_DIR}
PYTHON=${PYTHON:-python3}
PY_ENV="$IMAGE_DIR/.venv"
IMAGE_PORT=${IMAGE_PROCESSOR_PORT:-8790}
WITHOUTBG_PORT=${WITHOUTBG_PROCESSOR_PORT:-8791}
WEB_HOST=${WEB_HOST:-127.0.0.1}
WEB_PORT=${WEB_PORT:-8765}

if [ "$#" -gt 1 ]; then
  echo "Cách dùng: ./run-local.sh [--processor-only]" >&2
  exit 2
fi
case "${1:-}" in
  "") ;;
  --processor-only) ;;
  *) echo "Cách dùng: ./run-local.sh [--processor-only]" >&2; exit 2 ;;
esac

prepare_processor() {
  command -v "$PYTHON" >/dev/null 2>&1 || { echo "Không tìm thấy $PYTHON." >&2; exit 1; }
  if [ ! -x "$PY_ENV/bin/python" ]; then
    "$PYTHON" -m venv "$PY_ENV"
  fi
  PIP_DISABLE_PIP_VERSION_CHECK=1 "$PY_ENV/bin/python" -m pip install -q -r "$IMAGE_DIR/requirements.txt"
  if [ "${IMAGE_PROCESSOR_WITHOUTBG:-0}" = 1 ]; then
    PIP_DISABLE_PIP_VERSION_CHECK=1 "$PY_ENV/bin/python" -m pip install -q -r "$IMAGE_DIR/requirements-withoutbg.txt"
  fi
  "$PY_ENV/bin/python" "$IMAGE_DIR/watermark_models.py"
  export IMAGE_PROCESSOR_PORT=$IMAGE_PORT
}

prepare_manufacturer_reader() {
  reader_dir="$VIEWER_DIR/manufacturer-browser"
  reader_env="$reader_dir/.venv"
  if [ ! -x "$reader_env/bin/python" ]; then
    "$PYTHON" -m venv "$reader_env"
  fi
  if ! cmp -s "$reader_dir/requirements.txt" "$reader_env/installed-requirements.txt"; then
    echo "Đang cài Trafilatura và Crawl4AI để đọc trang nguồn hãng."
    PIP_DISABLE_PIP_VERSION_CHECK=1 "$reader_env/bin/python" -m pip install -q -r "$reader_dir/requirements.txt"
    cp "$reader_dir/requirements.txt" "$reader_env/installed-requirements.txt"
  fi
  "$reader_env/bin/python" -m playwright install --no-shell chromium
}

start_mip_search() {
  SEARCH_URL=${SEARXNG_URL:-http://127.0.0.1:8888}
  SEARCH_URL=${SEARCH_URL%/}
  case "$SEARCH_URL" in
    http://127.0.0.1:8888|http://localhost:8888) ;;
    *) return 0 ;;
  esac
  if curl -fsS --max-time 1 "$SEARCH_URL/config" >/dev/null 2>&1; then
    echo "Dùng lại dịch vụ tra cứu SearXNG tại $SEARCH_URL."
    return 0
  fi

  if ! SEARCH_DIR=$(CDPATH= cd -- "$ROOT" && cd -- "${MIP_SEARCH_DIR:-../MIP}" && pwd) ||
     [ ! -x "$SEARCH_DIR/.local-searxng/.venv/bin/python" ] ||
     [ ! -f "$SEARCH_DIR/config/searxng/settings.yml" ]; then
    echo "Chưa có môi trường SearXNG của MIP. Kiểm tra MIP_SEARCH_DIR và cấu hình dev:search." >&2
    return 0
  fi

  # Run the same command as MIP's dev:search and keep the server PID for cleanup.
  (cd "$SEARCH_DIR/.local-searxng" &&
    SEARXNG_SETTINGS_PATH="$SEARCH_DIR/config/searxng/settings.yml" exec .venv/bin/python -m searx.webapp) &
  SEARXNG_PID=$!
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    if curl -fsS --max-time 1 "$SEARCH_URL/config" >/dev/null 2>&1; then
      echo "Dịch vụ tra cứu SearXNG sẵn sàng tại $SEARCH_URL."
      return 0
    fi
    if ! kill -0 "$SEARXNG_PID" 2>/dev/null; then break; fi
    sleep 1
  done
  echo "Chưa kết nối được SearXNG tại $SEARCH_URL. Viewer vẫn khởi động." >&2
}

start_openserp() {
  case "$OPENSERP_URL" in
    http://127.0.0.1:*|http://localhost:*) openserp_port=${OPENSERP_URL##*:} ;;
    *) return 0 ;;
  esac
  case "$openserp_port" in
    ""|*[!0-9]*) return 0 ;;
  esac
  if curl -fsS --max-time 1 "$OPENSERP_URL/health" >/dev/null 2>&1; then
    echo "Dùng lại OpenSERP tại $OPENSERP_URL."
    return 0
  fi

  mkdir -p "$LOCAL_TOOLS_DIR/bin"
  openserp_bin="$LOCAL_TOOLS_DIR/bin/openserp"
  if [ ! -x "$openserp_bin" ]; then
    echo "Đang cài OpenSERP vào $LOCAL_TOOLS_DIR/bin."
    if ! GOBIN="$LOCAL_TOOLS_DIR/bin" go install github.com/karust/openserp@v0.8.22; then
      echo "Cài OpenSERP thất bại. Viewer vẫn dùng các nguồn tìm kiếm được cấu hình khác." >&2
      return 0
    fi
  fi
  chromium_bin=$("$reader_env/bin/python" -c '
from playwright.sync_api import sync_playwright
with sync_playwright() as browser:
    print(browser.chromium.executable_path)
')
  (cd "$LOCAL_TOOLS_DIR" &&
    exec "$openserp_bin" serve -a 127.0.0.1 -p "$openserp_port" --browser-path "$chromium_bin" --save_log=false) &
  OPENSERP_PID=$!
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    if curl -fsS --max-time 1 "$OPENSERP_URL/health" >/dev/null 2>&1; then
      echo "OpenSERP sẵn sàng tại $OPENSERP_URL."
      return 0
    fi
    if ! kill -0 "$OPENSERP_PID" 2>/dev/null; then break; fi
    sleep 1
  done
  echo "Chưa kết nối được OpenSERP tại $OPENSERP_URL. Viewer vẫn khởi động." >&2
}

if [ "${1:-}" = --processor-only ]; then
  prepare_processor
  echo "Dịch vụ xử lý ảnh trên cổng $IMAGE_PORT. Nhấn Ctrl+C để dừng."
  cd "$IMAGE_DIR"
  exec "$PY_ENV/bin/python" service.py
fi

command -v go >/dev/null 2>&1 || { echo "Go chưa có trong PATH." >&2; exit 1; }
mkdir -p "$DATA_DIR/data/sites"
if [ ! -f "$DATA_DIR/groups.json" ]; then
  cp "$VIEWER_DIR/groups.json" "$DATA_DIR/groups.json"
fi

command -v curl >/dev/null 2>&1 || { echo "Cần curl để kiểm tra dịch vụ xử lý ảnh." >&2; exit 1; }
export IMAGE_PROCESSOR_WITHOUTBG=${IMAGE_PROCESSOR_WITHOUTBG:-1}
export SEARXNG_URL=${SEARXNG_URL:-http://127.0.0.1:8888}
export OPENSERP_URL=${OPENSERP_URL:-http://127.0.0.1:7000}
OPENSERP_URL=${OPENSERP_URL%/}
prepare_manufacturer_reader
prepare_processor
export IMAGE_PROCESSOR_URL="http://127.0.0.1:$IMAGE_PORT"
PROCESSOR_PID=
WITHOUTBG_PID=
SEARXNG_PID=
OPENSERP_PID=
cleanup() {
  if [ -n "$OPENSERP_PID" ]; then
    kill "$OPENSERP_PID" 2>/dev/null || true
    wait "$OPENSERP_PID" 2>/dev/null || true
  fi
  if [ -n "$SEARXNG_PID" ]; then
    kill "$SEARXNG_PID" 2>/dev/null || true
    wait "$SEARXNG_PID" 2>/dev/null || true
  fi
  if [ -n "$WITHOUTBG_PID" ]; then
    kill "$WITHOUTBG_PID" 2>/dev/null || true
    wait "$WITHOUTBG_PID" 2>/dev/null || true
  fi
  if [ -n "$PROCESSOR_PID" ]; then
    kill "$PROCESSOR_PID" 2>/dev/null || true
    wait "$PROCESSOR_PID" 2>/dev/null || true
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

READY=0
if curl -fsS --max-time 1 "$IMAGE_PROCESSOR_URL/capabilities" >/dev/null 2>&1; then
  READY=1
  echo "Dùng lại dịch vụ xử lý ảnh tại $IMAGE_PROCESSOR_URL."
else
  (cd "$IMAGE_DIR" && exec "$PY_ENV/bin/python" service.py) &
  PROCESSOR_PID=$!
fi
for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30; do
  [ "$READY" -eq 0 ] || break
  if ! kill -0 "$PROCESSOR_PID" 2>/dev/null; then
    echo "Dịch vụ xử lý ảnh không chạy được; kiểm tra cổng $IMAGE_PORT." >&2
    exit 1
  fi
  if curl -fsS --max-time 1 "$IMAGE_PROCESSOR_URL/health" >/dev/null 2>&1; then READY=1; break; fi
  sleep 1
done
if [ "$READY" -ne 1 ]; then
  echo "Dịch vụ xử lý ảnh chưa sẵn sàng sau 30 giây." >&2
  exit 1
fi
echo "Dịch vụ xử lý ảnh của db-crawl sẵn sàng trên cổng $IMAGE_PORT."

if [ "${IMAGE_PROCESSOR_WITHOUTBG:-0}" = 1 ] && [ -z "${WITHOUTBG_PROCESSOR_URL:-}" ]; then
  export WITHOUTBG_PROCESSOR_URL="http://127.0.0.1:$WITHOUTBG_PORT"
  if [ "$WITHOUTBG_PORT" = "$IMAGE_PORT" ]; then
    echo "Cổng withoutBG phải khác cổng xử lý ảnh." >&2
    exit 1
  fi
  READY=0
  if curl -fsS --max-time 1 "$WITHOUTBG_PROCESSOR_URL/capabilities" >/dev/null 2>&1; then
    READY=1
    echo "Dùng lại withoutBG tại $WITHOUTBG_PROCESSOR_URL."
  else
    (cd "$IMAGE_DIR" && IMAGE_PROCESSOR_PORT="$WITHOUTBG_PORT" exec "$PY_ENV/bin/python" service.py) &
    WITHOUTBG_PID=$!
  fi
  for _ in 1 2 3 4 5 6 7 8 9 10; do
    [ "$READY" -eq 0 ] || break
    if ! kill -0 "$WITHOUTBG_PID" 2>/dev/null; then break; fi
    if curl -fsS --max-time 1 "$WITHOUTBG_PROCESSOR_URL/health" >/dev/null 2>&1; then READY=1; break; fi
    sleep 1
  done
  if [ "$READY" -ne 1 ]; then
    echo "Dịch vụ withoutBG không sẵn sàng trên cổng $WITHOUTBG_PORT." >&2
    exit 1
  fi
  echo "withoutBG v4 cục bộ sẵn sàng trên cổng $WITHOUTBG_PORT."
fi

start_mip_search
start_openserp

echo "Website: http://localhost:$WEB_PORT"
echo "Nhấn Ctrl+C để dừng."
cd "$VIEWER_DIR"
go run -tags sqlite_fts5 . -host "$WEB_HOST" -port "$WEB_PORT" \
  -dir "$DATA_DIR" -dumps "$ROOT/DUM_MIP" -groups "$DATA_DIR/groups.json"
