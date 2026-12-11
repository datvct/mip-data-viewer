package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"crawlviewer/internal/source"
)

func TestManufacturerPlusSeriesLookupAndMatching(t *testing.T) {
	identity := manufacturerIdentity{Brand: "Acme", SKU: "AXG＋Series"}
	if query := identity.datasheetQuery(); query != "AXG+ Series Acme datasheet" {
		t.Fatalf("unexpected search query %q", query)
	}
	relevant := manufacturerSearchRelevance(identity, "https://seller.example/axg", "")
	for _, sample := range []struct {
		path string
		want bool
	}{
		{"/products/axg-plus", true},
		{"/products/axg%2B", true},
		{"/products/axg", false},
		{"/products/axg-l", false},
	} {
		if relevant(manufacturerLink{URL: "https://acme.example" + sample.path}) != sample.want {
			t.Errorf("unexpected relevance for %s", sample.path)
		}
	}
	if manufacturerExactCode("AXG ＋ Series", "AXG") || !manufacturerExactCode("AXG ⁺", "AXG+") {
		t.Fatal("base and Plus models should remain distinct")
	}
}

func TestManufacturerPublisherRootFromAssetLink(t *testing.T) {
	roots := manufacturerAttachmentSites([]manufacturerLink{{URL: "https://api.acmepower.example/files/catalog.pdf"}},
		"Acme", "https://seller.example/item")
	if len(roots) != 2 || roots[0].URL != "https://acmepower.example/" {
		t.Fatalf("expected the public website before the API host, got %+v", roots)
	}
}

func TestManufacturerGoogleResultKeepsSourceURL(t *testing.T) {
	const source = "https://brand.example/products/axg%2B?lang=en"
	address, err := url.Parse("https://www.google.com/url?" + url.Values{"q": {source}}.Encode())
	if err != nil || !googleSearchLink(address) {
		t.Fatalf("invalid Google result fixture: %v", err)
	}
	target, err := googleResultTarget(address)
	if err != nil || target.String() != source {
		t.Fatalf("expected the source URL unchanged, got %v, %v", target, err)
	}
	for _, value := range []string{"https://www.google.com/search?q=axg", "http://127.0.0.1/internal"} {
		address.RawQuery = url.Values{"q": {value}}.Encode()
		if _, err := googleResultTarget(address); err == nil {
			t.Fatalf("accepted %q as a source", value)
		}
	}
}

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
			values.Get("format") != "json" || values.Get("engines") != "google,bing" ||
			values.Get("language") != "all" {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"url":"https://example.org/datasheet.pdf"}],"unresponsive_engines":[["google","CAPTCHA"]]}`))
	}))
	defer server.Close()
	t.Setenv("SEARXNG_URL", server.URL)
	got, err := newManufacturerResolver(t.Context()).search(t.Context(), query, manufacturerPrimarySearchEngines, "all")
	if err != nil || len(got) != 1 || got[0].Title != "example.org" {
		t.Fatalf("got %+v; error %v", got, err)
	}
}

func TestManufacturerDescriptiveQueryIncludesPortCountAndFrequency(t *testing.T) {
	identity := manufacturerIdentity{
		Brand: "Tojoin",
		SKU:   "Power Splitter 0.8 – 5.5GHz",
		Title: "Power Splitter 0.8 – 5.5GHz, 2-way",
	}
	if got := identity.describeProductQuery(); got != "Tojoin 2 way Power Splitter 0.8 5.5 GHz" {
		t.Fatalf("unexpected descriptive query: %q", got)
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
