package server

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

const (
	minManufacturerRequestInterval = 1500 * time.Millisecond
	maxManufacturerRequestInterval = 3 * time.Second
)

// One transport covers both lookup modes, including redirects and browser resources.
type manufacturerPacedTransport struct {
	base http.RoundTripper

	mu      sync.Mutex
	next    map[string]time.Time
	cleanAt time.Time
}

func (transport *manufacturerPacedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	host := strings.ToLower(strings.TrimSuffix(request.URL.Hostname(), "."))
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		domain = host
	}
	if err := transport.wait(request.Context(), domain); err != nil {
		return nil, err
	}
	return transport.base.RoundTrip(request)
}

func (transport *manufacturerPacedTransport) wait(ctx context.Context, domain string) error {
	for {
		transport.mu.Lock()
		if err := ctx.Err(); err != nil {
			transport.mu.Unlock()
			return err
		}
		now := time.Now()
		if !now.Before(transport.cleanAt) {
			for key, next := range transport.next {
				if !now.Before(next) {
					delete(transport.next, key)
				}
			}
			transport.cleanAt = now.Add(time.Minute)
		}
		delay := transport.next[domain].Sub(now)
		if delay <= 0 {
			interval := minManufacturerRequestInterval +
				rand.N(maxManufacturerRequestInterval-minManufacturerRequestInterval)
			transport.next[domain] = now.Add(interval)
			transport.mu.Unlock()
			return nil
		}
		transport.mu.Unlock()

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
