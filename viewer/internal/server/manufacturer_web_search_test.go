package server

import (
	"context"
	"errors"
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
	}
}

func TestOpenSERPQueuesConcurrentSearches(t *testing.T) {
	started := make(chan string, 2)
	release := make(chan struct{})
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query().Get("text")
		started <- query
		if query == "first" {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer service.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	search := newOpenSERPSearch(service.URL)
	finished := make(chan error, 2)
	go func() { _, err := search(ctx, "first"); finished <- err }()
	<-started
	go func() { _, err := search(ctx, "second"); finished <- err }()
	select {
	case err := <-finished:
		close(release)
		t.Fatalf("queued request returned before the first one finished: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	if query := <-started; query != "second" {
		t.Fatalf("unexpected queued request %q", query)
	}
}

func TestOpenSERPBacksOffAfterGatewayTimeout(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	search := newOpenSERPSearch(service.URL)
	_, err := search(t.Context(), "first")
	service.Close()
	var status manufacturerSearchHTTPError
	if !errors.As(err, &status) || status.code != http.StatusGatewayTimeout {
		t.Fatalf("expected gateway timeout, got %v", err)
	}
	if _, err := search(t.Context(), "second"); !errors.Is(err, errOpenSERPCooldown) {
		t.Fatalf("expected cooldown, got %v", err)
	}
}

func TestOpenSERPBatchWaitsForRecoveryAfterGatewayTimeout(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("text") == "first" {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"type":"organic","url":"https://acme.example/products/ax-100","title":"Acme AX-100"}]}`))
	}))
	t.Cleanup(service.Close)
	search := newOpenSERPSearch(service.URL)
	if _, err := search(t.Context(), "first"); err == nil {
		t.Fatal("expected an upstream timeout for the first product")
	}
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), waitForOpenSERP{}, true), 6*time.Second)
	defer cancel()
	links, err := search(ctx, "second")
	if err != nil || len(links) != 1 || links[0].Title != "Acme AX-100" {
		t.Fatalf("batch search did not reach OpenSERP after cooldown: %+v, %v", links, err)
	}
}
