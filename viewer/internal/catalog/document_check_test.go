package catalog

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"crawlviewer/internal/source"
)

type documentRoundTripper func(*http.Request) (*http.Response, error)

type testPDFMatcher struct{}

func (testPDFMatcher) CatalogCandidateURLs(context.Context, source.M) ([]string, error) {
	return nil, nil
}

func (testPDFMatcher) CatalogPDFMatches(_ context.Context, file []byte, model string) bool {
	return strings.Contains(string(file), model)
}

func (f documentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCatalogDownloadsFromManufacturerPage(t *testing.T) {
	const pageURL = "https://manufacturer.test/product/series"
	const sheet = "https://downloads.test/files/857b0ec2.pdf"
	const manual = "https://manufacturer.test/Series%20Manual.pdf"
	const missing = "https://manufacturer.test/missing.pdf"
	const fake = "https://manufacturer.test/fake.pdf"
	previous := documentClient
	documentClient = &http.Client{Transport: documentRoundTripper(func(req *http.Request) (*http.Response, error) {
		contents, contentType, status := "", "text/html", http.StatusOK
		switch req.URL.String() {
		case pageURL:
			contents = `<a href="/Series Manual.pdf">Manual</a><a href="/Series Manual.pdf">Duplicate</a>
				<a href="https://downloads.test/files/857b0ec2.pdf"><span>Data Sheet</span></a>
				<a href="/missing.pdf">Missing</a><a href="/fake.pdf">Fake</a>
				<a href="/icon.png">Icon</a>`
		case sheet, manual:
			if req.Header.Get("Referer") != pageURL || req.Header.Get("Range") != "bytes=0-1023" {
				t.Errorf("incorrect PDF request headers: %v", req.Header)
			}
			contents, contentType, status = "%PDF-1.7", "application/pdf", http.StatusPartialContent
		case fake:
			contents, contentType = "<html>Sign in</html>", "application/pdf"
		default:
			status = http.StatusNotFound
		}
		return &http.Response{Request: req, StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(contents))}, nil
	})}
	t.Cleanup(func() { documentClient = previous })

	page := checkCatalogPage(context.Background(), pageURL, 4, "")
	var got []string
	for _, download := range page.downloads {
		if download.DownloadPage != pageURL || !download.IsPDF {
			t.Errorf("download reference = %+v", download)
		}
		got = append(got, download.URL)
	}
	if !page.valid || !reflect.DeepEqual(got, []string{sheet, manual}) {
		t.Fatalf("checked page = %+v", page)
	}
	for _, dead := range []string{missing, fake} {
		if checkCatalogPage(context.Background(), dead, 0, "").valid {
			t.Errorf("accepted broken document %s", dead)
		}
	}
}

func TestCrawledDocumentsAreFallbackWhenManufacturerHasNoPDF(t *testing.T) {
	const officialPage = "https://manufacturer.test/products/adg-plus"
	const officialPDF = "https://manufacturer.test/official.pdf"
	const drive = "https://drive.google.com/file/d/abc_/view"
	const distributorPDF = "https://distributor.test/files/adg-plus-datasheet.pdf"
	const blockedPDF = "https://library.test/files/adg-plus.pdf"
	const fakePDF = "https://distributor.test/files/adg-plus-catalog.pdf"
	body := catalogSourceBody{}
	body.Metadata.Markdown = "[Datasheet](https://drive.google.com/file/d/abc\\_/view)"
	docs := body.documentURLs("https://retailer.test/product")
	if !reflect.DeepEqual(docs, []string{drive}) {
		t.Fatalf("crawl documents = %v", docs)
	}

	previous := documentClient
	documentClient = &http.Client{Transport: documentRoundTripper(func(req *http.Request) (*http.Response, error) {
		content, contentType := "<html>Manufacturer product page</html>", "text/html"
		status := http.StatusOK
		switch req.URL.String() {
		case officialPage:
		case officialPDF, distributorPDF:
			content, contentType = "%PDF-1.7", "application/pdf"
		case blockedPDF:
			content, status = "Forbidden", http.StatusForbidden
		case fakePDF:
			content, contentType = "<html>Sign in</html>", "application/pdf"
		default:
			t.Fatalf("unexpected server download of source fallback %q", req.URL)
		}
		return &http.Response{Request: req, StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(content))}, nil
	})}
	t.Cleanup(func() { documentClient = previous })
	snapshot := &catalogProductSnapshot{Product: catalogOriginalProduct{Documents: docs}}
	results := []catalogContentResult{
		{Status: "draft", Snapshot: snapshot},
		{Status: "draft", Snapshot: snapshot, ManufacturerSources: []string{officialPage}},
		{Status: "draft", Snapshot: snapshot, ManufacturerSources: []string{officialPage, officialPDF}, alternativeDocuments: []string{distributorPDF}},
		{Status: "draft", Snapshot: snapshot, ManufacturerSources: []string{officialPage}, alternativeDocuments: []string{blockedPDF, distributorPDF}},
		{Status: "draft", Snapshot: snapshot, alternativeDocuments: []string{fakePDF, blockedPDF}},
	}
	checkCatalogDocuments(context.Background(), results, nil)
	for i, want := range [][]string{{drive}, {drive, officialPage}, {officialPDF, officialPage}, {distributorPDF, drive, officialPage}, {drive}} {
		if got := results[i].checkedDocuments; !reflect.DeepEqual(got, want) {
			t.Errorf("result %d documents = %v, want %v", i, got, want)
		}
	}
	if got := results[3].ManufacturerSources; !reflect.DeepEqual(got, []string{officialPage}) {
		t.Errorf("manufacturer sources include a third-party document: %v", got)
	}
}

func TestCatalogCandidateMustContainExactModel(t *testing.T) {
	const candidate = "https://manufacturer.test/series"
	const brochure = "https://manufacturer.test/catalog.pdf"
	const unrelated = "https://manufacturer.test/other-datasheet.pdf"
	previous := documentClient
	documentClient = &http.Client{Transport: documentRoundTripper(func(req *http.Request) (*http.Response, error) {
		content, mime := "<table><tr><td>ANRGS <b>005S</b>-350 (F)</td></tr></table>"+
			"<script>ANRGS006S-350(F)</script><a href='/other-datasheet.pdf'>Datasheet</a><a href='/catalog.pdf'>Catalog</a>", "text/html"
		switch req.URL.String() {
		case brochure:
			content, mime = "%PDF-1.7\nANRGS005S-350(F)", "application/pdf"
		case unrelated:
			content, mime = "%PDF-1.7\nANRGS006S-350(F)", "application/pdf"
		}
		return &http.Response{Request: req, StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {mime}}, Body: io.NopCloser(strings.NewReader(content))}, nil
	})}
	t.Cleanup(func() { documentClient = previous })
	results := []catalogContentResult{
		{Status: "draft", Snapshot: &catalogProductSnapshot{Product: catalogOriginalProduct{SKU: "ANRGS005S-350(F)"}}, manufacturerCandidates: []string{candidate}},
		{Status: "draft", Snapshot: &catalogProductSnapshot{Product: catalogOriginalProduct{SKU: "ANRGS006S-350(F)"}}, manufacturerCandidates: []string{candidate}},
	}
	checkCatalogDocuments(context.Background(), results, testPDFMatcher{})
	if got := results[0].checkedDocuments; !reflect.DeepEqual(got, []string{brochure, candidate}) {
		t.Fatalf("matching product documents = %v", got)
	}
	if got := results[1].checkedDocuments; len(got) != 0 {
		t.Fatalf("incorrectly accepted different model: %v", got)
	}
}
