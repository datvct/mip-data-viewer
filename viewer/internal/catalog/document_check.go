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
	"strconv"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"golang.org/x/net/html"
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

func getCatalogDocument(ctx context.Context, rawURL, referer string, probe bool) (*http.Response, *bufio.Reader, bool) {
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
	res, err := documentClient.Do(req)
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

func catalogPDFLinks(page string, body io.Reader) []string {
	var links []string
	tokenizer := html.NewTokenizer(io.LimitReader(body, 2<<20))
	for len(links) < 30 {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return normalizeDocumentURLs(page, links)
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := tokenizer.TagName()
			if string(name) != "a" || !hasAttr {
				continue
			}
			for {
				key, value, more := tokenizer.TagAttr()
				if string(key) == "href" {
					parsed, err := url.Parse(strings.TrimSpace(string(value)))
					if err == nil && strings.HasSuffix(strings.ToLower(parsed.Path), ".pdf") {
						links = append(links, string(value))
					}
					break
				}
				if !more {
					break
				}
			}
		}
	}
	return normalizeDocumentURLs(page, links)
}

type checkedCatalogPage struct {
	valid     bool
	pdf       bool
	downloads []catalogManufacturerReference
}

func checkCatalogPage(ctx context.Context, source string, limit int) checkedCatalogPage {
	res, body, pdf := getCatalogDocument(ctx, source, "", false)
	if res == nil {
		return checkedCatalogPage{}
	}
	defer res.Body.Close()
	if pdf {
		return checkedCatalogPage{valid: true, pdf: true}
	}
	parsed, _ := url.Parse(source)
	if strings.HasSuffix(strings.ToLower(parsed.Path), ".pdf") ||
		!strings.HasPrefix(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return checkedCatalogPage{}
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
		file, _, isPDF := getCatalogDocument(ctx, link, referer, true)
		if file != nil {
			file.Body.Close()
		}
		if isPDF {
			page.downloads = append(page.downloads, catalogManufacturerReference{URL: link, DownloadPage: referer})
		}
	}
	return page
}

func checkCatalogDocuments(ctx context.Context, results []catalogContentResult) {
	official := make(map[string]checkedCatalogPage)
	original := make(map[string]checkedCatalogPage)
	for i := range results {
		result := &results[i]
		if result.Status != "draft" || result.Snapshot == nil {
			continue
		}
		itemCtx, cancel := context.WithTimeout(ctx, 14*time.Second)
		var documents, sources []string
		var downloads []catalogManufacturerReference
		for _, source := range normalizeDocumentURLs("", result.ManufacturerSources) {
			page, checked := official[source]
			if !checked {
				page = checkCatalogPage(itemCtx, source, 4)
				if itemCtx.Err() == nil {
					official[source] = page
				}
			}
			if page.valid {
				sources = append(sources, source)
				if page.pdf {
					documents = append(documents, source)
					downloads = append(downloads, catalogManufacturerReference{URL: source})
				}
				for _, download := range page.downloads {
					documents = append(documents, download.URL)
					downloads = append(downloads, download)
				}
			}
		}
		result.ManufacturerSources = normalizeDocumentURLs("", append(append([]string{}, documents...), sources...))
		// Preserve facts and specification tables attached to the original
		// citation. Download-only references carry their manufacturer page.
		for _, download := range downloads {
			if download.DownloadPage != "" {
				result.ManufacturerReferences = append(result.ManufacturerReferences, download)
			}
		}
		for _, source := range normalizeDocumentURLs(result.Snapshot.Source.URL, result.Snapshot.Product.Documents) {
			if page, checked := official[source]; checked {
				if page.valid {
					documents = append(documents, source)
				}
				continue
			}
			page, checked := original[source]
			if !checked {
				page = checkCatalogPage(itemCtx, source, 0)
				if itemCtx.Err() == nil {
					original[source] = page
				}
			}
			if page.valid {
				documents = append(documents, source)
			}
		}
		result.checkedDocuments = normalizeDocumentURLs("", append(append([]string{}, result.ManufacturerSources...), documents...))
		cancel()
	}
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
	res, body, pdf := getCatalogDocument(r.Context(), reference.URL, reference.DownloadPage, false)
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
