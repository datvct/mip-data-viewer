package auth

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"crawlviewer/internal/httpx"
)

func readForm(r *http.Request) map[string]string {
	m := map[string]string{}
	json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&m)
	return m
}

func (auth *Service) RegisterRoutes(mux *http.ServeMux, assets fs.FS) {
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		if auth.sessionUser(r) != nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		b, _ := fs.ReadFile(assets, "login.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		if u := auth.sessionUser(r); u != nil {
			httpx.WriteJSON(w, 200, map[string]any{"name": roleLabel(u.Role), "role": u.Role})
			return
		}
		setup := len(auth.loadUsers()) == 0
		httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Chưa đăng nhập", "setup": setup, "setup_here": setup && httpx.IsLocal(r)})
	})
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.WriteJSON(w, 405, map[string]any{"error": "Dùng POST"})
			return
		}
		ip := failKey(auth.clientIP(r))
		auth.failMu.Lock()
		fi := auth.fails[ip]
		if fi != nil && time.Now().Before(fi.until) {
			wait := time.Until(fi.until).Round(time.Second)
			auth.failMu.Unlock()
			httpx.WriteJSON(w, 429, map[string]any{"error": fmt.Sprintf("Nhập sai quá nhiều lần, hãy thử lại sau %v", wait)})
			return
		}
		auth.failMu.Unlock()
		f := readForm(r)
		u := auth.matchPassword(f["password"])
		if u == nil {
			auth.failMu.Lock()
			if auth.fails[ip] == nil {
				auth.fails[ip] = &failInfo{}
			}
			fi := auth.fails[ip]
			fi.n++
			now := time.Now()
			if fi.n >= 5 {
				fi.until = now.Add(time.Duration(fi.n-4) * time.Minute)
			}
			if now.Sub(auth.globalFails.start) > 15*time.Minute {
				auth.globalFails.start, auth.globalFails.n = now, 0
			}
			if auth.globalFails.n++; auth.globalFails.n >= globalFailMax {
				auth.globalFails.strict, auth.globalFails.n = now.Add(30*time.Minute), 0
			}
			if now.Before(auth.globalFails.strict) && fi.until.Before(now.Add(15*time.Minute)) {
				fi.until = now.Add(15 * time.Minute)
			}
			if len(auth.fails) > 10000 { // dọn bớt để bộ nhớ không phình
				for k, v := range auth.fails {
					if now.After(v.until) {
						delete(auth.fails, k)
					}
				}
			}
			auth.failMu.Unlock()
			httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "Mật khẩu không đúng"})
			return
		}
		auth.failMu.Lock()
		delete(auth.fails, ip)
		auth.failMu.Unlock()
		auth.setSession(w, r, u)
		httpx.WriteJSON(w, 200, map[string]any{"name": roleLabel(u.Role), "role": u.Role})
	})
	mux.HandleFunc("/api/logout", func(w http.ResponseWriter, r *http.Request) {
		clearSession(w, r)
		httpx.WriteJSON(w, 200, map[string]any{"ok": true})
	})
	// đặt mật khẩu quản trị lần đầu: chỉ khi chưa có mật khẩu nào và làm trên chính máy chủ
	mux.HandleFunc("/api/setup", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpx.WriteJSON(w, 405, map[string]any{"error": "Dùng POST"})
			return
		}
		if len(auth.loadUsers()) > 0 {
			httpx.WriteJSON(w, 409, map[string]any{"error": "Đã có mật khẩu, hãy đăng nhập"})
			return
		}
		if !httpx.IsLocal(r) {
			httpx.WriteJSON(w, 403, map[string]any{"error": "Chỉ đặt mật khẩu lần đầu được trên chính máy chạy website"})
			return
		}
		f := readForm(r)
		if err := auth.setRolePassword("admin", f["password"]); err != nil {
			httpx.WriteJSON(w, 400, map[string]any{"error": err.Error()})
			return
		}
		u := auth.findUser("admin")
		auth.setSession(w, r, u)
		httpx.WriteJSON(w, 200, map[string]any{"name": roleLabel(u.Role), "role": u.Role})
	})
	// quản lý mật khẩu (chỉ quản trị – middleware đã kiểm tra)
	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		me := auth.sessionUser(r)
		switch r.Method {
		case http.MethodGet:
			v := auth.findUser("viewer")
			out := map[string]any{"viewer": v != nil, "admin_since": auth.findUser("admin").Created}
			if v != nil {
				out["viewer_since"] = v.Created
			}
			httpx.WriteJSON(w, 200, out)
		case http.MethodPost:
			f := readForm(r)
			if subtle.ConstantTimeCompare([]byte(hashPw(f["current"], me.Salt)), []byte(me.Hash)) != 1 {
				httpx.WriteJSON(w, 400, map[string]any{"error": "Mật khẩu quản trị hiện tại không đúng"})
				return
			}
			if err := auth.setRolePassword(f["role"], f["password"]); err != nil {
				httpx.WriteJSON(w, 400, map[string]any{"error": err.Error()})
				return
			}
			if f["role"] == "admin" {
				auth.setSession(w, r, auth.findUser("admin")) // giữ phiên của chính mình
			}
			httpx.WriteJSON(w, 200, map[string]any{"ok": true})
		case http.MethodDelete:
			if err := auth.disableViewer(); err != nil {
				httpx.WriteJSON(w, 400, map[string]any{"error": err.Error()})
				return
			}
			httpx.WriteJSON(w, 200, map[string]any{"ok": true})
		default:
			httpx.WriteJSON(w, 405, map[string]any{"error": "Không hỗ trợ"})
		}
	})
}
