#!/bin/sh
# Deploy / cập nhật website xem dữ liệu crawl bằng Docker.
#   Lần đầu:      ./deploy.sh          (hỏi mật khẩu quản trị nếu chưa có)
#   Cập nhật:     ./deploy.sh          (git pull + build lại; dữ liệu và mật khẩu giữ nguyên)
#   Xem log:      docker compose logs -f viewer
#   Đổi mật khẩu: docker compose exec -it viewer ./crawl-viewer password admin|viewer
set -e
cd "$(dirname "$0")"

command -v docker >/dev/null || { echo "Chưa cài Docker: https://docs.docker.com/engine/install/"; exit 1; }
docker compose version >/dev/null || { echo "Chưa có Docker Compose v2."; exit 1; }

if [ -d .git ] && git remote | grep -q .; then
  echo "== Lấy code mới"
  git pull --ff-only
fi

mkdir -p viewer/data/sites DUM_MIP
if [ ! -f .env ]; then
  (umask 077; cp .env.example .env)
fi
docker compose config --quiet
if docker compose config --services | grep -qx catalog-postgres; then
  if ! docker compose config --environment | grep -Eq '^CATALOG_POSTGRES_PASSWORD=.+'; then
    echo "Điền CATALOG_POSTGRES_PASSWORD trong .env để khởi động PostgreSQL của catalog." >&2
    exit 1
  fi
fi

# đọc .env (chỉ các dòng KEY=VALUE)
DOMAIN=$(grep -E '^DOMAIN=' .env | tail -1 | cut -d= -f2- | sed -E 's#^https?://##; s#/+$##')
export DOMAIN   # bỏ https:// nếu lỡ điền
ADMIN_PASSWORD=$(grep -E '^ADMIN_PASSWORD=' .env | tail -1 | cut -d= -f2-)
PORT=${PORT:-$(grep -E '^PORT=' .env | tail -1 | cut -d= -f2-)}
PORT=${PORT:-8765}
export PORT

if [ ! -f viewer/data/users.json ] && [ -z "$ADMIN_PASSWORD" ]; then
  echo "== Chưa có mật khẩu quản trị. Nhập mật khẩu (ít nhất 8 ký tự):"
  stty -echo 2>/dev/null || true; read -r ADMIN_PASSWORD; stty echo 2>/dev/null || true; echo
  [ ${#ADMIN_PASSWORD} -ge 8 ] || { echo "Mật khẩu quá ngắn"; exit 1; }
  export ADMIN_PASSWORD
fi

if [ -n "$DOMAIN" ]; then
  echo "== Chạy với HTTPS tại https://$DOMAIN"
  BIND=127.0.0.1 VIEWER_PORT=8764 TRUST_PROXY=1 docker compose --profile https up -d --build --wait --wait-timeout 300
else
  echo "== Chạy không có tên miền (mạng LAN)"
  VIEWER_PORT="${VIEWER_PORT:-$PORT}" docker compose up -d --build --wait --wait-timeout 300
fi

n=$(ls viewer/data/sites/*.db 2>/dev/null | wc -l | tr -d ' ')
echo
if [ -n "$DOMAIN" ]; then echo "Xong. Website: https://$DOMAIN  (trong mạng LAN: http://<IP-máy-chủ>:$PORT)"; else echo "Xong. Website: http://<IP-máy-chủ>:${VIEWER_PORT:-$PORT}"; fi
echo "Đang có $n website đã nạp dữ liệu."
if [ "$n" = "0" ]; then echo "Chưa có dữ liệu: copy viewer/data/sites/*.db từ máy cũ lên, hoặc tải dump lên ở mục Nạp dữ liệu."; fi
if [ -n "${CATALOG_N8N_WEBHOOK_URL:-}" ] || grep -Eq "^CATALOG_N8N_WEBHOOK_URL=[[:space:]]*['\"]?https?://" .env; then
  echo "Catalog n8n: cập nhật và publish workflow Full Site Catalog trên máy chủ n8n khi file workflow thay đổi. Xem DEPLOY.md."
fi
echo "Đặt mật khẩu xem cho nhân viên: đăng nhập quản trị → menu góc phải → Đổi mật khẩu."
