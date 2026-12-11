package images

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/imageprocessor"
)

const (
	imageMaxBytes   = 10 << 20
	imageMaskMax    = 512 << 10
	imageRequestMax = 15 << 20
	// A processed 12 megapixel image can expand to almost 48 MB as RGBA PNG.
	imagePreviewMax = 48 << 20
)

// imageProcessAPI proxies watermark previews to the image processor.
func (service *Service) imageProcessAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ POST."})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		httpx.WriteJSON(w, http.StatusUnsupportedMediaType, M{"error": "Yêu cầu JSON không hợp lệ."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, imageRequestMax)
	var input imageprocessor.WatermarkInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, M{"error": "Ảnh gửi lên vượt quá giới hạn dung lượng."})
			return
		}
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Dữ liệu xử lí ảnh không hợp lệ."})
		return
	}
	if err := ensureJSONEnd(r.Body); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Dữ liệu xử lí ảnh không hợp lệ."})
		return
	}
	if !validImageBase64(input.Image, imageMaxBytes, false) ||
		!validImageBase64(input.Template, imageMaskMax, true) ||
		!validImageBase64(input.Mask, imageMaskMax, true) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Ảnh, mẫu logo hoặc vùng tô không hợp lệ hoặc vượt quá dung lượng cho phép."})
		return
	}
	service.imageJobs.run(w, r, imageprocessor.WatermarkTimeout, func(ctx context.Context, w http.ResponseWriter) {
		service.writeWatermarkResult(ctx, w, input)
	})
}

func (service *Service) writeWatermarkResult(ctx context.Context, w http.ResponseWriter, input imageprocessor.WatermarkInput) {
	ctx, cancel := context.WithTimeout(ctx, imageprocessor.WatermarkTimeout)
	defer cancel()
	response, err := service.processor.RemoveWatermark(ctx, input)
	if err != nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, M{"error": "Chưa kết nối được dịch vụ xử lí ảnh cục bộ. Hãy chạy ./run-local.sh."})
		return
	}
	defer response.Body.Close()
	imageprocessor.CopyMetadata(w.Header(), response.Header)
	if value := response.Header.Get("Content-Type"); value != "" {
		w.Header().Set("Content-Type", value)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, imagePreviewMax))
}

// imageBackgroundAPI proxies the processor's /background operation for the embedded preview UI.
func (service *Service) imageBackgroundAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ POST."})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		httpx.WriteJSON(w, http.StatusUnsupportedMediaType, M{"error": "Yêu cầu JSON không hợp lệ."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, imageRequestMax)
	var input imageprocessor.BackgroundInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteJSON(w, http.StatusRequestEntityTooLarge, M{"error": "Ảnh gửi lên vượt quá giới hạn dung lượng."})
			return
		}
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Dữ liệu tách nền không hợp lệ."})
		return
	}
	if err := ensureJSONEnd(r.Body); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Dữ liệu tách nền không hợp lệ."})
		return
	}
	if input.Background != "white" && input.Background != "transparent" {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Chọn nền trắng hoặc nền trong suốt."})
		return
	}
	if !validImageBase64(input.Image, imageMaxBytes, false) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Ảnh không hợp lệ hoặc vượt quá 10 MB."})
		return
	}
	service.imageJobs.run(w, r, imageprocessor.BackgroundTimeout, func(ctx context.Context, w http.ResponseWriter) {
		service.writeBackgroundResult(ctx, w, input)
	})
}

func (service *Service) writeBackgroundResult(ctx context.Context, w http.ResponseWriter, input imageprocessor.BackgroundInput) {
	ctx, cancel := context.WithTimeout(ctx, imageprocessor.BackgroundTimeout)
	defer cancel()
	response, err := service.processor.ChangeBackground(ctx, input)
	if err != nil {
		engine := service.processor.BackgroundEngine(input)
		label := "dịch vụ tách nền OpenCV"
		if engine == "withoutbg" {
			label = "dịch vụ withoutBG v4"
		}
		if errors.Is(err, context.DeadlineExceeded) {
			httpx.WriteJSON(w, http.StatusGatewayTimeout, M{"error": "Đã hết thời gian chờ " + label + ". Kiểm tra log và tài nguyên máy chủ."})
		} else {
			httpx.WriteJSON(w, http.StatusServiceUnavailable, M{"error": "Không nhận được phản hồi từ " + label + ". Kiểm tra trạng thái và log của dịch vụ trên máy chủ."})
		}
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(response.Body, 1<<20))
		return
	}
	if response.Header.Get("Content-Type") != "image/png" {
		httpx.WriteJSON(w, http.StatusBadGateway, M{"error": "Dịch vụ tách nền trả về định dạng không hợp lệ."})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(response.Body, imagePreviewMax))
}

func (service *Service) imageCapabilitiesAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ GET."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	response, err := service.processor.Capabilities(ctx)
	if err != nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, M{"error": "Chưa kết nối được dịch vụ xử lý ảnh."})
		return
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 32<<10))
	if err != nil || response.StatusCode != http.StatusOK || !json.Valid(body) {
		httpx.WriteJSON(w, http.StatusBadGateway, M{"error": "Dịch vụ ảnh chưa cung cấp danh sách công cụ."})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

func validImageBase64(value string, maxBytes int, optional bool) bool {
	if value == "" {
		return optional
	}
	if len(value) > base64.StdEncoding.EncodedLen(maxBytes) {
		return false
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) > 0 && len(decoded) <= maxBytes
}

func ensureJSONEnd(body io.Reader) error {
	var extra any
	if err := json.NewDecoder(body).Decode(&extra); err != io.EOF {
		return errors.New("dữ liệu thừa sau JSON")
	}
	return nil
}

// imageSourceAPI pins DNS to a public IP,
// follow a short redirect chain, then identify the image from its bytes.
func imageSourceAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ POST."})
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		httpx.WriteJSON(w, http.StatusUnsupportedMediaType, M{"error": "Yêu cầu JSON không hợp lệ."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6000)
	var input struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.URL) == 0 || len(input.URL) > 5000 {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Link ảnh không hợp lệ."})
		return
	}
	if err := ensureJSONEnd(r.Body); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Link ảnh không hợp lệ."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	body, mime, err := downloadPublicSourceImage(ctx, input.URL)
	if err != nil {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, M{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if mime == "image/svg+xml" {
		w.Header().Set("Content-Disposition", "attachment")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
