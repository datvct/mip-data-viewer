package catalog

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

const documentBrowser = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"

var documentClient = &http.Client{
	Timeout: 6 * time.Second,
	Transport: &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		scheme := "https"
		if port == "80" {
			scheme = "http"
		}
		ip, port, err := httpx.PublicTarget(ctx, &url.URL{Scheme: scheme, Host: address})
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}},
	CheckRedirect: func(req *http.Request, previous []*http.Request) error {
		if len(previous) >= 5 || !httpx.ValidPublicURL(req.URL) ||
			(previous[0].URL.Scheme == "https" && req.URL.Scheme != "https") {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func getCatalogDocument(ctx context.Context, client *http.Client, rawURL, referer string, probe bool) (*http.Response, *bufio.Reader, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil || !httpx.ValidPublicURL(req.URL) {
		return nil, nil, false
	}
	req.Header.Set("User-Agent", documentBrowser)
	req.Header.Set("Accept", "application/pdf,text/html;q=0.9,*/*;q=0.5")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if probe {
		req.Header.Set("Range", "bytes=0-1023")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, false
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		res.Body.Close()
		return nil, nil, false
	}
	body := bufio.NewReader(res.Body)
	prefix, _ := body.Peek(5)
	return res, body, bytes.Equal(prefix, []byte("%PDF-"))
}

func catalogPDFLinks(page string, body io.Reader) []catalogManufacturerReference {
	root, err := html.Parse(io.LimitReader(body, 2<<20))
	if err != nil {
		return nil
	}
	var links []catalogManufacturerReference
	seen := make(map[string]bool)
	for node := range root.Descendants() {
		if node.Type != html.ElementNode || node.Data != "a" {
			continue
		}
		for _, attr := range node.Attr {
			if attr.Key != "href" || !catalogDocumentPDF(strings.TrimSpace(attr.Val)) {
				continue
			}
			resolved := normalizeDocumentURLs(page, []string{attr.Val})
			if len(resolved) == 0 || seen[resolved[0]] {
				continue
			}
			link := resolved[0]
			var text []string
			for child := range node.Descendants() {
				if child.Type == html.TextNode {
					text = append(text, child.Data)
				}
			}
			title := strings.Join(strings.Fields(strings.Join(text, " ")), " ")
			links = append(links, catalogManufacturerReference{URL: link, Title: catalogText(title, 250)})
			seen[link] = true
			break
		}
		if len(links) == 30 {
			break
		}
	}
	slices.SortStableFunc(links, func(a, b catalogManufacturerReference) int {
		return catalogPDFPriority(a.URL, a.Title) - catalogPDFPriority(b.URL, b.Title)
	})
	return links
}

type checkedCatalogPage struct {
	valid     bool
	pdf       bool
	downloads []catalogManufacturerReference
}

func checkCatalogPage(ctx context.Context, source string, limit int, model string) checkedCatalogPage {
	res, body, pdf := getCatalogDocument(ctx, documentClient, source, "", false)
	if res == nil {
		return checkedCatalogPage{}
	}
	defer res.Body.Close()
	if pdf {
		return checkedCatalogPage{valid: model == "", pdf: true}
	}
	parsed, _ := url.Parse(source)
	if strings.HasSuffix(strings.ToLower(parsed.Path), ".pdf") ||
		!strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return checkedCatalogPage{}
	}
	if model != "" {
		content, err := io.ReadAll(io.LimitReader(body, 2<<20))
		if err != nil || !catalogPageMentionsModel(content, model) {
			return checkedCatalogPage{}
		}
		body = bufio.NewReader(bytes.NewReader(content))
	}
	page := checkedCatalogPage{valid: true}
	if limit == 0 {
		return page
	}
	// Resolve the actual hrefs on the verified product page. CDN downloads
	// may require this Referer and may redirect to expiring signed URLs.
	for index, link := range catalogPDFLinks(res.Request.URL.String(), body) {
		if index >= 8 || len(page.downloads) >= limit {
			break
		}
		referer := res.Request.URL.String()
		file, _, isPDF := getCatalogDocument(ctx, documentClient, link.URL, referer, true)
		if file != nil {
			file.Body.Close()
		}
		if isPDF {
			link.IsPDF, link.DownloadPage = true, referer
			page.downloads = append(page.downloads, link)
		}
	}
	return page
}

var catalogModelWords = regexp.MustCompile(`[a-z0-9]+`)

func catalogPageMentionsModel(content []byte, model string) bool {
	words := func(s string) []string {
		return catalogModelWords.FindAllString(strings.ReplaceAll(strings.ToLower(norm.NFKC.String(s)), "+", " plus "), -1)
	}
	target := strings.Join(words(model), "")
	if len(target) < 4 || !strings.ContainsAny(target, "0123456789") {
		return false
	}
	tokenizer := html.NewTokenizer(bytes.NewReader(content))
	var visibleText strings.Builder
	var hidden bool
	for kind := tokenizer.Next(); kind != html.ErrorToken; kind = tokenizer.Next() {
		switch kind {
		case html.StartTagToken, html.EndTagToken:
			name, _ := tokenizer.TagName()
			if string(name) == "script" || string(name) == "style" {
				hidden = kind == html.StartTagToken
			}
		case html.TextToken:
			if !hidden {
				visibleText.Write(tokenizer.Text())
				visibleText.WriteByte(' ')
			}
		}
	}
	tokens := words(visibleText.String())
	for start := range tokens {
		candidate := ""
		for i := start; i < len(tokens) && len(candidate) < len(target); i++ {
			candidate += tokens[i]
			if !strings.HasPrefix(target, candidate) {
				break
			}
			if candidate == target {
				return true
			}
		}
	}
	return false
}

func checkCatalogDocuments(ctx context.Context, results []catalogContentResult, manufacturer ManufacturerResearch) {
	type probe struct{ source, expectedModel string }
	official := make(map[probe]checkedCatalogPage)
	for i := range results {
		result := &results[i]
		if result.Status != "draft" || result.Snapshot == nil {
			continue
		}
		itemCtx, cancel := context.WithTimeout(ctx, 14*time.Second)
		var documents, sources []string
		var downloads, pageDownloads []catalogManufacturerReference
		var checks []probe
		for _, source := range normalizeDocumentURLs("", result.ManufacturerSources) {
			checks = append(checks, probe{source: source})
		}
		model := result.Snapshot.Product.SKU
		for _, detail := range result.Snapshot.Product.productDetails() {
			if detail.Key == "model" && strings.TrimSpace(detail.Value) != "" {
				model = detail.Value
				break
			}
		}
		if model != "" {
			for _, source := range normalizeDocumentURLs("", result.manufacturerCandidates) {
				checks = append(checks, probe{source: source, expectedModel: model})
			}
		}
		for _, check := range checks {
			page, checked := official[check]
			if !checked {
				page = checkCatalogPage(itemCtx, check.source, 4, check.expectedModel)
				if itemCtx.Err() == nil {
					official[check] = page
				}
			}
			if page.valid {
				sources = append(sources, check.source)
				if page.pdf {
					documents = append(documents, check.source)
					downloads = append(downloads, catalogManufacturerReference{URL: check.source, IsPDF: true})
				}
				pageDownloads = append(pageDownloads, page.downloads...)
			}
		}
		// An official product page may link to other models. Check the file
		// itself before using a PDF that the lookup model did not corroborate.
		seen := make(map[string]bool)
		var checked int
		hasConfirmedPDF := len(documents) > 0
		for _, download := range pageDownloads {
			if seen[download.URL] {
				continue
			}
			seen[download.URL] = true
			if !slices.Contains(documents, download.URL) {
				if hasConfirmedPDF || manufacturer == nil || model == "" || checked >= 3 || itemCtx.Err() != nil {
					continue
				}
				checked++
				if !verifyCatalogDownloadModel(itemCtx, manufacturer, download, model) {
					continue
				}
				documents = append(documents, download.URL)
			}
			downloads = append(downloads, download)
		}
		for _, download := range downloads {
			index := slices.IndexFunc(result.ManufacturerReferences, func(ref catalogManufacturerReference) bool {
				return ref.URL == download.URL
			})
			if index < 0 {
				result.ManufacturerReferences = append(result.ManufacturerReferences, download)
				continue
			}
			ref := &result.ManufacturerReferences[index]
			ref.IsPDF = true
			if ref.Title == "" {
				ref.Title = download.Title
			}
			if ref.DownloadPage == "" {
				ref.DownloadPage = download.DownloadPage
			}
		}
		officialLinks := append(append([]string{}, documents...), sources...)
		result.ManufacturerSources = preferredCatalogDocuments("", officialLinks, officialLinks, result.ManufacturerReferences)
		if len(documents) == 0 {
			alternatives := normalizeDocumentURLs("", result.alternativeDocuments)
			for _, link := range alternatives[:min(len(alternatives), 2)] {
				res, _, isPDF := getCatalogDocument(itemCtx, documentClient, link, "", true)
				if res != nil {
					res.Body.Close()
				}
				if isPDF {
					documents = append(documents, link)
				}
			}
			// Crawled documents can be browser-only viewers or temporarily
			// deny server downloads. Keep them as source links for the reader.
			documents = append(documents, normalizeDocumentURLs(result.Snapshot.Source.URL, result.Snapshot.Product.Documents)...)
		}
		result.checkedDocuments = preferredCatalogDocuments("", documents, result.ManufacturerSources, result.ManufacturerReferences)
		cancel()
	}
}

func verifyCatalogDownloadModel(ctx context.Context, manufacturer ManufacturerResearch, download catalogManufacturerReference, model string) bool {
	res, body, isPDF := getCatalogDocument(ctx, documentClient, download.URL, download.DownloadPage, false)
	if res == nil {
		return false
	}
	defer res.Body.Close()
	const maxPDF = 12 << 20
	if !isPDF || res.StatusCode != http.StatusOK || res.ContentLength > maxPDF {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(body, maxPDF+1))
	return err == nil && len(data) <= maxPDF && manufacturer.CatalogPDFMatches(ctx, data, model)
}

func (service *Service) downloadDocument(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id, err := strconv.ParseInt(query.Get("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	db, err := service.open(r.Context(), query.Get("site"), false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	var stored string
	err = db.QueryRowContext(r.Context(), `SELECT COALESCE(manufacturer_references_json,'[]')
		FROM products WHERE site=$1 AND id=$2 AND current=1`, db.site, id).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		catalogFailure(w, err)
		return
	}
	var references []catalogManufacturerReference
	_ = json.Unmarshal([]byte(stored), &references)
	for _, reference := range references {
		if reference.URL == query.Get("url") && reference.DownloadPage != "" {
			downloadCatalogPDF(w, r, reference)
			return
		}
	}
	http.NotFound(w, r)
}

func downloadCatalogPDF(w http.ResponseWriter, r *http.Request, reference catalogManufacturerReference) {
	client := *documentClient
	client.Timeout = 45 * time.Second
	res, body, pdf := getCatalogDocument(r.Context(), &client, reference.URL, reference.DownloadPage, false)
	if res != nil {
		defer res.Body.Close()
	}
	const maxPDF = 32 << 20
	if !pdf || res.StatusCode != http.StatusOK || res.ContentLength > maxPDF {
		httpx.WriteJSON(w, http.StatusBadGateway, M{"error": "Chưa tải được PDF. Mở mục Downloads trên trang hãng."})
		return
	}
	data, err := io.ReadAll(io.LimitReader(body, maxPDF+1))
	if err != nil || len(data) > maxPDF {
		httpx.WriteJSON(w, http.StatusBadGateway, M{"error": "Không tải được toàn bộ PDF. Mở mục Downloads trên trang hãng."})
		return
	}
	source, _ := url.Parse(reference.URL)
	filename := path.Base(source.Path)
	if !strings.HasSuffix(strings.ToLower(filename), ".pdf") {
		filename = "tai-lieu.pdf"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
