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

func getCatalogDocument(ctx context.Context, client *http.Client, rawURL, referer string) (*http.Response, *bufio.Reader, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil || !httpx.ValidPublicURL(req.URL) {
		return nil, nil, false
	}
	req.Header.Set("User-Agent", documentBrowser)
	req.Header.Set("Accept", "application/pdf,text/html;q=0.9,*/*;q=0.5")
	if referer != "" {
		req.Header.Set("Referer", referer)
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
	res, body, pdf := getCatalogDocument(r.Context(), &client, reference.URL, reference.DownloadPage)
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
