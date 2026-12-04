# Website xem dữ liệu crawl

Website này dùng để xem toàn bộ dữ liệu đã cào trong `DUM_MIP/`, theo **nhóm ngành → website → sản phẩm**. Người xem không cần biết code: chỉ cần bấm chọn, tìm kiếm và mở từng sản phẩm.

## Chạy website

```bash
cd viewer
./crawl-viewer                  # mở http://localhost:8765
./crawl-viewer -host 0.0.0.0    # cho đồng nghiệp cùng mạng LAN mở bằng http://<IP-máy-này>:8765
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

| Thành phần | Vai trò |
|---|---|
| `importer.py` | Đọc dump `.sql.gz` dạng stream (không giải nén ra đĩa) và ghi ra `data/sites/<site>.db` (SQLite + chỉ mục tìm kiếm FTS5). |
| `normalize.py` | Chuẩn hoá dữ liệu giữa các site có cấu trúc khác nhau (xem bên dưới). |
| `site_defaults.json` | Hãng mặc định cho website của chính hãng (Swan, UNI-T, Winsen…). Sửa xong chạy `python3 viewer/importer.py --harmonize-only`. |
| `groups.json` | Danh sách nhóm ngành và đơn vị, theo bảng gốc. `site: null` nghĩa là chưa có dữ liệu. |
| `main.go` + `static/` | Máy chủ web viết bằng Go. Giao diện được nhúng vào file chạy `crawl-viewer`. |
| `build.sh` | Build lại `crawl-viewer` sau khi sửa `main.go` hoặc `static/`. Cần Go và clang. |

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
