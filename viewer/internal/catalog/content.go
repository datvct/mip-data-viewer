package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"crawlviewer/internal/httpx"
)

type catalogEvidence struct {
	Title             string                 `json:"title"`
	SKU               string                 `json:"sku"`
	Brand             string                 `json:"brand"`
	Category          string                 `json:"category"`
	Description       string                 `json:"description"`
	SourceBody        string                 `json:"source_body,omitempty"`
	Specs             []catalogSpec          `json:"specifications"`
	SourceParts       []catalogSourceParts   `json:"source_product_parts,omitempty"`
	Details           []catalogProductDetail `json:"product_details,omitempty"`
	TableMarkers      []string               `json:"table_markers,omitempty"`
	descriptionTables []string
}

type catalogCleanSource struct {
	Text  string     `json:"text"`
	Specs [][]string `json:"specs"`
}

func (clean catalogCleanSource) specifications() []catalogSpec {
	specs := make([]catalogSpec, 0, len(clean.Specs))
	for _, pair := range clean.Specs {
		if len(pair) == 0 {
			continue
		}
		name, value := strings.TrimSpace(pair[0]), ""
		if len(pair) > 1 {
			value = strings.TrimSpace(pair[1])
		}
		if name != "" || value != "" {
			specs = append(specs, catalogSpec{Name: name, Value: value})
		}
	}
	return specs
}

func catalogText(s string, length int) string {
	s = strings.TrimSpace(s)
	for pos := range s {
		if length == 0 {
			return s[:pos]
		}
		length--
	}
	return s
}

func (service *Service) loadProductSource(site string, item catalogWorkItem) (M, error) {
	record, err := service.sources.Item(map[string]string{"site": site, "id": strconv.FormatInt(item.SourceID, 10)})
	if err != nil {
		return nil, err
	}
	text := func(field string) string {
		s, _ := record[field].(string)
		return s
	}
	revision, ok := record["chash"].(string)
	if !ok {
		revision = text("crawled_at")
	}
	if text("kind") != "product" || text("cid") != item.ContentID || text("url") != item.SourceURL ||
		catalogRevision(revision, text("title"), text("sku"), text("brand"), text("category")) != item.Revision {
		return nil, errors.New("Bản ghi nguồn đã thay đổi. Chạy lại catalog.")
	}
	return record, nil
}

func (service *Service) loadEvidence(site string, item catalogWorkItem) (catalogEvidence, catalogProductSnapshot, error) {
	d, err := service.loadProductSource(site, item)
	if err != nil {
		return catalogEvidence{}, catalogProductSnapshot{}, err
	}
	text := func(field string) string {
		s, _ := d[field].(string)
		return s
	}
	var clean catalogCleanSource
	if body, ok := d["clean"].(json.RawMessage); ok {
		_ = json.Unmarshal(body, &clean)
	}
	var body catalogSourceBody
	if raw, ok := d["data"].(json.RawMessage); ok {
		_ = json.Unmarshal(raw, &body)
	}
	description := strings.TrimSpace(clean.Text)
	if description == "" {
		description = strings.TrimSpace(body.Description)
		if description == "" {
			description = strings.TrimSpace(body.Body)
		}
	}
	evidence := catalogEvidence{
		Title: catalogText(text("title"), 250), SKU: catalogText(text("sku"), 100),
		Brand: catalogText(text("brand"), 120), Category: catalogText(text("category"), 240),
		Description: description, Specs: clean.specifications(),
	}
	// The flattened table drops section headings and can merge identical rows
	// from different sections. The ordered source keeps those relationships.
	if sourceBody := strings.TrimSpace(body.Body); sourceBody != description && !strings.Contains(description, sourceBody) {
		evidence.SourceBody = sourceBody
	}
	snapshot := productSnapshot(site, item, d, body, description, evidence.Specs)
	snapshot.sourceRecord = d
	evidence.SourceParts = snapshot.Product.SourceParts
	evidence.Details = snapshot.Product.productDetails()
	evidence.prepareDescriptionTables(body)
	if path := snapshot.Product.WebsiteCategoryPath; len(path) > 0 {
		labels := make([]string, len(path))
		for i, node := range path {
			labels[i] = node.Name
		}
		evidence.Category = strings.Join(labels, " › ")
	}
	return evidence, snapshot, nil
}

func (service *Service) runContent(run *catalogRun, db *catalogDatabase, dispatcher *catalogDispatcher) {
	defer service.finishRun(run)
	if !run.acquire(service.contentSlot) {
		return
	}
	defer func() { <-service.contentSlot }()
	ctx := context.Background()
	var after int64
	for {
		items, err := pendingCatalogContent(run.pause, db, after, int64(dispatcher.batchSize))
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				recordTaskError(ctx, db, contentTask, err)
			}
			return
		}
		if len(items) == 0 {
			return
		}
		if after != 0 {
			if err := waitCatalogDelay(run.pause, dispatcher.batchInterval); err != nil {
				return
			}
		}
		after = items[len(items)-1].ID
		title := items[0].OriginalTitle
		if title == "" {
			title = fmt.Sprintf("Sản phẩm #%d", items[0].SourceID)
		}
		if len(items) > 1 {
			title = fmt.Sprintf("Lô %d sản phẩm · %s", len(items), title)
		}
		if !service.beginUnit(run, title) {
			return
		}
		if err := service.processContentBatch(ctx, run.pause, db, db.site, items, dispatcher, false); err != nil {
			if !errors.Is(err, context.Canceled) {
				recordTaskError(ctx, db, contentTask, err)
			}
			return
		}
	}
}

func (service *Service) startProductContent(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Site string `json:"site"`
		ID   int64  `json:"id"`
	}
	if !readCatalogJSON(w, r, &input) {
		return
	}
	dispatcher := configuredCatalogDispatcher()
	if dispatcher == nil {
		httpx.WriteJSON(w, http.StatusServiceUnavailable, M{"error": "Chưa cấu hình webhook n8n cho catalog."})
		return
	}
	db, err := service.open(r.Context(), input.Site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	if service.jobs[catalogRunKey{db.site, contentTask}] != nil {
		httpx.WriteJSON(w, http.StatusConflict, M{"error": "Website này đang có lượt xử lý nội dung."})
		return
	}
	var item catalogWorkItem
	err = db.QueryRowContext(r.Context(), `SELECT id,source_id,product_key,content_id,source_url,source_revision,original_title
		FROM products WHERE site=$1 AND current=1 AND id=$2`, db.site, input.ID).
		Scan(&item.ID, &item.SourceID, &item.Key, &item.ContentID, &item.SourceURL, &item.Revision, &item.OriginalTitle)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Không tìm thấy sản phẩm trong catalog."})
		return
	}
	if err != nil {
		catalogFailure(w, err)
		return
	}
	if _, err := db.ExecContext(r.Context(), "DELETE FROM catalog_job_errors WHERE task=$1", db.taskKey(contentTask)); err != nil {
		catalogFailure(w, err)
		return
	}
	run := service.registerRun(db.site, contentTask)
	go func() {
		defer service.finishRun(run)
		if !run.acquire(service.contentSlot) {
			return
		}
		defer func() { <-service.contentSlot }()
		if !service.beginUnit(run, item.OriginalTitle) {
			return
		}
		ctx := context.Background()
		if err := service.processContentBatch(ctx, run.pause, db, db.site, []catalogWorkItem{item}, dispatcher, true); err != nil && !errors.Is(err, context.Canceled) {
			recordTaskError(ctx, db, contentTask, err)
		}
	}()
	httpx.WriteJSON(w, http.StatusAccepted, M{"queued": 1})
}

func (service *Service) processContentBatch(ctx, pause context.Context, db *catalogDatabase, site string, items []catalogWorkItem, dispatcher *catalogDispatcher, refresh bool) error {
	requests := make([]catalogDispatchInput, 0, len(items))
	queued := make(map[string]catalogContentResult, len(items))
	results := make([]catalogContentResult, 0, len(items))
	for _, item := range items {
		result := catalogContentResult{Site: site, Key: item.Key, Revision: item.Revision, refresh: refresh}
		evidence, snapshot, err := service.loadEvidence(site, item)
		if err != nil {
			if refresh {
				return err
			}
			result.Status, result.Error = "error", "Không đọc được dữ liệu gốc của sản phẩm."
			results = append(results, result)
			continue
		}
		if service.manufacturer != nil {
			candidates, err := service.manufacturer.CatalogCandidateURLs(pause, snapshot.sourceRecord)
			if err != nil {
				log.Printf("Đọc kết quả tra nguồn hãng %s/%d: %v", site, item.SourceID, err)
			} else {
				urls := normalizeDocumentURLs("", append(candidates, snapshot.Product.ManufacturerCandidateURLs...))
				snapshot.Product.ManufacturerCandidateURLs = urls[:min(4, len(urls))]
			}
		}
		result.Specs = snapshot.Product.Specs
		result.Snapshot = &snapshot
		id := strconv.FormatInt(item.ID, 10)
		requests = append(requests, catalogDispatchInput{
			JobID: id, MemoryKey: item.Key + ":" + item.Revision, Evidence: evidence, catalogProductSnapshot: snapshot,
		})
		queued[id] = result
	}
	if len(requests) == 0 {
		return saveCatalogBatch(ctx, db, results)
	}
	succeeded := false
	for attempt := 0; ; attempt++ {
		drafts, err := dispatcher.writeDrafts(ctx, pause, requests)
		var retry []catalogDispatchInput
		if err == nil {
			var written []catalogContentResult
			written, retry, err = resultsFromDrafts(requests, queued, drafts)
			checkCatalogDocuments(ctx, written, service.manufacturer)
			results = append(results, written...)
			for _, result := range written {
				succeeded = succeeded || result.Status == "draft"
			}
		}
		// Commit usable drafts before retrying so later failures cannot undo this batch.
		if saveErr := saveCatalogBatch(ctx, db, results); saveErr != nil {
			return saveErr
		}
		if len(retry) == 0 {
			return err
		}
		if attempt == maxCatalogRetries {
			if !succeeded {
				return err
			}
			// Isolate products that repeatedly fail while the same batch can still make progress.
			failed := make([]catalogContentResult, 0, len(retry))
			for _, request := range retry {
				result := queued[request.JobID]
				result.Status, result.Error = "error", err.Error()
				failed = append(failed, result)
			}
			return saveCatalogBatch(ctx, db, failed)
		}
		if err := waitCatalogDelay(pause, catalogRetryDelay(attempt)); err != nil {
			return err
		}
		requests, results = retry, results[:0]
	}
}

func resultsFromDrafts(requests []catalogDispatchInput, queued map[string]catalogContentResult, drafts map[string]catalogDraft) ([]catalogContentResult, []catalogDispatchInput, error) {
	results := make([]catalogContentResult, 0, len(requests))
	var retry []catalogDispatchInput
	succeeded := 0
	var pause error
	var itemError error
	var retryError error
	for _, request := range requests {
		draft, returned := drafts[request.JobID]
		if !returned {
			if pause == nil {
				pause = errors.New("n8n chưa trả đủ kết quả. Các sản phẩm còn thiếu vẫn đang chờ.")
			}
			continue
		}
		message := catalogText(draft.Error, 300)
		if message == "" {
			message = "AI Agent chưa trả được bản nháp hợp lệ."
		}
		if draft.Status == "retry" {
			retry = append(retry, request)
			retryError = errors.New(message)
			continue
		}
		if draft.Status == "blocked" {
			pause = errors.New(message)
			continue
		}
		result := queued[request.JobID]
		result.Status = draft.Status
		result.Title, result.Description = draft.Title, draft.Description
		result.ShortDescription, result.SEOTitle, result.MetaDescription = draft.ShortDescription, draft.SEOTitle, draft.MetaDescription
		result.ReviewNotes = draft.ReviewNotes
		result.ManufacturerSources, result.Parts = draft.ManufacturerSources, draft.Parts
		result.manufacturerCandidates = draft.ManufacturerCandidates
		result.alternativeDocuments = draft.AlternativeDocuments
		result.ManufacturerReferences = draft.ManufacturerReferences
		if result.Status == "draft" && result.valid() {
			result.Description = request.Evidence.restoreDescriptionTables(result.Description)
			succeeded++
		} else {
			result.Status, result.Error = "error", message
			itemError = errors.New(message)
		}
		results = append(results, result)
	}
	if pause != nil {
		return results, nil, pause
	}
	if succeeded == 0 && len(retry) == 0 {
		// Keep a completely failed batch pending so a workflow-wide failure can be corrected and resumed.
		return nil, nil, itemError
	}
	return results, retry, retryError
}
