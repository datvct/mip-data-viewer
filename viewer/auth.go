// Đăng nhập nội bộ: mọi trang và API đều cần đăng nhập.
// Chỉ nhập mật khẩu, không có tên đăng nhập. Hai mật khẩu lưu ở data/users.json
// (băm PBKDF2-SHA256): quản trị (xem + nạp dữ liệu + đổi mật khẩu) và xem (chỉ xem).
// Phiên đăng nhập là cookie ký HMAC, nhớ 7 ngày (khoá ở data/.session-secret).
package main

import (
	"bufio"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pbkdfIter  = 600000
	sessionTTL = 7 * 24 * time.Hour
	cookieName = "cv_session"
)

type user struct {
	Name    string `json:"name"`
	Role    string `json:"role"` // admin | viewer
	Salt    string `json:"salt"`
	Hash    string `json:"hash"`
	Stamp   string `json:"stamp"` // đổi khi đổi mật khẩu -> phiên cũ hết hiệu lực
	Created string `json:"created"`
}

var (
	userMu     sync.Mutex
	usersFile  string
	secretFile string
	secret     []byte

	failMu sync.Mutex
	fails  = map[string]*failInfo{}
)

type failInfo struct {
	n     int
	until time.Time
}

func initAuth() {
	usersFile = filepath.Join(baseDir, "data", "users.json")
	secretFile = filepath.Join(baseDir, "data", ".session-secret")
	os.MkdirAll(filepath.Dir(usersFile), 0o755)
	if b, err := os.ReadFile(secretFile); err == nil && len(b) >= 32 {
		secret = b
		return
	}
	secret = make([]byte, 32)
	rand.Read(secret)
	os.WriteFile(secretFile, secret, 0o600)
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func loadUsers() []user {
	b, err := os.ReadFile(usersFile)
	if err != nil {
		return nil
	}
	var u []user
	json.Unmarshal(b, &u)
	return u
}

func saveUsers(u []user) error {
	sort.Slice(u, func(i, j int) bool { return u[i].Name < u[j].Name })
	b, _ := json.MarshalIndent(u, "", "  ")
	tmp := usersFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, usersFile)
}

func hashPw(pw, salt string) string {
	k, _ := pbkdf2.Key(sha256.New, pw, []byte(salt), pbkdfIter, 32)
	return hex.EncodeToString(k)
}

func checkPw(pw string) error {
	if len([]rune(pw)) < 8 {
		return errors.New("mật khẩu cần ít nhất 8 ký tự")
	}
	return nil
}

// Chỉ có 2 "tài khoản" cố định theo vai trò: admin (mật khẩu quản trị) và viewer (mật khẩu xem).
func roleLabel(role string) string {
	if role == "admin" {
		return "Quản trị"
	}
	return "Người xem"
}

// setRolePassword đặt mật khẩu cho một vai trò (admin | viewer).
func setRolePassword(role, pw string) error {
	if role != "admin" && role != "viewer" {
		return errors.New("vai trò phải là admin hoặc viewer")
	}
	if err := checkPw(pw); err != nil {
		return err
	}
	userMu.Lock()
	defer userMu.Unlock()
	us := loadUsers()
	for _, u := range us {
		if u.Role != role && subtle.ConstantTimeCompare([]byte(hashPw(pw, u.Salt)), []byte(u.Hash)) == 1 {
			return errors.New("mật khẩu xem và mật khẩu quản trị phải khác nhau")
		}
	}
	salt := randHex(16)
	nu := user{Name: role, Role: role, Salt: salt, Hash: hashPw(pw, salt), Stamp: randHex(8), Created: time.Now().Format("2006-01-02 15:04")}
	for i, u := range us {
		if u.Role == role {
			us[i] = nu
			return saveUsers(us)
		}
	}
	return saveUsers(append(us, nu))
}

// disableViewer tắt mật khẩu xem (chỉ quản trị vào được website).
func disableViewer() error {
	userMu.Lock()
	defer userMu.Unlock()
	us := loadUsers()
	out := us[:0]
	for _, u := range us {
		if u.Role != "viewer" {
			out = append(out, u)
		}
	}
	return saveUsers(out)
}

func findUser(name string) *user {
	for _, u := range loadUsers() {
		if u.Name == name {
			return &u
		}
	}
	return nil
}

// matchPassword trả về vai trò khớp với mật khẩu (luôn kiểm tra hết để thời gian xử lý như nhau).
func matchPassword(pw string) *user {
	var hit *user
	us := loadUsers()
	for i := range us {
		if subtle.ConstantTimeCompare([]byte(hashPw(pw, us[i].Salt)), []byte(us[i].Hash)) == 1 && hit == nil {
			hit = &us[i]
		}
	}
	if len(us) == 0 {
		hashPw(pw, "x")
	}
	return hit
}

/* ---------- phiên đăng nhập ---------- */

func sign(s string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(s))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func setSession(w http.ResponseWriter, r *http.Request, u *user) {
	exp := time.Now().Add(sessionTTL).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%d|%s", u.Name, exp, u.Stamp)))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: payload + "." + sign(payload), Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), Expires: time.Unix(exp, 0)})
}

func clearSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r), MaxAge: -1})
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func sessionUser(r *http.Request) *user {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || subtle.ConstantTimeCompare([]byte(sig), []byte(sign(payload))) != 1 {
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
	u := findUser(parts[0])
	if u == nil || subtle.ConstantTimeCompare([]byte(u.Stamp), []byte(parts[2])) != 1 {
		return nil
	}
	return u
}

// stdin dùng chung cho mọi lần hỏi mật khẩu (tạo mới mỗi lần sẽ làm mất dòng đã đọc sẵn).
var stdin = bufio.NewReader(os.Stdin)

// trustProxy: tin header của reverse proxy gửi từ mạng nội bộ (Docker, LAN), không chỉ từ 127.0.0.1.
var trustProxy bool

// clientIP lấy địa chỉ thật của người dùng. Chỉ đọc header khi yêu cầu đến từ proxy tin cậy,
// và lấy địa chỉ CUỐI trong X-Forwarded-For (do proxy của mình thêm vào, không giả mạo được).
func clientIP(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(h)
	if ip == nil || !(ip.IsLoopback() || (trustProxy && ip.IsPrivate())) {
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

// Theo dõi số lần sai trên toàn hệ thống để phát hiện dò mật khẩu bằng nhiều IP khác nhau.
// Khi vượt ngưỡng KHÔNG khoá đăng nhập của mọi người (kẻ xấu sẽ lợi dụng để chặn người dùng thật),
// mà chuyển sang chế độ nghiêm: mỗi IP chỉ được sai 1 lần là bị khoá 15 phút.
var globalFails struct {
	start  time.Time
	n      int
	strict time.Time // đến lúc này vẫn ở chế độ nghiêm
}

const globalFailMax = 60 // số lần sai trong 15 phút trên toàn hệ thống thì bật chế độ nghiêm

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

/* ---------- middleware & API ---------- */

var publicPaths = map[string]bool{"/login": true, "/app.css": true, "/login.js": true, "/favicon.ico": true, "/logo-mark.png": true, "/site.webmanifest": true, "/robots.txt": true, "/api/login": true, "/api/setup": true, "/api/me": true}

func requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeJSON(w, http.StatusForbidden, M{"error": "Yêu cầu không hợp lệ (khác nguồn)"})
			return
		}
		if publicPaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		u := sessionUser(r)
		if u == nil {
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/media/") {
				writeJSON(w, http.StatusUnauthorized, M{"error": "Phiên đăng nhập đã hết, hãy đăng nhập lại", "login": true})
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if (strings.HasPrefix(r.URL.Path, "/api/import/") || strings.HasPrefix(r.URL.Path, "/api/users")) && u.Role != "admin" {
			writeJSON(w, http.StatusForbidden, M{"error": "Chỉ tài khoản quản trị mới dùng được chức năng này"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func readForm(r *http.Request) map[string]string {
	m := map[string]string{}
	json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&m)
	return m
}

func authRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if sessionUser(r) != nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		b, _ := staticFS.ReadFile("static/login.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		if u := sessionUser(r); u != nil {
			writeJSON(w, 200, M{"name": roleLabel(u.Role), "role": u.Role})
			return
		}
		setup := len(loadUsers()) == 0
		writeJSON(w, http.StatusUnauthorized, M{"error": "Chưa đăng nhập", "setup": setup, "setup_here": setup && isLocal(r)})
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, M{"error": "Dùng POST"})
			return
		}
		ip := failKey(clientIP(r))
		failMu.Lock()
		fi := fails[ip]
		if fi != nil && time.Now().Before(fi.until) {
			wait := time.Until(fi.until).Round(time.Second)
			failMu.Unlock()
			writeJSON(w, 429, M{"error": fmt.Sprintf("Nhập sai quá nhiều lần, hãy thử lại sau %v", wait)})
			return
		}
		failMu.Unlock()
		f := readForm(r)
		u := matchPassword(f["password"])
		if u == nil {
			failMu.Lock()
			if fails[ip] == nil {
				fails[ip] = &failInfo{}
			}
			fi := fails[ip]
			fi.n++
			now := time.Now()
			if fi.n >= 5 {
				fi.until = now.Add(time.Duration(fi.n-4) * time.Minute)
			}
			if now.Sub(globalFails.start) > 15*time.Minute {
				globalFails.start, globalFails.n = now, 0
			}
			if globalFails.n++; globalFails.n >= globalFailMax {
				globalFails.strict, globalFails.n = now.Add(30*time.Minute), 0
			}
			if now.Before(globalFails.strict) && fi.until.Before(now.Add(15*time.Minute)) {
				fi.until = now.Add(15 * time.Minute)
			}
			if len(fails) > 10000 { // dọn bớt để bộ nhớ không phình
				for k, v := range fails {
					if now.After(v.until) {
						delete(fails, k)
					}
				}
			}
			failMu.Unlock()
			writeJSON(w, http.StatusUnauthorized, M{"error": "Mật khẩu không đúng"})
			return
		}
		failMu.Lock()
		delete(fails, ip)
		failMu.Unlock()
		setSession(w, r, u)
		writeJSON(w, 200, M{"name": roleLabel(u.Role), "role": u.Role})
	})
	mux.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		clearSession(w, r)
		writeJSON(w, 200, M{"ok": true})
	})
	// đặt mật khẩu quản trị lần đầu: chỉ khi chưa có mật khẩu nào và làm trên chính máy chủ
	mux.HandleFunc("/api/setup", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, 405, M{"error": "Dùng POST"})
			return
		}
		if len(loadUsers()) > 0 {
			writeJSON(w, 409, M{"error": "Đã có mật khẩu, hãy đăng nhập"})
			return
		}
		if !isLocal(r) {
			writeJSON(w, 403, M{"error": "Chỉ đặt mật khẩu lần đầu được trên chính máy chạy website"})
			return
		}
		f := readForm(r)
		if err := setRolePassword("admin", f["password"]); err != nil {
			writeJSON(w, 400, M{"error": err.Error()})
			return
		}
		u := findUser("admin")
		setSession(w, r, u)
		writeJSON(w, 200, M{"name": roleLabel(u.Role), "role": u.Role})
	})
	// quản lý mật khẩu (chỉ quản trị – middleware đã kiểm tra)
	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		me := sessionUser(r)
		switch r.Method {
		case http.MethodGet:
			v := findUser("viewer")
			out := M{"viewer": v != nil, "admin_since": findUser("admin").Created}
			if v != nil {
				out["viewer_since"] = v.Created
			}
			writeJSON(w, 200, out)
		case http.MethodPost:
			f := readForm(r)
			if subtle.ConstantTimeCompare([]byte(hashPw(f["current"], me.Salt)), []byte(me.Hash)) != 1 {
				writeJSON(w, 400, M{"error": "Mật khẩu quản trị hiện tại không đúng"})
				return
			}
			if err := setRolePassword(f["role"], f["password"]); err != nil {
				writeJSON(w, 400, M{"error": err.Error()})
				return
			}
			if f["role"] == "admin" {
				setSession(w, r, findUser("admin")) // giữ phiên của chính mình
			}
			writeJSON(w, 200, M{"ok": true})
		case http.MethodDelete:
			if err := disableViewer(); err != nil {
				writeJSON(w, 400, M{"error": err.Error()})
				return
			}
			writeJSON(w, 200, M{"ok": true})
		default:
			writeJSON(w, 405, M{"error": "Không hỗ trợ"})
		}
	})
}

/* ---------- dòng lệnh: ./crawl-viewer user add|passwd|del|list ---------- */

func readPassword(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	exec.Command("stty", "-echo").Run()
	defer func() { exec.Command("stty", "echo").Run(); fmt.Fprintln(os.Stderr) }()
	s, _ := stdin.ReadString('\n')
	return strings.TrimRight(s, "\r\n")
}

func userCLI(args []string) {
	usage := `Đặt mật khẩu vào website:
  ./crawl-viewer password admin        đặt mật khẩu quản trị (xem + nạp dữ liệu + đổi mật khẩu)
  ./crawl-viewer password viewer       đặt mật khẩu xem (chỉ xem dữ liệu)
  ./crawl-viewer password viewer off   tắt mật khẩu xem (chỉ quản trị vào được)`
	if len(args) == 0 || (args[0] != "admin" && args[0] != "viewer") {
		fmt.Println(usage)
		os.Exit(2)
	}
	var err error
	if len(args) > 1 && args[1] == "off" && args[0] == "viewer" {
		err = disableViewer()
	} else {
		pw := readPassword("Mật khẩu mới: ")
		if pw2 := readPassword("Nhập lại: "); pw != pw2 {
			err = errors.New("hai lần nhập không khớp")
		} else {
			err = setRolePassword(args[0], pw)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Lỗi:", err)
		os.Exit(1)
	}
	fmt.Println("Đã lưu. Mọi phiên đăng nhập cũ của vai trò này đã bị đăng xuất.")
}
