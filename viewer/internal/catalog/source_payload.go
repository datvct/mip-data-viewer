package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
)

func catalogSourceJSON(record M) (string, error) {
	if record == nil {
		return "", nil
	}
	payload := make(M, len(record))
	for key, value := range record {
		switch key {
		case "processed_image_url", "processed_image_key", "processed_image_source":
			// Image results have their own authoritative storage.
			continue
		}
		if raw, ok := value.(json.RawMessage); ok && !json.Valid(raw) {
			value = string(raw)
		}
		payload[key] = value
	}
	body, err := json.Marshal(payload)
	return string(body), err
}

// BackfillSourcePayloads archives crawler data for existing results in place.
// It uses source revisions to avoid attaching a newer crawl to an older draft.
func (service *Service) BackfillSourcePayloads(ctx context.Context) {
	for _, site := range service.sources.AvailableSites() {
		if ctx.Err() != nil {
			return
		}
		db, err := service.open(ctx, site, false)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			log.Printf("Catalog nguồn (%s): %v", site, err)
			continue
		}
		saved, skipped, err := service.backfillSourcePayloads(ctx, db)
		if err != nil {
			log.Printf("Catalog nguồn (%s): %v", site, err)
		}
		if saved != 0 || skipped != 0 {
			log.Printf("Catalog nguồn (%s): đã lưu %d bản ghi, %d bản ghi chưa đối chiếu được với nguồn hiện tại", site, saved, skipped)
		}
	}
}

func (service *Service) backfillSourcePayloads(ctx context.Context, db *catalogDatabase) (saved, skipped int64, err error) {
	var after int64
	for {
		items, err := sourcePayloadWork(ctx, db, after)
		if err != nil || len(items) == 0 {
			return saved, skipped, err
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return saved, skipped, err
			}
			record, err := service.loadProductSource(db.site, item)
			if err != nil {
				skipped++
				continue
			}
			payload, err := catalogSourceJSON(record)
			if err != nil {
				return saved, skipped, err
			}
			var documents, sourceParts any
			var body catalogSourceBody
			if raw, ok := record["data"].(json.RawMessage); ok && json.Unmarshal(raw, &body) == nil {
				documents = documentURLsJSON(item.SourceURL, body.documentURLs(item.SourceURL))
				sourceParts = sourcePartsJSON(body.sourceParts())
			}
			var specs []catalogSpec
			if raw, ok := record["clean"].(json.RawMessage); ok {
				specs = sourceSpecsFromClean(raw)
			}
			brand, _ := record["brand"].(string)
			details := sourceProductDetailsJSON(body.productDetails(specs, brand))
			result, err := db.ExecContext(ctx, `UPDATE products SET source_payload_json=COALESCE(source_payload_json,$1),
				document_urls_json=COALESCE(document_urls_json,$2),
				product_details_json=COALESCE(product_details_json,$3),
				source_parts_json=COALESCE(source_parts_json,$4)
				WHERE id=$5 AND site=$6 AND source_id=$7 AND source_revision=$8 AND current=1
				AND (source_payload_json IS NULL OR source_parts_json IS NULL)`,
				payload, documents, details, sourceParts, item.ID, db.site, item.SourceID, item.Revision)
			if err != nil {
				return saved, skipped, err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return saved, skipped, err
			}
			saved += n
		}
		after = items[len(items)-1].ID
	}
}

func sourcePayloadWork(ctx context.Context, db *catalogDatabase, after int64) ([]catalogWorkItem, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,source_id,content_id,source_url,source_revision
		FROM products WHERE site=$1 AND id>$2 AND current=1
		AND (source_payload_json IS NULL OR source_parts_json IS NULL)
		AND (COALESCE(source_snapshot_json,'')<>'' OR COALESCE(title,'')<>''
			OR image_status IN ('ready','review','no_match'))
		ORDER BY id LIMIT 48`, db.site, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []catalogWorkItem
	for rows.Next() {
		var item catalogWorkItem
		if err := rows.Scan(&item.ID, &item.SourceID, &item.ContentID, &item.SourceURL, &item.Revision); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
