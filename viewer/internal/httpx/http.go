package httpx

import (
	"encoding/json"
	"net"
	"net/http"
	"strconv"
)

func WriteJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func IntParam(p map[string]string, k string, def, lo, hi int64) int64 {
	v, err := strconv.ParseInt(p[k], 10, 64)
	if err != nil {
		v = def
	}
	if v < lo {
		v = lo
	}
	if v > hi {
		v = hi
	}
	return v
}

// isLocal: yêu cầu đến từ chính máy chạy server (không qua proxy).
func IsLocal(r *http.Request) bool {
	// đi qua proxy (nginx…) thì địa chỉ luôn là 127.0.0.1: không coi là máy chạy server
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-Ip") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
