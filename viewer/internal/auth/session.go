package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
)

const (
	pbkdfIter  = 600000
	sessionTTL = 7 * 24 * time.Hour
	cookieName = "cv_session"
)

func (auth *Service) sign(s string) string {
	m := hmac.New(sha256.New, auth.secret)
	m.Write([]byte(s))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (auth *Service) setSession(w http.ResponseWriter, r *http.Request, u *user) {
	exp := time.Now().Add(sessionTTL).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%d|%s", u.Name, exp, u.Stamp)))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: payload + "." + auth.sign(payload), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), Expires: time.Unix(exp, 0)})
}

func clearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: -1})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (auth *Service) sessionUser(r *http.Request) *user {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || subtle.ConstantTimeCompare([]byte(sig), []byte(auth.sign(payload))) != 1 {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return nil
	}
	exp, _ := strconv.ParseInt(parts[1], 10, 64)
	if time.Now().Unix() > exp {
		return nil
	}
	u := auth.findUser(parts[0])
	if u == nil || subtle.ConstantTimeCompare([]byte(u.Stamp), []byte(parts[2])) != 1 {
		return nil
	}
	return u
}

// clientIP lấy địa chỉ thật của người dùng. Chỉ đọc header khi yêu cầu đến từ proxy tin cậy,
// và lấy địa chỉ CUỐI trong X-Forwarded-For (do proxy của mình thêm vào, không giả mạo được).
func (auth *Service) clientIP(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(h)
	if ip == nil || !(ip.IsLoopback() || (auth.trustProxy && ip.IsPrivate())) {
		return h
	}
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		parts := strings.Split(f, ",")
		if v := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(v) != nil {
			return v
		}
	}
	return h
}

// failKey: IPv6 gom theo dải /64 (một máy thường có cả dải /64, đổi địa chỉ rất dễ).
func failKey(ip string) string {
	p := net.ParseIP(ip)
	if p == nil || p.To4() != nil {
		return ip
	}
	return p.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// sameOrigin chặn yêu cầu thay đổi dữ liệu gửi từ website khác (CSRF).
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

const globalFailMax = 60 // số lần sai trong 15 phút trên toàn hệ thống thì bật chế độ nghiêm

var publicPaths = map[string]bool{"/login": true, "/app.css": true, "/login.js": true, "/favicon.ico": true, "/logo-mark.png": true, "/site.webmanifest": true, "/robots.txt": true, "/api/login": true, "/api/setup": true, "/api/me": true}

// The login page uses the same stylesheet entry as the authenticated viewer.
func isPublicStylesheet(path string) bool {
	name, ok := strings.CutPrefix(path, "/styles/")
	return ok && !strings.Contains(name, "/") && strings.HasSuffix(name, ".css")
}

func (auth *Service) RequireLogin(next http.Handler, tokenPaths ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "Yêu cầu không hợp lệ (khác nguồn)"})
			return
		}
		if publicPaths[r.URL.Path] || isPublicStylesheet(r.URL.Path) || slices.Contains(tokenPaths, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		u := auth.sessionUser(r)
		if u == nil {
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/media/") {
				httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Phiên đăng nhập đã hết, hãy đăng nhập lại", "login": true})
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if (strings.HasPrefix(r.URL.Path, "/api/import/") || strings.HasPrefix(r.URL.Path, "/api/users")) && u.Role != "admin" {
			httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "Chỉ tài khoản quản trị mới dùng được chức năng này"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (auth *Service) IsAdmin(r *http.Request) bool {
	user := auth.sessionUser(r)
	return user != nil && user.Role == "admin"
}

// SessionFingerprint identifies the authenticated session without retaining its cookie.
// Call it only after RequireLogin has accepted the request.
func SessionFingerprint(r *http.Request) [sha256.Size]byte {
	if cookie, err := r.Cookie(cookieName); err == nil {
		return sha256.Sum256([]byte(cookie.Value))
	}
	return [sha256.Size]byte{}
}
