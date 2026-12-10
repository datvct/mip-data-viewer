package catalog

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type documentRoundTripper func(*http.Request) (*http.Response, error)

func (f documentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCatalogDownloadsFromManufacturerPage(t *testing.T) {
	const pageURL = "https://manufacturer.test/product/series"
	const sheet = "https://downloads.test/Series%20Datasheet.pdf"
	const manual = "https://manufacturer.test/Series%20Manual.pdf"
	const missing = "https://manufacturer.test/missing.pdf"
	const fake = "https://manufacturer.test/fake.pdf"
	previous := documentClient
	documentClient = &http.Client{Transport: documentRoundTripper(func(req *http.Request) (*http.Response, error) {
		contents, contentType, status := "", "text/html", http.StatusOK
		switch req.URL.String() {
		case pageURL:
			contents = `<a href="https://downloads.test/Series Datasheet.pdf">Datasheet</a>
				<a href="/Series Manual.pdf">Manual</a><a href="/Series Manual.pdf">Duplicate</a>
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

	page := checkCatalogPage(context.Background(), pageURL, 4)
	var got []string
	for _, download := range page.downloads {
		if download.DownloadPage != pageURL {
			t.Errorf("download referrer = %q", download.DownloadPage)
		}
		got = append(got, download.URL)
	}
	if !page.valid || !reflect.DeepEqual(got, []string{sheet, manual}) {
		t.Fatalf("checked page = %+v", page)
	}
	for _, dead := range []string{missing, fake} {
		if checkCatalogPage(context.Background(), dead, 0).valid {
			t.Errorf("accepted broken document %s", dead)
		}
	}
}
