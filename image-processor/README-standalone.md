# Xử lý ảnh sản phẩm

Ứng dụng web cục bộ dùng bộ xử lý ảnh trong thư mục `image-processor/` của db-crawl.
Chạy với Python, OpenCV và tùy chọn LaMa. Việc xử lý ảnh diễn ra trên máy và
không yêu cầu tài khoản, khóa API hay cơ sở dữ liệu.

## Cài và chạy

Giải nén gói source và mở terminal trong thư mục `mip-image-processor`.
Chế độ OpenCV dùng Python 3.11 trở lên.

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt
.venv/bin/python standalone.py
```

Trên Windows, thay `.venv/bin/python` bằng `.venv\Scripts\python.exe` và
dùng `py -3 -m venv .venv` để tạo môi trường.

Cài Tesseract và đặt lệnh `tesseract` trong PATH để đối chiếu chữ trên ảnh.
Trên macOS dùng `brew install tesseract`. Trên Debian/Ubuntu cài gói
`tesseract-ocr`. Nếu OCR chưa chạy được, giao diện báo kiểm tra chưa hoàn tất.

Mở [giao diện xử lý ảnh](http://127.0.0.1:8791). Có thể đổi cổng bằng
`standalone.py --port 8792`. Nhấn `Ctrl+C` trong terminal để dừng.

## Bật LaMa trên máy

Tạo môi trường riêng bằng Python 3.11. Lần sử dụng LaMa đầu tiên cần mạng
để tải trọng số mô hình. Chế độ **Tự động** dùng OpenCV ở các vùng phù hợp
và có thể dùng OpenCV ngay khi LaMa chưa sẵn sàng.

```sh
python3.11 -m venv .venv-lama
.venv-lama/bin/python -m pip install -r requirements-lama.txt
.venv-lama/bin/python standalone.py
```

Trên Windows, dùng `py -3.11 -m venv .venv-lama` và gọi
`.venv-lama\Scripts\python.exe`. Nếu đã chạy IOPaint trên máy, tùy chọn **LaMa
qua IOPaint** dùng `http://127.0.0.1:8790` mặc định hoặc địa chỉ trong biến
môi trường `IOPAINT_URL`.

## Xử lý và lấy kết quả

- **Một ảnh** nhận tệp PNG, JPEG, WebP hoặc link ảnh công khai, tối đa 10 MB.
  Ảnh nghi còn dấu được khoanh để kiểm tra. Dùng **Tô vùng còn sót** để chỉnh
  vùng cụ thể và **Tải ảnh** để xuất WebP.
- **Xử lý theo lô** nhận nhiều tệp ảnh. Có thể đính kèm mẫu logo tối đa 512 KB
  đã cắt sát theo kích thước pixel gốc. Chương trình xử lý từng ảnh để giới hạn
  mức dùng RAM. Có thể tải từng kết quả từ danh sách và dừng sau ảnh hiện tại.

Ảnh đang xem và kết quả lô nằm trong phiên trình duyệt. Hãy tải ảnh muốn giữ
trước khi đóng hoặc tải lại trang. Với ảnh tải qua URL, máy gửi yêu cầu tới
website lưu ảnh.

Chạy kiểm tra bộ xử lý bằng `python -m unittest discover -v` trong môi trường
Python đã cài OpenCV.
