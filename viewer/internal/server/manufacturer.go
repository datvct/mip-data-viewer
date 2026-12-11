package server

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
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
	Origin  string `json:"origin,omitempty"`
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
		case "hãng", "hãng sản xuất", "nhà sản xuất", "thương hiệu", "manufacturer", "brand":
			identity.Brand = manufacturerBrandName(identity.Brand, text)
		}
	}
	return identity
}

func manufacturerBrandName(brand, specification string) string {
	for _, separator := range []string{" - ", " – ", " — ", " ("} {
		name, _, extra := strings.Cut(specification, separator)
		if extra && strings.EqualFold(strings.TrimSpace(name), brand) {
			return brand
		}
	}
	return specification
}

func (identity manufacturerIdentity) datasheetQuery() string {
	term := identity.lookupTerm()
	if term == "" {
		return ""
	}
	return strings.Join(strings.Fields(term+" "+identity.Brand+" datasheet"), " ")
}

var manufacturerWayCount = regexp.MustCompile(`(?i)\b\d+\s*-?\s*way\b`)
var manufacturerFrequencyPunctuation = strings.NewReplacer("-", " ", "~", " ", "–", " ")
var manufacturerFrequencyUnit = regexp.MustCompile(`(?i)(\d)\s*(ghz|mhz|khz|hz)\b`)

func (identity manufacturerIdentity) describeProductQuery() string {
	term := identity.lookupTerm()
	ways := manufacturerWayCount.FindString(term)
	if ways == "" {
		ways = manufacturerWayCount.FindString(identity.Title)
	}
	term = manufacturerWayCount.ReplaceAllString(term, "")
	term = manufacturerDescriptiveRange.ReplaceAllStringFunc(term, func(span string) string {
		return manufacturerFrequencyUnit.ReplaceAllString(manufacturerFrequencyPunctuation.Replace(span), "${1} ${2}")
	})
	return strings.Join(strings.Fields(identity.Brand+" "+strings.ReplaceAll(ways, "-", " ")+" "+term), " ")
}

func (identity manufacturerIdentity) lookupTerm() string {
	model := identity.Model
	if model == "" {
		model = identity.SKU
	}
	if model == "" {
		return normalizeManufacturerTerm(identity.Title)
	}
	for _, suffix := range []string{"(eol)", "(discontinued)", "(obsolete)", "(nrnd)"} {
		if strings.HasSuffix(strings.ToLower(model), suffix) {
			model = strings.TrimSpace(model[:len(model)-len(suffix)])
			break
		}
	}
	words, brand := strings.Fields(model), strings.Fields(identity.Brand)
	if len(brand) > 0 && len(words) > len(brand) &&
		strings.EqualFold(strings.Join(words[:len(brand)], " "), strings.Join(brand, " ")) {
		words = words[len(brand):]
	}
	return normalizeManufacturerTerm(strings.Join(words, " "))
}

var manufacturerPlusSeries = regexp.MustCompile(`(?i)[ \t]*\+[ \t]*(series\b)`)
var manufacturerPlusSigns = strings.NewReplacer("＋", "+", "⁺", "+")

func normalizeManufacturerTerm(term string) string {
	return manufacturerPlusSeries.ReplaceAllString(manufacturerPlusSigns.Replace(term), "+ $1")
}

func searchIdentifier(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, value)
}

func (scan *manufacturerScan) lookupHandler(w http.ResponseWriter, r *http.Request) {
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
	started := time.Now()
	site := r.URL.Query().Get("site")
	_, revision, _ := scan.store.Path(site)
	item, err := scan.store.Item(map[string]string{"site": site, "id": r.URL.Query().Get("id")})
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
	var input struct {
		PageURL string `json:"page_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input); err != nil && err != io.EOF {
		fail(http.StatusBadRequest, "Dữ liệu tra cứu không hợp lệ.")
		return
	}
	var pageURL string
	var repairedFile bool
	if raw := normalizeDocumentURL(input.PageURL); raw != "" {
		page, parseErr := url.Parse(raw)
		if parseErr != nil || !documentWebURL(page) {
			fail(http.StatusBadRequest, "Hãy nhập link HTTP hoặc HTTPS của trang sản phẩm.")
			return
		}
		repairedFile = raw != strings.TrimSpace(input.PageURL) && manufacturerDocumentKind(page) == "document"
		if googleSearchLink(page) {
			if page.Path == "/search" {
				fail(http.StatusBadRequest, "Hãy dán link của một kết quả trên Google để đọc trang nguồn.")
				return
			}
			page, parseErr = googleResultTarget(page)
			if parseErr != nil {
				fail(http.StatusBadRequest, "Link kết quả Google không chứa địa chỉ trang nguồn hợp lệ.")
				return
			}
		}
		page.Fragment = ""
		pageURL = page.String()
	}
	scan.respondToLookup(w, r, item, identity, query, pageURL, repairedFile, revision.UnixNano(), started)
}

func googleSearchLink(address *url.URL) bool {
	switch registeredManufacturerDomain(address.String()) {
	case "google.com", "google.com.vn":
		return address.Path == "/url" || address.Path == "/search" || address.Path == "/goto"
	default:
		return false
	}
}

func googleResultTarget(address *url.URL) (*url.URL, error) {
	params := address.Query()
	for _, key := range []string{"url", "q"} {
		if target, err := url.Parse(params.Get(key)); err == nil && manufacturerCrawlURL(target) && !googleSearchLink(target) {
			return target, nil
		}
	}
	return nil, errors.New("missing Google result URL")
}

func (scan *manufacturerScan) respondToLookup(w http.ResponseWriter, r *http.Request, item source.M,
	identity manufacturerIdentity, query, pageURL string, repairedFile bool, revision int64, started time.Time) {
	ctx, cancel := context.WithTimeout(r.Context(), 34*time.Second)
	defer cancel()
	site := item["site"].(string)
	id := item["id"].(int64)
	resolver := scan.newCrawlResolver(ctx)
	var result manufacturerScanResult
	if repairedFile {
		result = newManufacturerCrawlResult(identity)
		result.Documents = resolveManufacturerDownloads(ctx, []manufacturerLink{{URL: pageURL, Kind: "download", Origin: "manual"}})
		if len(result.Documents) == 0 {
			result = resolver.crawl(ctx, item, false)
		} else {
			result.State, result.Issue = "documents", ""
		}
	} else if pageURL != "" {
		address, _ := url.Parse(pageURL)
		result = newManufacturerCrawlResult(identity)
		resolver.crawlLinks(ctx, &result, []manufacturerLink{{URL: pageURL, Title: address.Hostname()}}, nil)
	} else {
		resolve := scan.lookup
		if resolve == nil {
			resolve = resolver.crawl
		}
		result = resolve(ctx, item, false)
	}
	result.requirePage()
	var documents []manufacturerLink
	for _, document := range result.Documents {
		if document.Origin != "attachment" {
			documents = append(documents, document)
		}
	}
	lookupState, lookupIssue := result.State, result.Issue
	var warning string
	if result.hasSources() {
		var err error
		result, err = scan.saveDetailResult(ctx, item, revision, started, result)
		if err != nil {
			log.Printf("Lưu nguồn hãng %s/%d: %v", site, id, err)
			warning = "Đã lấy được liên kết, nhưng chưa lưu được vào cơ sở dữ liệu."
			result.References = manufacturerReferencesForResult(result)
		}
	}
	for i := range result.pages {
		page := &result.pages[i]
		if preview := []rune(page.previewText); len(preview) > 0 {
			page.Text = string(preview[:min(len(preview), maxManufacturerText)])
			page.Truncated = len(preview) > maxManufacturerText
		}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"sources": result.Sources, "documents": documents,
		"pages": result.pages, "query": query, "page_url": pageURL, "warning": warning,
		"search_provider": result.SearchProvider,
		"state":           result.State, "issue": result.Issue, "manufacturer_references": result.References,
		"lookup_state": lookupState, "lookup_issue": lookupIssue,
		"saved": result.hasSources() && warning == "",
	})
}

func searchManufacturerWithParams(ctx context.Context, endpoint *url.URL, params url.Values) ([]manufacturerLink, error) {
	target := *endpoint
	target.RawQuery = params.Encode()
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
		var issues []string
		for _, entry := range response.UnresponsiveEngines {
			if len(entry) >= 2 {
				issues = append(issues, entry[0]+": "+entry[1])
			}
		}
		if len(issues) > 0 {
			return nil, fmt.Errorf("SearXNG: %s", strings.Join(issues, " · "))
		}
		return nil, errors.New("SearXNG chưa nhận được kết quả từ các công cụ tìm kiếm.")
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
	}
	return links, nil
}
