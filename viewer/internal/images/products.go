package images

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"crawlviewer/internal/imageprocessor"
)

type ProductInput struct {
	Site        string           `json:"site"`
	ID          int64            `json:"id"`
	Engine      string           `json:"engine"`
	Template    string           `json:"template"`
	RetainClean bool             `json:"-"`
	Expected    *ProductIdentity `json:"-"`
}

type ProductIdentity struct {
	PageURL, ContentID string
}

// ReusableProductImageURL checks saved images whose original can be resolved
// from the primary image field alone. The image worker checks fallbacks in body.
func ReusableProductImageURL(pageURL, primary, savedSource, savedURL string) string {
	if savedURL == "" || savedSource == "" {
		return ""
	}
	base, _ := url.Parse(pageURL)
	if original := resolveProductImageURL(base, primary); original != nil &&
		(savedSource == original.String() || savedSource == primary) {
		return savedURL
	}
	return ""
}

type ProductGalleryResult struct {
	Title       string         `json:"title,omitempty"`
	Status      string         `json:"status"`
	URL         string         `json:"url,omitempty"`
	Images      []GalleryImage `json:"images,omitempty"`
	Saved       bool           `json:"saved"`
	Skipped     bool           `json:"skipped"`
	NeedsReview bool           `json:"needs_review"`
	NoMatch     bool           `json:"no_match"`
	Error       string         `json:"error,omitempty"`
}

func (service *Service) ProcessProduct(parent context.Context, input ProductInput) (int, ProductGalleryResult) {
	problem := func(code int, message string) (int, ProductGalleryResult) {
		return code, ProductGalleryResult{Status: "error", Error: message}
	}
	// A single slot protects against duplicate work across the image tab and catalog.
	select {
	case service.productSlot <- struct{}{}:
		defer func() { <-service.productSlot }()
	case <-parent.Done():
		return problem(http.StatusRequestTimeout, "Đã hết thời gian chờ lượt xử lý ảnh.")
	}
	productDB, _, err := service.sources.Open(input.Site)
	if err != nil {
		return problem(http.StatusNotFound, "Không tìm thấy dữ liệu website của sản phẩm.")
	}
	product, err := service.productImageSet(parent, productDB, input.Site, input.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return problem(http.StatusNotFound, "Sản phẩm không còn ảnh nguồn để xử lí.")
	}
	if err != nil {
		return problem(http.StatusInternalServerError, "Không đọc được trạng thái gallery ảnh.")
	}
	if input.Expected != nil && *input.Expected != product.identity {
		return problem(http.StatusConflict, "Bản ghi sản phẩm đã đổi. Chạy lại catalog để đọc dữ liệu mới.")
	}
	if len(product.gallery) == 0 {
		return http.StatusUnprocessableEntity, ProductGalleryResult{Status: "missing", Error: "Bản ghi sản phẩm chưa có URL ảnh nguồn hợp lệ."}
	}

	status := http.StatusOK
	changed := false
	for index := range product.gallery {
		image := &product.gallery[index]
		if image.Status == "ready" {
			continue
		}
		if parent.Err() != nil {
			break
		}
		changed = true
		code := service.processGalleryImage(parent, input, product.identity, index == 0, image)
		if err := service.saveGalleryImage(parent, input.Site, product.identity, *image); err != nil {
			image.Status, image.Error, image.URL = "error", "Không ghi được kết quả từng ảnh vào DB.", ""
			status = http.StatusInternalServerError
			break
		}
		if code == http.StatusServiceUnavailable {
			status = code
			break
		}
	}
	return status, summarizeProductGallery(product, !changed)
}

func summarizeProductGallery(product productImageSet, skipped bool) ProductGalleryResult {
	result := ProductGalleryResult{Title: product.title, URL: product.gallery[0].URL, Images: product.gallery, Skipped: skipped}
	var ready, noMatch, failed int
	for _, image := range product.gallery {
		switch image.Status {
		case "ready":
			ready++
		case "no_match":
			noMatch++
		case "error":
			failed++
		}
		if result.Error == "" && image.Error != "" {
			result.Error = image.Error
		}
	}
	switch {
	case ready == len(product.gallery):
		result.Status, result.Saved = "ready", true
	case noMatch == len(product.gallery):
		result.Status, result.NoMatch = "no_match", true
	case failed > 0:
		// Retain accepted images, and let retry process only the missing results.
		result.Status = "error"
	default:
		result.Status, result.NeedsReview = "review", true
	}
	return result
}

func (service *Service) processGalleryImage(parent context.Context, input ProductInput, identity ProductIdentity, primary bool, image *GalleryImage) int {
	fail := func(status int, message string) int {
		image.Status, image.Error, image.URL, image.objectKey = "error", message, "", ""
		return status
	}
	ctx, cancel := context.WithTimeout(parent, 240*time.Second)
	defer cancel()
	sourceCtx, cancelSource := context.WithTimeout(ctx, 25*time.Second)
	original, _, err := service.readStoredProductImage(sourceCtx, image.SourceURL)
	cancelSource()
	if err != nil {
		return fail(http.StatusUnprocessableEntity, err.Error())
	}
	processorCtx, cancelProcessor := context.WithTimeout(ctx, imageprocessor.WatermarkTimeout)
	defer cancelProcessor()
	response, err := service.processor.RemoveWatermark(processorCtx, imageprocessor.WatermarkInput{
		Image: base64.StdEncoding.EncodeToString(original), Engine: input.Engine, Template: input.Template,
		RetainClean: input.RetainClean,
	})
	if err != nil {
		return fail(http.StatusServiceUnavailable, "Chưa kết nối được dịch vụ xử lí ảnh cục bộ. Hãy chạy ./run-local.sh.")
	}
	defer response.Body.Close()
	processed, problem := imageprocessor.ReadWatermarkResult(response)
	if problem != nil {
		return fail(problem.Status, problem.Error())
	}
	if processed.NoMatch {
		image.Status, image.Error = "no_match", ""
		return http.StatusOK
	}
	if processed.NeedsReview {
		image.Status, image.Error = "review", ""
		return http.StatusOK
	}
	objectKey, publicURL, err := saveProcessedImage(ctx, input.Site, input.ID, image.SourceURL, processed.Image)
	if err != nil {
		return fail(http.StatusBadGateway, err.Error())
	}
	if primary {
		ref := productImageRef{source: image.SourceURL, url: publicURL, key: objectKey}
		if err := service.writeProductImageRow(ctx, input.Site, input.ID, identity, ref, false); err != nil {
			return fail(http.StatusInternalServerError, "Ảnh đã lên MinIO nhưng chưa ghi được URL ảnh chính vào dòng sản phẩm.")
		}
	}
	image.Status, image.Error, image.URL, image.objectKey = "ready", "", publicURL, objectKey
	return http.StatusOK
}

// AttachProductResult adds the saved image URL to an item sent to the browser.
func (service *Service) AttachProductResult(item M) {
	site, _ := item["site"].(string)
	id, _ := item["id"].(int64)
	raw, _ := item["data"].(json.RawMessage)
	primary, _ := item["image"].(string)
	pageURL, _ := item["url"].(string)
	savedSource, _ := item["processed_image_source"].(string)
	savedURL, _ := item["processed_image_url"].(string)
	if savedURL == "" || (savedSource != primary && savedSource != productImageSource(pageURL, primary, raw)) {
		item["processed_image_url"] = service.processedImageLink(site, id, pageURL, primary, raw)
	}
	delete(item, "processed_image_key")
	delete(item, "processed_image_source")
}
