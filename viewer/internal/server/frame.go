package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"crawlviewer/internal/source"
)

var (
	frameCache  sync.Map // host -> M
	frameClient = &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: 6 * time.Second, Control: publicOnly}).DialContext,
	}}
	frameAncRe = regexp.MustCompile(`(?i)frame-ancestors\s+([^;]*)`)
)

// publicOnly chặn kết nối tới địa chỉ nội bộ (127.0.0.1, mạng LAN, metadata đám mây…),
// kiểm tra sau khi phân giải tên miền và ở mọi lần chuyển hướng, để không bị lợi dụng dò mạng nội bộ.
func publicOnly(_, address string, _ syscall.RawConn) error {
	h, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(h)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.ParseIP("100.100.100.200")) || (ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64) {
		return fmt.Errorf("không kết nối tới địa chỉ nội bộ %s", h)
	}
	return nil
}

// apiFrame cho biết trang gốc có cho phép nhúng vào khung (iframe) hay không,
// bằng cách đọc header X-Frame-Options / CSP frame-ancestors của website đó.
// Chỉ kiểm tra đường dẫn đã lưu trong dữ liệu, không nhận URL tuỳ ý.
func frameInfo(sources *source.Store, p map[string]string) (any, error) {
	id, err := strconv.ParseInt(p["id"], 10, 64)
	if err != nil {
		return nil, errors.New("id không hợp lệ")
	}
	db, _, err := sources.Open(p["site"])
	if err != nil {
		return nil, err
	}
	var u string
	if err := db.QueryRow(`SELECT url FROM content WHERE id = ?`, id).Scan(&u); err != nil {
		return nil, source.NotFound{Message: "Không tìm thấy trang"}
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return map[string]any{"url": u, "embeddable": false, "reason": "Đường dẫn không hợp lệ"}, nil
	}
	host := u
	if i := strings.Index(u[8:], "/"); i >= 0 {
		host = u[:8+i]
	}
	if v, ok := frameCache.Load(host); ok {
		r := v.(map[string]any)
		return map[string]any{"url": u, "embeddable": r["embeddable"], "reason": r["reason"]}, nil
	}
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124 Safari/537.36")
	resp, err := frameClient.Do(req)
	if err != nil {
		// không kết nối được thì vẫn thử nhúng; trình duyệt sẽ tự báo lỗi
		return map[string]any{"url": u, "embeddable": true, "reason": "Không kiểm tra được website"}, nil
	}
	resp.Body.Close()
	ok, reason := true, ""
	if xfo := strings.ToLower(resp.Header.Get("X-Frame-Options")); xfo == "deny" || xfo == "sameorigin" {
		ok, reason = false, "Website gốc chặn hiển thị trong khung (X-Frame-Options)"
	}
	if m := frameAncRe.FindStringSubmatch(resp.Header.Get("Content-Security-Policy")); m != nil {
		v := strings.TrimSpace(m[1])
		if v != "*" && !strings.Contains(v, "*") {
			ok, reason = false, "Website gốc chặn hiển thị trong khung (frame-ancestors)"
		}
	}
	frameCache.Store(host, map[string]any{"embeddable": ok, "reason": reason})
	return map[string]any{"url": u, "embeddable": ok, "reason": reason}, nil
}
