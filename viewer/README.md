# Website xem dữ liệu crawl

Website này dùng để xem toàn bộ dữ liệu đã cào trong `DUM_MIP/`, theo **nhóm ngành → website → sản phẩm**. Người xem không cần biết code: chỉ cần bấm chọn, tìm kiếm và mở từng sản phẩm.

## Chạy website

```bash
cd viewer
./crawl-viewer                  # mở http://localhost:8765
./crawl-viewer -host 0.0.0.0    # cho đồng nghiệp cùng mạng LAN mở bằng http://<IP-máy-này>:8765
```

### Chạy website kèm xử lý ảnh

Khi phát triển hoặc thử xử lý ảnh, chạy một lệnh ở thư mục gốc dự án:

```bash
./run-local.sh
```

Script tự tạo môi trường Python cục bộ cho `image-processor/`, cài OpenCV nếu cần,
rồi chạy mã xử lý ảnh của repo này và website Go trong cùng terminal. Mở `http://localhost:8765`,
đăng nhập và chọn **Xử lí ảnh sản phẩm** ở thanh bên. Nhấn `Ctrl+C` để dừng cả hai.
Lần chạy đầu cần kết nối mạng để cài OpenCV. Có thể đổi cổng bằng
`WEB_PORT=8766 IMAGE_PROCESSOR_PORT=8790 ./run-local.sh`. Dữ liệu website mặc định
được lưu như trước trong `viewer/`; để thử bằng dữ liệu tạm, đặt
`VIEWER_DATA_DIR=/tmp/crawl-viewer-dev`.

Giao diện nhúng hỗ trợ xóa watermark, tách nền trắng hoặc
trong suốt, kết hợp xóa watermark rồi tách nền; xử lý một ảnh hoặc một lô ảnh cục bộ,
tải ảnh từ URL công khai, xem vùng nghi còn watermark, tô mask thủ công và dùng template
logo trong batch. Tab **Theo website** cho tài khoản quản trị chọn một website đã nạp dữ liệu
và chạy một lần để xử lý ảnh chính của các sản phẩm thuộc website đó. Giữ tab trình duyệt mở.
Có thể chuyển giữa **Xử lý ảnh sản phẩm** và **Tiến độ catalog**. Trang catalog hiển thị thêm
tiến độ batch ảnh đã mở cho website đang chọn.
Viewer ưu tiên tải URL ảnh đã lưu trong bản ghi. Nếu cột ảnh chính trỏ tới `/media/…`,
viewer tìm URL gốc trong danh sách ảnh của sản phẩm và ưu tiên ảnh trùng tên file.
Khi chạy lại, hệ thống bỏ qua các ảnh đã lưu. Ảnh chỉ được lưu lên MinIO nếu bộ xử lý trả về kết quả
đã qua kiểm tra residue; ảnh cần xem lại hoặc không nhận diện được sẽ không được đánh dấu
đã xử lý. URL kết quả được ghi vào cột `content.processed_image_url` của chính dòng sản phẩm
trong `viewer/data/sites/<site>.db`. Cột `image` vẫn lưu đường dẫn ảnh gốc. Khi nạp lại website,
trình nhập giữ kết quả của sản phẩm có cùng mã bản ghi, URL trang và ảnh gốc. Các kết quả từ
`viewer/data/processed-images.db` được chép vào dòng tương ứng khi viewer khởi động.

Phần lưu kết quả cần `STORAGE_DRIVER=s3`, `S3_ENDPOINT`, `S3_PUBLIC_URL`, `S3_BUCKET`,
`S3_ACCESS_KEY`, `S3_SECRET_KEY` và `S3_REGION` trong `.env`. Bucket phải tồn tại.
`S3_PUBLIC_URL` là URL gốc dùng để tạo liên kết, còn quyền đọc do MinIO cấp.
Prefix lưu ảnh lấy từ `S3_PREFIX`.
`./run-local.sh` nạp cấu hình này tự động; Docker Compose truyền các biến MinIO vào viewer.
Với bucket private, đăng nhập viewer rồi mở **Ảnh đã xử lý → Xem ảnh** trong chi tiết
sản phẩm. Viewer đọc file bằng quyền MinIO của backend. Với website mới, phục vụ ảnh
qua backend hoặc cấp quyền đọc công khai giới hạn ở prefix ảnh định xuất bản.

OpenCV có sẵn khi chạy `./run-local.sh`. Chạy
`IMAGE_PROCESSOR_WITHOUTBG=1 ./run-local.sh` để dùng withoutBG v4 làm mặc định
qua tiến trình riêng ở cổng `8791`; lần đầu có thể cần cài gói và tải model.
Có thể chọn OpenCV trong giao diện hoặc đổi cổng bằng `WITHOUTBG_PROCESSOR_PORT`.
Nếu đã có dịch vụ withoutBG cục bộ, đặt `WITHOUTBG_PROCESSOR_URL` để dùng lại.
LaMa watermark
cần cài theo `image-processor/README-standalone.md` hoặc chạy IOPaint riêng.

### Dịch vụ xử lý ảnh

`image-processor/` chạy bằng Python và phụ trách thuật toán, các engine, kiểm tra
watermark còn sót và định dạng ảnh đầu ra. `service.py` công bố các engine cho
giao diện qua `GET /capabilities`. Phần xử lý ảnh sử dụng `POST /inpaint` và
`POST /background`. Viewer gọi các endpoint này qua
`viewer/internal/imageprocessor`. Viewer tải ảnh nguồn, áp dụng quyền truy cập,
lưu ảnh đạt kiểm tra lên MinIO và ghi URL vào dòng sản phẩm. n8n điều phối catalog
qua API của viewer.

Khi chỉnh thuật toán hoặc model, cập nhật `image-processor/`. Nếu thêm một
engine cần xuất hiện trên web, khai báo lựa chọn trong `CAPABILITIES` ở
`service.py`. Giữ hợp đồng HTTP tương thích để viewer dùng được bản mới.

`./run-local.sh` chạy cả viewer và Python trong một terminal. Để chỉ chạy
dịch vụ Python khi kiểm tra API xử lý ảnh, dùng `./run-local.sh --processor-only`.
Docker Compose build dịch vụ từ cùng thư mục `image-processor/`. Cập nhật riêng service bằng
`docker compose up -d --build --no-deps image-processor`.

### Tạo catalog sản phẩm bằng n8n

Hàng đợi chuẩn hóa nội dung và xử lý ảnh lấy các dòng sản phẩm đang hiển thị
trong viewer (`kind=product`). Tin tức, bài viết và trang danh mục vẫn được lưu
trong dữ liệu nguồn để tra cứu.

Import `workflows/n8n-full-site-catalog.json` vào n8n. Tạo credential **Header Auth**
cho node **Nhận sản phẩm** với tên header `X-Catalog-Token` và một token riêng.
Gắn credential **OpenAI API** cho **Tìm tài liệu chính hãng** và **Soạn nội dung OpenAI**, publish workflow rồi điền
`CATALOG_N8N_WEBHOOK_URL` bằng **Production URL** và `CATALOG_N8N_TOKEN` bằng token
đó trong `.env`. Khởi động lại viewer để nạp cấu hình.

Để bấm chạy từ n8n, đặt thêm `CATALOG_JOB_TOKEN` trong `.env`. Mở **Cấu hình website**
và điền URL viewer mà n8n truy cập được cùng mã website đã nạp. Gắn credential
**Header Auth** vào node **Khởi chạy nội dung và ảnh** với tên `Authorization`
và giá trị `Bearer <CATALOG_JOB_TOKEN>`. Chạy từ node **Chạy toàn website** và
mở link ở **Kết quả khởi chạy** để theo dõi hai hàng đợi. Lượt khởi chạy nhận
HTTP 202 ngay khi viewer đã đưa công việc vào hàng đợi.

Hàng đợi ảnh catalog dùng **Tự động (OpenCV + LaMa)**. Ảnh gốc đã qua kiểm tra
mà không cần chỉnh được lưu dưới dạng WebP để có URL xuất sang website.
Với ảnh từng có trạng thái **Không nhận diện dấu**, dùng nút
**Kiểm tra lại ảnh chưa lưu** trong thẻ ảnh của catalog.

Để bắt đầu từ viewer, mở **Tiến độ catalog**, chọn website và bấm **Xử lý dữ liệu**.
Viewer gửi webhook n8n ở nền ngay sau khi nhận yêu cầu. Bạn có thể rời trang
trong lúc nội dung và ảnh đang xử lý. Nút này dùng phiên quản trị của viewer
và chỉ cần cấu hình webhook ở chiều viewer gọi n8n.
Viewer gom tối đa 5 sản phẩm vào mỗi webhook và chờ kết quả lô trước khi gửi lô tiếp.
n8n đưa sản phẩm vào **Lặp theo lô nội dung**, tìm nguồn hãng rồi biên tập song song tối đa
3 sản phẩm mỗi vòng rồi trả cả lô qua cổng **done**. Viewer ghép bản nháp
theo mã tác vụ và ghi các kết quả nhận được trong cùng một giao dịch. Dịch vụ ảnh chạy nền
song song. Với lô 5, luồng bình thường dùng 200 lượt gọi webhook cho 1.000 sản
phẩm đang chờ và 400 lượt cho 2.000 sản phẩm. Mỗi sản phẩm có lượt tìm nguồn và
lượt biên tập riêng. Nếu tra cứu lỗi hoặc thiếu tài liệu đủ căn cứ, lượt biên tập
dùng JSON ban đầu. Viewer mặc định nghỉ 500 ms giữa các lô.

Khi dump MIP có kết quả tra cứu trong `ManufacturerLookup.sources`, viewer
ghép chúng theo `Content.id` và gửi tối đa 4 URL mỗi sản phẩm. Nếu đã map link
trong n8n, truyền `manufacturer_candidate_urls` ở mỗi phần tử `items` hoặc
bên trong `product`. Mảng nhận chuỗi URL HTTPS hoặc object có trường `url`.
Workflow ưu tiên mở các URL này để kiểm tra hãng và model, rồi tìm thêm khi
nguồn chưa đủ. Node tra cứu gửi thêm tối đa 2 link tài liệu crawl sau khi bỏ
trùng, dùng ngữ cảnh web thấp và giới hạn 5 lượt công cụ nếu có ít nhất 2 URL
gợi ý, hoặc 6 lượt khi thiếu link. Xem `body.usage.input_tokens` và
`body.usage.output_tokens` của node **Tìm tài liệu chính hãng** để đo chi phí.
Link đã xác minh được lưu trong **Nguồn tham khảo** và **Tài liệu**
của sản phẩm. Khi thiếu file hãng, workflow có thể tìm tối đa hai PDF đúng hãng
và model trên website nhà phân phối, đại lý hoặc kho tài liệu. Viewer kiểm tra
file còn tải được rồi thêm vào **Tài liệu**. Link từ dữ liệu crawl tiếp tục làm
nguồn dự phòng.

Các link đã lưu từ **Nguồn hãng → Tra cứu trong ứng dụng** hoặc từ lượt quét
nguồn hãng cũng được đưa vào danh sách gợi ý khi chạy Full Site Catalog cho
sản phẩm tương ứng. Ưu tiên trang sản phẩm và PDF đã tìm được. Để cập nhật
sản phẩm đã xử lý, dùng **Tìm tài liệu hãng và biên tập** trong **Xem trước catalog**.

Trong **Xem trước catalog**, mở sản phẩm đã có trong catalog rồi dùng nút
**Tìm tài liệu hãng và biên tập** để cập nhật riêng nội dung của sản phẩm đó.

Node **Soạn nội dung OpenAI** mặc định dùng `gpt-6-luna`, đặt `reasoning.effort`
là `none` và giới hạn 6.000 token đầu ra. Mỗi lượt nhận mô tả, toàn bộ thông số
và văn bản theo thứ tự trang nguồn nếu có để đối chiếu tên nhóm và ngữ cảnh.
Mô tả được viết gọn theo lượng dữ kiện. Xem `body.usage.input_tokens` và
`body.usage.output_tokens` trong output của node để đối chiếu chi phí.

`job_id` là ID hàng đợi, ví dụ `"1"`, `"2"`, `"3"`. Viewer gửi theo thứ tự ID
và giữ lại ID cũ khi thử lại. Một lượt mới có thể bỏ qua ID của sản phẩm đã xong.
Publish lại workflow trước khi khởi động viewer mới để webhook nhận được ID dạng số.

`CATALOG_N8N_BATCH_SIZE` nhận giá trị từ 1 đến 5. Import và publish workflow
mới để dùng lô nhiều sản phẩm. Đặt `1` nếu vẫn dùng workflow một sản phẩm hoặc
gặp giới hạn thấp từ nhà cung cấp AI. Dùng `CATALOG_N8N_BATCH_INTERVAL_MS`
để điều chỉnh khoảng nghỉ giữa các lô.

Workflow xem trước `workflows/n8n-product-content.json` nhận một sản phẩm qua
POST JSON. Gắn **Header Auth** cho node **Nhận sản phẩm thử**. Payload mẫu
là `{"title":"Cảm biến A1","sku":"A1","description":"Cảm biến 24 V"}`. Bạn có
thể gửi thêm thông số, `source_body` (văn bản theo thứ tự trang) và
`processed_image_url` để nhận lại cùng bản nháp.
Phản hồi xem trước cũng trả `usage` của OpenAI để kiểm tra token cho một sản phẩm.

Để hệ thống khác khởi chạy tự động, đặt `CATALOG_JOB_TOKEN` riêng trong `.env`
và gửi request từ server hoặc terminal:

```bash
curl -fsS -X POST http://127.0.0.1:8765/api/jobs/catalog \
  -H "Authorization: Bearer $CATALOG_JOB_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"site":"lidinco.com"}'
```

Request nhận HTTP 202 cùng `status_url`. Gọi GET đường dẫn đó với cùng token
để xem tiến độ. Webhook n8n dùng token riêng với chiều gọi từ viewer sang n8n.

Kết quả được ghép vào cùng dòng theo mã sản phẩm và phiên bản nguồn trong
catalog. Ảnh đạt bước kiểm tra được tải lên MinIO. URL vào cột
`products.processed_image_url` trong catalog và `content.processed_image_url`
trong `viewer/data/sites/<site>.db`. Model viết nội dung tiếng Việt cho người
mua thiết bị công nghiệp và trả tên sản phẩm, mô tả ngắn, bài Markdown, tiêu đề SEO
và mô tả SEO. Viewer lấy bảng thông số từ dữ liệu nguồn. Dữ kiện mâu thuẫn hoặc
thiếu ngữ cảnh được giữ trong mô tả với cách diễn đạt thể hiện đúng nội dung nguồn
và phần chưa rõ. Bản nháp cần xác định lại sản phẩm hoặc vi phạm định dạng biên
tập được đưa vào **Cần kiểm tra**. Sau khi publish workflow mới, dùng
**Viết lại mục cần xem lại** ở thẻ nội dung để xử lý lại các bản nháp cũ đang
chờ kiểm tra khi hàng đợi nội dung đã chạy xong.
Webhook gửi và trả `product` cùng `source`. AI chỉ nhận phần dữ kiện cần biên tập.
Viewer lưu bản chụp dữ liệu sản phẩm gốc và thông tin nguồn vào `source_snapshot_json`
khi lưu kết quả nội dung. Cột `source_payload_json` trong bảng `products` giữ bản ghi
crawler đầy đủ, gồm nội dung nguồn, dữ liệu đã trích xuất và metadata gốc. Viewer
lưu phần này theo phiên bản sản phẩm và tự bổ sung cho kết quả cũ còn khớp với
dữ liệu nguồn khi khởi động. Payload gốc chỉ nằm trong DB catalog. URL ảnh đã xử
lý dùng cột `processed_image_url` và ảnh nguồn nằm trong `original_image` cùng
`source_snapshot_json`.
Trong PostgreSQL, dùng `crawl_catalog.products` để rà tất cả kết quả và
`crawl_catalog.publishable_products` để đọc những dòng đã đủ nội dung và URL
ảnh đã đạt. Các giới hạn ký tự trong prompt là quy ước biên tập cho catalog.

#### Dữ liệu cho website mới

CMS dùng PostgreSQL có thể đọc `crawl_catalog.cms_products`. View dùng cùng
tập sản phẩm sẵn sàng xuất với `publishable_products` và trả các mảng JSON
trực tiếp, gồm `category_path`, `specifications`, `product_details`,
`product_parts`, `image_urls`, `manufacturer_references` và `documents`.
Mỗi mục trong `documents` có `url`, `title`, `kind`, `source`, `is_pdf`
và `is_primary`. `download_page` xuất hiện khi catalog có trang tải của
tài liệu. `source=MANUFACTURER` lấy từ nguồn hãng đã đối chiếu.

```sql
SELECT product_key, sync_fingerprint, title, manufacturer_source_url,
       primary_document_url, documents, product_details, product_parts, image_urls
FROM crawl_catalog.cms_products
WHERE site = $1
ORDER BY source_id, product_key;
```

Dùng `product_key` để ghép sản phẩm và lưu `sync_fingerprint` sau khi đồng bộ
thành công. Mã thay đổi khi dữ liệu xuất thay đổi, kể cả ảnh, tài liệu, linh kiện
hoặc bảo hành. Bộ nhập và tác vụ kiểm tra thay đổi của CMS cần đọc cùng view.
Khi có `documents`, dùng mảng này để hiển thị tên, loại và nguồn tài liệu.
Nút mở tài liệu dùng `primary_document_url`, còn nút nguồn hãng dùng
`manufacturer_source_url`.

Đọc `crawl_catalog.website_products` để lấy các sản phẩm đã đủ nội dung, ảnh,
mã hàng, thương hiệu và danh mục website. Trường `category` giữ nhãn nguồn.
`website_category_path_json` là mảng các cấp danh mục, mỗi cấp có `name` và
`slug`, theo thứ tự từ nhóm đến danh mục con.
`primary_document_url` là link ưu tiên cho nút tải hoặc xem tài liệu, có trong
`website_products` và phản hồi chi tiết của **Xem trước catalog**. Catalog ưu
tiên datasheet PDF chính hãng đã kiểm tra, sau đó là PDF khác của hãng, PDF
đã đối chiếu từ bên thứ ba, link tài liệu crawl và trang sản phẩm hãng.
Trường này rỗng (SQL `NULL`)
khi sản phẩm chưa có link.
`document_urls_json` vẫn cung cấp danh sách URL tài liệu theo sản phẩm. Trang
**Xem trước catalog** hiển thị danh sách dưới mục **Tài liệu đính kèm**.
Workflow tự lấy hãng từ thông tin sản phẩm hoặc nhận diện từ tiêu đề khi thiếu.
Link tìm kiếm chỉ được thêm khi công cụ đã mở tài liệu và đối chiếu đúng model.
Nếu tìm kiếm không có kết quả phù hợp, catalog tiếp tục bằng dữ liệu nguồn.
`product_details_json` lấy Model, Xuất xứ, Hãng sản xuất và Bảo hành
từ bảng thông số và metadata nguồn. Thời hạn, điều kiện bảo hành và ghi chú
được giữ thành mục riêng khi có. Mỗi mục có `key`, `name` và `value`.
Model và mã hàng được lưu riêng. Bảng thông số đầy đủ nằm trong `specifications_json`.
`manufacturer_sources_json` chứa các URL chính hãng dùng để biên tập.
`manufacturer_source_url` là một URL hãng đã xác minh để CMS dùng trực tiếp,
ưu tiên datasheet, PDF khác của hãng, sau đó đến trang hãng. Trường này có
trong `website_products` và phản hồi chi tiết catalog, trả `NULL` khi chưa có
nguồn hãng đã xác minh.
`manufacturer_references_json` lưu tiêu đề, URL, ghi chú, bảng thông số có
ngữ cảnh model hoặc điều kiện đo và linh kiện theo từng tài liệu hãng. Bảng
**Thông số từ tài liệu hãng** trong trang xem trước dùng trường này.
`product_parts_json` chứa linh kiện và phụ kiện được nêu trong nguồn, gồm tên,
chi tiết và loại. Mảng rỗng nghĩa là kết quả chưa có dữ liệu ở mục đó.
`source_parts_json` giữ nguyên các trường linh kiện và phụ kiện có cấu trúc
trong JSON nguồn, kể cả mã hoặc số lượng. Bảng thông số nguồn và bảng của hãng
được giữ riêng để website hiển thị đúng xuất xứ và phạm vi của từng thông số.
Khi lên phiên bản mới, viewer bổ sung trường linh kiện gốc cho các bản ghi cũ
còn đối chiếu được với nguồn. Để lấy bảng chi tiết từ hãng cho bản đã xử lý,
dùng **Tìm tài liệu hãng và biên tập**.
`processed_image_urls_json` là danh sách ảnh đã xử lý theo thứ tự gallery.
`image_url` là ảnh chính. Trang **Xem trước catalog** hiển thị kết quả từng ảnh và
có thể chạy riêng sản phẩm đang xem. Ảnh đã lưu được dùng lại khi xử lý tiếp.

Viewer chuẩn hóa bằng quy tắc ở `internal/catalog/taxonomy.txt` và chuyển đường
dẫn danh mục cho n8n để viết đúng ngữ cảnh. Sản phẩm có nhiều nhóm mâu thuẫn hoặc
thiếu dữ liệu phân loại được giữ trong catalog để kiểm tra trước khi xuất.
Sau khi bổ sung quy tắc, khởi động lại viewer và mở trang catalog để đồng bộ
danh mục mới cho những dòng đã có. Nội dung đã hoàn tất vẫn dùng lại được.
Số lượng hàng lấy từ hệ thống kho của website đích.

```sql
SELECT product_key, sku, brand, website_category_path_json::jsonb AS category_path,
       title, description, short_description, seo_title, meta_description, image_url,
       specifications_json::jsonb AS specifications,
       manufacturer_source_url, primary_document_url, document_urls_json::jsonb AS document_urls,
       processed_image_urls_json::jsonb AS image_urls,
       product_details_json::jsonb AS product_details,
       manufacturer_sources_json::jsonb AS manufacturer_sources,
       manufacturer_references_json::jsonb AS manufacturer_references,
       product_parts_json::jsonb AS product_parts
FROM crawl_catalog.website_products
WHERE site = 'lidinco.com';
```

Để tạo menu, lấy các đường dẫn danh mục phân biệt từ `website_products`.
Lặp qua các cấp của mỗi đường dẫn theo thứ tự mảng và dùng dãy `slug` từ
gốc đến cấp hiện tại làm khóa của mục menu.

Trong viewer, vào **Tiến độ catalog** bằng tài khoản quản trị để xem phần trăm
nội dung và ảnh theo từng website. Trang tự cập nhật, hiển thị số kết quả đạt,
còn chờ, cần xem lại và lỗi. Dùng nút trên từng thẻ để bắt đầu hoặc tạm dừng riêng
nội dung và ảnh. Viewer lưu xong lô nội dung hoặc ảnh đang xử lý trước khi
ngừng nhận việc mới. Trạng thái tạm dừng được giữ trong catalog sau khi mở lại
viewer. Bấm **Tiếp tục** để xử lý phần còn chờ. Bấm vào sản phẩm trong danh sách
**Cần kiểm tra** để mở bản ghi nguồn.

Khi một sản phẩm lỗi trong lô có kết quả hợp lệ, viewer ghi lỗi cho sản phẩm đó
và xử lý các lô tiếp theo. Với lỗi AI tạm thời, viewer lưu các bản nháp đã
nhận và chỉ gửi lại các sản phẩm cần thử lại, tối đa hai lần với khoảng chờ
tăng dần. Nếu lô đã có bản nháp hợp lệ, sản phẩm vẫn lỗi sau hai lần thử lại
được đưa vào danh sách cần kiểm tra để viewer chạy tiếp các lô sau.
HTTP 429 từ webhook cũng được thử lại tối đa hai lần và tôn trọng
`Retry-After` đến 30 giây. Lỗi credential, mất kết nối webhook hoặc phản hồi
thiếu kết quả sẽ tạm dừng để kiểm tra. Sau khi xử lý lỗi hoặc khởi động lại
viewer, bấm **Chạy catalog** hoặc gửi lại request cho cùng website. Viewer dùng
lại các bản ghi đã hoàn tất và cùng phiên bản dữ liệu. Nếu catalog còn thiếu URL
ảnh nhưng dòng sản phẩm nguồn đã lưu URL MinIO khớp với ảnh gốc hiện tại, viewer
dùng lại URL đó cho catalog. Các dòng đã đồng bộ và không đổi được bỏ qua ở bước
đồng bộ danh sách, nên lượt chạy lại không ghi lại nội dung và URL ảnh đã lưu.

Khi deploy, giữ `viewer/data` trên volume lưu bền cho dữ liệu crawl nguồn.
Chạy một instance viewer phụ trách các hàng đợi. Các tác vụ đang chờ có thể
tiếp tục từ trang quản lý sau khi khởi động lại.

#### Lưu catalog vào PostgreSQL

Đặt `CATALOG_DATABASE_URL` trong `.env` bằng connection URL của PostgreSQL và
khởi động lại viewer. Viewer tạo schema `crawl_catalog` trong database đó.
Tài khoản kết nối cần quyền tạo schema, bảng và view. Tất cả website dùng chung
`crawl_catalog.products` và trường `site` để tìm dữ liệu theo website.

Nếu cần một PostgreSQL riêng cho catalog, đặt `CATALOG_POSTGRES_PASSWORD` trong
`.env` rồi chạy từ thư mục gốc:

```bash
docker compose up -d catalog-postgres
```

Database và tài khoản đều là `catalog`. Với `./run-local.sh`, dùng
`postgres://catalog:MAT_KHAU@127.0.0.1:5433/catalog?sslmode=disable`.
Nếu viewer chạy trong Compose, dùng host `catalog-postgres` và cổng `5432`.
Nếu mật khẩu có ký tự đặc biệt, mã hóa chúng theo định dạng URL.

Mở **Tiến độ catalog** và chạy lại từng website cần dùng. Lần đầu một website
được đưa sang PostgreSQL, viewer tự chép kết quả từ
`viewer/data/catalogs/<site>.db` nếu có. Bản nháp và URL ảnh đã hoàn tất được
dùng lại khi phiên bản nguồn còn khớp. File SQLite gốc vẫn có thể dùng để đối chiếu.
Khi `CATALOG_DATABASE_URL` để trống, viewer dùng catalog SQLite theo website.

```sql
SELECT source_id, title, image_url
FROM crawl_catalog.publishable_products
WHERE site = 'lidinco.com';
```

## Khi có dump mới

1. Chép dữ liệu vào `DUM_MIP/<tên-site>/`. Bộ nạp đọc được hai dạng:
   - dump PostgreSQL `<tên-site>.dump.sql.gz` (toàn bộ trang đã cào);
   - `products.jsonl` (sản phẩm đã làm sạch, ví dụ `swanvietnam.vn`, `baa.vn`), kèm thư mục `images/` chứa ảnh đã tải về. Ảnh được phục vụ thẳng từ thư mục này.

   Thư mục không có file nào ở hai dạng trên sẽ được bỏ qua. Nếu một thư mục có cả hai, bản jsonl hiện thành site riêng tên `<tên-site>-products`.
2. Chạy `python3 viewer/importer.py`. Lệnh này chỉ nạp các dump mới hoặc đã thay đổi, rồi đồng bộ lại tên hãng giữa mọi site.
3. Nếu site mới thuộc một nhóm ngành, thêm nó vào `viewer/groups.json`. Site chưa được xếp nhóm sẽ tự hiện trong mục "Chưa xếp nhóm".
4. Tải lại trang web. Không cần khởi động lại `crawl-viewer`.

Muốn nạp lại tất cả thì dùng `python3 viewer/importer.py --force` (khoảng 6 phút). Muốn nạp một vài site thì dùng `--only emin.vn,lidinco.com`.

## Cấu trúc

### Backend Go

```text
viewer/
├── main.go                    Điểm vào, nhúng giao diện tĩnh
└── internal/
    ├── server/                Khởi động, nối các package, route duyệt dữ liệu và phục vụ giao diện
    ├── auth/                  Tài khoản, mật khẩu, cookie và phân quyền
    ├── source/                SQLite nguồn, nhóm ngành, tìm kiếm và đọc sản phẩm
    ├── ingest/                Tải dump lên, chạy importer.py và theo dõi lượt nạp
    ├── images/                Xử lý ảnh sản phẩm, MinIO và ghi kết quả vào SQLite
    ├── imageprocessor/        Client HTTP gọi dịch vụ xử lý ảnh Python
    ├── catalog/               Hàng đợi catalog, gửi dữ liệu đến n8n và theo dõi tiến độ
    └── httpx/                 Tiện ích HTTP dùng chung
```

Đọc `internal/server/run.go` để biết các package được nối như thế nào. Route catalog
bắt đầu ở `internal/catalog/http.go`, worker nội dung ở `content.go`, phần gọi
n8n ở `n8n.go`, câu lệnh lưu catalog ở `store.go` và setup PostgreSQL ở
`postgres.go`. Luồng ảnh sản phẩm bắt đầu
ở `internal/images/products_http.go`, gọi nghiệp vụ trong `products.go`, rồi lưu
qua `minio.go` và `store.go`. Thuật toán xử lý ảnh nằm ở dịch vụ `image-processor/`
tại thư mục gốc của repo.

### Giao diện viewer

```text
viewer/static/
├── index.html              Khung ứng dụng và ngăn chi tiết sản phẩm
├── login.html              Trang đăng nhập
├── app.js                  Chọn màn hình theo URL và khởi động giao diện
├── app.css                 Nạp các stylesheet theo thứ tự ưu tiên
├── styles/                 CSS chung và CSS từng màn hình
└── ui/
    ├── core/               DOM, gọi API, định dạng, URL và trạng thái dùng chung
    ├── components/         Thanh bên, khung điều khiển và chi tiết sản phẩm
    └── pages/
        ├── browse/         Thông tin website, bộ lọc, danh sách và phân trang
        ├── images/         Sửa ảnh lẻ, xử lý lô cục bộ và xử lý theo website
        ├── catalog.js      Tiến độ nội dung và ảnh
        ├── imports.js      Nạp dữ liệu
        ├── account.js      Quản lý tài khoản
        └── overview.js     Tổng quan
```

Giao diện dùng JavaScript module của trình duyệt. Khi sửa phần xử lý ảnh trên
web, bắt đầu ở `ui/pages/images/index.js`. File `template.js` chứa bố cục của
ba chế độ và `styles.css` chứa CSS trang ảnh. Sau khi sửa, chạy lại
`./run-local.sh` hoặc build lại bằng `viewer/build.sh` để nhúng các file mới.

### Dữ liệu

| Thành phần | Vai trò |
|---|---|
| `importer.py` | Đọc dump `.sql.gz` dạng stream (không giải nén ra đĩa) và ghi ra `data/sites/<site>.db` (SQLite + chỉ mục tìm kiếm FTS5). |
| `normalize.py` | Chuẩn hoá dữ liệu giữa các site có cấu trúc khác nhau (xem bên dưới). |
| `site_defaults.json` | Hãng mặc định cho website của chính hãng (Swan, UNI-T, Winsen…). Sửa xong chạy `python3 viewer/importer.py --harmonize-only`. |
| `groups.json` | Danh sách nhóm ngành và đơn vị, theo bảng gốc. `site: null` nghĩa là chưa có dữ liệu. |
| `static/` | Giao diện được nhúng vào file chạy `crawl-viewer`. |
| `build.sh` | Build lại `crawl-viewer` sau khi sửa code Go hoặc `static/`. Cần Go và clang. |

## Chuẩn hoá dữ liệu (migration)

Mọi site được đưa về **một bảng chung** `content` với các cột: `title`, `sku`, `brand`, `category`, `price`, `currency`, `image`, `kind` (`product` là sản phẩm, `page` là bài viết, danh mục và các trang khác).

Mỗi trường được lấy theo thứ tự ưu tiên sau. Cột `*_src` ghi lại giá trị lấy từ đâu, và giao diện sẽ đánh dấu những giá trị không do crawler ghi.

| Trường | Thứ tự lấy |
|---|---|
| Mã hàng | Crawler (`catalogSku`, `product.sku`) → dòng "Mã sản phẩm / Model / SKU:" trong nội dung |
| Hãng | Crawler (`product.brand`) → dòng "Thương hiệu / Hãng:" hoặc dòng ngay trên "Mã sản phẩm:" → **suy từ tên** sản phẩm, dựa trên từ điển hãng gộp từ mọi site |
| Danh mục | Crawler (bỏ qua "Chưa phân loại", "Uncategorized", đường dẫn URL) → breadcrumb của trang (bỏ qua breadcrumb thực chất là menu) |
| Giá | Crawler. Giá 0 hiển thị "Liên hệ". Giá dưới 1.000₫ coi là giá ảo nhưng vẫn giữ chuỗi gốc. |

Tên hãng được gộp cách viết giữa mọi site, ví dụ "ENDRESS HAUSER" và "Endress Hauser" thành một, và bỏ đuôi nước sản xuất như "MESAN - TURKEY" thành "MESAN".

## Kiểm soát chất lượng (`quality.py`)

Bộ nạp tự động xử lý các vấn đề sau:

| Vấn đề | Cách xử lý | Cột |
|---|---|---|
| Bản dịch trùng (trang tiếng Anh/Hàn/Nhật có bản tiếng Việt cùng mã hàng hoặc cùng mã số trong URL) | Đánh dấu trùng, ẩn mặc định | `dup_of`, `dup_reason = 'bản dịch'` |
| Cùng một trang nhưng khác www, dấu `/` cuối hoặc tham số | Đánh dấu trùng, ẩn mặc định | `dup_reason = 'trùng đường dẫn'` |
| Nội dung giống hệt (theo `contentHash` của crawler) | Đánh dấu trùng, ẩn mặc định | `dup_reason = 'trùng nội dung'` |
| Trang phân trang, tag, danh mục | Loại "Trang danh mục" | `kind = 'listing'` |
| Giỏ hàng, đăng nhập, tìm kiếm, 404 | Loại "Trang rác", ẩn mặc định | `kind = 'junk'` |
| Ngôn ngữ do website khai báo sai | Nhận diện theo chữ thật trong trang | `lang` |
| Tên website dính vào tiêu đề ("… \| EMIN.VN") | Tự học đuôi tiêu đề của từng site và cắt bỏ; tiêu đề gốc vẫn giữ trong blob | `title` |
| Trang cào nguyên cả HTML (menu, tin tức, sản phẩm liên quan, form báo giá, đánh giá, chân trang) | Bắt đầu từ tên sản phẩm, cắt ở mốc "Sản phẩm mới / Cùng danh mục / Đánh giá…", bỏ dòng liên hệ, quảng cáo và các dòng lặp trên mọi trang của site, tách "Thông số kỹ thuật" thành bảng | `clean` (tab **Nội dung đã lọc**) |
| Sản phẩm thiếu ảnh, mã hàng, hãng, danh mục hoặc nội dung | Gắn cờ để lọc ra soi | `issues` |

Cột `visible = 0` nghĩa là trang bị ẩn vì trùng hoặc là rác. Trên website, bật "Hiện cả trang trùng & rác" để xem lại các trang này.

Dữ liệu gốc không mất. Nội dung đầy đủ (văn bản, markdown, metadata, danh sách ảnh và các trường crawler gốc) được nén trong bảng `body` (cột `blob`; nội dung đã lọc ở cột `clean`). Bảng `content` chỉ giữ các cột dùng để lọc, nhờ vậy lọc và đếm trên hàng triệu trang vẫn nhanh và hiện ở các tab "Văn bản gốc" và "Dữ liệu JSON" của mỗi sản phẩm.

## Sử dụng website

### Đăng nhập (bảo mật nội bộ)

Vào website phải nhập mật khẩu (chỉ một ô mật khẩu, không có tên đăng nhập). Máy đã đăng nhập được nhớ 7 ngày. Có 2 mật khẩu:

- **Mật khẩu quản trị**: xem dữ liệu, dùng mục **Nạp dữ liệu** và đổi mật khẩu.
- **Mật khẩu xem**: chỉ xem dữ liệu. Đưa cho nhân viên.

Lần đầu mở website trên chính máy chạy nó (`http://localhost:8765`), trang sẽ hỏi đặt mật khẩu quản trị. Sau đó vào menu tên tài khoản ở góc trên → **Đổi mật khẩu** để bật mật khẩu xem. Đổi mật khẩu nào thì mọi máy đang dùng mật khẩu đó bị đăng xuất.

Đặt mật khẩu bằng dòng lệnh (khi chạy trên máy chủ, hoặc quên mật khẩu quản trị):

```bash
./crawl-viewer password admin        # đặt lại mật khẩu quản trị
./crawl-viewer password viewer       # đặt mật khẩu xem
./crawl-viewer password viewer off   # tắt mật khẩu xem
```

Mật khẩu được băm (PBKDF2) trong `viewer/data/users.json`; khoá ký phiên đăng nhập ở `viewer/data/.session-secret`. Nhập sai 5 lần liên tiếp thì máy đó bị chặn đăng nhập vài phút. Nếu đưa website ra Internet, hãy chạy sau HTTPS (nginx/Caddy) để mật khẩu không bị lộ trên đường truyền.

### Giao diện

- **Thanh bên trái**: nhóm ngành → đơn vị. Đơn vị "chưa cào" là chưa có dữ liệu.
- **Cột bộ lọc**: loại trang, danh mục, thương hiệu (có ô tìm nhanh, hiện 8 mục nhiều nhất, bấm "Xem thêm"), chỉ hiện có ảnh/giá/thông số, ngôn ngữ, soi dữ liệu thiếu. Số bên cạnh mỗi mục là số kết quả nếu chọn mục đó. Danh mục hiện dạng cây: bấm ▸ để mở danh mục con, bấm tên danh mục lớn để lọc cả nhánh. Mặc định chỉ mở Danh mục và Thương hiệu; bấm tiêu đề khối để thu gọn/mở, trình duyệt nhớ lựa chọn.
- **Khung chi tiết sản phẩm**: thanh trên cùng có nút trước/sau, đường dẫn trang gốc (bấm để mở tab mới) và nút phóng to toàn màn hình. Tab **Xem trang gốc** hiện thẳng website gốc ngay trong khung; website nào chặn việc này (ví dụ nshopvn.com) thì hiện nút mở trong tab mới.
- **Hàng chip phía trên kết quả**: các bộ lọc đang bật, bấm ✕ để bỏ.
- **Nạp dữ liệu** (mục trên thanh bên): kéo thả file `tên-website.dump.sql.gz` xuất từ MIP, chọn nhóm ngành và tên hiển thị, bấm "Tải lên và xử lý". Website tự lưu file vào `DUM_MIP/<tên website>/`, chạy `importer.py` (lọc nội dung, tìm trang trùng, chuẩn hoá mã/hãng/danh mục) và hiện tiến trình. Bảng "Các file trong DUM_MIP" cho biết file nào chưa nạp hoặc có bản mới, kèm nút "Nạp lại". Chỉ mật khẩu quản trị mới vào được mục này.
- Phím tắt: `/` để tìm kiếm, `Esc` đóng chi tiết, `←` `→` sang sản phẩm trước/sau.
