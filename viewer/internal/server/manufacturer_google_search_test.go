package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crawlviewer/internal/source"
)

func TestManufacturerCrawlerUsesGoogleAndFallsBack(t *testing.T) {
	const googlePage = "https://acme.example/products/axg-plus"
	const fallbackPage = "https://acme.example/catalog/axg-plus"
	const query = "AXG+ Series Acme datasheet"
	const supplement = "AXG+ Series Acme (product OR manual OR downloads)"
	item := source.M{"brand": "Acme", "sku": "AXG＋Series", "url": "https://dealer.example/axg"}

	for _, failure := range []string{"", "rate limit", "timeout"} {
		t.Run("provider "+failure, func(t *testing.T) {
			var googleCalls, fallbackCalls atomic.Int32
			google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				googleCalls.Add(1)
				var input map[string]string
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.Method != http.MethodPost ||
					r.Header.Get("X-API-KEY") != "test-key" || (input["q"] != query && input["q"] != supplement) {
					t.Errorf("wrong Serper request: method=%s query=%q", r.Method, input["q"])
				}
				switch failure {
				case "rate limit":
					w.WriteHeader(http.StatusTooManyRequests)
					return
				case "timeout":
					<-r.Context().Done()
					return
				}
				_ = json.NewEncoder(w).Encode(source.M{
					"knowledgeGraph": source.M{"website": "https://unrelated.example/"},
					"organic": []source.M{
						{"link": "http://127.0.0.1/test", "title": "AXG+ Series"},
						{"link": googlePage, "title": "AXG+ Series", "snippet": "Specifications"},
					},
				})
			}))
			defer google.Close()
			searx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallbackCalls.Add(1)
				_ = json.NewEncoder(w).Encode(source.M{"results": []source.M{{"url": fallbackPage, "title": "AXG+ Series"}}})
			}))
			defer searx.Close()
			t.Setenv("SEARXNG_URL", searx.URL)
			resolver := newManufacturerResolver(t.Context())
			providerTimeout := 5 * time.Second
			if failure == "timeout" {
				providerTimeout = 150 * time.Millisecond
			}
			resolver.webSearches = []manufacturerWebSearch{{"google", providerTimeout, newSerperSearch("test-key", google.URL)}}
			resolver.pages[googlePage] = manufacturerPage{URL: googlePage, Text: "AXG+ Series specifications"}
			resolver.pages[fallbackPage] = manufacturerPage{URL: fallbackPage, Text: "AXG+ Series specifications"}

			result := resolver.crawl(t.Context(), item, false)
			expectedPage, provider, fallbackCount := googlePage, "google", int32(0)
			googleCount := int32(2)
			if failure != "" {
				expectedPage, provider, fallbackCount, googleCount = fallbackPage, "", 2, 1
			}
			if result.State != "collected" || result.SearchProvider != provider || len(result.Sources) != 1 ||
				result.Sources[0].URL != expectedPage || googleCalls.Load() != googleCount || fallbackCalls.Load() != fallbackCount {
				t.Fatalf("incorrect provider selection: %+v, Google=%d SearXNG=%d", result, googleCalls.Load(), fallbackCalls.Load())
			}
		})
	}
}

func TestManufacturerCrawlerKeepsMultiplePagesAndDirectDocuments(t *testing.T) {
	const model = "AX-410"
	const official = "https://acme.example/catalog/ax-410"
	const datasheet = "https://files.example/acme-ax-410.pdf"
	const manual = "https://files.example/acme-ax-410-manual.docx"
	const specs = "https://files.example/acme-ax-410-specs.xlsx"
	const unrelated = "https://elsewhere.example/other-model"
	distributors := []string{
		"https://alpha.example/ax-410", "https://beta.example/ax-410",
		"https://gamma.example/ax-410", "https://delta.example/ax-410",
		"https://epsilon.example/ax-410",
	}
	resolver := newManufacturerResolver(t.Context())
	addresses := append([]string{official}, distributors...)
	hits := []manufacturerLink{{URL: datasheet, Title: "Acme AX-410 datasheet"},
		{URL: unrelated, Title: "AX-411"}}
	for _, address := range addresses {
		title := "Acme " + model
		hits = append(hits, manufacturerLink{URL: address, Title: title})
		resolver.pages[address] = manufacturerPage{URL: address, Title: title, Text: "Specifications for " + model}
	}
	var searches int
	resolver.webSearches = []manufacturerWebSearch{{
		name: "openserp", timeout: time.Second,
		search: func(_ context.Context, query string) ([]manufacturerLink, error) {
			searches++
			if strings.Contains(query, "manual") {
				return []manufacturerLink{{URL: manual, Title: "Acme AX-410 manual"},
					{URL: specs, Title: "Acme AX-410 specifications"},
					{URL: datasheet, Title: "Acme AX-410 datasheet"}}, nil
			}
			return hits, nil
		},
	}}
	result := resolver.crawl(t.Context(), source.M{
		"brand": "Acme", "sku": model, "url": "https://dealer.example/ax-410",
	}, false)
	if result.State != "collected" || len(result.Sources) != len(addresses) ||
		result.Sources[0].URL != official || len(result.Documents) != 3 || searches != 2 {
		t.Fatalf("unexpected sources or documents: %+v / %+v", result.Sources, result.Documents)
	}
	for _, address := range []string{datasheet, manual, specs} {
		if !slices.ContainsFunc(result.Documents, func(link manufacturerLink) bool { return link.URL == address }) {
			t.Errorf("missing document %s", address)
		}
	}
	for _, address := range addresses {
		if !slices.ContainsFunc(result.Sources, func(link manufacturerLink) bool { return link.URL == address }) {
			t.Errorf("missing page %s", address)
		}
	}
}

func TestManufacturerBatchSearchUsesBingFirst(t *testing.T) {
	const page = "https://acme.example/ax-410"
	searx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("engines") != "bing" {
			t.Error("batch should start with Bing")
		}
		_ = json.NewEncoder(w).Encode(source.M{"results": []source.M{{"url": page, "title": "Acme AX-410"}}})
	}))
	defer searx.Close()
	t.Setenv("SEARXNG_URL", searx.URL)
	resolver := newManufacturerResolver(t.Context())
	resolver.batch = true
	resolver.pages[page] = manufacturerPage{URL: page, Title: "Acme AX-410", Text: "Specifications for AX-410"}
	resolver.webSearches = []manufacturerWebSearch{{
		name: "openserp", timeout: time.Second,
		search: func(context.Context, string) ([]manufacturerLink, error) {
			t.Error("OpenSERP should not run if Bing finds the product")
			return nil, nil
		},
	}}
	result := resolver.crawl(t.Context(), source.M{"brand": "Acme", "sku": "AX-410"}, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != page {
		t.Fatalf("unexpected batch result: %+v", result)
	}
}
