package catalog

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type documentRoundTripper func(*http.Request) (*http.Response, error)

func (f documentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDownloadSavedManufacturerPDF(t *testing.T) {
	const page = "https://manufacturer.test/product"
	const file = "https://downloads.test/files/datasheet.pdf"
	const payload = "%PDF-1.7"
	previous := documentClient
	t.Cleanup(func() { documentClient = previous })

	for _, tc := range []struct {
		name, body   string
		status, want int
	}{
		{"saved PDF", payload, http.StatusOK, http.StatusOK},
		{"login page", "<html>Log in</html>", http.StatusOK, http.StatusBadGateway},
		{"expired link", "Forbidden", http.StatusForbidden, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			documentClient = &http.Client{Transport: documentRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != file || req.Header.Get("Referer") != page {
					t.Errorf("GET %s with Referer %q", req.URL, req.Header.Get("Referer"))
				}
				return &http.Response{Request: req, StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			out := httptest.NewRecorder()
			downloadCatalogPDF(out, httptest.NewRequest(http.MethodGet, "/", nil), catalogManufacturerReference{URL: file, DownloadPage: page})
			if out.Code != tc.want {
				t.Fatalf("status = %d, want %d", out.Code, tc.want)
			}
			if tc.want == http.StatusOK && (out.Body.String() != payload || out.Header().Get("Content-Type") != "application/pdf") {
				t.Fatalf("PDF response = %q, %v", out.Body, out.Header())
			}
		})
	}
}
