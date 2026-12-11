package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenSERPSearchReturnsDirectLinks(t *testing.T) {
	const query = "AXG+ Series Acme datasheet"
	const source = "https://acme.example/product/axg-plus"
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/google/search" || r.Method != http.MethodGet || r.URL.Query().Get("text") != query {
			t.Error("unexpected OpenSERP request")
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"results":[
			{"type":"ad","url":"https://ads.example/product"},
			{"type":"organic","url":"https://www.google.com/goto?url=opaque"},
			{"type":"organic","url":"https://www.google.com/url?q=https%3A%2F%2Facme.example%2Fproduct%2Faxg-plus","title":"AXG+ Series","snippet":"Specifications"}
		]}`))
	}))
	defer service.Close()
	links, err := newOpenSERPSearch(service.URL)(t.Context(), query)
	if err != nil || len(links) != 1 || links[0].URL != source || links[0].Content != "Specifications" {
		t.Fatalf("unexpected links %+v: %v", links, err)
	}
}

func TestOpenSERPReportsResponseTimeout(t *testing.T) {
	for _, headersSent := range []bool{false, true} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if headersSent {
				w.(http.Flusher).Flush()
			}
			<-r.Context().Done()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		search := newOpenSERPSearch(service.URL)
		_, err := search(ctx, "AXG Acme datasheet")
		cancel()
		service.Close()
		if err == nil || !strings.Contains(err.Error(), "OpenSERP không trả kết quả trong thời gian chờ") {
			t.Fatalf("unexpected timeout (headers sent %t): %v", headersSent, err)
		}
		if _, err := search(t.Context(), "AXH Acme datasheet"); err == nil || !strings.Contains(err.Error(), "OpenSERP đang tạm nghỉ") {
			t.Fatalf("expected a cooldown after the timeout, got %v", err)
		}
	}
}
