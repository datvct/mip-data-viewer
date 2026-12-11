package catalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type catalogDispatcher struct {
	endpoint      string
	token         string
	batchSize     int
	batchInterval time.Duration
	client        *http.Client
}

const maxCatalogBatchSize = 5
const maxCatalogRetries = 2

type catalogDispatchInput struct {
	JobID     string          `json:"job_id"`
	MemoryKey string          `json:"memory_key,omitempty"`
	Evidence  catalogEvidence `json:"evidence"`
	catalogProductSnapshot
}

type catalogDraft struct {
	JobID                  string                         `json:"job_id"`
	Status                 string                         `json:"status"`
	Error                  string                         `json:"error"`
	Title                  string                         `json:"title"`
	Description            string                         `json:"description"`
	ShortDescription       string                         `json:"short_description"`
	SEOTitle               string                         `json:"seo_title"`
	MetaDescription        string                         `json:"meta_description"`
	ReviewNotes            []string                       `json:"review_notes"`
	ManufacturerSources    []string                       `json:"manufacturer_sources"`
	ManufacturerCandidates []string                       `json:"manufacturer_candidates"`
	AlternativeDocuments   []string                       `json:"alternative_documents"`
	ManufacturerReferences []catalogManufacturerReference `json:"manufacturer_references"`
	Parts                  []catalogPart                  `json:"product_parts"`
}

func configuredCatalogDispatcher() *catalogDispatcher {
	endpoint := strings.TrimSpace(os.Getenv("CATALOG_N8N_WEBHOOK_URL"))
	token := strings.TrimSpace(os.Getenv("CATALOG_N8N_TOKEN"))
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || token == "" {
		return nil
	}
	batchSize := maxCatalogBatchSize
	if size, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CATALOG_N8N_BATCH_SIZE"))); err == nil && size > 0 {
		batchSize = min(size, maxCatalogBatchSize)
	}
	interval := 500 * time.Millisecond
	if ms, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CATALOG_N8N_BATCH_INTERVAL_MS"))); err == nil && ms >= 0 {
		interval = time.Duration(min(ms, 10000)) * time.Millisecond
	}
	return &catalogDispatcher{endpoint: endpoint, token: token, batchSize: batchSize, batchInterval: interval, client: &http.Client{
		Timeout:       125 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (d *catalogDispatcher) writeDrafts(ctx, pause context.Context, items []catalogDispatchInput) (map[string]catalogDraft, error) {
	var payload any = struct {
		Items []catalogDispatchInput `json:"items"`
	}{Items: items}
	// A batch of one can also use an older, single-product webhook.
	if len(items) == 1 {
		payload = items[0]
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		drafts, retryIn, err := d.requestDrafts(ctx, body, items)
		if err == nil || retryIn <= 0 || attempt == maxCatalogRetries {
			return drafts, err
		}
		if err := waitCatalogDelay(pause, max(retryIn, catalogRetryDelay(attempt))); err != nil {
			return nil, err
		}
	}
}

func catalogRetryDelay(attempt int) time.Duration {
	return (4 * time.Second) << attempt
}

func waitCatalogDelay(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (d *catalogDispatcher) requestDrafts(ctx context.Context, body []byte, items []catalogDispatchInput) (map[string]catalogDraft, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("Không tạo được request webhook n8n.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Catalog-Token", d.token)
	res, err := d.client.Do(req)
	if err != nil {
		return nil, 0, errors.New("Không nhận được phản hồi từ webhook n8n trong thời gian cho phép.")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, 0, errors.New("Webhook n8n từ chối xác thực. Kiểm tra header X-Catalog-Token của node Nhận sản phẩm.")
	case http.StatusNotFound:
		return nil, 0, errors.New("Webhook n8n chưa nhận yêu cầu POST. Publish workflow và kiểm tra Production URL của node Nhận sản phẩm.")
	case http.StatusTooManyRequests:
		return nil, retryAfter(res.Header.Get("Retry-After")), errors.New("Webhook n8n trả HTTP 429. Chờ hết giới hạn rồi tiếp tục catalog.")
	default:
		return nil, 0, fmt.Errorf("Webhook n8n trả mã HTTP %d. Kiểm tra lần chạy trong n8n.", res.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 4<<20))
	var response struct {
		catalogDraft
		Items []catalogDraft `json:"items"`
	}
	if err := decoder.Decode(&response); err != nil || !catalogJSONEnd(decoder) {
		return nil, 0, errors.New("Webhook n8n trả dữ liệu sai định dạng.")
	}
	if response.Items == nil && len(items) == 1 && response.JobID != "" {
		response.Items = []catalogDraft{response.catalogDraft}
	}
	if len(response.Items) == 0 || len(response.Items) > len(items) {
		return nil, 0, errors.New("Webhook n8n trả số kết quả không hợp lệ. Kiểm tra phiên bản workflow.")
	}
	// Use the job ID, never the position returned by concurrently running AI nodes.
	requested := make(map[string]bool, len(items))
	for _, item := range items {
		requested[item.JobID] = true
	}
	drafts := make(map[string]catalogDraft, len(response.Items))
	for _, draft := range response.Items {
		if !requested[draft.JobID] {
			return nil, 0, errors.New("Webhook n8n trả mã tác vụ lạ hoặc trùng trong lô.")
		}
		delete(requested, draft.JobID)
		drafts[draft.JobID] = draft
	}
	return drafts, 0, nil
}

func retryAfter(value string) time.Duration {
	if value == "" {
		return 3 * time.Second
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 && seconds <= 30 {
		return time.Duration(max(seconds, 1)) * time.Second
	}
	if until, err := http.ParseTime(value); err == nil {
		if wait := time.Until(until); wait <= 30*time.Second {
			return max(wait, time.Second)
		}
	}
	// Leave a longer cooldown to the operator instead of ignoring Retry-After.
	return 0
}

func catalogJSONEnd(decoder *json.Decoder) bool {
	var extra any
	return decoder.Decode(&extra) == io.EOF
}
