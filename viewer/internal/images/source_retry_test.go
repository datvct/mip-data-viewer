package images

import (
	"errors"
	"io"
	"net/http"
	"testing"
)

type sourceTransport func(*http.Request) (*http.Response, error)

func (f sourceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchSourceImage(t *testing.T) {
	for _, tc := range []struct {
		first    error
		attempts int
	}{
		{io.ErrUnexpectedEOF, 2}, {errors.New("invalid certificate"), 1},
	} {
		calls := 0
		client := &http.Client{Transport: sourceTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, tc.first
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})}
		req, _ := http.NewRequest("GET", "https://example.org/image", nil)
		res, err := fetchSourceImage(client, req)
		if res != nil {
			res.Body.Close()
		}
		if calls != tc.attempts || (err == nil) != (tc.attempts == 2) {
			t.Fatalf("attempts=%d err=%v", calls, err)
		}
	}
}
