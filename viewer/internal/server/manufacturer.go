package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/source"
)

type manufacturerLink struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Content string `json:"content,omitempty"`
	Kind    string `json:"kind,omitempty"`
	PageURL string `json:"page_url,omitempty"`
}

type manufacturerIdentity struct {
	Brand string
	Model string
	SKU   string
	Title string
}

//go:embed manufacturer_sources.json
var reviewedManufacturerSources []byte

var reviewedManufacturerIndex = loadReviewedManufacturerIndex(reviewedManufacturerSources)

func loadReviewedManufacturerIndex(data []byte) map[[2]string][]manufacturerLink {
	var entries []struct {
		Brand   string
		Model   string
		Sources []manufacturerLink
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		panic("invalid reviewed manufacturer sources: " + err.Error())
	}
	index := make(map[[2]string][]manufacturerLink, len(entries))
	for _, entry := range entries {
		index[[2]string{searchIdentifier(entry.Brand), searchIdentifier(entry.Model)}] = entry.Sources
	}
	return index
}

func reviewedLinksFor(identity manufacturerIdentity) []manufacturerLink {
	model := identity.Model
	if model == "" {
		model = identity.SKU
	}
	return reviewedManufacturerIndex[[2]string{searchIdentifier(identity.Brand), searchIdentifier(model)}]
}

func manufacturerIdentityFor(item source.M) manufacturerIdentity {
	value := func(key string) string {
		text, _ := item[key].(string)
		return strings.TrimSpace(text)
	}
	identity := manufacturerIdentity{
		Brand: value("brand"), SKU: value("sku"), Title: value("title"),
	}
	var clean struct {
		Specs [][2]string `json:"specs"`
	}
	if raw, ok := item["clean"].(json.RawMessage); ok {
		_ = json.Unmarshal(raw, &clean)
	}
	for _, pair := range clean.Specs {
		label := strings.ToLower(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(pair[0]), ":：")))
		text := strings.TrimSpace(pair[1])
		if text == "" {
			continue
		}
		switch label {
		case "model", "model sản phẩm", "mã model", "mã kiểu máy", "model number", "manufacturer part number", "mpn":
			if identity.Model == "" {
				identity.Model = text
			}
		case "hãng sản xuất", "nhà sản xuất", "manufacturer":
			identity.Brand = text
		}
	}
	return identity
}

func (identity manufacturerIdentity) datasheetQuery() string {
	model := identity.Model
	if model == "" {
		model = identity.SKU
	}
	if model == "" {
		model = identity.Title
	}
	if model == "" {
		return ""
	}
	return strings.Join(strings.Fields(model+" "+identity.Brand+" datasheet"), " ")
}

func (identity manufacturerIdentity) modelMatch() string {
	model := identity.Model
	if model == "" {
		model = identity.SKU
	}
	return searchIdentifier(strings.TrimSuffix(strings.ToLower(model), " series"))
}

func searchIdentifier(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

func manufacturerLookupHandler(store *source.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fail := func(status int, message string) {
			httpx.WriteJSON(w, status, map[string]string{"error": message})
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			fail(http.StatusMethodNotAllowed, "Chỉ hỗ trợ POST.")
			return
		}
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(http.StatusUnsupportedMediaType, "Yêu cầu JSON không hợp lệ.")
			return
		}
		item, err := store.Item(map[string]string{
			"site": r.URL.Query().Get("site"), "id": r.URL.Query().Get("id"),
		})
		if err != nil || item["kind"] != "product" {
			fail(http.StatusNotFound, "Không tìm thấy sản phẩm cần tra cứu.")
			return
		}
		identity := manufacturerIdentityFor(item)
		query := identity.datasheetQuery()
		if query == "" {
			fail(http.StatusBadRequest, "Sản phẩm chưa có tên hoặc mã để tra cứu.")
			return
		}
		searxURL := strings.TrimSpace(os.Getenv("SEARXNG_URL"))
		if searxURL == "" {
			searxURL = "http://127.0.0.1:8888"
		}
		var input struct {
			PageURL string `json:"page_url"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil && err != io.EOF {
			fail(http.StatusBadRequest, "Dữ liệu tra cứu không hợp lệ.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 32*time.Second)
		defer cancel()
		if raw := strings.TrimSpace(input.PageURL); raw != "" {
			page, parseErr := url.Parse(raw)
			if parseErr != nil || !documentWebURL(page) {
				fail(http.StatusBadRequest, "Hãy nhập link HTTP hoặc HTTPS của trang sản phẩm.")
				return
			}
			page.Fragment = ""
			research := discoverManufacturerPages(ctx, []manufacturerLink{{URL: page.String()}}, identity.modelMatch())
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"documents": research.Documents, "pages": research.Pages, "page_url": page.String()})
			return
		}
		links, err := searchManufacturer(ctx, searxURL, query, identity.modelMatch())
		candidates := make([]manufacturerLink, 0, 4)
		for _, page := range reviewedLinksFor(identity) {
			if page.Kind == "distributor" || page.Kind == "" {
				candidates = append(candidates, page)
			}
		}
		candidates = append(candidates, links...)
		research := discoverManufacturerPages(ctx, candidates, identity.modelMatch())
		if err != nil && len(research.Documents) == 0 && len(research.Pages) == 0 {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				fail(http.StatusGatewayTimeout, "Tra nguồn hãng mất quá nhiều thời gian. Bạn có thể thử lại hoặc dùng Google.")
			} else {
				fail(http.StatusBadGateway, err.Error())
			}
			return
		}
		var warning string
		if err != nil {
			warning = err.Error()
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"sources": links, "documents": research.Documents, "pages": research.Pages, "query": query, "warning": warning,
		})
	}
}

func searchManufacturer(ctx context.Context, base, query, model string) ([]manufacturerLink, error) {
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("SEARXNG_URL phải là địa chỉ HTTP hoặc HTTPS hợp lệ.")
	}
	endpoint = endpoint.JoinPath("search")
	var lastError error
	for _, search := range []struct{ query, engines string }{
		{query, "google"},
		{query, "bing,duckduckgo"},
		{strings.TrimSuffix(query, " datasheet"), "google,bing,duckduckgo"},
	} {
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		links, err := searchManufacturerEngines(attempt, endpoint, search.query, search.engines)
		cancel()
		if err != nil {
			lastError = err
			continue
		}
		filtered := make([]manufacturerLink, 0, 8)
		for _, link := range links {
			if len(model) < 4 || strings.Contains(searchIdentifier(link.Title+" "+link.URL+" "+link.Content), model) {
				link.Content = ""
				filtered = append(filtered, link)
				if len(filtered) == 8 {
					break
				}
			}
		}
		if len(filtered) > 0 {
			return filtered, nil
		}
	}
	if lastError != nil {
		return nil, lastError
	}
	return []manufacturerLink{}, nil
}

func searchManufacturerEngines(ctx context.Context, endpoint *url.URL, query, engines string) ([]manufacturerLink, error) {
	target := *endpoint
	target.RawQuery = url.Values{
		"q": {query}, "format": {"json"}, "engines": {engines}, "language": {"all"},
	}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("Không kết nối được SearXNG. Hãy chạy dịch vụ tìm kiếm của MIP hoặc kiểm tra SEARXNG_URL.")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SearXNG trả HTTP %d. Kiểm tra cấu hình đã bật định dạng JSON", response.StatusCode)
	}
	return readManufacturerLinks(io.LimitReader(response.Body, 2<<20))
}

func readManufacturerLinks(body io.Reader) ([]manufacturerLink, error) {
	var response struct {
		Results             []manufacturerLink `json:"results"`
		UnresponsiveEngines [][]string         `json:"unresponsive_engines"`
	}
	if err := json.NewDecoder(body).Decode(&response); err != nil {
		return nil, errors.New("SearXNG không trả về kết quả JSON hợp lệ.")
	}
	if len(response.Results) == 0 && len(response.UnresponsiveEngines) > 0 {
		return nil, errors.New("Công cụ tìm kiếm của SearXNG đang không phản hồi hoặc gặp CAPTCHA. Bạn có thể mở truy vấn trên Google.")
	}
	links := []manufacturerLink{}
	seen := make(map[string]bool)
	for _, link := range response.Results {
		u, err := url.Parse(link.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") ||
			u.Hostname() == "" || u.User != nil || seen[link.URL] {
			continue
		}
		if strings.TrimSpace(link.Title) == "" {
			link.Title = u.Hostname()
		}
		seen[link.URL] = true
		links = append(links, link)
		if len(links) == 24 {
			break
		}
	}
	return links, nil
}
