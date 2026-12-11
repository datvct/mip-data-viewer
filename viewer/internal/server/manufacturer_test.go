package server

import (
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
			values.Get("format") != "json" || values.Get("engines") != "google,bing,duckduckgo" ||
			values.Get("language") != "all" {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.org/datasheet.pdf"}]}`))
	}))
	defer server.Close()
	t.Setenv("SEARXNG_URL", server.URL)
	got, err := newManufacturerResolver(t.Context()).search(t.Context(), query, "google,bing,duckduckgo", "all")
	if err != nil || len(got) != 1 || got[0].Title != "example.org" {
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

func TestManufacturerQueryIgnoresLifecycleAndOriginAnnotations(t *testing.T) {
	identity := manufacturerIdentityFor(source.M{
		"sku": "AX-100(EOL)", "brand": "Acme",
		"clean": json.RawMessage(`{"specs":[["Model","AX-100(EOL)"],["Hãng sản xuất","Acme - Taiwan"]]}`),
	})
	if got := identity.datasheetQuery(); got != "AX-100 Acme datasheet" {
		t.Fatalf("unexpected query: %q", got)
	}
	identity.Model = "AX-100(F)"
	if got := identity.datasheetQuery(); got != "AX-100(F) Acme datasheet" {
		t.Fatalf("unexpected variant query: %q", got)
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

func TestReadManufacturerLinksReportsUnavailableEngine(t *testing.T) {
	links, err := readManufacturerLinks(strings.NewReader(`{"results":[],"unresponsive_engines":[["google","access denied"]]}`))
	if len(links) != 0 || err == nil || !strings.Contains(err.Error(), "google: access denied") {
		t.Fatalf("expected provider error, got %+v and %v", links, err)
	}
}
