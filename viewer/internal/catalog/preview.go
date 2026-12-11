package catalog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/images"
)

const previewHasContent = "COALESCE(title,'')<>''"
const previewHasImage = "COALESCE(processed_image_url,'')<>''"
const previewWhere = "site=$1 AND current=1 AND (" + previewHasContent + " OR " + previewHasImage + ")"
const previewColumns = `id,source_id,COALESCE(NULLIF(title,''),original_title),sku,brand,
	original_image,source_url,(` + previewHasImage + `),content_status,image_status`
const previewPageSize = 18

type previewSummary struct {
	ID             int64  `json:"id"`
	SourceID       int64  `json:"source_id"`
	Title          string `json:"title"`
	SKU            string `json:"sku"`
	Brand          string `json:"brand"`
	OriginalImage  string `json:"original_image"`
	SourceURL      string `json:"source_url"`
	ProcessedImage bool   `json:"processed_image"`
	ContentStatus  string `json:"content_status"`
	ImageStatus    string `json:"image_status"`
}

func (p *previewSummary) destinations() []any {
	return []any{&p.ID, &p.SourceID, &p.Title, &p.SKU, &p.Brand,
		&p.OriginalImage, &p.SourceURL, &p.ProcessedImage, &p.ContentStatus, &p.ImageStatus}
}

type previewProduct struct {
	previewSummary
	OriginalTitle          string                         `json:"original_title"`
	Category               string                         `json:"category"`
	CategoryPath           []websiteCategory              `json:"category_path"`
	Description            string                         `json:"description"`
	ShortDescription       string                         `json:"short_description"`
	SEOTitle               string                         `json:"seo_title"`
	MetaDescription        string                         `json:"meta_description"`
	OriginalCopy           string                         `json:"original_description"`
	SourceImages           []string                       `json:"source_images"`
	ImageGallery           []images.GalleryImage          `json:"image_gallery"`
	DocumentURLs           []string                       `json:"document_urls"`
	PrimaryDocumentURL     *string                        `json:"primary_document_url"`
	ManufacturerSourceURL  *string                        `json:"manufacturer_source_url"`
	ManufacturerSources    []string                       `json:"manufacturer_sources"`
	ManufacturerReferences []catalogManufacturerReference `json:"manufacturer_references"`
	Parts                  []catalogPart                  `json:"product_parts"`
	ProductDetails         []catalogProductDetail         `json:"product_details"`
	Specs                  []catalogSpec                  `json:"specifications"`
	ReviewNotes            []string                       `json:"review_notes"`
	ContentError           string                         `json:"content_error"`
	ImageError             string                         `json:"image_error"`
}

func (service *Service) preview(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	db, err := service.open(r.Context(), query.Get("site"), false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if item := query.Get("id"); item != "" {
		id, err := strconv.ParseInt(item, 10, 64)
		if err != nil || id <= 0 {
			httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Mã sản phẩm không hợp lệ."})
			return
		}
		service.previewItem(w, r, db, id)
		return
	}

	where := previewWhere
	args := []any{db.site}
	search := strings.TrimSpace(query.Get("q"))
	if search != "" && query.Get("status") == "" {
		where = "site=$1 AND current=1"
	}
	switch query.Get("status") {
	case "ready":
		where += " AND content_status='ready' AND image_status='ready' AND " + previewHasContent + " AND " + previewHasImage
	case "review":
		where += " AND (content_status='review' OR image_status='review')"
	}
	if search != "" {
		where += " AND (LOWER(COALESCE(title,'')) LIKE LOWER($2) ESCAPE '!' OR LOWER(original_title) LIKE LOWER($2) ESCAPE '!' OR LOWER(sku) LIKE LOWER($2) ESCAPE '!')"
		args = append(args, "%"+strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(search)+"%")
	}
	var total int64
	if err := db.QueryRowContext(r.Context(), "SELECT count(*) FROM products WHERE "+where, args...).Scan(&total); err != nil {
		catalogFailure(w, err)
		return
	}
	pages := max(1, (total+previewPageSize-1)/previewPageSize)
	page := httpx.IntParam(map[string]string{"page": query.Get("page")}, "page", 1, 1, pages)
	args = append(args, (page-1)*previewPageSize)
	rows, err := db.QueryContext(r.Context(), "SELECT "+previewColumns+" FROM products WHERE "+where+
		" ORDER BY CASE WHEN content_status='ready' AND image_status='ready' AND "+previewHasContent+
		" AND "+previewHasImage+" THEN 0 WHEN "+previewHasContent+" THEN 1 ELSE 2 END, id DESC LIMIT "+
		strconv.Itoa(previewPageSize)+" OFFSET $"+strconv.Itoa(len(args)), args...)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	defer rows.Close()
	items := make([]previewSummary, 0, previewPageSize)
	for rows.Next() {
		var item previewSummary
		if err := rows.Scan(item.destinations()...); err != nil {
			catalogFailure(w, err)
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		catalogFailure(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, M{"items": items, "page": page, "pages": pages, "total": total})
}

func (service *Service) previewItem(w http.ResponseWriter, r *http.Request, db *catalogDatabase, id int64) {
	var item previewProduct
	var work catalogWorkItem
	var specsJSON, notesJSON, snapshotJSON, categoriesJSON, docsJSON, galleryJSON, detailsJSON, sourcesJSON, partsJSON, referencesJSON string
	dest := append(item.destinations(), &item.OriginalTitle, &item.Category,
		&item.Description, &item.ShortDescription, &item.SEOTitle, &item.MetaDescription,
		&specsJSON, &notesJSON, &snapshotJSON, &categoriesJSON, &docsJSON, &galleryJSON, &detailsJSON, &item.ContentError, &item.ImageError,
		&work.ContentID, &work.Revision, &sourcesJSON, &partsJSON, &referencesJSON)
	err := db.QueryRowContext(r.Context(), "SELECT "+previewColumns+`,
		original_title,category,COALESCE(description,''),COALESCE(short_description,''),
		COALESCE(seo_title,''),COALESCE(meta_description,''),COALESCE(specifications_json,''),
		COALESCE(review_notes_json,''),COALESCE(source_snapshot_json,''),COALESCE(website_category_path_json,''),
		COALESCE(document_urls_json,''),COALESCE(image_gallery_json,''),COALESCE(product_details_json,''),
		COALESCE(content_error,''),COALESCE(image_error,''),content_id,source_revision,
		COALESCE(manufacturer_sources_json,'[]'),COALESCE(product_parts_json,'[]'),COALESCE(manufacturer_references_json,'[]')
		FROM products WHERE site=$1 AND current=1 AND id=$2`, db.site, id).Scan(dest...)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Không tìm thấy sản phẩm trong catalog."})
		return
	}
	if err != nil {
		catalogFailure(w, err)
		return
	}
	_ = json.Unmarshal([]byte(specsJSON), &item.Specs)
	_ = json.Unmarshal([]byte(notesJSON), &item.ReviewNotes)
	_ = json.Unmarshal([]byte(categoriesJSON), &item.CategoryPath)
	_ = json.Unmarshal([]byte(sourcesJSON), &item.ManufacturerSources)
	if len(item.ManufacturerSources) > 0 {
		item.ManufacturerSourceURL = &item.ManufacturerSources[0]
	}
	_ = json.Unmarshal([]byte(partsJSON), &item.Parts)
	_ = json.Unmarshal([]byte(referencesJSON), &item.ManufacturerReferences)

	var snapshot catalogProductSnapshot
	// Older snapshots may lack inline images. Image-only results may have no snapshot at all.
	work.SourceID, work.SourceURL = item.SourceID, item.SourceURL
	_, sourceSnapshot, _ := service.loadEvidence(db.site, work)
	_ = json.Unmarshal([]byte(galleryJSON), &item.ImageGallery)
	if len(item.ImageGallery) == 0 && sourceSnapshot.Source.ID != 0 {
		item.ImageGallery, _ = service.images.ProductGallery(r.Context(), db.site, item.SourceID)
	}
	if json.Unmarshal([]byte(snapshotJSON), &snapshot) != nil || snapshot.Source.ID != item.SourceID {
		snapshot = sourceSnapshot
	}
	item.OriginalCopy = snapshot.Product.Description
	item.SourceImages = append([]string{snapshot.Product.ImageURL}, snapshot.Product.ImageURLs...)
	item.SourceImages = append(item.SourceImages, sourceSnapshot.Product.ImageURLs...)
	_ = json.Unmarshal([]byte(docsJSON), &item.DocumentURLs)
	if len(item.DocumentURLs) == 0 {
		links := append(append([]string{}, snapshot.Product.Documents...), sourceSnapshot.Product.Documents...)
		item.DocumentURLs = normalizeDocumentURLs(item.SourceURL, links)
	}
	if len(item.DocumentURLs) > 0 {
		item.PrimaryDocumentURL = &item.DocumentURLs[0]
	}
	if len(item.Specs) == 0 {
		item.Specs = snapshot.Product.Specs
		if len(item.Specs) == 0 {
			item.Specs = sourceSnapshot.Product.Specs
		}
	}
	if json.Unmarshal([]byte(detailsJSON), &item.ProductDetails) != nil || len(item.ProductDetails) == 0 {
		item.ProductDetails = sourceSnapshot.Product.productDetails()
		if len(item.ProductDetails) == 0 {
			item.ProductDetails = snapshot.Product.productDetails()
		}
		if len(item.ProductDetails) == 0 {
			item.ProductDetails = sourceProductDetails(item.Specs, catalogSpec{Name: "Thương hiệu", Value: item.Brand})
		}
	}
	if len(item.CategoryPath) == 0 {
		item.CategoryPath = snapshot.Product.WebsiteCategoryPath
	}
	httpx.WriteJSON(w, http.StatusOK, item)
}
