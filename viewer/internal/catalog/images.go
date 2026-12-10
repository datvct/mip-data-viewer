package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"crawlviewer/internal/images"
)

func validCatalogImageURL(value string) bool {
	link, err := url.Parse(value)
	return err == nil && link.Hostname() != "" && link.User == nil && (link.Scheme == "http" || link.Scheme == "https")
}

const catalogImageEngine = "hybrid"
const pendingCatalogImages = `(image_status='pending' OR (image_status='ready' AND image_gallery_json IS NULL))`

func (service *Service) runImages(run *catalogRun, db *catalogDatabase, productID int64) {
	defer service.finishRun(run)
	if !run.acquire(service.imageSlot) {
		return
	}
	defer func() { <-service.imageSlot }()
	for {
		var item catalogWorkItem
		var missingSource bool
		var previousState string
		err := db.QueryRowContext(run.pause, `SELECT id,source_id,product_key,content_id,source_url,source_revision,original_title,
			(document_urls_json IS NULL OR source_payload_json IS NULL OR product_details_json IS NULL),image_status FROM products
			WHERE site=$1 AND current=1 AND (id=$2 OR ($2=0 AND `+pendingCatalogImages+`)) ORDER BY id LIMIT 1`, db.site, productID).
			Scan(&item.ID, &item.SourceID, &item.Key, &item.ContentID, &item.SourceURL, &item.Revision, &item.OriginalTitle, &missingSource, &previousState)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, context.Canceled) {
				recordTaskError(context.Background(), db, imageTask, err)
			}
			return
		}
		title := item.OriginalTitle
		if title == "" {
			title = fmt.Sprintf("Sản phẩm #%d", item.SourceID)
		}
		if !service.beginUnit(run, title) {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		status, result := service.images.ProcessProduct(ctx, images.ProductInput{
			Site: db.site, ID: item.SourceID, Engine: catalogImageEngine, RetainClean: true,
			Expected: &images.ProductIdentity{PageURL: item.SourceURL, ContentID: item.ContentID},
		})
		cancel()
		state, message, imageURL := result.Status, result.Error, result.URL
		if imageURL != "" && !validCatalogImageURL(imageURL) {
			state, message, imageURL = "error", "Ảnh chính chưa có URL lưu trữ HTTP(S) hợp lệ.", ""
		}
		gallery, _ := json.Marshal(result.Images)
		urls := make([]string, 0, len(result.Images))
		for _, image := range result.Images {
			if image.Status == "ready" && validCatalogImageURL(image.URL) {
				urls = append(urls, image.URL)
			}
		}
		urlsJSON, _ := json.Marshal(urls)
		var savedImageURL any = imageURL
		if len(result.Images) == 0 && state == "error" {
			// A failure before reading the gallery supplies no replacement data.
			savedImageURL, gallery, urlsJSON = nil, nil, nil
		}
		var documents, archive, details string
		if missingSource && status == http.StatusOK {
			if _, snapshot, err := service.loadEvidence(db.site, item); err == nil {
				documents = documentURLsJSON(item.SourceURL, snapshot.Product.Documents)
				details = sourceProductDetailsJSON(snapshot.Product.productDetails())
				archive, err = catalogSourceJSON(snapshot.sourceRecord)
				if err != nil {
					recordTaskError(context.Background(), db, imageTask, err)
					return
				}
			}
		}
		saved, err := db.Exec(`UPDATE products SET image_status=$1,
			processed_image_url=NULLIF(COALESCE($2,processed_image_url),''),
			image_error=NULLIF($3,''),
			document_urls_json=COALESCE(document_urls_json,NULLIF($4,'')),
			source_payload_json=COALESCE(source_payload_json,NULLIF($5,'')),
			image_gallery_json=COALESCE(NULLIF($6,''),image_gallery_json),
			processed_image_urls_json=COALESCE(NULLIF($7,''),processed_image_urls_json),
			product_details_json=COALESCE(product_details_json,NULLIF($8,''))
			WHERE id=$9 AND product_key=$10 AND source_revision=$11 AND site=$12 AND current=1 AND image_status=$13`,
			state, savedImageURL, message, documents, archive, string(gallery), string(urlsJSON), details, item.ID, item.Key, item.Revision, db.site, previousState)
		if err != nil {
			recordTaskError(context.Background(), db, imageTask, err)
			return
		}
		if n, err := saved.RowsAffected(); err == nil && n > 0 {
			recordCatalogActivity(context.Background(), db, "image")
		}
		if status == http.StatusServiceUnavailable {
			// Leave the remaining rows pending so the next run can resume.
			recordTaskError(context.Background(), db, imageTask, fmt.Errorf("Dịch vụ ảnh chưa sẵn sàng. %s", message))
			return
		}
		if productID != 0 {
			return
		}
	}
}

func primaryImageURLsJSON(imageURL string) string {
	urls := []string{}
	if imageURL != "" {
		urls = append(urls, imageURL)
	}
	value, _ := json.Marshal(urls)
	return string(value)
}

func backfillProcessedImageURLs(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,processed_image_url FROM products
		WHERE processed_image_urls_json IS NULL AND COALESCE(processed_image_url,'')<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type legacyImage struct {
		id  int64
		url string
	}
	var missing []legacyImage
	for rows.Next() {
		var item legacyImage
		if err := rows.Scan(&item.id, &item.url); err != nil {
			return err
		}
		missing = append(missing, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range missing {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET processed_image_urls_json=$1 WHERE id=$2 AND processed_image_urls_json IS NULL",
			primaryImageURLsJSON(item.url), item.id); err != nil {
			return err
		}
	}
	return nil
}
