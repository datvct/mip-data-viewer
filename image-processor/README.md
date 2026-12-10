# Dịch vụ xử lý ảnh của db-crawl

Mã xử lý ảnh nằm trong thư mục `image-processor/` của db-crawl. Tài liệu này mô tả API, pipeline phát hiện watermark và cách chạy dịch vụ.

## 1. Mục tiêu và phạm vi

Dịch vụ Python chạy cục bộ, nhận ảnh và tùy chọn ảnh mẫu hoặc mask do người dùng tô, phát hiện/xóa watermark rồi trả ảnh WebP cùng trạng thái kiểm tra. Hai chế độ:

- **Có template**: tìm đúng một vị trí trong ảnh trùng với ảnh mẫu logo; chỉ xóa vị trí đó.
- **Tự động** (không template, không brush mask): phát hiện nhiều dạng dấu/overlay phổ biến trên ảnh sản phẩm: dấu nhỏ ở mép/góc, dấu lặp trong lòng ảnh, chữ watermark lặp dạng lưới, chữ phủ tối, badge có khung và banner liên hệ ở chân ảnh.

Không nên xem phát hiện tự động là nhận diện watermark tổng quát. Các detector dựa trên hình học, màu, độ tương phản và vị trí thường gặp trong ảnh sản phẩm; khi không đủ bằng chứng thì bỏ qua hoặc yêu cầu review.

## 2. Cấu trúc mã nguồn

- `service.py` khởi chạy HTTP server và công bố danh sách engine ở `GET /capabilities`.
- `server.py`: HTTP API, decode/encode ảnh, điều phối pipeline, mask, backend inpainting, kiểm tra residue.
- `repeated_watermark.py`: học hình dạng/opacity từ dấu xanh ở mép, tìm bản lặp trong ảnh và đảo phép pha màu để khử dấu; có kiểm tra dấu còn sót.
- `text_watermark.py`: phát hiện chữ sáng lặp theo lưới hoặc chữ tối phủ qua nhiều nền; ước lượng opacity và kiểm tra residue.
- `contact_overlay.py`: detector và khôi phục banner/strip liên hệ ở chân ảnh, gồm strip trong suốt, tile logo và chữ.
- `test_watermark_review.py`, `test_footer_banner.py`: các trường hợp hồi quy cho residue, backend hybrid, detector logo và footer. Đây là ví dụ tốt để hiểu các điều kiện biên cần giữ khi tái tạo.
- Phụ thuộc mặc định trong `requirements.txt`: `opencv-python-headless==4.13.0.92`; LaMa/IOPaint là backend tùy chọn, không phải dependency bắt buộc của cài đặt tối thiểu.

## 3. API của dịch vụ

Mặc định bind `127.0.0.1:8789`; cổng đổi bằng `IMAGE_PROCESSOR_PORT`.

### `GET /health`

Trả `200` để báo dịch vụ đang chạy.

### `POST /inpaint`

Body JSON:

```json
{
  "image": "<base64 ảnh gốc>",
  "template": "<base64 ảnh mẫu, tùy chọn>",
  "mask": "<base64 ảnh mask tô, tùy chọn>",
  "engine": "opencv"
}
```

`engine` nhận `opencv`, `lama`, `iopaint` hoặc `hybrid`; mặc định `opencv`. Ảnh và template decode thành BGR; brush mask decode grayscale. Giới hạn request là 15 MiB. Mã hóa base64 được kiểm tra nghiêm ngặt. Mask tô phải cùng tỷ lệ khung hình với ảnh (cho phép sai số làm tròn 1 px) và không được rỗng.

Phản hồi:

- `200 image/webp`: ảnh đã xử lý; header `X-Watermark-Coverage`, `X-Image-Engine`, `X-Watermark-Review`, `X-Watermark-Regions`.
- `204`: không tìm thấy vùng nào để xử lý.
- `413`: body rỗng hoặc lớn hơn giới hạn.
- `422`: JSON/ảnh/mẫu/mask/engine không hợp lệ.
- `503`: backend xử lý ảnh thất bại hoặc chưa sẵn sàng.

`X-Watermark-Coverage` là `border` khi chỉ xử lý dấu ở vùng biên trong chế độ tự động, còn trường hợp có xử lý phần giữa ảnh/template/brush là `detected`. `X-Image-Engine` liệt kê backend thực sự đã được dùng. `X-Watermark-Review` là `clear` hoặc `review`. `X-Watermark-Regions` là tối đa 8 vùng nghi ngờ, mỗi vùng `[x, y, width, height]` theo phần nghìn kích thước ảnh (0–1000), sắp theo diện tích giảm dần.

## 4. Pipeline xử lý

### Bước A — Chọn mask ban đầu

Ưu tiên theo thứ tự:

1. **Brush mask được gửi lên**: resize nearest-neighbor về kích thước ảnh gốc, nhị phân hóa 0/255, từ chối nếu rỗng. Dùng đúng vùng người dùng tô.
2. **Template được gửi lên**: template tối thiểu 8×8 px, không quá 10% diện tích ảnh, không lớn hơn ảnh và phải có đủ chi tiết (độ lệch chuẩn kênh tối đa ít nhất 8). Dùng `matchTemplate` với normalized correlation. Chấp nhận chỉ khi điểm cao nhất ≥ `0.92` và không có match thứ hai ≥ `0.92` sau khi loại vùng lân cận match đầu. Mask nới quanh hộp khớp thêm 1 px. Nếu không có match duy nhất, không xóa theo template.
3. **Tự động**: gọi detector dấu mép `edge_watermark_mask`. Nó xem màu HSV, vùng nền gần trắng, thành phần liên thông sau dilation và vị trí (góc trên, gần góc trên, dải dưới); kiểm tra kích thước hợp lý, vòng nền xung quanh đủ sáng và yêu cầu chữ cho dải dưới. Có detector riêng cho logo màu ở góc trên trên nền màu trơn và badge gần nhau. Với badge dưới logo, chỉ nhận nếu thẳng hàng, cách nhau ít và có độ chồng ngang đủ lớn. Dấu màu nhạt sát nền trắng có detector viền riêng. Một số hình cần tránh chạm mép bị loại bằng `require_margin`.

Nếu không có mask, vẫn tiếp tục thử các detector overlay tự động. Chỉ trả `204` nếu không detector nào khác tìm được nội dung để xử lý.

### Bước B — Khôi phục vùng bị che

`restore_masked` chỉ thay pixel nằm trong mask; pixel ngoài mask được chép nguyên từ ảnh đầu vào. Backend:

- `opencv`: `cv2.inpaint`, bán kính 3, mặc định Telea; một số nhánh chữ dùng Navier–Stokes.
- `lama`: Simple LaMa trên CPU, model khởi tạo lazy và cache; giới hạn thread Torch là 2.
- `iopaint`: POST PNG base64 ảnh và mask tới `${IOPAINT_URL:-http://127.0.0.1:8790}/api/v1/inpaint`.
- `hybrid`: xử lý crop bao mask có padding 64–160 px, thu nhỏ tối đa cạnh 1024 px; thử LaMa cục bộ, sau đó IOPaint, nếu cả hai lỗi thì quay về OpenCV. Kết quả crop được phóng lại và chỉ chép vùng mask. Backend đã lỗi được ghi nhớ trong request để không thử lại.

Kiểm tra shape kết quả phải bằng ảnh nguồn. Lỗi backend không được làm hỏng vùng không mask.

### Bước C — Xử lý các dạng watermark trong ảnh (chỉ chế độ tự động)

Nhánh xử lý phần giữa ảnh chạy sau bước mask mép ban đầu:

1. **Chữ sáng lặp dạng lưới** (`tiled_light_pattern`): thu nhỏ ảnh tối đa cạnh 640; tách nét sáng khỏi nền bằng morphology và autocorrelation FFT; suy ra pitch X/Y từ các harmonic; chỉ giữ stroke được nhiều tile độc lập ủng hộ. Ước lượng opacity, mask phần phẳng để bù màu ngược công thức alpha overlay trắng, dùng inpaint ở vùng phẳng để giữ cạnh/chi tiết. Các vùng mask mép và footer được loại khỏi pattern này.
2. **Logo/dấu xanh bán trong suốt lặp** (`remove_repeated_watermark`): lấy template opacity/màu từ dấu xanh đã phát hiện ở mép hoặc từ các pattern vừa thấy trong các ảnh gần đây (cache tối đa 4). Tìm bản tương tự trong vùng giữa bằng đối sánh ở nhiều scale, cross-check contrast/saturation và trường hợp watermark rất nhạt trên nền sáng. Nếu xác nhận, ước lượng phép blend ngược để khôi phục ảnh. Sau đó kiểm tra phần dư theo tương quan stroke.
3. **Chữ sáng lặp không phải tile xanh** (`text_watermark_mask`): tìm periodicity chéo và khoảng cách hàng bằng autocorrelation; yêu cầu stroke xuất hiện ở nhiều cạnh ảnh, tránh pattern chỉ nằm trên sản phẩm. Mask được nới nhẹ rồi xử lý bằng inpaint NS.

Hai detector đầu được thử theo thứ tự tiled-light trước, repeated-watermark sau; nếu một nhánh đã xử lý phần giữa thì không chạy nhánh chữ sáng/tối tổng quát phía sau. Không được suy ra template từ footer vì footer được xử lý tách biệt.

### Bước D — Badge góc và footer

Chỉ trong chế độ tự động:

- **Badge góc có khung**: dò các khung/nhãn góc, đo nền và hình học, sau đó xóa vùng được xác nhận. Một số cạnh được khôi phục từ bề mặt phẳng lân cận.
- **Banner chữ trên dải sáng** (`footer_banner_mask`): tìm từ khoảng 76% chiều cao trở xuống; dải phải có tỷ lệ/kích thước phù hợp, nằm sát một cạnh, có ranh giới sáng và có chuỗi glyph thẳng hàng đủ dài. Khi đạt điều kiện mới tạo mask.
- **Banner tile + chữ trong suốt** (`translucent_footer_banner`): tìm từ 80% chiều cao; kiểm tra màu xanh/tint, logo tile nối với dòng chữ, cạnh ngang của strip và bố cục chữ; có nhánh dự phòng cho JPEG subsampling, nền màu mạnh và tint rất nhạt. Trả bounds toàn dải gồm tile và chữ.
- **Khôi phục banner trong suốt**: trước tiên ước lượng opacity từ nền/strip và đảo blend để giữ grain, cạnh và chuyển bề mặt. Dò residue riêng của tile/chữ. Nếu cần, LaMa thử trên vùng residue nhỏ; nếu không phù hợp thì hướng dẫn bề mặt phẳng bằng pixel nền lân cận rồi sửa footer bằng OpenCV. Chỉ nhận phương án thay thế khi kiểm tra residue tốt hơn.

Footer được xử lý riêng sau các detector ở giữa để logo/footer không trở thành template cho watermark lặp. Nếu đã xử lý mask mép/center mà chưa có banner, detector footer được chạy lại trên ảnh đã phục hồi.

### Bước E — Kiểm tra lại và quyết định lưu

Quét lại ảnh kết quả ở preview tối đa cạnh 640 bằng detector dấu mép, chữ watermark, footer sáng, badge, banner trong suốt và kiểm tra template/stamp residue. Gom component gần nhau bằng dilation, trả tối đa 8 vùng lớn nhất.

- Nếu dấu mép còn sót, chỉ retry các pixel residue giao với mask gốc đã nới nhẹ. Chấp nhận ảnh retry chỉ khi số pixel review giảm và không xuất hiện vùng review mới.
- Với tiled-light, giữ opacity/predicted từ ảnh gốc để tìm residue ngay cả khi pattern không còn đủ bản sao để detector phát hiện lại; retry residue và thêm vùng còn nghi vào review.
- Với footer, kiểm tra residue tile và text riêng.
- Encode kết quả thành WebP quality 101.

Viewer lưu ảnh khi `X-Watermark-Review` là `clear`. Mã `204` báo rằng bộ xử lý chưa xác nhận được vùng nào cần xử lý.

## 5. Tích hợp trong viewer

Viewer gọi dịch vụ qua client tại `viewer/internal/imageprocessor/`. `viewer/internal/images/` kiểm tra URL ảnh nguồn, dùng lại ảnh đã lưu nếu nguồn còn khớp, và ghi URL MinIO vào đúng dòng sản phẩm. Worker catalog dùng chung đường xử lý này trong `viewer/internal/catalog/images.go`.

## 6. Chạy local

```sh
./run-local.sh --processor-only
```

Health check: `GET http://127.0.0.1:8789/health`.

Hướng dẫn thiết lập LaMa và IOPaint tùy chọn nằm trong [README-standalone.md](README-standalone.md).
