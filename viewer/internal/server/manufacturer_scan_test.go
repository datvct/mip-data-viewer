package server

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crawlviewer/internal/source"
)

func TestManufacturerScanFastAndRetry(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 9)
	var inFlight, maximum atomic.Int32
	var mu sync.Mutex
	requests := make(map[int64]int)
	scan.lookup = func(ctx context.Context, item source.M, deep bool) manufacturerScanResult {
		active := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			peak := maximum.Load()
			if active <= peak || maximum.CompareAndSwap(peak, active) {
				break
			}
		}
		id := item["id"].(int64)
		mu.Lock()
		requests[id]++
		mu.Unlock()
		select {
		case <-ctx.Done():
			return manufacturerScanResult{State: "retry"}
		case <-time.After(40 * time.Millisecond):
		}
		if id == 2 && !deep {
			return manufacturerScanResult{State: "missing", Issue: "Chưa xác minh."}
		}
		if id == 4 && !deep {
			return manufacturerScanResult{State: "retry", Issue: "Dịch vụ tìm kiếm chưa phản hồi."}
		}
		return manufacturerScanResult{State: "collected", Sources: []manufacturerLink{{URL: "https://acme.example/product"}},
			Documents: []manufacturerLink{{URL: "https://acme.example/model.pdf", Content: "AX-100"}}}
	}
	if err := scan.start(site, "start", "fast"); err != nil {
		t.Fatal(err)
	}
	first := waitManufacturerScan(t, scan, site, "done")
	if first.Done != 9 || first.Found != 7 || first.Missing != 1 || first.Retry != 1 || maximum.Load() != manufacturerScanWorkers {
		t.Fatalf("unexpected first run: %+v with concurrency %d", first, maximum.Load())
	}
	assertManufacturerDump(t, scan, site)
	if err := scan.start(site, "retry", "fast"); err != nil {
		t.Fatal(err)
	}
	second := waitManufacturerScan(t, scan, site, "done")
	if second.Found != 9 || second.Done != 9 || second.Missing != 0 || second.Retry != 0 {
		t.Fatalf("unexpected retry: %+v", second)
	}
	for id, count := range requests {
		want := 1
		if id == 2 || id == 4 {
			want = 2
		}
		if count != want {
			t.Errorf("product %d looked up %d times, want %d", id, count, want)
		}
	}
	item, err := scan.store.Item(map[string]string{"site": site, "id": "2"})
	if err != nil {
		t.Fatal(err)
	}
	scan.attach(item)
	references, ok := item["manufacturer_references"].([]manufacturerLink)
	if !ok || len(references) != 2 || references[1].URL != "https://acme.example/model.pdf" || references[1].Kind != "document" {
		t.Fatalf("verified references are missing from product detail: %+v", references)
	}
	if err := scan.reset(site); err != nil {
		t.Fatal(err)
	}
	if reset, err := scan.state(site); err != nil || reset.Status != "idle" || reset.Done != 0 {
		t.Fatalf("unexpected reset: %+v %v", reset, err)
	}
}

func assertManufacturerDump(t *testing.T, scan *manufacturerScan, site string) {
	t.Helper()
	results := readManufacturerSQLDump(t, scan, site)
	if len(results) != 9 {
		t.Fatalf("exported %d rows, expected 9", len(results))
	}
	first := results[0]
	if len(first.References) != 2 || first.References[0].Kind != "page" || first.References[1].Content != "AX-100" ||
		len(first.Documents) != 1 || first.ID != 1 {
		t.Fatalf("verified references were not exported: %+v", first)
	}
	missing := results[1]
	if missing.State != "missing" || missing.References == nil || len(missing.References) != 0 {
		t.Fatalf("unverified item received references or an absent field: %+v", missing)
	}
}

func readManufacturerSQLDump(t *testing.T, scan *manufacturerScan, site string) []manufacturerScanResult {
	t.Helper()
	mux := http.NewServeMux()
	scan.register(mux, func(*http.Request) bool { return true })
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/manufacturer/batch?site="+site+"&dump=1", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/gzip" ||
		!strings.Contains(response.Header().Get("Content-Disposition"), "nguon-hang-"+site+".dump.sql.gz") {
		t.Fatalf("unexpected download: %d %q", response.Code, response.Header().Get("Content-Disposition"))
	}
	compressed, err := gzip.NewReader(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	body, err := io.ReadAll(compressed)
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(body), "FROM stdin;\n")
	rows, _, closed := strings.Cut(table, "\\.\nCOMMIT;\n")
	lines := strings.Split(strings.TrimSuffix(rows, "\n"), "\n")
	if !found || !closed {
		t.Fatalf("unexpected SQL dump: %s", body)
	}
	copyDecoder := strings.NewReplacer("\\\\", "\\", "\\n", "\n", "\\r", "\r", "\\t", "\t")
	results := make([]manufacturerScanResult, 0, len(lines))
	for _, row := range lines {
		fields := strings.Split(row, "\t")
		if len(fields) != 6 || fields[0] != site || fields[1] == "" {
			t.Fatalf("unexpected SQL row: %q", row)
		}
		var item manufacturerScanResult
		if err := json.Unmarshal([]byte(copyDecoder.Replace(fields[4])), &item); err != nil {
			t.Fatal(err)
		}
		var refs []manufacturerLink
		if err := json.Unmarshal([]byte(copyDecoder.Replace(fields[5])), &refs); err != nil || len(refs) != len(item.References) {
			t.Fatalf("unexpected reference column: %s (%v)", fields[5], err)
		}
		results = append(results, item)
	}
	return results
}

func TestManufacturerReferencesMigrationPreservesVerifiedLinks(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "manufacturer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE manufacturer_scan_results (item_id INTEGER PRIMARY KEY, state TEXT NOT NULL, payload TEXT NOT NULL);
		INSERT INTO manufacturer_scan_results VALUES
		(1, 'verified', '{"id":1,"state":"verified","sources":[{"url":"https://acme.example/ax100"}],"documents":[{"url":"https://acme.example/doc.pdf","content":"AX100","page_url":"https://acme.example/ax100"}]}'),
		(2, 'missing', '{"id":2,"state":"missing","sources":[{"url":"https://shop.example/guess"}]}');`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateManufacturerReferences(db); err != nil {
			t.Fatal(err)
		}
	}
	first, err := readManufacturerResultRow(db.QueryRow(`SELECT payload,manufacturer_references_json FROM manufacturer_scan_results WHERE item_id=1`))
	if err != nil || len(first.References) != 2 || len(first.Sources) != 1 || first.References[1].Kind != "document" || first.References[1].PageURL != first.Sources[0].URL {
		t.Fatalf("migration lost verified references: %+v %v", first, err)
	}
	second, err := readManufacturerResultRow(db.QueryRow(`SELECT payload,manufacturer_references_json FROM manufacturer_scan_results WHERE item_id=2`))
	if err != nil || len(second.References) != 0 || len(second.Sources) != 0 {
		t.Fatalf("migration exposed an unverified reference: %+v %v", second, err)
	}
}

func TestManufacturerSearchSharesResultsAndKeepsIndependentSlices(t *testing.T) {
	var requests atomic.Int32
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"results":[{"title":"Acme AX-100","url":"https://acme.example/ax100"}]}`))
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	resolver := newManufacturerResolver(t.Context())
	first, err := resolver.search(t.Context(), "Acme AX100", "google,bing", "all")
	if err != nil || len(first) != 1 {
		t.Fatalf("first search: %+v %v", first, err)
	}
	first[0].URL = "https://modified.example/"
	next, err := resolver.search(t.Context(), "acme  AX100", "google,bing", "all")
	if err != nil || len(next) != 1 || next[0].URL != "https://acme.example/ax100" || requests.Load() != 1 {
		t.Fatalf("shared search was retried or mutated: %+v %v requests=%d", next, err, requests.Load())
	}
}

func TestManufacturerResolverChecksBothSearchLanguagesForEvidence(t *testing.T) {
	const official = "https://acme.example/models"
	const reseller = "https://dealer.example/ax-100-1"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("q") != "AX-100-1 Acme datasheet" {
			t.Errorf("unexpected query: %s", q.Get("q"))
		}
		if q.Get("language") == "all" {
			fmt.Fprintf(w, `{"results":[{"url":%q,"title":"Acme AX-100-1 datasheet"}]}`, reseller)
			return
		}
		fmt.Fprintf(w, `{"results":[{"url":%q,"title":"Acme product family"}]}`, official)
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	item := source.M{"brand": "Acme", "title": "Acme AX-100-1", "sku": "AX-100-1", "url": "https://shop.example/product"}
	address, _ := url.Parse(official)
	page := readManufacturerPage([]byte(`<main><h1>Acme product family</h1><table>
		<tr><td>Product Series</td><td>Product Models</td><td>Other Accessories</td></tr>
		<tr><td rowspan="2">AX-100</td><td>AX-100-10</td><td>AX-100-11</td></tr>
		<tr><td>AX-100-1</td><td>AX-100-12</td></tr>
	</table></main>`), address)
	if manufacturerPageEvidence(page, "AX-100-12") != "" {
		t.Fatalf("accessory code was mistaken for a model: %+v", page.ModelCells)
	}
	for _, deep := range []bool{false, true} {
		resolver := newManufacturerResolver(t.Context())
		resolver.pages[official] = page
		result := resolver.resolve(t.Context(), item, deep)
		if result.State != "verified" || len(result.Sources) != 1 || result.Sources[0].URL != official ||
			len(result.candidates) != 2 || result.candidates[0].URL != reseller {
			t.Fatalf("deep=%t: unexpected source evidence: %+v", deep, result)
		}
	}
}

func TestManufacturerDetailSharesCollectedReferencesWithBatch(t *testing.T) {
	const site = "test.example"
	const official = "https://acme.example/ax-100-1.pdf"
	scan := newManufacturerScanFixture(t, site, 2)
	sourceDB, revision, err := scan.store.Open(site)
	if err != nil {
		t.Fatal(err)
	}
	job := manufacturerScanJob{Site: site, Revision: revision.UnixNano(), Pass: 1, Mode: "fast"}
	item, err := scan.store.Item(map[string]string{"site": site, "id": "1"})
	if err != nil {
		t.Fatal(err)
	}
	work := manufacturerScanItem{ID: 1, URL: item["url"].(string)}
	missing := func(context.Context, source.M, bool) manufacturerScanResult {
		return manufacturerScanResult{State: "missing"}
	}
	if _, err := scan.processProduct(t.Context(), job, work, missing); err != nil {
		t.Fatal(err)
	}
	scan.lookup = func(_ context.Context, item source.M, retry bool) manufacturerScanResult {
		if retry {
			t.Fatal("ordinary detail lookup requested a retry")
		}
		if item["id"] == int64(2) {
			return manufacturerScanResult{State: "missing"}
		}
		return manufacturerScanResult{State: "collected", Sources: []manufacturerLink{{URL: "https://acme.example/ax-100-1"}},
			Documents: []manufacturerLink{{URL: official}}}
	}
	for _, id := range []string{"1", "2"} {
		request := httptest.NewRequest(http.MethodPost, "/api/item/manufacturer?site="+site+"&id="+id, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		scan.lookupHandler(response, request)
		var detail struct {
			Saved      bool               `json:"saved"`
			References []manufacturerLink `json:"manufacturer_references"`
		}
		err := json.Unmarshal(response.Body.Bytes(), &detail)
		if response.Code != http.StatusOK || err != nil || detail.Saved != (id == "1") ||
			(id == "1" && (len(detail.References) != 2 || detail.References[1].URL != official)) ||
			(id == "2" && len(detail.References) != 0) {
			t.Fatalf("unexpected detail lookup: %d %s", response.Code, response.Body.String())
		}
	}
	if _, err := scan.processProduct(t.Context(), job, work, missing); err != nil {
		t.Fatal(err)
	}
	items, _, err := scan.nextItems(t.Context(), sourceDB, job, 2)
	if err != nil || len(items) != 1 || items[0].ID != 2 {
		t.Fatalf("batch did not reuse the detail result: %+v %v", items, err)
	}
	state, err := scan.state(site)
	if err != nil || state.Done != 1 || state.Found != 1 || state.Verified != 0 {
		t.Fatalf("missing shared progress: %+v %v", state, err)
	}
	results := readManufacturerSQLDump(t, scan, site)
	if len(results) != 1 || len(results[0].References) != 2 || results[0].References[1].URL != official {
		t.Fatalf("detail verification missing from dump: %+v", results)
	}
}

func TestManufacturerReusesVerifiedModelTableForExactProduct(t *testing.T) {
	const original = "https://shop.example/ax100-2"
	const address = "https://acme.example/models"
	resolver := newManufacturerResolver(t.Context())
	resolver.pages[address] = manufacturerPage{
		URL: address, Title: "Acme technical data", ModelCells: []string{"AX-100-1", "AX-100-2"},
	}
	resolver.rememberManufacturerPage("Acme", original, address)
	t.Setenv("SEARXNG_URL", ":invalid")
	result := resolver.resolve(t.Context(), source.M{"brand": "Acme", "sku": "AX-100-2", "title": "Acme AX-100-2", "url": original}, false)
	if result.State != "verified" || len(result.Sources) != 1 || result.Sources[0].Content != "Model: AX-100-2" {
		t.Fatalf("exact manufacturer model table entry was not reused: %+v", result)
	}
	if _, evidence := resolver.findKnownPage("Acme", original, "AX-100"); evidence != "" {
		t.Fatalf("a partial variant matched the known manufacturer table: %q", evidence)
	}
}

func TestManufacturerBatchStartsAndRetriesFromHTTP(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 3)
	scan.lookup = func(_ context.Context, _ source.M, retry bool) manufacturerScanResult {
		if !retry {
			return manufacturerScanResult{State: "attached",
				Documents: []manufacturerLink{{URL: "https://example.com/manual.pdf", Kind: "document"}}}
		}
		return manufacturerScanResult{State: "collected", Sources: []manufacturerLink{{URL: "https://example.com/product"}}}
	}
	mux := http.NewServeMux()
	scan.register(mux, func(*http.Request) bool { return true })
	for _, action := range []string{"start", "retry"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/api/manufacturer/batch?site="+site,
			strings.NewReader(`{"action":"`+action+`"}`))
		request.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", action, response.Code, response.Body.String())
		}
		job := waitManufacturerScan(t, scan, site, "done")
		if (action == "start" && job.Attached != 3) || (action == "retry" && job.Found != 3) {
			t.Fatalf("%s unexpected results: %+v", action, job)
		}
	}
}

func TestManufacturerCrawlerFiltersNoiseWithoutVerifyingDocuments(t *testing.T) {
	const first = "https://dealer.example/ax-100"
	const datasheet = "https://dealer.example/catalog.pdf"
	const drive = "https://drive.google.com/file/d/abc123/view"
	unrelated := manufacturerLink{URL: "https://unrelated.example/chat", Title: "An unrelated chat service", Content: "Acme AX-100"}
	links := []manufacturerLink{{URL: first, Title: "AX-100"}, {URL: datasheet, Title: "Acme catalog"}, unrelated,
		{URL: "https://dealer.example/ax-100-a.pdf", Title: "AX-100-A datasheet"}}
	for i := 1; i <= 12; i++ {
		links = append(links, manufacturerLink{URL: fmt.Sprintf("https://dealer.example/item-%d", i), Title: "Acme instruments", Content: "Acme AX-100"})
	}
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if search := query.Get("q"); search != "AX-100 Acme datasheet" &&
			search != "AX-100 Acme (product OR manual OR downloads)" {
			t.Errorf("unexpected query: %q", query.Get("q"))
		}
		results := links
		if query.Get("language") == "all" {
			results = []manufacturerLink{unrelated}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	resolver := newManufacturerResolver(t.Context())
	for _, link := range links {
		resolver.pages[link.URL] = manufacturerPage{URL: link.URL}
	}
	resolver.pages[first] = manufacturerPage{
		URL: first, Title: "AX-100", Text: "Acme AX-100 power supply.",
		Links: []manufacturerLink{
			{URL: drive, Title: "Datasheet", Kind: "drive", PageURL: first},
			{URL: "https://dealer.example/global-catalog.pdf", Title: "Dealer catalog", Kind: "document", PageURL: first},
			{URL: "https://unrelated.example/contest.pdf", Title: "Contest", Kind: "document", PageURL: first},
		},
	}
	item := source.M{"brand": "Acme", "title": "Acme AX-100", "sku": "Acme AX-100"}
	result := resolver.crawl(t.Context(), item, false)
	references := manufacturerReferencesForResult(result)
	if result.State != "collected" || len(result.Sources) != 1 || len(result.Documents) != 2 ||
		len(references) != 3 || references[2].Kind != "drive" || len(result.pages) != 1 {
		t.Fatalf("crawl did not preserve relevant results: %+v", result)
	}
	for _, reference := range references {
		if reference.URL == unrelated.URL || strings.Contains(reference.URL, "ax-100-a") {
			t.Fatalf("unexpected unrelated reference: %+v", reference)
		}
	}
}

func TestManufacturerCrawlerFollowsRelevantLinksFromBrandWebsite(t *testing.T) {
	const home = "https://acme.example/"
	const product = "https://acme.example/instruments/AX-810-81.html"
	const wrongProduct = "https://acme.example/instruments/AX-810-82.html"
	const sitemapProduct = "https://acme.example/instruments/AX-811.html"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var links []manufacturerLink
		switch query := r.URL.Query().Get("q"); query {
		case "AX-810 Acme datasheet", "AX-811 Acme datasheet", "AX-810 Acme product", "AX-811 Acme product":
			links = []manufacturerLink{{URL: "https://noise.example/help", Title: "Help Center"}}
		case "Acme official website":
			links = []manufacturerLink{{URL: home, Title: "Acme"}}
		default:
			t.Errorf("unexpected query: %s", query)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": links})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	resolver := newManufacturerResolver(t.Context())
	resolver.pages[home] = manufacturerPage{URL: home, Text: "Acme products", References: []manufacturerLink{
		{URL: wrongProduct},
		{URL: product},
		{URL: "https://other.example/copy", Title: "AX-810 power supply"},
	}}
	resolver.pages[product] = manufacturerPage{URL: product, Title: "AX-810", Text: "AX-810 power supply"}
	resolver.pages[wrongProduct] = manufacturerPage{URL: wrongProduct, Title: "AX-810-82", Text: "AX-810-82 power supply"}
	resolver.pages[sitemapProduct] = manufacturerPage{URL: sitemapProduct, Title: "AX-811", Text: "AX-811 power supply"}
	sitemap, err := readManufacturerSitemap(strings.NewReader(`<urlset>
		<url><loc>https://acme.example/instruments/AX-811.html</loc></url>
		<url><loc>https://other.example/AX-811.html</loc></url>
	</urlset>`), "acme.example")
	if err != nil || len(sitemap) != 1 {
		t.Fatalf("unexpected sitemap links: %+v %v", sitemap, err)
	}
	resolver.sitemaps[home+"sitemap.xml"] = sitemap
	item := source.M{"brand": "Acme", "title": "Acme AX-810", "sku": "AX-810"}
	result := resolver.crawl(t.Context(), item, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != product {
		t.Fatalf("wrong website fallback: %+v", result)
	}
	item = source.M{"brand": "Acme", "title": "Acme AX-811", "sku": "AX-811"}
	result = resolver.crawl(t.Context(), item, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != sitemapProduct {
		t.Fatalf("wrong sitemap fallback: %+v", result)
	}
}

func TestManufacturerPublisherIndexFindsModelOnSeriesPage(t *testing.T) {
	const right = "https://acme.example/products/series"
	const wrong = "https://acme.example/products/wrong-series"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []manufacturerLink{{URL: "https://noise.example/", Title: "Noise"}},
		})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	resolver := newManufacturerResolver(t.Context())
	resolver.pages[right] = manufacturerPage{URL: right, Title: "Acme series", Text: "Input specifications", ModelCells: []string{"AX902", "AX903"}}
	resolver.pages[wrong] = manufacturerPage{URL: wrong, Title: "Acme other series", Text: "AX902R", ModelCells: []string{"AX902R"}}
	resolver.publisherIndex = func(_ context.Context, root, model string) []publisherSearchHit {
		if root != "https://acme.example/" || model != "AX902" {
			return nil
		}
		return []publisherSearchHit{{URL: wrong, Subtype: "product"}, {URL: right, Subtype: "page"}}
	}
	resolver.savedSites = func(context.Context, string, string, string) []manufacturerLink {
		return []manufacturerLink{{URL: "https://acme.example/"}}
	}
	result := resolver.crawl(t.Context(), source.M{"brand": "Acme", "sku": "AX902", "url": "https://dealer.example/ax902"}, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != right {
		t.Fatalf("publisher fallback failed to select the matching series: %+v", result)
	}
}

func TestManufacturerCrawlerSearchesPublisherSiteBeyondExistingAttachment(t *testing.T) {
	const home = "https://acme.example/"
	const pdf = "https://acme.example/Acme_Datasheet_AX_2023.pdf"
	const related = "https://acme.example/power-supply.html"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query().Get("q"); q != "AX100 Acme datasheet" && q != "PSU100 Acme datasheet" &&
			q != "AX100 Acme product" && q != "PSU100 Acme product" {
			t.Errorf("unexpected search query: %s", q)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []manufacturerLink{{URL: pdf, Title: "Acme AX catalog"}}})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	resolver := newManufacturerResolver(t.Context())
	resolver.pages[home] = manufacturerPage{URL: home, Text: "Acme instruments", SiteSearch: home}
	resolver.sitemaps[home+"sitemap.xml"] = nil
	for _, code := range []string{"AX100", "PSU100", "PSU"} {
		address := home + "?s=" + code
		resolver.pages[address] = manufacturerPage{URL: address, Text: "Search"}
	}
	resolver.pages[home+"?s=PSU"] = manufacturerPage{URL: home + "?s=PSU", Text: "Search", References: []manufacturerLink{
		{URL: related, Title: "PSU Series Linear Power Supply"},
	}}
	resolver.pages[related] = manufacturerPage{URL: related, Title: "PSU Series Linear Power Supply", Text: "PSU series technical data"}
	item := source.M{"brand": "Acme", "sku": "AX100", "title": "Acme AX100", "url": "https://dealer.example/ax100",
		"data": json.RawMessage(`{"metadata":{"documentUrls":["https://www.acme.example/Acme_Datasheet_AX_2023.pdf"]}}`)}
	resolver.pages["https://www.acme.example/"] = manufacturerPage{URL: home, Text: "Acme instruments", SiteSearch: home}
	resolver.sitemaps["https://www.acme.example/sitemap.xml"] = nil
	result := resolver.crawl(t.Context(), item, false)
	if result.State != "attached" || len(result.Sources) != 0 || len(result.Documents) != 1 || result.Documents[0].Origin != "attachment" {
		t.Fatalf("existing attachment counted as a web source: %+v", result)
	}

	item["sku"] = "PSU100"
	item["data"] = json.RawMessage(`{"metadata":{"documentUrls":["https://acme.example/Acme_Datasheet_PSU_2023.pdf","https://acme.example/Acme_Datasheet_AX_2023.pdf"]}}`)
	result = resolver.crawl(t.Context(), item, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != related || result.Sources[0].Origin != "web" {
		t.Fatalf("publisher search did not find the series: %+v", result)
	}
}

func TestManufacturerCrawlerFindsExactModelInsideSearchCatalog(t *testing.T) {
	const catalog = "https://distributor.example/files/product-catalog.pdf#page=59"
	const otherCatalog = "https://distributor.example/files/older-catalog.pdf"
	const model = "AX1200-2000C(F)"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []manufacturerLink{
			{URL: otherCatalog, Title: "Product Catalog"},
			{URL: catalog, Title: "Product Catalog"},
		}})
	}))
	t.Cleanup(search.Close)
	t.Setenv("SEARXNG_URL", search.URL)
	t.Setenv("OPENSERP_URL", "")
	t.Setenv("SERPER_API_KEY", "")
	resolver := newManufacturerResolver(t.Context())
	resolver.documents[catalog+"\x00deep"] = "Model " + model
	resolver.documents[otherCatalog+"\x00deep"] = "Model AX1200-200C(F)"
	item := source.M{"brand": "Acme", "sku": model, "url": "https://dealer.example/ax1200"}
	result := resolver.crawl(t.Context(), item, false)
	if result.State != "documents" || len(result.Sources) != 0 || len(result.Documents) != 1 ||
		result.Documents[0].URL != catalog || result.Documents[0].Content != model {
		t.Fatalf("catalog model evidence was not used: %+v", result)
	}
}

func TestManufacturerCrawlerReportsNoMatchWhenSearchResponded(t *testing.T) {
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []manufacturerLink{
			{URL: "https://unrelated.example/article", Title: "Unrelated article"},
		}})
	}))
	t.Cleanup(search.Close)
	t.Setenv("SEARXNG_URL", search.URL)
	t.Setenv("OPENSERP_URL", "")
	t.Setenv("SERPER_API_KEY", "")
	resolver := newManufacturerResolver(t.Context())
	result := resolver.crawl(t.Context(), source.M{"sku": "AX-101"}, false)
	if result.State != "missing" || result.Issue != manufacturerSearchNoMatch || result.providerUnavailable {
		t.Fatalf("unexpected result for a successful search with no match: %+v", result)
	}
}

func TestManufacturerCrawlerKeepsSearchingAfterDocumentOnlyHits(t *testing.T) {
	const directPDF = "https://acme.example/zx520.pdf"
	const fileViewer = "https://acme.example/files/ZX520"
	const broken = "https://acme.example/products/ZX520"
	const productPage = "https://acme.example/products/ZX520-meter"
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		links := []manufacturerLink{
			{URL: directPDF, Title: "ZX520 datasheet"},
			{URL: fileViewer, Title: "ZX520 datasheet"},
			{URL: broken, Title: "ZX520 product"},
		}
		if r.URL.Query().Get("q") == "ZX520 Acme product" {
			links = append(links, manufacturerLink{URL: productPage, Title: "Acme ZX520 meter"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": links})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	item := source.M{"brand": "Acme", "sku": "ZX520", "url": "https://dealer.example/zx520"}
	resolver := newManufacturerResolver(t.Context())
	resolver.pages[fileViewer] = manufacturerPage{Links: []manufacturerLink{{URL: fileViewer, Kind: "document"}}}
	resolver.pages[broken] = manufacturerPage{URL: broken, Title: "404 Not Found", Text: "Page not found"}
	resolver.pages[productPage] = manufacturerPage{URL: productPage, Title: "Acme ZX520 meter", Text: "Specifications for ZX520"}
	result := resolver.crawl(t.Context(), item, false)
	if result.State != "collected" || len(result.Sources) != 1 || result.Sources[0].URL != productPage || len(result.Documents) != 2 {
		t.Fatalf("crawler accepted a PDF or error response as a page: %+v", result)
	}
}

func TestManufacturerPastedFilesRemainDocumentOnly(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 1)
	for _, name := range []string{"datasheet.pdf", "specs.xlsx", "model.step", "drawing.zip", "notes.rtf"} {
		request := httptest.NewRequest(http.MethodPost, "/api/item/manufacturer?site="+site+"&id=1",
			strings.NewReader(`{"page_url":"https://brand.example/`+name+`"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		scan.lookupHandler(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"lookup_state":"documents"`) ||
			!strings.Contains(response.Body.String(), name) {
			t.Fatalf("unexpected file lookup for %s: %s", name, response.Body.String())
		}
	}
	found := httptest.NewRecorder()
	scan.serveResults(found, httptest.NewRequest(http.MethodGet, "/api/manufacturer/batch?site="+site+"&results=1&filter=found", nil), site)
	if found.Code != http.StatusOK || !strings.Contains(found.Body.String(), `"items":[]`) {
		t.Fatalf("downloaded file appears in pages filter: %s", found.Body.String())
	}
}

func TestManufacturerRelevanceUsesFilenameAndIndexedTextForExtensionlessDocuments(t *testing.T) {
	relevant := manufacturerSearchRelevance(manufacturerIdentity{Brand: "Acme", SKU: "HXV8000-60"}, "https://seller.example/item", "")
	address := "https://distributor.example/attachments/view/?attach_id=42"
	for _, link := range []manufacturerLink{
		{URL: address, Title: "Acme_Datasheet_HXV_Series.pdf"},
		{URL: address, Title: "Specifications", Content: "Acme HXV series high power source"},
	} {
		if !relevant(link) {
			t.Fatalf("related document was discarded: %+v", link)
		}
	}
	if relevant(manufacturerLink{URL: address, Title: "Unrelated file", Content: "Another brand HXV series"}) {
		t.Fatal("unrelated file was treated as a product document")
	}
}

func TestManufacturerAttachmentRepairsRepeatedImportedURL(t *testing.T) {
	const address = "https://acme.example/files/catalog_XYZ_2024.pdf"
	const viewer = "https://acme.example/view?file=https%3A%2F%2Fcdn.example%2Fcatalog.pdf"
	item := source.M{
		"url": "https://dealer.example/item",
		"data": json.RawMessage(`{"metadata":{"documentUrls":[` +
			strconv.Quote(address+address) + `,` + strconv.Quote(viewer) + `]}}`),
	}
	attachments := manufacturerAttachmentURLs(item)
	if len(attachments) != 2 || attachments[0].URL != address || attachments[0].Kind != "download" ||
		attachments[1].URL != viewer {
		t.Fatalf("unexpected normalized attachments: %+v", attachments)
	}
	if series := manufacturerCrawlSeries("XYZ8000-60", attachments); series != "XYZ" {
		t.Fatalf("expected recovered datasheet to supply series hint, got %q", series)
	}
}

func TestManufacturerReplacementPrefersPageWithMatchingDatasheet(t *testing.T) {
	const wrongPage = "https://acme.example/another-series-product"
	const rightPage = "https://acme.example/matching-series-product"
	const wrongPDF = "https://acme.example/series-small.pdf"
	const rightPDF = "https://acme.example/series-large.pdf"
	resolver := newManufacturerResolver(t.Context())
	resolver.documents[wrongPDF] = "Model XYZ3000-60"
	resolver.documents[rightPDF] = "Model XYZ8000-60"
	result := manufacturerScanResult{
		Sources: []manufacturerLink{{URL: wrongPage}, {URL: rightPage}},
		Documents: []manufacturerLink{
			{URL: wrongPDF, PageURL: wrongPage},
			{URL: rightPDF, PageURL: rightPage},
		},
		pages: []manufacturerPage{{URL: wrongPage}, {URL: rightPage}},
	}
	resolver.preferReplacementDatasheet(t.Context(), &result, "XYZ8000-60")
	if len(result.Sources) != 1 || result.Sources[0].URL != rightPage || len(result.Documents) != 1 ||
		result.Documents[0].URL != rightPDF || result.Documents[0].Content != "XYZ8000-60" ||
		len(result.pages) != 1 || result.pages[0].URL != rightPage {
		t.Fatalf("did not prioritize the exact replacement document: %+v", result)
	}
}

func TestManufacturerScanRetriesLegacyDocumentOnlyResults(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 1)
	_, revision, err := scan.store.Open(site)
	if err != nil {
		t.Fatal(err)
	}
	item, err := scan.store.Item(map[string]string{"site": site, "id": "1"})
	if err != nil {
		t.Fatal(err)
	}
	document := manufacturerLink{URL: "https://brand.example/datasheet.pdf"}
	payload, refs, err := encodeManufacturerScanResult(manufacturerScanResult{ID: 1, URL: item["url"].(string),
		State: "collected", Query: "AX-100 Acme datasheet", CollectionVersion: 3, Documents: []manufacturerLink{document}})
	if err == nil {
		_, err = scan.db.Exec(`INSERT INTO manufacturer_scan_results (site,revision,item_id,state,pass,payload,manufacturer_references_json)
			VALUES (?,?,1,'collected',1,?,?)`, site, revision.UnixNano(), payload, refs)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := queueUncheckedManufacturerPages(scan.db); err != nil {
		t.Fatal(err)
	}
	before, err := scan.state(site)
	if err != nil || before.Found != 0 || before.Documents != 1 {
		t.Fatalf("legacy document counted as a web match: %+v %v", before, err)
	}
	scan.lookup = func(_ context.Context, _ source.M, retry bool) manufacturerScanResult {
		if !retry {
			return manufacturerScanResult{State: "missing"}
		}
		return manufacturerScanResult{State: "collected", Sources: []manufacturerLink{{URL: "https://brand.example/ax100"}},
			Documents: []manufacturerLink{document}}
	}
	if err := scan.start(site, "retry", "fast"); err != nil {
		t.Fatal(err)
	}
	after := waitManufacturerScan(t, scan, site, "done")
	if after.Found != 1 || after.Documents != 0 {
		t.Fatalf("attachment-only row did not graduate after web lookup: %+v", after)
	}
}

func TestManufacturerLegacyCrawlResultsAreQueuedWithoutDeletingLinks(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 1)
	_, revision, _ := scan.store.Path(site)
	old := manufacturerScanResult{ID: 1, State: "collected", Sources: []manufacturerLink{{URL: "https://unrelated.example/chat"}}}
	payload, references, err := encodeManufacturerScanResult(old)
	if err != nil {
		t.Fatal(err)
	}
	_, err = scan.db.Exec(`INSERT INTO manufacturer_scan_results (site,revision,item_id,state,pass,payload,manufacturer_references_json)
		VALUES (?,?,1,'collected',1,?,?)`, site, revision.UnixNano(), payload, references)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := queueUnfilteredManufacturerResults(scan.db); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := readManufacturerResultRow(scan.db.QueryRow(`SELECT payload,manufacturer_references_json FROM manufacturer_scan_results`))
	if err != nil || saved.State != "retry" || len(saved.References) != 0 {
		t.Fatalf("legacy links are still publicly visible: %+v %v", saved, err)
	}
	var retained string
	if err := scan.db.QueryRow(`SELECT manufacturer_references_json FROM manufacturer_scan_results`).Scan(&retained); err != nil || retained != references {
		t.Fatalf("legacy data was deleted: %q %v", retained, err)
	}
}

func TestManufacturerFastScanKeepsWorkingAndResumesSlowItem(t *testing.T) {
	const site = "test.example"
	scan := newManufacturerScanFixture(t, site, 35)
	slowStarted := make(chan struct{}, 1)
	var slowAttempts atomic.Int32
	scan.lookup = func(ctx context.Context, item source.M, _ bool) manufacturerScanResult {
		if item["id"] == int64(1) && slowAttempts.Add(1) == 1 {
			slowStarted <- struct{}{}
			<-ctx.Done()
			return manufacturerScanResult{State: "retry"}
		}
		return manufacturerScanResult{State: "verified", Sources: []manufacturerLink{{URL: "https://acme.example/product"}}}
	}
	if err := scan.start(site, "start", "fast"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("slow item did not start")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		state, err := scan.state(site)
		if err != nil {
			t.Fatal(err)
		}
		if state.Done == 34 {
			if state.Cursor != 0 {
				t.Fatalf("checkpoint passed slow item: %+v", state)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("slow item blocked other work: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := scan.pause(site); err != nil {
		t.Fatal(err)
	}
	paused := waitManufacturerScan(t, scan, site, "paused")
	if paused.Done != 34 || paused.Cursor != 0 {
		t.Fatalf("unexpected paused state: %+v", paused)
	}
	if err := scan.start(site, "start", "fast"); err != nil {
		t.Fatal(err)
	}
	finished := waitManufacturerScan(t, scan, site, "done")
	if finished.Verified != 35 || slowAttempts.Load() != 2 {
		t.Fatalf("unexpected resume: %+v", finished)
	}
}

func TestManufacturerFindsExactPageWhileAnotherCandidateWaits(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	resolver := newManufacturerResolver(ctx)
	const slow = "https://acme.example/slow"
	const exact = "https://acme.example/AX100"
	blocked := resolver.fetch.DoChan(slow, func() (any, error) {
		<-ctx.Done()
		return manufacturerPage{}, ctx.Err()
	})
	defer func() { cancel(); <-blocked }()
	resolver.pages[exact] = manufacturerPage{URL: exact, Heading: "ACME AX100"}
	result := manufacturerScanResult{Brand: "Acme", Model: "AX100"}
	if !resolver.verifyCandidates(ctx, &result, []manufacturerLink{{URL: slow}, {URL: exact}}, "https://shop.example/item", false) ||
		len(result.Sources) != 1 || result.Sources[0].URL != exact || ctx.Err() != nil {
		t.Fatalf("slow candidate delayed or displaced the exact source: %+v", result)
	}
}

func TestManufacturerPDFChecksTechnicalRowsAfterAccessoriesField(t *testing.T) {
	const table = "Accessories Power cord x1\nModel\nSP-1303 0-30V 0-3A\nSP-1303D 0-30V 0-3A"
	if !manufacturerPDFEvidence(table, "SP-1303") || manufacturerPDFEvidence("Related products\nSP-1303 0-30V", "SP-1303") {
		t.Fatal("PDF verification lost the exact model table or accepted a related product")
	}
}

func TestManufacturerScanRequiresExactVariantAndOfficialSource(t *testing.T) {
	product := manufacturerIdentity{
		Model: "ANEVT1000-800C(F)", SKU: "ANEVT1000-800C(F)", Brand: "Ainuo",
		Title: "Bộ nguồn DC hai chiều Ainuo ANEVT1000-800C(F)",
	}
	if raw := manufacturerProductCode(product); raw != product.Model {
		t.Fatalf("lost the real model: %q", raw)
	}
	for _, wrong := range []string{"ANEVT1000-800C", "ANEVT1000-800C(F)-A", "ANEVT1000-800C(F) (B)", "ANEVT1000-800CF2"} {
		if manufacturerExactCode(wrong, product.Model) {
			t.Errorf("accepted a different variant: %s", wrong)
		}
	}
	base, _ := url.Parse("https://www.acme-china.example/model")
	page := readManufacturerPage([]byte(`<title>SP series</title><main><h1>SP series</h1>
		<table><tr><th>Model</th><th>Output</th></tr><tr><td>SP-1303D</td><td>30 V</td></tr>
		<tr><td>SP-1303</td><td>30 V</td></tr></table>
		<h2>Related products</h2><table><tr><td>Model</td></tr><tr><td>SP-1502</td></tr></table></main>
		<div class="copyright">Copyright 2026 Acme Electronics</div>`), base)
	if !manufacturerOfficialPage(page, "Acme", "https://shop.example/p") || manufacturerPageEvidence(page, "SP-1303") == "" {
		t.Fatalf("exact model in the official model table was not accepted: %+v", page)
	}
	if manufacturerPageEvidence(page, "SP-1502") != "" {
		t.Fatal("accepted related-product evidence")
	}
	page.URL = "https://acme-shop.example/model"
	if manufacturerOfficialPage(page, "Acme", "https://shop.example/p") {
		t.Fatal("accepted a reseller domain")
	}
}

func TestManufacturerSavesSearchLinksWithoutRequestingPublisherPage(t *testing.T) {
	const site = "dealer.example"
	const page = "https://acme.example/products/ax-101"
	const document = "https://acme.example/files/ax-101.pdf"
	scan := newManufacturerScanFixture(t, site, 1)
	_, revision, _ := scan.store.Path(site)
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []manufacturerLink{
			{URL: "https://unknown.example/ax-101", Title: "AX-101 on another site"},
			{URL: "https://acme.example/products/ax-101-a", Title: "Acme AX-101-A"},
			{URL: page, Title: "Acme AX-101"},
			{URL: document, Title: "AX-101 datasheet"},
		}})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	t.Setenv("OPENSERP_URL", "")
	t.Setenv("SERPER_API_KEY", "")
	oldClient := documentPageClient
	documentPageClient = &http.Client{Transport: manufacturerDownloadTestTransport(func(request *http.Request) (*http.Response, error) {
		t.Errorf("unexpected page request: %s", request.URL)
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader("CAPTCHA"))}, nil
	})}
	t.Cleanup(func() { documentPageClient = oldClient })

	for _, pass := range []string{"initial", "retry"} {
		t.Run(pass, func(t *testing.T) {
			resolver := newManufacturerResolver(t.Context())
			resolver.batch = true
			job := manufacturerScanJob{Site: site, Revision: revision.UnixNano(), PassKind: pass}
			item := manufacturerScanItem{ID: 1, URL: "https://" + site + "/AX-101"}
			if _, err := scan.processProduct(t.Context(), job, item, resolver.crawl); err != nil {
				t.Fatal(err)
			}
			saved, err := scan.savedResult(t.Context(), site, job.Revision, item.ID)
			if err != nil || saved.State != "page_pending" || len(saved.Sources) != 1 ||
				saved.Sources[0].URL != page || len(saved.Documents) != 1 || saved.Documents[0].URL != document {
				t.Fatalf("unexpected saved search results: %+v, %v", saved, err)
			}
		})
	}
}

func TestManufacturerKeepsRelatedLinkWhenPageIsBlocked(t *testing.T) {
	const site = "dealer.example"
	const page = "https://acme.example/products/linear-power-supply"
	scan := newManufacturerScanFixture(t, site, 1)
	_, revision, _ := scan.store.Path(site)
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []manufacturerLink{
			{URL: page, Title: "Acme Linear Power Supplies", Content: "Specifications for Acme AX-101"},
			{URL: "https://other.example/ax-102", Title: "AX-102 power supply"},
		}})
	}))
	defer search.Close()
	t.Setenv("SEARXNG_URL", search.URL)
	t.Setenv("OPENSERP_URL", "")
	t.Setenv("SERPER_API_KEY", "")
	resolver := newManufacturerResolver(t.Context())
	blocked := manufacturerPage{URL: page, Title: "403 Forbidden"}
	resolver.pages[page], resolver.pages[page+"\x00rendered"] = blocked, blocked
	job := manufacturerScanJob{Site: site, Revision: revision.UnixNano()}
	item := manufacturerScanItem{ID: 1, URL: "https://" + site + "/AX-101"}
	if _, err := scan.processProduct(t.Context(), job, item, resolver.crawl); err != nil {
		t.Fatal(err)
	}
	saved, err := scan.savedResult(t.Context(), site, job.Revision, item.ID)
	if err != nil || saved.State != "page_pending" || len(saved.Sources) != 1 || saved.Sources[0].URL != page {
		t.Fatalf("expected blocked page link to be stored for review: %+v, %v", saved, err)
	}
}

func newManufacturerScanFixture(t *testing.T, site string, count int) *manufacturerScan {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, site+".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE content (id INTEGER PRIMARY KEY, kind TEXT, url TEXT, title TEXT, brand TEXT, sku TEXT, image TEXT);
		CREATE TABLE body (id INTEGER PRIMARY KEY, blob BLOB, clean BLOB);`); err != nil {
		t.Fatal(err)
	}
	var blob bytes.Buffer
	writer := zlib.NewWriter(&blob)
	_, _ = writer.Write([]byte("{}"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= count; id++ {
		code := fmt.Sprintf("AX-%d", 100+id)
		if _, err := db.Exec(`INSERT INTO content VALUES (?, 'product', ?, ?, 'Acme', ?, '')`, id, "https://"+site+"/"+code, code, code); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO body(id,blob) VALUES (?,?)`, id, blob.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO content VALUES (999,'article','https://test.example/news','Article','','','')`); err != nil {
		t.Fatal(err)
	}
	scan, err := openManufacturerScan(source.New(dir, ""), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = scan.pause(site)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			scan.mu.Lock()
			active := scan.activeSite != ""
			scan.mu.Unlock()
			if !active {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_ = scan.db.Close()
	})
	return scan
}

func waitManufacturerScan(t *testing.T, scan *manufacturerScan, site, status string) manufacturerScanJob {
	t.Helper()
	var job manufacturerScanJob
	var err error
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		job, err = scan.state(site)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status == status {
			return job
		}
	}
	t.Fatalf("expected %s: %+v", status, job)
	return job
}
