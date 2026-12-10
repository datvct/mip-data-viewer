package server

import (
	"net/http"
	"net/url"
	"os"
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

func TestRenderDocumentPageOpensDynamicDatasheetTab(t *testing.T) {
	t.Chdir("../..")
	if _, err := os.Stat("manufacturer-browser/node_modules/playwright/package.json"); err != nil {
		t.Skip("Playwright dependencies are not installed")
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
	if len(links) != 1 || links[0].Kind != "drive" || !matchesDocumentModel(links[0], "th665009015") {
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
	if len(links) != 5 || links[2].Kind != "download" ||
		links[3].Kind != "shared" || links[4].Kind != "shared" {
		t.Fatalf("unexpected document links: %+v", links)
	}
}

func TestDocumentResponseNameUsesAttachmentMetadata(t *testing.T) {
	target, _ := url.Parse("https://example.test/download/42")
	header := http.Header{"Content-Disposition": {"attachment; filename*=UTF-8''Scope%20V2.pdf"}}
	if got := documentResponseName(header, target); got != "Scope V2.pdf" {
		t.Fatalf("unexpected attachment title: %q", got)
	}
}
