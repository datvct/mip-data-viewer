#!/bin/sh
# Chạy website trong container.
# groups.json được giữ trong thư mục data (gắn từ máy chủ) vì mục "Nạp dữ liệu" sửa file này.
# Lần chạy đầu: chép bản groups.json trong code vào data/.
set -e
cd /app/viewer
if [ ! -f data/groups.json ]; then
  cp groups.json data/groups.json
  echo "Đã tạo data/groups.json từ bản trong code"
fi
# Chỉ tin X-Forwarded-For khi đứng sau Caddy (TRUST_PROXY=1, deploy.sh tự đặt khi có DOMAIN).
# Không có proxy mà vẫn tin thì người dùng tự điền header để né giới hạn nhập sai mật khẩu.
set -- -host 0.0.0.0 -port 8765 -dir /app/viewer -dumps /app/DUM_MIP -groups /app/viewer/data/groups.json "$@"
if [ "$TRUST_PROXY" = "1" ]; then set -- "$@" -trust-proxy; fi
exec ./crawl-viewer "$@"
