package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type manufacturerWebSearch struct {
	name    string
	timeout time.Duration
	search  func(context.Context, string) ([]manufacturerLink, error)
}

var manufacturerWebSearchClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func configuredManufacturerWebSearches() []manufacturerWebSearch {
	var providers []manufacturerWebSearch
	if key := strings.TrimSpace(os.Getenv("SERPER_API_KEY")); key != "" {
		providers = append(providers, manufacturerWebSearch{"google", 5 * time.Second, newSerperSearch(key, "https://google.serper.dev/search")})
	}
	if endpoint := strings.TrimSpace(os.Getenv("OPENSERP_URL")); endpoint != "" {
		providers = append(providers, manufacturerWebSearch{"openserp", 12 * time.Second, newOpenSERPSearch(endpoint)})
	}
	return providers
}

func newOpenSERPSearch(base string) func(context.Context, string) ([]manufacturerLink, error) {
	var retryAfter atomic.Int64
	var busy atomic.Bool
	return func(ctx context.Context, query string) ([]manufacturerLink, error) {
		if !busy.CompareAndSwap(false, true) {
			return nil, errors.New("OpenSERP đang xử lý truy vấn khác.")
		}
		defer busy.Store(false)
		if time.Now().UnixNano() < retryAfter.Load() {
			return nil, errors.New("OpenSERP đang tạm nghỉ sau khi phản hồi chậm hoặc giới hạn truy vấn.")
		}
		endpoint, err := webSearchEndpoint(base, "google/search")
		if err != nil {
			return nil, fmt.Errorf("OPENSERP_URL: %w", err)
		}
		endpoint.RawQuery = url.Values{"text": {query}, "format": {"json"}, "limit": {"10"}}.Encode()
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
		if err != nil {
			return nil, err
		}
		var result struct {
			Meta struct {
				EnginesFailed []json.RawMessage `json:"engines_failed"`
			} `json:"meta"`
			Results []struct {
				Type    string `json:"type"`
				URL     string `json:"url"`
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			} `json:"results"`
		}
		if err := requestManufacturerSearch(request, "OpenSERP", &result); err != nil {
			var status manufacturerSearchHTTPError
			if errors.Is(ctx.Err(), context.DeadlineExceeded) ||
				(errors.As(err, &status) && (status.code == http.StatusTooManyRequests || status.code == http.StatusGatewayTimeout)) {
				retryAfter.Store(time.Now().Add(time.Minute).UnixNano())
			}
			return nil, err
		}
		if len(result.Results) == 0 && len(result.Meta.EnginesFailed) > 0 {
			return nil, errors.New("OpenSERP không lấy được kết quả từ Google.")
		}
		var links []manufacturerLink
		for _, hit := range result.Results {
			if hit.Type == "organic" {
				if link, ok := publicSearchResult(hit.URL, hit.Title, hit.Snippet); ok {
					links = append(links, link)
				}
			}
		}
		return mergeManufacturerLinks(nil, links), nil
	}
}

func webSearchEndpoint(base, route string) (*url.URL, error) {
	address, err := url.Parse(base)
	if err != nil || address.User != nil || address.Hostname() == "" ||
		(address.Scheme != "http" && address.Scheme != "https") || address.RawQuery != "" || address.Fragment != "" {
		return nil, errors.New("địa chỉ dịch vụ tìm kiếm không hợp lệ")
	}
	return address.JoinPath(route), nil
}

func requestManufacturerSearch(request *http.Request, provider string, result any) error {
	request.Header.Set("Accept", "application/json")
	response, err := manufacturerWebSearchClient.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return manufacturerSearchTimeout(provider)
		}
		return fmt.Errorf("Không kết nối được %s.", provider)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return manufacturerSearchHTTPError{provider, response.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(result); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return manufacturerSearchTimeout(provider)
		}
		return fmt.Errorf("%s trả dữ liệu tìm kiếm không hợp lệ.", provider)
	}
	return nil
}

type manufacturerSearchHTTPError struct {
	provider string
	code     int
}

func (err manufacturerSearchHTTPError) Error() string {
	return fmt.Sprintf("%s trả HTTP %d.", err.provider, err.code)
}

func manufacturerSearchTimeout(provider string) error {
	return fmt.Errorf("%s không trả kết quả trong thời gian chờ.", provider)
}

func publicSearchResult(raw, title, snippet string) (manufacturerLink, bool) {
	target, err := url.Parse(raw)
	if err != nil || !manufacturerCrawlURL(target) {
		return manufacturerLink{}, false
	}
	if googleSearchLink(target) {
		if target.Path != "/url" {
			return manufacturerLink{}, false
		}
		target, err = googleResultTarget(target)
		if err != nil {
			return manufacturerLink{}, false
		}
	}
	return manufacturerLink{URL: target.String(), Title: title, Content: snippet}, true
}
