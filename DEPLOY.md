# Deploy website xem dữ liệu crawl bằng Docker

Máy chủ chỉ cần **Docker**, **Docker Compose v2.20+** và **git**. Để CMS đọc
catalog, dùng PostgreSQL của Compose hoặc một PostgreSQL có sẵn.

## Lần đầu

```bash
git clone <địa-chỉ-repo> db-crawl
cd db-crawl
./deploy.sh
```

Lần đầu deploy tự tạo `.env`, bật PostgreSQL của Compose, tạo mật khẩu
database và mật khẩu quản trị nếu chưa có. Các giá trị được lưu trong `.env`
để dùng lại khi cập nhật. Lấy `ADMIN_PASSWORD` trong file để đăng nhập lần đầu.

Có thể chuẩn bị `.env` từ `.env.example` trước khi chạy nếu dùng tên miền hoặc
hệ thống bên ngoài. Điền `DOMAIN` để bật HTTPS cùng các dịch vụ trong profile
Compose đã chọn. Để xử lý nội dung và ảnh
catalog, điền `CATALOG_N8N_WEBHOOK_URL`, `CATALOG_N8N_TOKEN` và cấu hình
S3/MinIO trỏ tới bucket hiện có. `CATALOG_JOB_TOKEN` dùng khi hệ thống khác
chủ động gọi API khởi chạy catalog.

Chuyển dữ liệu từ máy cũ lên nếu muốn dùng lại dữ liệu đã nạp:

```bash
# chạy trên máy cũ
rsync -avP viewer/data/sites/ user@server:db-crawl/viewer/data/sites/   # db đã nạp (~11 GB)
rsync -avP DUM_MIP/           user@server:db-crawl/DUM_MIP/             # file dump (~6 GB), để nạp lại khi cần
```

Đường dẫn viewer sau khi deploy:

- có tên miền: `https://<DOMAIN>` (Caddy tự lấy chứng chỉ HTTPS; tên miền phải trỏ về IP máy chủ, mở cổng 80 và 443)
- trong mạng LAN (có hay không có tên miền): `http://<IP-máy-chủ>:8765`

Đăng nhập bằng mật khẩu quản trị → menu góc phải → **Đổi mật khẩu** để bật **mật khẩu xem** cho nhân viên.

## Tự chạy sau khi server khởi động lại

Sau lần deploy đầu, Docker tự khởi động lại PostgreSQL, viewer, dịch vụ ảnh
và Caddy nếu đã bật. Viewer đợi PostgreSQL sẵn sàng trước khi mở website.
Trên Linux dùng Docker Engine với systemd, `deploy.sh` tự bật `docker.service`
lúc khởi động máy nếu tài khoản triển khai có quyền. Các container dùng
`restart: unless-stopped`, nên thao tác dừng chủ động được giữ lại.

## Cập nhật code

```bash
./deploy.sh      # git pull + build lại; dữ liệu và mật khẩu giữ nguyên
```

Compose chạy **withoutBG v4** trong dịch vụ riêng và dùng nó làm mặc định cho
chế độ tách nền. Lần xử lý đầu có thể cần tải trọng số. Nếu gặp lỗi, xem
`docker compose logs --tail=100 withoutbg`.

Nếu proxy Go gặp lỗi kết nối, build viewer sẽ thử lấy module từ kho mã nguồn.
Có thể dùng `GO_BUILD_GOPROXY=direct docker compose build viewer` để lấy trực
tiếp từ kho mã nguồn ngay từ đầu. Các phiên bản và checksum vẫn theo `go.sum`.


## PostgreSQL và CMS

Khi profile `catalog-postgres` được bật trong `.env`, Compose chạy PostgreSQL 16
với database và user `catalog`. Viewer tự kết nối qua
`catalog-postgres:5432` và tạo schema `crawl_catalog`, gồm view
`crawl_catalog.cms_products`, ngay khi khởi động.
Lệnh deploy hoàn tất sau khi kiểm tra truy vấn được view này trên PostgreSQL
đi kèm.

- CMS chạy trực tiếp trên cùng máy chủ dùng `127.0.0.1:5433` theo mặc định.
- CMS chạy trong Docker trên cùng máy chủ cần tham gia mạng Compose của
  db-crawl để dùng `catalog-postgres:5432`.
- Với PostgreSQL có sẵn, bỏ `catalog-postgres` khỏi `COMPOSE_PROFILES` và đặt
  `CATALOG_DATABASE_URL` bằng địa chỉ truy cập được từ container viewer.
  Viewer cần quyền tạo hoặc cập nhật schema `crawl_catalog` và các view.
  CMS đọc `crawl_catalog.cms_products` bằng tài khoản có quyền truy cập schema
  và quyền `SELECT` trên view.
- Nếu chỉ chạy viewer với SQLite, đặt `COMPOSE_PROFILES=` và để trống
  `CATALOG_DATABASE_URL`.
- Khi dùng lại volume PostgreSQL cũ, giữ `CATALOG_POSTGRES_PASSWORD` đã dùng
  khi tạo database.

Để kiểm tra database đi kèm sau deploy:

```bash
docker compose exec -T catalog-postgres psql -U catalog -d catalog \
  -c 'SELECT site, count(*) FROM crawl_catalog.cms_products GROUP BY site;'
```

**Chuyển catalog đã xử lý** bằng bản dump PostgreSQL. Tạo dump từ database cũ,
chép file lên server mới rồi khôi phục vào database mới trước khi chạy viewer.

```bash
# Máy cũ, dùng URL PostgreSQL của catalog cũ
pg_dump "$OLD_CATALOG_DATABASE_URL" --format=custom --schema=crawl_catalog \
  --no-owner --no-privileges --file=../catalog.dump

# Server mới, sau khi đã chép catalog.dump lên
./deploy.sh --db-only
docker compose exec -T catalog-postgres pg_restore --no-owner --no-privileges \
  --exit-on-error -U catalog -d catalog < ../catalog.dump
./deploy.sh
```

## Full Site Catalog và n8n

Container viewer cần truy cập được n8n, trang hãng, CDN tài liệu và MinIO
đã cấu hình. API key OpenAI nằm trong credential của n8n.

Khi file [`workflows/n8n-full-site-catalog.json`](workflows/n8n-full-site-catalog.json)
thay đổi, cập nhật workflow **Full Site Catalog** trên n8n server và publish
phiên bản mới. Kiểm tra credential OpenAI ở node **Soạn nội dung OpenAI**. Webhook **Nhận sản phẩm** dùng Header Auth `X-Catalog-Token` với giá trị
`CATALOG_N8N_TOKEN`. Giữ nguyên Production URL của webhook nếu cập nhật workflow
hiện tại. Nếu URL thay đổi, sửa `CATALOG_N8N_WEBHOOK_URL` trong `.env` rồi chạy
lại `./deploy.sh`.

Sau deploy, chọn một sản phẩm trong **Xem trước catalog**, bấm **Biên tập nội
dung**, rồi mở **Tài liệu đính kèm** để kiểm tra các link đã lưu.

## Lệnh hay dùng

Để **Nguồn hãng → Tra cứu trong ứng dụng** và quét theo lô lấy kết quả
Google trước, lấy khóa từ [Serper](https://serper.dev/) và đặt
`SERPER_API_KEY` trong `.env` của máy chủ. Chạy lại `./run-local.sh` ở local
hoặc `./deploy.sh` ở production để nạp cấu hình. Mỗi truy vấn mới qua Serper
dùng một lượt tìm kiếm của tài khoản.

Cả tab **Nguồn hãng** và nút **Tìm lại nguồn** ở trang quét theo lô dùng cùng
cấu hình. Nếu đã chạy OpenSERP, đặt `OPENSERP_URL` thành địa chỉ dịch vụ mà viewer có
thể truy cập, ví dụ `http://127.0.0.1:7000` cho local. Viewer dùng API
Google Search của OpenSERP và ưu tiên liên kết nguồn trực tiếp.

Viewer thử các dịch vụ đã cấu hình theo thứ tự Serper rồi OpenSERP.
Nếu chưa có trang phù hợp, app tiếp tục qua SearXNG và website hãng.
Đặt `SEARXNG_URL` trong
`.env` thành địa chỉ SearXNG mà
container viewer truy cập được. Khi chạy local, mặc định là
`http://127.0.0.1:8888`. Các nút mở Google trong trình duyệt vẫn dùng được
khi SearXNG chưa chạy hoặc đang gặp CAPTCHA. Có thể dán trực tiếp link trang
sản phẩm vào tab **Nguồn hãng** để đọc tài liệu trên trang đó.

<<<<<<< HEAD
Nếu đã thiết lập `npm run dev:search` trong MIP, thêm
`MIP_SEARCH_DIR=/duong/dan/den/mip` vào `.env` của db-crawl. Khi chạy
`./run-local.sh`, viewer sẽ dùng lại SearXNG ở cổng `8888` hoặc khởi động
SearXNG từ MIP nếu cổng đó chưa có dịch vụ. Có thể đặt `SEARXNG_URL` để
dùng một máy chủ tìm kiếm khác.

Viewer đọc HTML trước rồi dùng Playwright + Chromium để mở các mục tài
liệu nếu HTML chưa có link khớp mã thiết bị. Dockerfile cài Chromium khi
build image viewer. Để cài Chromium cho môi trường chạy local:

```bash
cd viewer/manufacturer-browser
npm ci
npx playwright install --only-shell chromium
```
=======
Viewer dùng Trafilatura để trích nội dung từ HTML và dùng Crawl4AI với
Chromium khi cần chạy JavaScript hoặc mở các mục tài liệu trên trang.
Hai trình đọc chạy trên máy đang chạy viewer và dùng chung cho tra cứu từng
sản phẩm và quét theo lô. `./run-local.sh` tự cài thư viện và Chromium vào
môi trường local. Dockerfile cài chúng khi build image viewer.
>>>>>>> minhdev

```bash
docker compose logs -f viewer                                   # xem log
docker compose restart viewer                                   # khởi động lại
docker compose exec -it viewer ./crawl-viewer password admin    # đặt lại mật khẩu quản trị (khi quên)
docker compose exec -it viewer ./crawl-viewer password viewer   # đặt mật khẩu xem
docker compose down                                             # dừng hẳn
```

## Dữ liệu nằm ở đâu

| Trên máy chủ | Nội dung |
|---|---|
| `viewer/data/sites/*.db` | dữ liệu đã nạp, website đọc từ đây |
| `viewer/data/manufacturer.db` | kết quả tra cứu và quét nguồn hãng |
| `viewer/data/groups.json` | nhóm ngành đang dùng (mục Nạp dữ liệu sửa file này) |
| `viewer/data/users.json`, `.session-secret` | mật khẩu (đã băm) và khoá đăng nhập |
| volume `catalog_postgres_data` | catalog đã xử lý và các view cho CMS khi dùng PostgreSQL đi kèm |
| `DUM_MIP/<site>/` | file dump; dump tải lên ở mục Nạp dữ liệu cũng lưu vào đây |

Sao lưu `viewer/data/`, dump PostgreSQL của schema `crawl_catalog` và
`DUM_MIP/` nếu muốn nạp lại từ dữ liệu gốc. Giữ các object ảnh trong bucket
để các URL đã lưu vẫn truy cập được.

**Lưu ý về nhóm ngành:** lần chạy đầu, `viewer/groups.json` trong code được chép sang `viewer/data/groups.json`, từ đó website dùng bản trong `data/`. Nếu sửa `viewer/groups.json` trong code và muốn áp dụng lên máy chủ: chép đè `viewer/data/groups.json` rồi `docker compose restart viewer`.

## Dung lượng

Cần trống ít nhất ~25 GB: ~11 GB db, ~6 GB dump, cộng chỗ để nạp dump mới (mục Nạp dữ liệu tự kiểm tra và báo nếu thiếu chỗ).
