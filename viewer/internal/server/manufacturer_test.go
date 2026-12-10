package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"crawlviewer/internal/source"
)

func TestReviewedManufacturerLinksRequireMatchingBrandAndModel(t *testing.T) {
	identity := manufacturerIdentity{Brand: "Seikoh-Giken", SKU: "3DScope V2"}
	if got := reviewedLinksFor(identity); len(got) != 4 {
		t.Fatalf("expected both reviewed sources: %+v", got)
	}
	identity.Model = "3DScope V3"
	if got := reviewedLinksFor(identity); len(got) != 0 {
		t.Fatalf("links must not carry over to a different model: %+v", got)
	}
}

func TestSearchManufacturerCallsSearXNG(t *testing.T) {
	query := "3DScope V2 Seikoh Giken datasheet"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/search" || values.Get("q") != query ||
			values.Get("format") != "json" || values.Get("engines") != "google" {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.org/datasheet.pdf"}]}`))
	}))
	defer server.Close()
	got, err := searchManufacturer(context.Background(), server.URL, query, "")
	if err != nil || len(got) != 1 || got[0].Title != "example.org" {
		t.Fatalf("got %+v; error %v", got, err)
	}
}

func TestSearXNGFallbackSkipsWrongModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("engines") == "google" {
			_, _ = w.Write([]byte(`{"results":[],"unresponsive_engines":[["google","CAPTCHA"]]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"url":"https://example.org/music","title":"MTP Fan"},
			{"url":"https://example.org/catalog","title":"Matrix MTP-200 Series"}
		]}`))
	}))
	defer server.Close()
	got, err := searchManufacturer(context.Background(), server.URL, "MTP-200 Series Matrix datasheet", "mtp200")
	if err != nil || len(got) != 1 || got[0].Title != "Matrix MTP-200 Series" {
		t.Fatalf("got %+v; error %v", got, err)
	}
}
func TestManufacturerIdentityPrefersModelOverSellerSKU(t *testing.T) {
	got := manufacturerIdentityFor(source.M{
		"sku": "seller-123", "brand": "Ainuo",
		"clean": json.RawMessage(`{"specs":[["Model：","ANEVT1000-800C(F)"]]}`),
	})
	if got.Brand != "Ainuo" || got.Model != "ANEVT1000-800C(F)" || got.SKU != "seller-123" {
		t.Fatalf("unexpected product identity: %+v", got)
	}
}

func TestManufacturerQueryUsesModelBrandDatasheet(t *testing.T) {
	got := (manufacturerIdentity{Brand: "Seikoh Giken", Model: "3DScope V2", SKU: "seller-1"}).datasheetQuery()
	if got != "3DScope V2 Seikoh Giken datasheet" {
		t.Fatalf("unexpected query: %q", got)
	}
}

func TestReadManufacturerLinksAcceptsOnlyUniqueHTTPResults(t *testing.T) {
	got, err := readManufacturerLinks(strings.NewReader(`{
		"results":[
			{"url":"https://example.org/technical.pdf","title":"Technical catalog"},
			{"url":"https://example.org/technical.pdf"},
			{"url":"javascript:alert(1)"}
		]
	}`))
	if err != nil || len(got) != 1 || got[0].Title != "Technical catalog" {
		t.Fatalf("got %+v; error %v", got, err)
	}
}

func TestSearchManufacturerReportsUnavailableEngineWhenFallbackHasNoMatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("engines") == "google" {
			_, _ = w.Write([]byte(`{"results":[],"unresponsive_engines":[["google","access denied"]]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.org/other.pdf","title":"Unrelated manual"}]}`))
	}))
	defer server.Close()

	links, err := searchManufacturer(context.Background(), server.URL, "Scope V2 datasheet", "scopev2")
	if len(links) != 0 || err == nil {
		t.Fatalf("expected search engine error, got %+v and %v", links, err)
	}
}
