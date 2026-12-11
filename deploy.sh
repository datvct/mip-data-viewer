#!/bin/sh
# Deploy / cập nhật website xem dữ liệu crawl bằng Docker.
#   Lần đầu:      ./deploy.sh          (tự chuẩn bị PostgreSQL và mật khẩu ban đầu)
#   Cập nhật:     ./deploy.sh          (git pull + build lại; dữ liệu và mật khẩu giữ nguyên)
#   Khôi phục:    ./deploy.sh --db-only (khởi động PostgreSQL trước khi nạp dump)
#   Xem log:      docker compose logs -f viewer
#   Đổi mật khẩu: docker compose exec -it viewer ./crawl-viewer password admin|viewer
set -e
cd "$(dirname "$0")"

case "$#:${1:-}" in
  0:|1:--db-only) ;;
  *) echo "Cách dùng: ./deploy.sh [--db-only]" >&2; exit 2 ;;
esac

enable_local_docker() {
  [ "$(uname -s)" = Linux ] && command -v systemctl >/dev/null || return 0
  engine_host=${DOCKER_HOST:-}
  if [ -n "${DOCKER_CONTEXT:-}" ] || [ -z "$engine_host" ]; then
    engine_host=$(docker context inspect --format '{{.Endpoints.docker.Host}}' 2>/dev/null) || return 0
  fi
  case "$engine_host" in
    unix:///var/run/docker.sock|unix:///run/docker.sock) ;;
    *) return 0 ;;
  esac
  docker_service=$(systemctl is-enabled docker.service 2>/dev/null || true)
  case "$docker_service" in
    enabled) systemctl is-active --quiet docker.service && return 0 ;;
    disabled|enabled-runtime) ;;
    *) return 0 ;;
  esac
  if [ "$(id -u)" -eq 0 ]; then
    systemctl enable --now docker.service && return 0
  elif command -v sudo >/dev/null && sudo -n systemctl enable --now docker.service; then
    return 0
  fi
  echo "Chưa bật được Docker lúc khởi động máy. Quản trị viên có thể chạy: sudo systemctl enable --now docker.service" >&2
}

command -v docker >/dev/null || { echo "Chưa cài Docker: https://docs.docker.com/engine/install/"; exit 1; }
docker compose version >/dev/null || { echo "Chưa có Docker Compose v2."; exit 1; }
enable_local_docker
docker info >/dev/null 2>&1 || { echo "Chưa kết nối được Docker daemon." >&2; exit 1; }

if [ -d .git ] && git remote | grep -q .; then
  echo "== Lấy code mới"
  git pull --ff-only
fi

mkdir -p viewer/data/sites DUM_MIP
if ! (umask 077; mkdir .deploy-env.lock); then
  echo "Đang có lượt chuẩn bị .env. Kiểm tra .deploy-env.lock nếu lượt trước đã dừng." >&2
  exit 1
fi
release_config_lock() {
  for file in .deploy-env.lock/settings .deploy-env.lock/env; do
    if [ -f "$file" ]; then unlink "$file"; fi
  done
  rmdir .deploy-env.lock
}
trap release_config_lock EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [ ! -f .env ]; then
  (umask 077; cp .env.example .env)
fi

# Để Compose đọc cú pháp .env, kể cả giá trị có dấu nháy và ký tự đặc biệt.
[ -n "${CATALOG_POSTGRES_PASSWORD:-}" ] || unset CATALOG_POSTGRES_PASSWORD
[ -n "${ADMIN_PASSWORD:-}" ] || unset ADMIN_PASSWORD
compose_environment=$(docker compose config --environment)
compose_value() {
  printf '%s\n' "$compose_environment" | awk -v key="$1=" 'index($0, key) == 1 { print substr($0, length(key) + 1); exit }'
}

generate_password() {
  password=$(od -An -N32 -tx1 /dev/urandom | tr -d '[:space:]')
  [ "${#password}" -eq 64 ] || { echo "Không tạo được mật khẩu." >&2; return 1; }
  printf '%s' "$password"
}

new_settings=
if [ -z "$(compose_value CATALOG_DATABASE_URL)" ] &&
   ! printf '%s\n' "$compose_environment" | grep -q '^COMPOSE_PROFILES='; then
  export COMPOSE_PROFILES=catalog-postgres
  new_settings="COMPOSE_PROFILES=$COMPOSE_PROFILES
"
fi

services=$(docker compose config --services)
bundled_postgres=false
if printf '%s\n' "$services" | grep -qx catalog-postgres; then
  bundled_postgres=true
  if [ -z "$(compose_value CATALOG_POSTGRES_PASSWORD)" ]; then
    project=$(docker compose config --format json | awk -F '"' '/^  "name":/ { print $4; exit }')
    [ -n "$project" ] || { echo "Không xác định được tên project Compose." >&2; exit 1; }
    volume="${project}_catalog_postgres_data"
    volumes=$(docker volume ls --quiet --filter "name=$volume")
    if printf '%s\n' "$volumes" | grep -Fxq "$volume"; then
      echo "Volume PostgreSQL đã tồn tại. Hãy điền lại CATALOG_POSTGRES_PASSWORD của database này trong .env." >&2
      exit 1
    fi
    CATALOG_POSTGRES_PASSWORD=$(generate_password)
    export CATALOG_POSTGRES_PASSWORD
    new_settings="${new_settings}CATALOG_POSTGRES_PASSWORD=$CATALOG_POSTGRES_PASSWORD
"
    echo "== Đã tạo mật khẩu PostgreSQL, lưu trong .env"
  fi
fi

if [ "${1:-}" = --db-only ]; then
  if [ "$bundled_postgres" != true ]; then
    echo "Chế độ --db-only dùng PostgreSQL của Compose. Kiểm tra COMPOSE_PROFILES trong .env." >&2
    exit 1
  fi
elif [ ! -f viewer/data/users.json ] && [ -z "$(compose_value ADMIN_PASSWORD)" ]; then
  ADMIN_PASSWORD=$(generate_password)
  export ADMIN_PASSWORD
  new_settings="${new_settings}ADMIN_PASSWORD=$ADMIN_PASSWORD
"
  echo "== Đã tạo mật khẩu quản trị, lưu trong .env"
fi

if [ -n "$new_settings" ]; then
  # Keep only one value per generated setting and publish the new file atomically.
  (umask 077
    printf '%s' "$new_settings" > .deploy-env.lock/settings
    awk '
    NR == FNR { key = substr($0, 1, index($0, "=") - 1); generated[key] = $0; next }
    {
      key = $0
      sub(/^[[:space:]]*(export[[:space:]]+)?/, "", key)
      sub(/[[:space:]]*=.*/, "", key)
      if (!(key in generated) || index($0, "=") == 0) print
    }
    END {
      print "\n# Cấu hình tự tạo bởi deploy.sh"
      for (key in generated) print generated[key]
    }
    ' .deploy-env.lock/settings .env > .deploy-env.lock/env
  )
  mv .deploy-env.lock/env .env
fi
release_config_lock
trap - EXIT INT TERM

if [ "${1:-}" = --db-only ]; then
  docker compose up -d --wait --wait-timeout 300 catalog-postgres
  exit 0
fi

DOMAIN=$(compose_value DOMAIN | sed -E 's#^https?://##; s#/+$##')
export DOMAIN
PORT=$(compose_value PORT)
PORT=${PORT:-8765}
export PORT

if [ -n "$DOMAIN" ]; then
  echo "== Chạy với HTTPS tại https://$DOMAIN"
  # A --profile flag overrides the profiles from COMPOSE_PROFILES.
  active_profiles=${COMPOSE_PROFILES-$(compose_value COMPOSE_PROFILES)}
  case ",$active_profiles," in
    *,https,*) ;;
    *) active_profiles="${active_profiles:+$active_profiles,}https" ;;
  esac
  COMPOSE_PROFILES="$active_profiles" BIND=127.0.0.1 VIEWER_PORT=8764 TRUST_PROXY=1 \
    docker compose up -d --build --wait --wait-timeout 300
else
  echo "== Chạy không có tên miền (mạng LAN)"
  VIEWER_PORT="${VIEWER_PORT:-$PORT}" docker compose up -d --build --wait --wait-timeout 300
fi
if [ "$bundled_postgres" = true ]; then
  docker compose exec -T catalog-postgres psql -X -q -v ON_ERROR_STOP=1 -U catalog -d catalog \
    -c 'SELECT 1 FROM crawl_catalog.cms_products LIMIT 0;' >/dev/null
  echo "PostgreSQL sẵn sàng. CMS đọc crawl_catalog.cms_products."
fi

n=$(ls viewer/data/sites/*.db 2>/dev/null | wc -l | tr -d ' ')
echo
if [ -n "$DOMAIN" ]; then echo "Xong. Website: https://$DOMAIN  (trong mạng LAN: http://<IP-máy-chủ>:$PORT)"; else echo "Xong. Website: http://<IP-máy-chủ>:${VIEWER_PORT:-$PORT}"; fi
echo "Đang có $n website đã nạp dữ liệu."
if [ "$n" = "0" ]; then echo "Chưa có dữ liệu: copy viewer/data/sites/*.db từ máy cũ lên, hoặc tải dump lên ở mục Nạp dữ liệu."; fi
if [ -n "$(compose_value CATALOG_N8N_WEBHOOK_URL)" ]; then
  echo "Catalog n8n: cập nhật và publish workflow Full Site Catalog trên máy chủ n8n khi file workflow thay đổi. Xem DEPLOY.md."
fi
echo "Đặt mật khẩu xem cho nhân viên: đăng nhập quản trị → menu góc phải → Đổi mật khẩu."
