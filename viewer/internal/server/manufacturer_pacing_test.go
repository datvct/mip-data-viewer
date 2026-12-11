package server

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestManufacturerPacingSharesDelayAcrossSubdomainsAndRedirects(t *testing.T) {
	type outgoing struct {
		host string
		at   time.Time
	}
	sent := make(chan outgoing, 3)
	client := &http.Client{Transport: &manufacturerPacedTransport{
		base: manufacturerDownloadTestTransport(func(request *http.Request) (*http.Response, error) {
			host := request.URL.Hostname()
			sent <- outgoing{host, time.Now()}
			response := &http.Response{StatusCode: http.StatusOK}
			if host == "www.publisher.test" {
				response.StatusCode = http.StatusFound
				response.Header = http.Header{"Location": {"https://docs.publisher.test/datasheet"}}
			}
			return response, nil
		}),
		next: make(map[string]time.Time),
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	fetch := func(address string) error {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	done := make(chan error, 1)
	go func() { done <- fetch("https://www.publisher.test/product") }()
	first := <-sent
	if err := fetch("https://another.test/product"); err != nil {
		t.Fatal(err)
	}
	second := <-sent
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	third := <-sent
	if first.host != "www.publisher.test" || second.host != "another.test" || third.host != "docs.publisher.test" {
		t.Fatalf("unexpected request order: %q, %q, %q", first.host, second.host, third.host)
	}
	if gap := third.at.Sub(first.at); gap < minManufacturerRequestInterval-5*time.Millisecond ||
		gap > maxManufacturerRequestInterval+time.Second {
		t.Fatalf("same-domain requests were separated by %s", gap)
	}
}

func TestManufacturerPacingStopsWaitingWhenCanceled(t *testing.T) {
	transport := &manufacturerPacedTransport{next: make(map[string]time.Time)}
	const domain = "publisher.test"
	if err := transport.wait(t.Context(), domain); err != nil {
		t.Fatal(err)
	}
	previous := transport.next[domain]
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := transport.wait(ctx, domain); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context deadline while waiting, got %v", err)
	}
	if !transport.next[domain].Equal(previous) {
		t.Fatal("canceled request advanced the schedule")
	}
}
