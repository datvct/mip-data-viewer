package images

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"crawlviewer/internal/httpx"
)

var localImageRE = regexp.MustCompile(`^/media/([\w.\-]+)/images/(.+)$`)

type productImageQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func storedProductImageSource(ctx context.Context, db productImageQueryer, id int64, pageURL, primary string) string {
	base, _ := url.Parse(pageURL)
	if remote := resolveProductImageURL(base, primary); remote != nil {
		return remote.String()
	}
	return productImageSource(pageURL, primary, productImageData(ctx, db, id))
}

func productImageData(ctx context.Context, db productImageQueryer, id int64) []byte {
	var compressed []byte
	err := db.QueryRowContext(ctx, `SELECT blob FROM body WHERE id=?`, id).Scan(&compressed)
	if err != nil && strings.Contains(err.Error(), "no such table: body") {
		// Older site databases keep the compressed body in content.
		err = db.QueryRowContext(ctx, `SELECT blob FROM content WHERE id=?`, id).Scan(&compressed)
	}
	if err != nil {
		return nil
	}
	reader, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil
	}
	defer reader.Close()
	const maxProductImageData = 16 << 20
	data, err := io.ReadAll(io.LimitReader(reader, maxProductImageData+1))
	if err != nil || len(data) > maxProductImageData {
		return nil
	}
	return data
}

type productImageDetails struct {
	ImageURLs []string `json:"imageUrls"`
	Crawler   struct {
		CatalogImageURL string `json:"catalogImageUrl"`
	} `json:"crawler"`
	Metadata struct {
		MainHeading  string `json:"mainHeading"`
		SourceFormat string `json:"source_format"`
		InlineImages []struct {
			URL string `json:"url"`
			Alt string `json:"alt"`
		} `json:"inlineImages"`
	} `json:"metadata"`
}

func productImageSource(pageURL, primary string, data []byte) string {
	base, _ := url.Parse(pageURL)
	if remote := resolveProductImageURL(base, primary); remote != nil {
		return remote.String()
	}
	local := ""
	filename := ""
	if match := localImageRE.FindStringSubmatch(primary); match != nil {
		local = primary
		filename = path.Base(match[2])
		if decoded, err := url.PathUnescape(filename); err == nil {
			filename = decoded
		}
	}
	var details productImageDetails
	if len(data) == 0 || json.Unmarshal(data, &details) != nil {
		return local
	}
	if remote := resolveProductImageURL(base, details.Crawler.CatalogImageURL); remote != nil {
		return remote.String()
	}
	candidates := details.ImageURLs
	for _, image := range details.Metadata.InlineImages {
		candidates = append(candidates, image.URL)
	}
	first := ""
	for _, candidate := range candidates {
		if remote := resolveProductImageURL(base, candidate); remote != nil {
			if filename != "" && strings.EqualFold(path.Base(remote.Path), filename) {
				return remote.String()
			}
			if first == "" {
				first = remote.String()
			}
		}
	}
	if first != "" {
		return first
	}
	return local
}

func resolveProductImageURL(base *url.URL, value string) *url.URL {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed == nil {
		return nil
	}
	if parsed.Host == "" && (parsed.Path == "" || localImageRE.MatchString(parsed.Path)) {
		return nil
	}
	if !parsed.IsAbs() && httpx.ValidPublicURL(base) {
		parsed = base.ResolveReference(parsed)
	}
	if !httpx.ValidPublicURL(parsed) {
		return nil
	}
	parsed.Fragment = ""
	return parsed
}

func (service *Service) readStoredProductImage(ctx context.Context, source string) ([]byte, string, error) {
	if match := localImageRE.FindStringSubmatch(source); match != nil {
		folder := match[1]
		rel := filepath.Clean(filepath.FromSlash(match[2]))
		if strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			return nil, "", errors.New("Đường dẫn ảnh nội bộ không hợp lệ.")
		}
		root, err := filepath.Abs(filepath.Join(service.dumpsDir, folder, "images"))
		if err != nil {
			return nil, "", errors.New("Không xác định được thư mục ảnh nội bộ.")
		}
		path, err := filepath.Abs(filepath.Join(root, rel))
		if err != nil || !strings.HasPrefix(path, root+string(os.PathSeparator)) {
			return nil, "", errors.New("Đường dẫn ảnh nội bộ không hợp lệ.")
		}
		root, err = filepath.EvalSymlinks(root)
		if err != nil {
			return nil, "", errors.New("Bản ghi chỉ có đường dẫn ảnh nội bộ và thư mục ảnh không có trên máy chủ.")
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil || !strings.HasPrefix(path, root+string(os.PathSeparator)) {
			return nil, "", errors.New("Đường dẫn ảnh nội bộ không hợp lệ.")
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > imageMaxBytes {
			return nil, "", errors.New("Không đọc được ảnh trong thư mục DUM_MIP hoặc ảnh vượt quá 10 MB.")
		}
		body, err := os.ReadFile(path)
		if err != nil || len(body) == 0 || len(body) > imageMaxBytes {
			return nil, "", errors.New("Không đọc được ảnh trong thư mục DUM_MIP hoặc ảnh vượt quá 10 MB.")
		}
		mime, err := sniffProductImage(body)
		if err != nil {
			return nil, "", err
		}
		return body, mime, nil
	}
	body, mime, err := downloadPublicImage(ctx, source)
	if err != nil {
		return nil, "", err
	}
	return body, mime, nil
}

func downloadPublicImage(ctx context.Context, value string) ([]byte, string, error) {
	return downloadPublicImageAs(ctx, value, "image/webp,image/png,image/jpeg,*/*;q=0.8", sniffProductImage)
}

func downloadPublicSourceImage(ctx context.Context, value string) ([]byte, string, error) {
	return downloadPublicImageAs(ctx, value, "image/svg+xml,image/png,image/jpeg,image/webp,image/gif,image/bmp,image/avif,image/x-icon,*/*;q=0.8", sniffSourceImage)
}

// Retry a read-only request once using the same validated address and deadline.
func fetchSourceImage(client *http.Client, req *http.Request) (*http.Response, error) {
	response, err := client.Do(req)
	if err == nil || req.Context().Err() != nil {
		return response, err
	}
	var networkError net.Error
	if !(errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE) || (errors.As(err, &networkError) && networkError.Timeout())) {
		return nil, err
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(200 * time.Millisecond):
		return client.Do(req.Clone(req.Context()))
	}
}

func downloadPublicImageAs(ctx context.Context, value, accept string, sniff func([]byte) (string, error)) ([]byte, string, error) {
	current, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return nil, "", errors.New("Nhập link ảnh HTTP hoặc HTTPS công khai.")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, "", errors.New("Hết thời gian tải ảnh.")
	}
	for hop := 0; hop < 5; hop++ {
		ip, port, err := httpx.PublicTarget(ctx, current)
		if err != nil {
			return nil, "", err
		}
		current.Fragment = ""
		transport := &http.Transport{Proxy: nil, DialContext: func(dialCtx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: minDuration(5*time.Second, time.Until(deadline))}).DialContext(dialCtx, network, net.JoinHostPort(ip.String(), port))
		}}
		client := &http.Client{Transport: transport, Timeout: time.Until(deadline), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, current.String(), nil)
		if err != nil {
			transport.CloseIdleConnections()
			return nil, "", errors.New("Link ảnh không hợp lệ.")
		}
		// Many product CDNs reject server-side requests without normal browser
		// headers. Use the image host as Referer; never forward the viewer's
		// cookies or credentials to a third-party site.
		req.Header.Set("Accept", accept)
		req.Header.Set("Accept-Language", "vi-VN,vi;q=0.9,en;q=0.8")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Referer", current.Scheme+"://"+current.Host+"/")
		response, err := fetchSourceImage(client, req)
		if err != nil {
			transport.CloseIdleConnections()
			cause := err
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				cause = urlErr.Err
			}
			log.Printf("Image download failed for %s: %v", current.Hostname(), cause)
			var certificateError *tls.CertificateVerificationError
			if errors.As(err, &certificateError) {
				return nil, "", errors.New("Không xác minh được chứng chỉ HTTPS của máy chủ ảnh.")
			}
			var networkError net.Error
			if ctx.Err() != nil || (errors.As(err, &networkError) && networkError.Timeout()) {
				return nil, "", errors.New("Hết thời gian tải ảnh. Hãy thử lại hoặc chọn tệp từ máy.")
			}
			return nil, "", fmt.Errorf("Không kết nối được với %s. Hãy thử lại hoặc chọn ảnh từ máy.", current.Hostname())
		}
		if response.StatusCode >= 300 && response.StatusCode < 400 {
			location := response.Header.Get("Location")
			response.Body.Close()
			transport.CloseIdleConnections()
			if location == "" {
				return nil, "", errors.New("Link ảnh chuyển hướng không có địa chỉ đích.")
			}
			next, parseErr := current.Parse(location)
			if parseErr != nil || !httpx.ValidPublicURL(next) || (current.Scheme == "https" && next.Scheme != "https") {
				return nil, "", errors.New("Link ảnh chuyển hướng không an toàn.")
			}
			current = next
			continue
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			transport.CloseIdleConnections()
			return nil, "", fmt.Errorf("Máy chủ ảnh trả về HTTP %d.", response.StatusCode)
		}
		if response.ContentLength > imageMaxBytes {
			response.Body.Close()
			transport.CloseIdleConnections()
			return nil, "", errors.New("Ảnh tải từ link vượt quá 10 MB.")
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, imageMaxBytes+1))
		response.Body.Close()
		transport.CloseIdleConnections()
		if readErr != nil || len(body) > imageMaxBytes {
			return nil, "", errors.New("Ảnh tải từ link vượt quá 10 MB hoặc bị lỗi.")
		}
		mime, err := sniff(body)
		if err != nil {
			return nil, "", err
		}
		return body, mime, nil
	}
	return nil, "", errors.New("Link ảnh chuyển hướng quá nhiều lần.")
}

func sniffSourceImage(body []byte) (string, error) {
	if mime, err := sniffProductImage(body); err == nil {
		return mime, nil
	}
	switch mime := http.DetectContentType(body); mime {
	case "image/gif", "image/bmp", "image/x-icon", "image/vnd.microsoft.icon":
		return mime, nil
	}
	if isAVIF(body) {
		return "image/avif", nil
	}
	if isSVG(body) {
		return "image/svg+xml", nil
	}
	return "", errors.New("Dán link trực tiếp đến ảnh SVG, PNG, JPG, WebP, GIF, BMP, AVIF hoặc ICO.")
}

func isAVIF(body []byte) bool {
	if len(body) < 16 || string(body[4:8]) != "ftyp" {
		return false
	}
	size := int(binary.BigEndian.Uint32(body[:4]))
	if size < 16 || size > len(body) {
		return false
	}
	brand := func(value []byte) bool { return string(value) == "avif" || string(value) == "avis" }
	if brand(body[8:12]) {
		return true
	}
	for offset := 16; offset+4 <= size; offset += 4 {
		if brand(body[offset : offset+4]) {
			return true
		}
	}
	return false
}

func isSVG(body []byte) bool {
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch token := token.(type) {
		case xml.StartElement:
			return token.Name.Local == "svg" && token.Name.Space == "http://www.w3.org/2000/svg"
		case xml.CharData:
			if len(bytes.TrimSpace(token)) > 0 {
				return false
			}
		}
	}
}

func sniffProductImage(body []byte) (string, error) {
	switch {
	case len(body) >= 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff:
		return "image/jpeg", nil
	case len(body) >= 8 && string(body[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png", nil
	case len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP":
		return "image/webp", nil
	default:
		return "", errors.New("Dán link trực tiếp đến ảnh PNG, JPEG hoặc WebP.")
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if b <= 0 || a < b {
		return a
	}
	return b
}
