import { imageAccept } from './image-source.js';

function brandNumber(id, label, min, max, unit) {
  return `<span class="brand-number">
    <input id="${id}-number" type="number" min="${min}" max="${max}" step="1"
      aria-label="${label} (${unit === "%" ? "phần trăm" : "độ"})">
    <span aria-hidden="true">${unit}</span>
  </span>`;
}

function brandRange(id, label, min, max) {
  return `<div class="brand-parameter">
    <label for="${id}">${label}</label>
    <div class="brand-value-controls">
      <input id="${id}" type="range" min="${min}" max="${max}">
      ${brandNumber(id, label, min, max, "%")}
    </div>
  </div>`;
}

function brandAngle(id, label) {
  return `<div class="brand-parameter">
    <label for="${id}">${label}</label>
    <div class="brand-value-controls">
      <select id="${id}">
        <option value="0">Ngang</option><option value="-35">Chéo lên</option><option value="35">Chéo xuống</option>
      </select>
      ${brandNumber(id, label, -180, 180, "°")}
    </div>
  </div>`;
}

const brandLibraryTemplate = `<details id="brand-panel" class="brand-panel" data-active-layer="logo">
    <summary>Logo thương hiệu</summary>
    <div class="brand-workspace">
      <div class="brand-settings">
        <div class="brand-switcher" role="group" aria-label="Lớp thương hiệu">
          <button type="button" id="brand-tab-logo" data-brand-tab="logo" aria-controls="brand-logo-card" aria-pressed="true">Logo</button>
          <button type="button" id="brand-tab-text" data-brand-tab="text" aria-controls="brand-text-card" aria-pressed="false">Chữ</button>
        </div>
        <section class="brand-card" id="brand-logo-card" aria-labelledby="brand-logo-heading">
          <h2 id="brand-logo-heading">Logo</h2>
          <div class="brand-fields">
            <label>
              <span>Logo đã lưu <span id="brand-logo-count">(0)</span></span>
              <select id="brand-logo" aria-label="Chọn logo để thêm vào ảnh"><option value="">Chọn logo để thêm</option></select>
            </label>
            <div class="brand-library-actions">
              <label class="brand-upload">Tải nhiều logo<input id="brand-files" type="file" accept="${imageAccept}" aria-describedby="brand-upload-hint" multiple></label>
              <button id="brand-delete" type="button" title="Xóa logo khỏi thư viện" hidden>Xóa logo</button>
            </div>
          </div>
          <p id="brand-upload-hint">Bạn cũng có thể kéo thả nhiều file vào khu vực Logo.</p>
          <form id="brand-url-form" class="brand-url-form">
            <label for="brand-url">Link ảnh logo</label>
            <input id="brand-url" type="url" maxlength="5000" placeholder="https://example.com/logo.svg" required>
            <button id="brand-url-submit" type="submit">Thêm từ link</button>
          </form>
          <div id="brand-options" hidden>
            <div class="brand-fields">
              <label>
                <span>Logo đang gắn <span id="brand-layer-count"></span></span>
                <select id="brand-active-logo" aria-label="Chọn lớp logo để chỉnh"></select>
              </label>
              <div class="brand-library-actions">
                <button id="brand-layer-remove" type="button">Bỏ lớp này</button>
              </div>
            </div>
            <div class="brand-fields brand-placement">
              <label>Vị trí nhanh <select id="brand-position">
                <option value="">Tùy chỉnh</option>
                <option value="0,0">Góc trên trái</option><option value="100,0">Góc trên phải</option>
                <option value="50,50">Giữa ảnh</option><option value="50,100">Giữa cạnh dưới</option>
                <option value="0,100">Góc dưới trái</option><option value="100,100">Góc dưới phải</option>
              </select></label>
              ${brandAngle("brand-angle", "Góc xoay")}
              ${brandRange("brand-x", "Vị trí ngang", 0, 100)}
              ${brandRange("brand-y", "Vị trí dọc", 0, 100)}
              ${brandRange("brand-size", "Kích thước", 5, 80)}
              ${brandRange("brand-opacity", "Độ đậm", 10, 100)}
            </div>
          </div>
        </section>
        <section class="brand-card" id="brand-text-card" aria-labelledby="brand-text-heading">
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
              ${brandAngle("brand-text-angle", "Góc xoay chữ")}
              ${brandRange("brand-text-size", "Kích thước", 5, 95)}
              ${brandRange("brand-text-x", "Vị trí ngang", 0, 100)}
              ${brandRange("brand-text-y", "Vị trí dọc", 0, 100)}
              ${brandRange("brand-text-opacity", "Độ đậm", 10, 100)}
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
  </details>`;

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
      <label for="source-url">Link trực tiếp đến ảnh gốc</label>
      <input id="source-url" type="url" required maxlength="5000" placeholder="https://example.com/anh.jpg" aria-describedby="source-formats" title="Dán link mở trực tiếp ảnh, kể cả link không có đuôi tệp.">
      <button type="submit">Xử lý từ link</button>
    </form>
    <div class="comparison">
      <figure class="original-card">
        <figcaption>Ảnh gốc</figcaption>
        <div class="preview"><span id="original-placeholder">Chọn ảnh hoặc dán link</span><div class="frame"><img id="original" alt="Ảnh gốc" hidden><div id="keep-overlay" class="selection-overlay" hidden><div id="keep-box" class="selection-box" hidden></div></div></div></div>
        <label class="file">
          Chọn ảnh từ máy <input id="single-file" type="file" accept="${imageAccept}" aria-describedby="source-formats">
          <small id="source-formats">JPG, PNG, WebP, GIF, SVG, BMP, AVIF, ICO</small>
        </label>
      </figure>
      <figure class="result-card">
        <figcaption class="result-caption">
          <span>Kết quả</span><span id="result-dimensions" aria-live="polite" hidden></span>
        </figcaption>
        <div class="preview">
          <span id="result-placeholder">Ảnh sau xử lý sẽ hiện tại đây</span>
          <div class="frame" id="result-frame">
            <img id="result" alt="Ảnh sau xử lý" hidden>
            <canvas id="result-brand-canvas" tabindex="0" aria-label="Chỉnh logo và chữ trên ảnh. Nhấn Delete để gỡ lớp đang chọn." hidden></canvas>
            <button id="result-brand-copy" type="button" aria-label="Nhân đôi logo" title="Nhân đôi logo" hidden>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="9" y="9" width="12" height="12" rx="2"/>
                <path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/>
              </svg>
            </button>
            <button id="result-brand-clear-background" type="button" aria-label="Xóa nền logo" title="Xóa nền logo" hidden>
              <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m7 20-4-4a2 2 0 0 1 0-3L13 3a2 2 0 0 1 3 0l5 5a2 2 0 0 1 0 3l-9 9H7Zm1-11 8 8m-4 3h9"/>
              </svg>
            </button>
            <div id="review-regions" aria-hidden="true" hidden></div>
            <div id="crop-overlay" hidden>
              <div id="crop-box" hidden>
                <button id="crop-move" type="button" aria-label="Di chuyển vùng cắt bằng các phím mũi tên" title="Kéo để di chuyển vùng cắt">
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M12 3v18M3 12h18m-12-6 3-3 3 3m-6 12 3 3 3-3M6 9l-3 3 3 3m12-6 3 3-3 3"/>
                  </svg>
                </button>
                <button type="button" class="crop-corner" data-crop-corner="nw" aria-label="Đổi kích thước từ góc trên trái" title="Kéo để đổi kích thước"></button>
                <button type="button" class="crop-corner" data-crop-corner="ne" aria-label="Đổi kích thước từ góc trên phải" title="Kéo để đổi kích thước"></button>
                <button type="button" class="crop-corner" data-crop-corner="sw" aria-label="Đổi kích thước từ góc dưới trái" title="Kéo để đổi kích thước"></button>
                <button type="button" class="crop-corner" data-crop-corner="se" aria-label="Đổi kích thước từ góc dưới phải" title="Kéo để đổi kích thước"></button>
              </div>
            </div>
          </div>
        </div>
        <div id="crop-settings" class="crop-settings" hidden>
          <label>Tỷ lệ nhanh
            <select id="crop-ratio">
              <option value="">Tự do</option>
              <option value="1:1">Hình vuông · 1:1</option>
              <option value="4:3">Ngang · 4:3</option>
              <option value="16:9">Ngang · 16:9</option>
              <option value="3:4">Dọc · 3:4</option>
              <option value="9:16">Dọc · 9:16</option>
            </select>
          </label>
          <label>Rộng (px)<input id="crop-width" type="number" min="1" step="1" inputmode="numeric"></label>
          <label>Cao (px)<input id="crop-height" type="number" min="1" step="1" inputmode="numeric"></label>
        </div>
        <div class="actions">
          <a id="download" class="button" download hidden>Tải ảnh</a>
          <button id="result-brand-toggle" type="button" aria-pressed="false" title="Kéo, đổi cỡ hoặc xoay logo và chữ trên ảnh" hidden>Kéo / xoay</button>
          <button id="crop-start" type="button" disabled>Cắt ảnh</button>
          <button id="crop-apply" type="button" hidden disabled>Áp dụng cắt</button>
          <button id="crop-cancel" type="button" hidden>Hủy cắt</button>
          <button id="crop-reset" type="button" hidden>Bỏ cắt</button>
          <button id="result-logo-settings-toggle" class="result-settings-button" type="button"
            aria-expanded="false" aria-controls="result-logo-settings">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" aria-hidden="true">
              <path d="m10 3-.6 2.4-2 .9-2.2-.9-2 3.4 1.7 1.6v2.3l-1.7 1.7 2 3.4 2.2-.9 2 .9.6 2.2h4l.6-2.2 2-.9 2.2.9 2-3.4-1.7-1.7v-2.3l1.7-1.6-2-3.4-2.2.9-2-.9L14 3z"/>
              <circle cx="12" cy="11.5" r="3"/>
            </svg>
            <span id="result-logo-settings-label">Chỉnh logo</span>
          </button>
          <label class="result-keep-brand">
            <input id="result-keep-brand" type="checkbox" checked>
            Giữ logo và chữ cho ảnh sau
          </label>
          <button id="result-logo-remove" type="button" hidden>Bỏ logo khỏi ảnh</button>
        </div>
      </figure>
      <section id="result-logo-settings" class="result-logo-settings" aria-labelledby="result-logo-heading" hidden>
        <header class="result-logo-header">
          <h2 id="result-logo-heading">Chỉnh logo</h2>
          <button id="result-logo-close" type="button">Về ảnh gốc</button>
        </header>
        <div id="result-logo-body" class="result-logo-body">
          ${brandLibraryTemplate}
        </div>
        <footer class="result-logo-footer">
          <button id="result-logo-apply" type="button" disabled>Áp dụng vào ảnh</button>
        </footer>
      </section>
    </div>
    <div class="actions">
      <button id="reprocess" type="button" disabled>Xử lý lại ảnh</button>
      <button id="brush-toggle" type="button" disabled>Tô vùng còn sót</button>
      <button id="background-brush-toggle" type="button" aria-pressed="false" hidden disabled>Cọ xóa nền</button>
      <button id="mask-view" type="button" hidden>Xem vùng giữ / xóa</button>
      <dialog id="mask-dialog" aria-label="Mặt nạ tách nền">
        <strong>Trắng giữ lại · Đen xóa · Xám giữ một phần</strong>
        <canvas id="mask-preview" style="display:block;max-width:80vw;max-height:65vh;margin:12px auto"></canvas>
        <button type="button" id="mask-close">Đóng</button>
      </dialog>
      <div id="keep-controls" class="keep-controls" hidden>
        <button id="keep-start" type="button" disabled>Khoanh vật cần giữ</button>
        <button id="keep-apply" type="button" hidden disabled>Tách vùng đã khoanh</button>
        <button id="keep-cancel" type="button" hidden>Hủy khoanh</button>
      </div>
      <label id="background-brush-size-control" hidden>
        <select id="brush-effect" aria-label="Thao tác cọ">
          <option value="erase">Xóa nền</option>
          <option value="restore">Khôi phục chi tiết</option>
        </select> Cỡ cọ <input id="background-brush-size" type="range" min="4" max="100" value="24"></label>
      <div class="actions" id="correction-controls" hidden>
        <select id="correction-action" aria-label="Cách xử lý vùng tô">
          <option value="erase">Xóa watermark</option>
          <option value="keep">Khôi phục từ ảnh gốc</option>
        </select>
        <label><input id="remember-correction" type="checkbox"> Lưu mẫu trên máy này</label>
        <button id="use-correction" type="button" hidden>Dùng vùng tô gợi ý</button>
        <button id="forget-corrections" type="button">Xóa mẫu đã học</button>
      </div>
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
