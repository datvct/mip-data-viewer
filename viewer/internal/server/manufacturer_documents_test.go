package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestExtractPageDocumentsFindsDistributorDownload(t *testing.T) {
	base, _ := url.Parse("https://www.connectedfibers.com/data-pixel-3dscopev2-interferometer-endface-geometry")
	const markup = `
		<script type="application/json">{"pdfUrl":"/_files/ugd/datasheet.pdf"}</script>
		<a href="/_files/ugd/datasheet.pdf"><span>Download 3D Scope-V2 Data Sheet</span></a>
		<a href="https://files.example.test/manual.pdf">Manual</a>
		<a href="https://example.test/products">Products</a>
		<a href="http://127.0.0.1/document.pdf">Internal</a>
	`
	links := extractPageDocuments(strings.NewReader(markup), base)
	if len(links) != 2 || links[0].Title != "Download 3D Scope-V2 Data Sheet" ||
		links[0].URL != "https://www.connectedfibers.com/_files/ugd/datasheet.pdf" ||
		links[0].PageURL != base.String() {
		t.Fatalf("unexpected documents: %+v", links)
	}
}

func TestCrawl4AIOpensDynamicDatasheetTab(t *testing.T) {
	t.Chdir("../..")
	if !manufacturerReaderInstalled() {
		t.Skip("The manufacturer reader is not installed")
	}
	base, err := url.Parse("https://example.test/product")
	if err != nil {
		t.Fatal(err)
	}
	const body = `<!doctype html>
	  <button type="button" aria-controls="docs" aria-expanded="false">Datasheets</button>
	  <div id="docs"></div>
	  <script>
	    document.querySelector('button').addEventListener('click', () => {
	      setTimeout(() => {
	        const link = document.createElement('a');
	        link.href = '/downloads/' + 'scope-v2.pdf';
	        link.textContent = 'Scope V2 datasheet';
	        document.querySelector('#docs').append(link);
	      }, 100);
	    });
	  </script>`
	links := renderDocumentPage(t.Context(), base, "text/html", []byte(body)).Links
	if len(links) != 1 || links[0].URL != "https://example.test/downloads/scope-v2.pdf" {
		t.Fatalf("unexpected rendered documents: %+v", links)
	}
}

func TestTrafilaturaExtractsManufacturerPreview(t *testing.T) {
	t.Chdir("../..")
	if !manufacturerReaderInstalled() {
		t.Skip("The manufacturer reader is not installed")
	}
	const body = `<!doctype html><html><body><nav>Site navigation</nav>
		<main><h1>Programmable power supply</h1>
		<p>This instrument measures current and voltage and supports programmable power settings.</p>
		<table><tr><th>Model</th><th>Output</th></tr>
			<tr><td>AX600</td><td>600 W</td></tr></table></main>
		<script>const invisible = 'skip script';</script></body></html>`
	got := extractManufacturerPreview(t.Context(), []byte(body), []string{"AX600"})
	if !strings.Contains(got, "AX600") || !strings.Contains(got, "600 W") ||
		strings.Contains(got, "Site navigation") || strings.Contains(got, "skip script") {
		t.Fatalf("unexpected preview %q", got)
	}
	if got := extractManufacturerPreview(t.Context(), []byte(body), []string{"AX700"}); got != "" {
		t.Fatalf("preview that omits a parsed model should fall back to the original text: %q", got)
	}
}

func TestReadManufacturerPageExtractsContentAndLinks(t *testing.T) {
	base, err := url.Parse("https://example.test/product")
	if err != nil {
		t.Fatal(err)
	}
	page := readManufacturerPage([]byte(`<title>Scope V2</title><nav>Navigation</nav>
		<main><h1>Scope V2 interferometer</h1><p>Measures endface geometry.</p>
		<a href="/scope-v2.pdf">Scope V2 datasheet</a><script>ignore me</script></main>`), base)
	if page.Title != "Scope V2" || !strings.Contains(page.Text, "Measures endface geometry.") ||
		strings.Contains(page.Text, "Navigation") || strings.Contains(page.Text, "ignore me") ||
		len(page.Links) != 1 || page.Links[0].URL != "https://example.test/scope-v2.pdf" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestExtractDriveDocuments(t *testing.T) {
	base, _ := url.Parse("https://example.test/product")
	links := extractPageDocuments(strings.NewReader(`
		<a href="https://drive.google.com/file/d/abc-123/view">Series datasheet</a>
		<a href="https://drive.google.com/drive/folders/abc-123">Folder</a>
		<a href="https://drive.google.com.example.test/file/d/abc-123/view">Wrong domain</a>
	`), base)
	if len(links) != 2 || links[0].Kind != "drive" || !matchesDocumentModel(links[0], "th665009015") ||
		links[1].Kind != "download" {
		t.Fatalf("unexpected Drive documents: %+v", links)
	}
}

func TestExtractAlternativeDocumentLinks(t *testing.T) {
	base, _ := url.Parse("https://example.test/product")
	links := extractPageDocuments(strings.NewReader(`
		<a href="/manuals/scope-v2.docx">Manual</a>
		<a href="/fetch?id=42&amp;filename=scope-v2.xlsx">Specs</a>
		<a href="/download/42">Scope V2 datasheet</a>
		<a href="https://www.dropbox.com/scl/fi/abc/manual?rlkey=key">Manual</a>
		<a href="https://1drv.ms/b/s!abc">Shared PDF</a>
		<a href="https://www.dropbox.com/scl/fo/abc">Folder</a>
		<a href="/download/app">Download software</a>
	`), base)
	if len(links) != 6 || links[1].Kind != "download" || links[2].Kind != "download" ||
		links[3].Kind != "shared" || links[4].Kind != "shared" {
		t.Fatalf("unexpected document links: %+v", links)
	}
}

func TestExtractPageDocumentsRetainsAttachmentViewersAndEmbeddedLinks(t *testing.T) {
	base, _ := url.Parse("https://example.test/products/meter")
	links := extractPageDocuments(strings.NewReader(`
		<a href="/attachments/view/?attach_id=390449">PCL specifications</a>
		<button data-attachment-url="/assets/view?fileId=4">Technical drawing</button>
		<iframe type="application/pdf" title="PCL Datasheet" src="/render/75"></iframe>
		<a href="/lookup/77" download>Download</a>
		<script type="application/json">{"attachment_url":"/preview/79"}</script>
	`), base)
	if len(links) != 5 || links[0].URL != "https://example.test/attachments/view/?attach_id=390449" {
		t.Fatalf("extensionless links were skipped: %+v", links)
	}
	for _, link := range links {
		if link.Kind != "download" || link.PageURL != base.String() {
			t.Fatalf("unexpected attachment candidate: %+v", link)
		}
	}
}

func TestExtractMixedTechnicalFileFormats(t *testing.T) {
	base, _ := url.Parse("https://example.test/products/meter")
	links := extractPageDocuments(strings.NewReader(`
		<a href="/specs.CSV">Specifications</a>
		<a href="/cad/mount.STEP">3D model</a>
		<a href="/files/manual.ODT">Manual</a>
		<a href="/pack.7z">Technical bundle</a>
		<a href="https://docs.google.com/spreadsheets/d/abcdef123456/edit">Specification table</a>
		<a href="https://docs.google.com/spreadsheets/create">New sheet</a>
		<a href="/about.html">About</a>
	`), base)
	if len(links) != 5 {
		t.Fatalf("unexpected extracted files: %+v", links)
	}
	for _, link := range links[:4] {
		if link.Kind != "document" || link.PageURL != base.String() {
			t.Fatalf("unexpected technical file: %+v", link)
		}
	}
	if links[4].Kind != "shared" {
		t.Fatalf("Google Sheet was not identified as a shared document: %+v", links[4])
	}
}

func TestInspectManufacturerDownloadIdentifiesResponseType(t *testing.T) {
	type responseCase struct {
		mime, disposition, body, want string
	}
	cases := []responseCase{
		{"application/pdf", `inline; filename="PCL Series.pdf"`, "%PDF-1.6", "PCL Series.pdf"},
		{"application/octet-stream", "", "%PDF-1.6", "Tài liệu PDF"},
		{"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", `attachment; filename="Specs.xlsx"`, "PK", "Specs.xlsx"},
		{"application/vnd.ms-excel.sheet.macroEnabled.12", "", "PK", "Tài liệu Excel"},
		{"application/vnd.oasis.opendocument.presentation", "", "PK", "Tài liệu OpenDocument"},
		{"text/csv; charset=utf-8", "", "Model,Voltage\nT100,24", "Tài liệu CSV"},
		{"application/octet-stream", "", "{\\rtf1 Product data}", "Tài liệu RTF"},
		{"application/octet-stream", "", "ISO-10303-21;\nHEADER;", "Bản vẽ STEP"},
		{"application/octet-stream", `attachment; filename="Manual.custom"`, "file data", "Manual.custom"},
		{"image/tiff", `inline; filename="Scan.tif"`, "file data", "Scan.tif"},
		{"application/zip", "", "PK", "Tài liệu ZIP"},
		{"application/octet-stream", "", "PK\x03\x04", "Tệp dạng ZIP"},
		{"application/octet-stream", `attachment; filename="Manual.custom"`, "<!DOCTYPE HTML><html>Login</html>", ""},
		{"text/plain", "", "Service status", ""},
		{"application/json", "", `{"status":"OK"}`, ""},
		{"text/html", `inline; filename="PCL Series.pdf"`, "<html>Login</html>", ""},
	}
	for _, fixture := range cases {
		transport := manufacturerDownloadTestTransport(func(request *http.Request) (*http.Response, error) {
			if request.URL.Query().Get("attach_id") != "390449" || request.Header.Get("Range") != "bytes=0-511" {
				t.Fatalf("unexpected download request: %s %v", request.URL, request.Header)
			}
			return &http.Response{Request: request, StatusCode: http.StatusPartialContent,
				Header: http.Header{"Content-Type": {fixture.mime}, "Content-Disposition": {fixture.disposition}},
				Body:   io.NopCloser(strings.NewReader(fixture.body))}, nil
		})
		link := manufacturerLink{URL: "https://example.test/attachments/view/?attach_id=390449",
			PageURL: "https://example.test/products/pcl", Title: "Datasheet", Kind: "download"}
		got := inspectManufacturerDownload(t.Context(), &http.Client{Transport: transport}, link)
		if got.Title != fixture.want || (fixture.want != "" && (got.Kind != "document" || got.URL != link.URL || got.PageURL != link.PageURL)) {
			t.Fatalf("unexpected result for %s: %+v", fixture.mime, got)
		}
	}
}

type manufacturerDownloadTestTransport func(*http.Request) (*http.Response, error)

func (transport manufacturerDownloadTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestDocumentResponseNameUsesAttachmentMetadata(t *testing.T) {
	target, _ := url.Parse("https://example.test/download/42")
	header := http.Header{"Content-Disposition": {"attachment; filename*=UTF-8''Scope%20V2.pdf"}}
	if got := documentResponseName(header, target); got != "Scope V2.pdf" {
		t.Fatalf("unexpected attachment title: %q", got)
	}
}
