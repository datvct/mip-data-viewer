package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"crawlviewer/internal/source"
)

const (
	manufacturerFilteredCollectionVersion = 2
	manufacturerCollectionVersion         = 4
)

const manufacturerRetryStates = `('missing','retry','attached','documents','page_pending')`

func queueUnfilteredManufacturerResults(db *sql.DB) error {
	const unfiltered = `state IN ('collected','missing') AND json_valid(payload) AND
		coalesce(json_extract(payload,'$.collection_version'),0) < ? AND
		(coalesce(json_extract(payload,'$.collection_version'),0)=0 OR coalesce(json_extract(payload,'$.query'),'')<>'')`
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE manufacturer_scan_jobs SET cursor=0 WHERE pass_kind='retry' AND EXISTS (
		SELECT 1 FROM manufacturer_scan_results AS result WHERE result.site=manufacturer_scan_jobs.site
		AND result.revision=manufacturer_scan_jobs.revision AND `+unfiltered+`)`, manufacturerFilteredCollectionVersion); err != nil {
		return err
	}
	// Keep the previous links on disk until the re-scan produces a replacement.
	if _, err := tx.Exec(`UPDATE manufacturer_scan_results SET state='retry', pass=0,
		payload=json_set(payload,'$.state','retry','$.issue',?)
		WHERE json_valid(payload) AND `+unfiltered,
		"Cần chạy lại lượt tra cứu bằng bộ lọc nguồn mới.", manufacturerFilteredCollectionVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func queueUncheckedManufacturerPages(db *sql.DB) error {
	const hasPage = `EXISTS (SELECT 1 FROM json_each(manufacturer_references_json) WHERE json_extract(value,'$.kind')='page')`
	const unchecked = `state IN ('collected','verified') AND json_valid(payload) AND
		(coalesce(json_extract(payload,'$.collection_version'),0) < ? OR NOT ` + hasPage + `)`
	const newState = `CASE WHEN ` + hasPage + ` THEN 'page_pending'
		WHEN json_array_length(manufacturer_references_json)>0 THEN 'documents' ELSE 'retry' END`
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE manufacturer_scan_jobs SET cursor=0 WHERE pass_kind='retry' AND EXISTS (
		SELECT 1 FROM manufacturer_scan_results AS result WHERE result.site=manufacturer_scan_jobs.site
		AND result.revision=manufacturer_scan_jobs.revision AND `+unchecked+`)`, manufacturerCollectionVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE manufacturer_scan_results SET state=`+newState+`, pass=0,
		payload=json_set(payload,'$.state',`+newState+`,'$.issue',?)
		WHERE `+unchecked, "Cần mở và kiểm tra liên kết trang từ lượt quét cũ.", manufacturerCollectionVersion); err != nil {
		return err
	}
	return tx.Commit()
}

func (scan *manufacturerScan) saveDetailResult(ctx context.Context, item source.M, revision int64, started time.Time,
	result manufacturerScanResult) (manufacturerScanResult, error) {
	site, _ := item["site"].(string)
	result.ID, _ = item["id"].(int64)
	result.URL, _ = item["url"].(string)
	result.Title, _ = item["title"].(string)
	result.Image, _ = item["image"].(string)

	scan.mu.Lock()
	defer scan.mu.Unlock()
	_, current, exists := scan.store.Path(site)
	if !exists || current.UnixNano() != revision || scan.resets[site].After(started) {
		return result, errors.New("Danh mục hoặc kết quả đã thay đổi. Hãy tra cứu lại để lưu nguồn.")
	}
	tx, err := scan.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	saved, err := readManufacturerResultRow(tx.QueryRowContext(ctx, savedManufacturerResult, site, revision, result.ID))
	if err == nil {
		if result.replacedAttachment && saved.State != "verified" {
			saved.Sources = slices.DeleteFunc(saved.Sources, func(link manufacturerLink) bool { return link.Origin == "web" })
			saved.Documents = slices.DeleteFunc(saved.Documents, func(link manufacturerLink) bool {
				return link.Origin == "web" && link.Content == ""
			})
		}
		if saved.State != "page_pending" || len(result.Sources) == 0 {
			result.Sources = mergeManufacturerLinks(saved.Sources, result.Sources)
		} else {
			indexed := slices.DeleteFunc(slices.Clone(saved.Sources), func(link manufacturerLink) bool {
				return link.Origin != "search"
			})
			result.Sources = mergeManufacturerLinks(result.Sources, indexed)
		}
		result.Documents = mergeManufacturerLinks(result.Documents, saved.Documents)
		if saved.State == "page_pending" && len(result.Sources) > 0 && result.State != "collected" ||
			(saved.State == "verified" || saved.State == "collected") && result.State != "collected" {
			result.State, result.Issue = saved.State, saved.Issue
		}
		if result.Query == "" {
			result.Query = saved.Query
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	result.requirePage()
	payload, references, err := encodeManufacturerScanResult(result)
	if err != nil {
		return result, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO manufacturer_scan_results
		(site,revision,item_id,state,pass,payload,manufacturer_references_json) VALUES (?,?,?,?,0,?,?)
		ON CONFLICT(site,revision,item_id) DO UPDATE SET state=excluded.state,payload=excluded.payload,
		manufacturer_references_json=excluded.manufacturer_references_json`, site, revision, result.ID, result.State, payload, references)
	if err != nil {
		return result, err
	}
	result.References = manufacturerReferencesForResult(result)
	return result, tx.Commit()
}

func mergeManufacturerLinks(existing, added []manufacturerLink) []manufacturerLink {
	seen := make(map[string]bool, len(existing)+len(added))
	var merged []manufacturerLink
	for _, group := range [][]manufacturerLink{existing, added} {
		for _, link := range group {
			key := manufacturerLinkKey(link.URL)
			if !seen[key] {
				seen[key] = true
				merged = append(merged, link)
			}
		}
	}
	return merged
}

func manufacturerLinkKey(raw string) string {
	address, err := url.Parse(raw)
	if err != nil || address.Host == "" {
		return raw
	}
	address.Host = strings.TrimPrefix(strings.ToLower(address.Host), "www.")
	address.Fragment = ""
	return address.String()
}

func migrateManufacturerReferences(db *sql.DB) error {
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM pragma_table_info('manufacturer_scan_results')
		WHERE name='manufacturer_references_json')`).Scan(&exists); err != nil || exists {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`ALTER TABLE manufacturer_scan_results ADD COLUMN manufacturer_references_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE manufacturer_scan_results AS saved
		SET manufacturer_references_json=(
			SELECT json_group_array(json(link)) FROM (
				SELECT json_set(value,'$.kind','page') AS link
					FROM json_each(saved.payload,'$.sources') WHERE type='object'
				UNION ALL
				SELECT json_set(value,'$.kind','document') AS link
					FROM json_each(saved.payload,'$.documents') WHERE type='object'
			)
		), payload=json_remove(payload,'$.sources','$.documents')
		WHERE state='verified' AND json_valid(payload)`)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func manufacturerReferencesForResult(result manufacturerScanResult) []manufacturerLink {
	references := make([]manufacturerLink, 0, len(result.Sources)+len(result.Documents))
	if !result.hasSources() {
		return references
	}
	for _, link := range result.Sources {
		link.Kind = "page"
		references = append(references, link)
	}
	for _, link := range result.Documents {
		if link.Kind == "" {
			link.Kind = "document"
		}
		references = append(references, link)
	}
	return references
}

func (result manufacturerScanResult) hasSources() bool {
	switch result.State {
	case "verified", "collected", "attached", "documents", "page_pending":
		return true
	default:
		return false
	}
}

func (result *manufacturerScanResult) requirePage() {
	if (result.State != "collected" && result.State != "verified") || len(result.Sources) > 0 {
		return
	}
	result.State = "missing"
	if len(result.Documents) > 0 {
		result.State = "documents"
	}
	result.Issue = "Chưa mở được trang web liên quan đến sản phẩm."
}

func encodeManufacturerScanResult(result manufacturerScanResult) (string, string, error) {
	references, err := json.Marshal(manufacturerReferencesForResult(result))
	if err != nil {
		return "", "", err
	}
	result.Sources, result.Documents, result.References = nil, nil, nil
	payload, err := json.Marshal(result)
	return string(payload), string(references), err
}

var manufacturerSavedIssueText = strings.NewReplacer(
	"Công cụ tìm kiếm trả về các liên kết lạc đề. Cần thử lại.", manufacturerSearchNoMatch,
	"Đã tra cứu trên web nhưng chưa có nguồn khớp mã thiết bị. Có thể thử lại.", manufacturerSearchNoMatch,
	"Các nguồn đã phản hồi chưa có kết quả khớp mã thiết bị. Cần thử lại khi OpenSERP sẵn sàng.", errManufacturerSearchDeferred.Error(),
)

func decodeManufacturerScanResult(payload, references string) (manufacturerScanResult, error) {
	var result manufacturerScanResult
	if err := json.Unmarshal([]byte(payload), &result); err != nil {
		return result, err
	}
	result.Issue = manufacturerSavedIssueText.Replace(result.Issue)
	if err := json.Unmarshal([]byte(references), &result.References); err != nil {
		return result, err
	}
	if !result.hasSources() || len(result.References) == 0 {
		result.References = manufacturerReferencesForResult(result)
	}
	result.Sources, result.Documents = nil, nil
	for _, reference := range result.References {
		switch reference.Kind {
		case "page":
			result.Sources = append(result.Sources, reference)
		case "document", "download", "drive", "shared":
			result.Documents = append(result.Documents, reference)
		}
	}
	result.requirePage()
	return result, nil
}
