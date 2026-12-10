export const imageToolsTemplate = `<div class="mip-image-tools">
  <h1>Xử lý ảnh sản phẩm</h1>
  <nav aria-label="Chế độ xử lý">
    <button type="button" data-panel="single" aria-pressed="true">Một ảnh</button>
    <button type="button" data-panel="batch" aria-pressed="false">Xử lý theo lô</button>
    <button type="button" data-panel="products" aria-pressed="false">Theo website</button>
    <a class="btn" id="image-catalog-link" href="#/?view=catalog">Theo dõi catalog</a>
  </nav>
  <label class="engine" id="watermark-engine-control">Công cụ xóa watermark
    <select id="engine">
      <option value="">Mặc định của dịch vụ</option>
    </select>
  </label>
  <details id="brand-panel" class="brand-panel">
    <summary>Logo thương hiệu</summary>
    <div class="brand-workspace">
      <div class="brand-settings">
        <section class="brand-card" aria-labelledby="brand-logo-heading">
          <h2 id="brand-logo-heading">Logo</h2>
          <div class="brand-fields">
            <label>Logo đã lưu <select id="brand-logo"><option value="">Không gắn logo</option></select></label>
            <div class="brand-library-actions">
              <label class="brand-upload">Tải logo lên<input id="brand-files" type="file" accept="image/png,image/jpeg,image/webp" multiple></label>
              <button id="brand-delete" type="button" hidden>Xóa logo</button>
            </div>
          </div>
          <div id="brand-options" hidden>
            <div class="brand-fields brand-placement">
              <label>Vị trí nhanh <select id="brand-position">
                <option value="">Tùy chỉnh</option>
                <option value="0,0">Góc trên trái</option><option value="100,0">Góc trên phải</option>
                <option value="50,50">Giữa ảnh</option><option value="50,100">Giữa cạnh dưới</option>
                <option value="0,100">Góc dưới trái</option><option value="100,100">Góc dưới phải</option>
              </select></label>
              <label>Hướng <select id="brand-angle">
                <option value="0">Ngang</option><option value="-35">Chéo lên</option><option value="35">Chéo xuống</option>
              </select></label>
              <label>Vị trí ngang <input id="brand-x" type="range" min="0" max="100"></label>
              <label>Vị trí dọc <input id="brand-y" type="range" min="0" max="100"></label>
              <label>Kích thước <input id="brand-size" type="range" min="5" max="80"></label>
              <label>Độ đậm <input id="brand-opacity" type="range" min="10" max="100"></label>
            </div>
          </div>
        </section>
        <section class="brand-card" aria-labelledby="brand-text-heading">
          <div class="brand-card-heading">
            <h2 id="brand-text-heading">Chữ tùy chỉnh</h2>
            <label class="brand-toggle"><input id="brand-text-enabled" type="checkbox"> Gắn chữ</label>
          </div>
          <div id="brand-text-options" hidden>
            <div class="brand-fields">
              <label class="brand-wide">Nội dung <input id="brand-text" type="text" maxlength="120" placeholder="Tên thương hiệu hoặc website"></label>
              <label>Màu chữ <input id="brand-text-color" type="color"></label>
              <label>Kiểu chữ <select id="brand-text-font">
                <option value="sans-serif">Không chân</option><option value="serif">Có chân</option><option value="monospace">Đơn cách</option>
              </select></label>
              <div class="brand-style-flags brand-wide">
                <label><input id="brand-text-bold" type="checkbox"> In đậm</label>
                <label><input id="brand-text-outline" type="checkbox"> Viền tương phản</label>
              </div>
              <label>Hướng chữ <select id="brand-text-angle">
                <option value="0">Ngang</option><option value="-35">Chéo lên</option><option value="35">Chéo xuống</option>
              </select></label>
              <label>Kích thước chữ <input id="brand-text-size" type="range" min="5" max="95"></label>
              <label>Vị trí ngang <input id="brand-text-x" type="range" min="0" max="100"></label>
              <label>Vị trí dọc <input id="brand-text-y" type="range" min="0" max="100"></label>
              <label>Độ đậm màu <input id="brand-text-opacity" type="range" min="10" max="100"></label>
            </div>
          </div>
        </section>
        <p id="brand-status" role="status"></p>
      </div>
      <aside class="brand-card brand-preview-card" aria-labelledby="brand-preview-heading">
        <h2 id="brand-preview-heading">Xem trước</h2>
        <div class="brand-stage">
          <canvas id="brand-preview" width="360" height="220" aria-label="Xem trước logo và chữ. Kéo từng lớp hoặc dùng thanh vị trí ngang và dọc." hidden></canvas>
          <span class="brand-empty">Chọn logo hoặc nhập chữ để xem trước</span>
        </div>
        <p>Kéo logo hoặc chữ để đổi vị trí. Cấu hình được lưu trên trình duyệt này.</p>
      </aside>
    </div>
  </details>
  <section id="single">
    <div class="operation-controls">
      <label>Thao tác
        <select id="image-operation">
          <option value="watermark">Xóa watermark</option>
          <option value="combined">Xóa watermark + tách nền</option>
          <option value="white">Nền trắng</option>
          <option value="transparent">Nền trong suốt</option>
          <option value="brand">Chỉ gắn logo hoặc chữ</option>
        </select>
      </label>
      <label id="background-engine-control" hidden>Công cụ tách nền
        <select id="background-engine">
          <option value="">Mặc định của dịch vụ</option>
        </select>
      </label>
      <label id="combined-background-control" hidden>Nền đầu ra
        <select id="combined-background">
          <option value="transparent">Trong suốt</option>
          <option value="white">Trắng</option>
        </select>
      </label>
      <p id="background-engine-note" hidden></p>
    </div>
    <form id="source-form" class="source">
      <label for="source-url">Link trực tiếp đến ảnh gốc (JPG, PNG hoặc WebP)</label>
      <input id="source-url" type="url" required maxlength="5000" placeholder="https://example.com/anh.jpg" title="Dán địa chỉ file ảnh, không phải đường dẫn trang sản phẩm.">
      <button type="submit">Xử lý từ link</button>
    </form>
    <div class="comparison">
      <figure>
        <figcaption>Ảnh gốc</figcaption>
        <div class="preview"><span id="original-placeholder">Chọn ảnh hoặc dán link</span><div class="frame"><img id="original" alt="Ảnh gốc" hidden><div id="keep-overlay" class="selection-overlay" hidden><div id="keep-box" class="selection-box" hidden></div></div></div></div>
        <label class="file">Chọn ảnh từ máy <input id="single-file" type="file" accept="image/png,image/jpeg,image/webp"></label>
      </figure>
      <figure>
        <figcaption>Kết quả</figcaption>
        <div class="preview"><span id="result-placeholder">Ảnh sau xử lý sẽ hiện tại đây</span><div class="frame" id="result-frame"><img id="result" alt="Ảnh sau xử lý" hidden><canvas id="result-brand-canvas" aria-label="Kéo logo hoặc chữ trực tiếp trên ảnh kết quả" hidden></canvas><div id="review-regions" aria-hidden="true" hidden></div><div id="crop-overlay" hidden><div id="crop-box" hidden></div></div></div></div>
        <div class="actions">
          <a id="download" class="button" download hidden>Tải ảnh</a>
          <button id="result-brand-toggle" type="button" aria-pressed="false" hidden>Di chuyển logo / chữ</button>
          <button id="crop-start" type="button" disabled>Cắt ảnh</button>
          <button id="crop-apply" type="button" hidden disabled>Áp dụng cắt</button>
          <button id="crop-cancel" type="button" hidden>Hủy cắt</button>
          <button id="crop-reset" type="button" hidden>Bỏ cắt</button>
        </div>
      </figure>
    </div>
    <div class="actions">
      <button id="reprocess" type="button" disabled>Xử lý lại ảnh</button>
      <button id="brush-toggle" type="button" disabled>Tô vùng còn sót</button>
      <button id="background-brush-toggle" type="button" aria-pressed="false" hidden disabled>Cọ xóa nền</button>
      <div id="keep-controls" class="keep-controls" hidden>
        <button id="keep-start" type="button" disabled>Khoanh vật cần giữ</button>
        <button id="keep-apply" type="button" hidden disabled>Tách vùng đã khoanh</button>
        <button id="keep-cancel" type="button" hidden>Hủy khoanh</button>
      </div>
      <label id="background-brush-size-control" hidden>Cỡ cọ <input id="background-brush-size" type="range" min="4" max="100" value="24"></label>
      <button id="brush-apply" type="button" hidden disabled>Xử lý vùng đã tô</button>
      <button id="review-toggle" type="button" hidden>Ẩn vùng nghi còn dấu</button>
    </div>
    <p id="single-status" role="status"></p>
  </section>
  <section id="batch" hidden>
    <form id="batch-form" class="batch-setup">
      <label>Ảnh cần xử lý <input id="batch-files" type="file" accept="image/png,image/jpeg,image/webp" multiple required></label>
      <label>Thao tác
        <select id="batch-operation">
          <option value="watermark">Xóa watermark</option>
          <option value="brand">Chỉ gắn logo hoặc chữ</option>
        </select>
      </label>
      <label>Mẫu logo (tùy chọn) <input id="template" type="file" accept="image/png,image/jpeg,image/webp"></label>
      <div class="actions"><button type="submit">Xử lý lô</button><button id="stop" type="button" disabled>Dừng sau ảnh hiện tại</button></div>
    </form>
    <p id="batch-status" role="status"></p>
    <ul id="batch-results"></ul>
  </section>
  <section id="products" hidden>
    <div class="product-batch-setup">
      <label>Website
        <select id="product-site" disabled><option value="">Đang tải website…</option></select>
      </label>
      <button type="button" id="refresh-product-site" disabled>Tải lại sản phẩm</button>
      <button type="button" id="process-product-site" class="product-primary" disabled>Chạy xử lý ảnh</button>
      <button type="button" id="stop-product-site" hidden>Dừng sau ảnh hiện tại</button>
    </div>
    <div id="product-run-summary" class="product-run-summary" hidden>
      <dl class="product-run-metrics">
        <div><dt>Lưu mới</dt><dd id="product-count-saved">0</dd></div>
        <div><dt>Đã có kết quả</dt><dd id="product-count-existing">0</dd></div>
        <div><dt>Chưa lưu</dt><dd id="product-count-review">0</dd></div>
        <div><dt>Lỗi</dt><dd id="product-count-failed">0</dd></div>
      </dl>
      <label class="product-progress-label" for="product-progress">Tiến độ <span id="product-progress-count"></span></label>
      <progress id="product-progress" value="0" max="1"></progress>
    </div>
    <p id="product-batch-status" role="status"></p>
    <div id="product-batch-list"><p class="product-empty">Chọn website để xem ảnh sản phẩm.</p></div>
    <div class="product-batch-paging">
      <button type="button" id="product-page-prev" disabled>Trang trước</button>
      <span id="product-page-label"></span>
      <button type="button" id="product-page-next" disabled>Trang sau</button>
    </div>
    <dialog id="product-image-dialog" aria-labelledby="product-image-title">
      <div class="product-dialog-header">
        <h2 id="product-image-title"></h2>
        <form method="dialog"><button type="submit">Đóng</button></form>
      </div>
      <div id="product-image-comparison" class="product-image-pair"></div>
      <div class="product-dialog-actions">
        <a id="product-result-download" class="button" download>Tải ảnh đã xử lý</a>
      </div>
    </dialog>
  </section>
  <canvas id="brush" aria-label="Tô vùng cần xử lý trên ảnh" hidden></canvas>
</div>`;
