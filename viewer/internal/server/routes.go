package server

import (
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/images"
	"crawlviewer/internal/source"
)

func registerBrowseRoutes(mux *http.ServeMux, sources *source.Store, productImages *images.Service, manufacturer *manufacturerScan) {
	mux.HandleFunc("/api/overview", handle(sources.Overview))
	mux.HandleFunc("/api/items", handle(sources.Items))
	mux.HandleFunc("/api/item", handle(func(params map[string]string) (any, error) {
		item, err := sources.Item(params)
		if err != nil {
			return nil, err
		}
		productImages.AttachProductResult(item)
		if item["kind"] == "product" {
			manufacturer.attach(item)
			attachments := manufacturerAttachmentURLs(item)
			addresses := make([]string, 0, len(attachments))
			for _, link := range attachments {
				if link.Kind != "download" {
					addresses = append(addresses, link.URL)
				}
			}
			item["manufacturer_attachment_urls"] = addresses
			identity := manufacturerIdentityFor(item)
			item["manufacturer_search_query"] = identity.datasheetQuery()
			if links := reviewedLinksFor(identity); len(links) > 0 {
				item["reviewed_manufacturer_sources"] = links
			}
		}
		return item, nil
	}))
	mux.HandleFunc("/api/site", handle(sources.Site))
	mux.HandleFunc("/api/failed", handle(sources.Failed))
	mux.HandleFunc("/api/facets", handle(sources.Facets))
	mux.HandleFunc("/api/frame", handle(func(params map[string]string) (any, error) {
		return frameInfo(sources, params)
	}))
}

func handle(fn func(map[string]string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := map[string]string{}
		for k, v := range r.URL.Query() {
			p[k] = v[len(v)-1]
		}
		t0 := time.Now()
		res, err := fn(p)
		if err != nil {
			code := http.StatusBadRequest
			var nf source.NotFound
			if errors.As(err, &nf) {
				code = http.StatusNotFound
			}
			httpx.WriteJSON(w, code, map[string]any{"error": err.Error()})
			return
		}
		if d := time.Since(t0); d > 2*time.Second {
			log.Printf("chậm %s: %s %v", d.Round(time.Millisecond), r.URL.Path, p)
		}
		httpx.WriteJSON(w, http.StatusOK, res)
	}
}

var mediaRe = regexp.MustCompile(`(?i)^/media/([\w.\-]+)/images/(.+\.(jpe?g|png|gif|webp|svg|bmp))$`)

func serveMedia(dumpsDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// chỉ phục vụ file ảnh nằm trong DUM_MIP/<site>/images/
		m := mediaRe.FindStringSubmatch(r.URL.Path)
		if m == nil || strings.Contains(r.URL.Path, "..") {
			http.NotFound(w, r)
			return
		}
		root := filepath.Join(dumpsDir, m[1], "images")
		f := filepath.Join(root, filepath.FromSlash(m[2]))
		if !strings.HasPrefix(f, root+string(os.PathSeparator)) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		// ảnh lấy từ website khác: không cho chạy script (ảnh SVG có thể chứa script)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
		http.ServeFile(w, r, f)
	}
}

func serveUI(assets fs.FS) http.HandlerFunc {
	files := http.FileServer(http.FS(assets))
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			if _, err := fs.Stat(assets, strings.TrimPrefix(r.URL.Path, "/")); err == nil {
				w.Header().Set("Cache-Control", "no-cache") // luôn lấy giao diện mới sau khi build lại
				files.ServeHTTP(w, r)
				return
			}
		}
		b, _ := fs.ReadFile(assets, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	}
}
