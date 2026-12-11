# Deploy website xem dữ liệu crawl bằng Docker

Máy chủ chỉ cần cài **Docker** (có sẵn `docker compose`) và **git**. Không cần cài Go hay Python.

## Lần đầu

```bash
git clone <địa-chỉ-repo> db-crawl
cd db-crawl
cp .env.example .env        # sửa .env: điền DOMAIN nếu có tên miền (để trống = dùng trong mạng LAN)
```

Chuyển dữ liệu từ máy cũ lên (dữ liệu không nằm trong git):

```bash
# chạy trên máy cũ
rsync -avP viewer/data/sites/ user@server:db-crawl/viewer/data/sites/   # db đã nạp (~11 GB)
rsync -avP DUM_MIP/           user@server:db-crawl/DUM_MIP/             # file dump (~6 GB), để nạp lại khi cần
```

Rồi trên máy chủ:

```bash
./deploy.sh
```

Lần đầu script hỏi **mật khẩu quản trị**. Xong thì mở:

- có tên miền: `https://<DOMAIN>` (Caddy tự lấy chứng chỉ HTTPS; tên miền phải trỏ về IP máy chủ, mở cổng 80 và 443)
- trong mạng LAN (có hay không có tên miền): `http://<IP-máy-chủ>:8765`

Đăng nhập bằng mật khẩu quản trị → menu góc phải → **Đổi mật khẩu** để bật **mật khẩu xem** cho nhân viên.

## Cập nhật code

```bash
./deploy.sh      # git pull + build lại; dữ liệu và mật khẩu giữ nguyên
```

Compose chạy **withoutBG v4** trong dịch vụ riêng và dùng nó làm mặc định cho chế
độ tách nền. Lần build chưa có cache cần kết nối Hugging Face để tải và kiểm
tra model CPU. Trọng số nằm trong image Docker. Khi khởi động, dịch vụ nạp
model ở chế độ offline và chỉ báo healthy sau khi nạp thành công. Nếu build
hoặc khởi động gặp lỗi, kiểm tra mạng, dung lượng đĩa, RAM và log
`docker compose logs --tail=100 withoutbg`.

Nếu proxy Go gặp lỗi kết nối, build viewer sẽ thử lấy module từ kho mã nguồn.
Có thể dùng `GO_BUILD_GOPROXY=direct docker compose build viewer` để lấy trực
tiếp từ kho mã nguồn ngay từ đầu. Các phiên bản và checksum vẫn theo `go.sum`.


## Catalog và n8n

`./deploy.sh` cập nhật viewer, gồm phần kiểm tra link tài liệu hãng và nút tải PDF.
Container viewer cần truy cập được trang hãng và CDN lưu tài liệu qua HTTP(S).
Đặt `CATALOG_DATABASE_URL` trong `.env` bằng địa chỉ PostgreSQL mà container
viewer truy cập được. Nếu dùng dịch vụ PostgreSQL của Compose, dùng host
`catalog-postgres:5432` trong URL và chạy `COMPOSE_PROFILES=catalog-postgres ./deploy.sh`.

Khi file [`workflows/n8n-full-site-catalog.json`](workflows/n8n-full-site-catalog.json)
thay đổi, cập nhật workflow **Full Site Catalog** trên n8n server và publish
phiên bản mới. Kiểm tra credential OpenAI ở hai node tìm tài liệu và soạn nội
dung. Webhook **Nhận sản phẩm** dùng Header Auth `X-Catalog-Token` với giá trị
`CATALOG_N8N_TOKEN`. Giữ nguyên Production URL của webhook nếu cập nhật workflow
hiện tại. Nếu URL thay đổi, sửa `CATALOG_N8N_WEBHOOK_URL` trong `.env` rồi chạy
lại `./deploy.sh`.

Sau deploy, chọn một sản phẩm trong **Xem trước catalog**, bấm **Tìm tài liệu
hãng và biên tập**, rồi thử tải PDF trong **Tài liệu đính kèm**. Bước kiểm tra
link chạy khi viewer xử lý nội dung của sản phẩm.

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

Viewer dùng Trafilatura để trích nội dung từ HTML và dùng Crawl4AI với
Chromium khi cần chạy JavaScript hoặc mở các mục tài liệu trên trang.
Hai trình đọc chạy trên máy đang chạy viewer và dùng chung cho tra cứu từng
sản phẩm và quét theo lô. `./run-local.sh` tự cài thư viện và Chromium vào
môi trường local. Dockerfile cài chúng khi build image viewer.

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
| `viewer/data/groups.json` | nhóm ngành đang dùng (mục Nạp dữ liệu sửa file này) |
| `viewer/data/users.json`, `.session-secret` | mật khẩu (đã băm) và khoá đăng nhập |
| `DUM_MIP/<site>/` | file dump; dump tải lên ở mục Nạp dữ liệu cũng lưu vào đây |

Sao lưu: chép `viewer/data/` (và `DUM_MIP/` nếu muốn nạp lại được).

**Lưu ý về nhóm ngành:** lần chạy đầu, `viewer/groups.json` trong code được chép sang `viewer/data/groups.json`, từ đó website dùng bản trong `data/`. Nếu sửa `viewer/groups.json` trong code và muốn áp dụng lên máy chủ: chép đè `viewer/data/groups.json` rồi `docker compose restart viewer`.

## Dung lượng

Cần trống ít nhất ~25 GB: ~11 GB db, ~6 GB dump, cộng chỗ để nạp dump mới (mục Nạp dữ liệu tự kiểm tra và báo nếu thiếu chỗ).
