// Package imageprocessor defines the viewer's HTTP boundary with the image processor.
package imageprocessor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	DefaultURL        = "http://127.0.0.1:8789"
	WatermarkTimeout  = 180 * time.Second
	BackgroundTimeout = 10 * time.Minute
	MaxOutputBytes    = 20 << 20
)

type WatermarkInput struct {
	Image       string `json:"image"`
	Template    string `json:"template,omitempty"`
	Mask        string `json:"mask,omitempty"`
	Engine      string `json:"engine,omitempty"`
	RetainClean bool   `json:"retain_clean,omitempty"`
}

type BackgroundInput struct {
	Image      string    `json:"image"`
	Background string    `json:"background"`
	Engine     string    `json:"engine,omitempty"`
	Region     []float64 `json:"region,omitempty"`
}

type Client struct {
	endpoint           string
	backgroundEndpoint string
	http               *http.Client
}

// NewWithBackground optionally routes model inference to a separate processor.
func NewWithBackground(endpoint, backgroundEndpoint string) *Client {
	client := New(endpoint)
	client.backgroundEndpoint = strings.TrimSpace(backgroundEndpoint)
	return client
}

func New(endpoint string) *Client {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = DefaultURL
	}
	return &Client{endpoint: endpoint, http: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) RemoveWatermark(ctx context.Context, input WatermarkInput) (*http.Response, error) {
	return c.request(ctx, http.MethodPost, "/inpaint", input)
}

func (c *Client) ChangeBackground(ctx context.Context, input BackgroundInput) (*http.Response, error) {
	input.Engine = c.BackgroundEngine(input)
	if c.backgroundEndpoint != "" && input.Engine == "withoutbg" {
		processor := *c
		processor.endpoint = c.backgroundEndpoint
		return processor.request(ctx, http.MethodPost, "/background", input)
	}
	return c.request(ctx, http.MethodPost, "/background", input)
}

// BackgroundEngine returns the engine used for this request.
func (c *Client) BackgroundEngine(input BackgroundInput) string {
	if len(input.Region) != 0 {
		return "opencv"
	}
	if input.Engine != "" {
		return input.Engine
	}
	if c.backgroundEndpoint != "" {
		return "withoutbg"
	}
	return "opencv"
}

func (c *Client) Capabilities(ctx context.Context) (*http.Response, error) {
	return c.request(ctx, http.MethodGet, "/capabilities", nil)
}

func (c *Client) request(ctx context.Context, method, path string, input any) (*http.Response, error) {
	endpoint, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, err
	}
	if (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Host == "" || endpoint.User != nil {
		return nil, errors.New("invalid image processor URL")
	}
	// Accept the old configuration ending in /inpaint, as well as a service base URL.
	endpoint.Path = strings.TrimSuffix(strings.TrimRight(endpoint.Path, "/"), "/inpaint") + path
	endpoint.RawPath, endpoint.Fragment = "", ""

	var body io.Reader
	if input != nil {
		payload, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), body)
	if err != nil {
		return nil, err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.http.Do(req)
}

const (
	engineHeader   = "X-Image-Engine"
	coverageHeader = "X-Watermark-Coverage"
	reviewHeader   = "X-Watermark-Review"
	regionsHeader  = "X-Watermark-Regions"
)

func CopyMetadata(dst, src http.Header) {
	for _, name := range []string{engineHeader, coverageHeader, reviewHeader, regionsHeader} {
		if value := src.Get(name); value != "" {
			dst.Set(name, value)
		}
	}
}

type WatermarkResult struct {
	Image       []byte
	NoMatch     bool
	NeedsReview bool
	Regions     json.RawMessage
}

type ResultError struct {
	Status  int
	Message string
}

func (e *ResultError) Error() string { return e.Message }

// ReadWatermarkResult prepares a result for storage. A preview can be streamed
// directly, but a stored result must be a verified WebP with an explicit review decision.
func ReadWatermarkResult(response *http.Response) (WatermarkResult, *ResultError) {
	if response.StatusCode == http.StatusNoContent {
		return WatermarkResult{NoMatch: true}, nil
	}
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "image/webp" {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&problem)
		if problem.Error == "" {
			problem.Error = "Dịch vụ xử lý ảnh chưa xử lý được ảnh."
		}
		return WatermarkResult{}, &ResultError{Status: http.StatusUnprocessableEntity, Message: problem.Error}
	}
	if response.Header.Get(reviewHeader) != "clear" {
		regions := json.RawMessage(response.Header.Get(regionsHeader))
		if !json.Valid(regions) {
			regions = nil
		}
		return WatermarkResult{NeedsReview: true, Regions: regions}, nil
	}
	image, err := io.ReadAll(io.LimitReader(response.Body, MaxOutputBytes))
	if err != nil || len(image) == 0 || len(image) >= MaxOutputBytes {
		return WatermarkResult{}, &ResultError{Status: http.StatusBadGateway, Message: "Ảnh kết quả không hợp lệ hoặc quá lớn."}
	}
	if len(image) < 12 || string(image[:4]) != "RIFF" || string(image[8:12]) != "WEBP" {
		return WatermarkResult{}, &ResultError{Status: http.StatusBadGateway, Message: "Bộ xử lí không trả về ảnh WebP hợp lệ."}
	}
	return WatermarkResult{Image: image}, nil
}
