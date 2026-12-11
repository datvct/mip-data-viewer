package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

func newSerperSearch(key, endpoint string) func(context.Context, string) ([]manufacturerLink, error) {
	return func(ctx context.Context, query string) ([]manufacturerLink, error) {
		body, err := json.Marshal(map[string]string{"q": query, "gl": "vn", "hl": "vi"})
		if err != nil {
			return nil, err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-API-KEY", key)
		response, err := manufacturerWebSearchClient.Do(request)
		if err != nil {
			return nil, errors.New("Không kết nối được dịch vụ tìm kiếm Google qua Serper.")
		}
		defer response.Body.Close()
		switch response.StatusCode {
		case http.StatusOK:
			return readSerperLinks(io.LimitReader(response.Body, 2<<20))
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, errors.New("Serper từ chối khóa API. Kiểm tra SERPER_API_KEY và số lượt còn lại.")
		case http.StatusTooManyRequests:
			return nil, errors.New("Serper đang giới hạn truy vấn. Hãy thử lại sau.")
		default:
			return nil, fmt.Errorf("Dịch vụ tìm kiếm Google qua Serper trả HTTP %d.", response.StatusCode)
		}
	}
}

func readSerperLinks(body io.Reader) ([]manufacturerLink, error) {
	var search struct {
		Organic []struct {
			URL     string `json:"link"`
			Title   string `json:"title"`
			Snippet string `json:"snippet"`
		} `json:"organic"`
	}
	if err := json.NewDecoder(body).Decode(&search); err != nil {
		return nil, errors.New("Serper trả dữ liệu tìm kiếm không hợp lệ.")
	}
	var links []manufacturerLink
	for _, hit := range search.Organic {
		if link, ok := publicSearchResult(hit.URL, hit.Title, hit.Snippet); ok {
			links = append(links, link)
		}
	}
	return mergeManufacturerLinks(nil, links), nil
}
