package catalog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteDraftsMatchesJobIDs(t *testing.T) {
	items := []catalogDispatchInput{{JobID: "1", MemoryKey: "product-a:revision"}, {JobID: "2", MemoryKey: "product-b:revision"}}
	items[0].Product = catalogOriginalProduct{SKU: "A-24", Price: 125000}
	items[0].Source = catalogProductSource{Site: "fixture.test", ID: 9, URL: "https://fixture.test/a-24"}
	for _, tc := range []struct {
		name   string
		items  []catalogDraft
		reject bool
	}{
		{name: "reordered", items: []catalogDraft{{JobID: "2", Title: "B"}, {JobID: "1", Title: "A"}}},
		{name: "duplicate", items: []catalogDraft{{JobID: "1"}, {JobID: "1"}}, reject: true},
		{name: "unknown", items: []catalogDraft{{JobID: "1"}, {JobID: "3"}}, reject: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			webhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Items []catalogDispatchInput }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Items) != 2 ||
					request.Items[0].JobID != "1" || request.Items[1].JobID != "2" ||
					request.Items[0].MemoryKey != "product-a:revision" || request.Items[1].MemoryKey != "product-b:revision" ||
					request.Items[0].Product.SKU != "A-24" || request.Items[0].Product.Price != float64(125000) ||
					request.Items[0].Source.URL != "https://fixture.test/a-24" ||
					r.Header.Get("X-Catalog-Token") != "test" {
					t.Errorf("invalid batch request: %+v, %v", request, err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"items": tc.items})
			}))
			defer webhook.Close()
			dispatcher := &catalogDispatcher{endpoint: webhook.URL, token: "test", client: webhook.Client()}
			drafts, err := dispatcher.writeDrafts(context.Background(), context.Background(), items)
			if tc.reject {
				if err == nil {
					t.Fatal("expected invalid job IDs to be rejected")
				}
				return
			}
			if err != nil || drafts["1"].Title != "A" || drafts["2"].Title != "B" {
				t.Fatalf("mismatched results: %+v, %v", drafts, err)
			}
		})
	}
}

func TestBatchPreservesSuccessWhenAnotherItemMustRetry(t *testing.T) {
	key := strings.Repeat("a", 64)
	revision := strings.Repeat("b", 64)
	requests := []catalogDispatchInput{{JobID: "ok"}, {JobID: "retry"}, {JobID: "error"}}
	queued := map[string]catalogContentResult{
		"ok":    {Key: key, Revision: revision, Specs: []catalogSpec{{Name: "Voltage", Value: "24 V"}}},
		"error": {Key: strings.Repeat("c", 64), Revision: revision},
	}
	drafts := map[string]catalogDraft{
		"ok":    {Status: "draft", Title: "Title", Description: "Description", ShortDescription: "Short", SEOTitle: "SEO", MetaDescription: "Meta"},
		"retry": {Status: "retry", Error: "Rate limit"},
		"error": {Status: "error", Error: "Invalid response"},
	}
	results, retry, err := resultsFromDrafts(requests, queued, drafts)
	if err == nil || err.Error() != "Rate limit" {
		t.Fatalf("expected request to pause on rate limit, got %v", err)
	}
	if len(retry) != 1 || retry[0].JobID != "retry" {
		t.Fatalf("expected only the rate-limited product to be retried, got %+v", retry)
	}
	if len(results) != 2 || results[0].Key != key || results[0].Status != "draft" || results[0].Specs[0].Value != "24 V" ||
		results[1].Status != "error" {
		t.Fatalf("expected saved draft and row error, got %+v", results)
	}
}

func TestBatchPausesOnMissingOrBlockedResult(t *testing.T) {
	requests := []catalogDispatchInput{{JobID: "known-retry"}, {JobID: "pending"}}
	for _, tc := range []struct {
		name   string
		drafts map[string]catalogDraft
	}{
		{"missing", map[string]catalogDraft{"known-retry": {Status: "retry"}}},
		{"blocked", map[string]catalogDraft{"known-retry": {Status: "retry"}, "pending": {Status: "blocked", Error: "invalid key"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results, retry, err := resultsFromDrafts(requests, nil, tc.drafts)
			if err == nil || len(retry) != 0 || len(results) != 0 {
				t.Fatalf("expected batch to pause without sending any additional products: %+v %+v %v", results, retry, err)
			}
		})
	}
}
