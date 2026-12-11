package images

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/imageprocessor"
	"crawlviewer/internal/source"

	minio "github.com/minio/minio-go/v7"
)

func (service *Service) imageSitesAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ GET."})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, M{"sites": service.sources.AvailableSites()})
}

func (service *Service) imageProductAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ GET."})
		return
	}
	params := r.URL.Query()
	site := params.Get("site")
	if !source.ValidSite(site) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Chọn một website hợp lệ."})
		return
	}
	db, mtime, err := service.sources.Open(site)
	if err != nil {
		var missing source.NotFound
		if errors.As(err, &missing) {
			httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Website chưa có dữ liệu sản phẩm."})
		} else {
			httpx.WriteJSON(w, http.StatusInternalServerError, M{"error": "Không mở được dữ liệu website."})
		}
		return
	}
	page := httpx.IntParam(map[string]string{"page": params.Get("page")}, "page", 1, 1, 1<<30)
	per := httpx.IntParam(map[string]string{"per": params.Get("per")}, "per", 24, 1, 100)
	total, items, err := service.sources.ProductsWithImages(r.Context(), db, mtime, site, page, per, params.Get("order") == "processed")
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, M{"error": err.Error()})
		return
	}
	type galleryRow struct {
		source.ProductImage
		Gallery []GalleryImage `json:"image_gallery"`
	}
	pageItems := make([]galleryRow, 0, len(items))
	for _, item := range items {
		product, err := service.productImageSet(r.Context(), db, site, item.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, M{"error": "Không đọc được trạng thái gallery ảnh."})
			return
		}
		item.ResultURL, item.Processed = "", false
		if len(product.gallery) > 0 {
			result := summarizeProductGallery(product, true)
			item.SourceURL, item.ResultURL, item.Processed = product.gallery[0].SourceURL, result.URL, result.Saved
		}
		pageItems = append(pageItems, galleryRow{ProductImage: item, Gallery: product.gallery})
	}
	httpx.WriteJSON(w, http.StatusOK, M{"site": site, "total": total, "page": page, "per": per, "items": pageItems})
}

func (service *Service) processProductImageAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteJSON(w, http.StatusMethodNotAllowed, M{"error": "Chỉ hỗ trợ POST."})
		return
	}
	if !service.isAdmin(r) {
		httpx.WriteJSON(w, http.StatusForbidden, M{"error": "Chỉ tài khoản quản trị mới được chạy xử lí và lưu ảnh."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, imageMaskMax+4096)
	var input ProductInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID <= 0 || !source.ValidSite(input.Site) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Sản phẩm không hợp lệ."})
		return
	}
	if err := ensureJSONEnd(r.Body); err != nil {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Yêu cầu xử lí ảnh không hợp lệ."})
		return
	}
	if !validImageBase64(input.Template, imageMaskMax, true) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Mẫu logo không hợp lệ hoặc vượt quá 512 KB."})
		return
	}
	service.imageJobs.run(w, r, imageprocessor.BackgroundTimeout, func(ctx context.Context, w http.ResponseWriter) {
		status, result := service.ProcessProduct(ctx, input)
		httpx.WriteJSON(w, status, result)
	})
}

// productImageResultAPI serves saved objects to signed-in viewers, including private buckets.
func (service *Service) productImageResultAPI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	site := r.URL.Query().Get("site")
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 || !source.ValidSite(site) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	db, _, err := service.sources.Open(site)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	product, err := service.productImageSet(ctx, db, site, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	imageID := r.URL.Query().Get("image")
	var key string
	for i, image := range product.gallery {
		if (imageID == "" && i == 0) || image.ID == imageID {
			key = image.objectKey
			break
		}
	}
	if key == "" {
		http.NotFound(w, r)
		return
	}
	client, bucket, _, err := processedImageStorage()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	object, err := client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer object.Close()
	body, err := io.ReadAll(io.LimitReader(object, (20<<20)+1))
	mime, _ := sniffProductImage(body)
	if err != nil || len(body) > 20<<20 || mime != "image/webp" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.URL.Query().Get("download") == "1" {
		filename := fmt.Sprintf("%s-%d", site, id)
		if imageID != "" {
			filename += "-" + imageID
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.webp"`, filename))
	}
	_, _ = w.Write(body)
}
