package ingest

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"crawlviewer/internal/httpx"
)

var (
	fileNameRe = regexp.MustCompile(`^[\w.\-]+\.dump\.sql\.gz$`)
	folderRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{1,80}$`)
)

func freeBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	for dir = filepath.Clean(dir); ; dir = filepath.Dir(dir) {
		err := syscall.Statfs(dir, &st)
		if err == nil {
			return uint64(st.Bavail) * uint64(st.Bsize), nil
		}
		if !errors.Is(err, syscall.ENOENT) || filepath.Dir(dir) == dir {
			return 0, err
		}
	}
}

func (service *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// quyền: chỉ tài khoản quản trị (kiểm tra trong requireLogin)
	fail := func(code int, msg string) { httpx.WriteJSON(w, code, map[string]any{"error": msg}) }
	q := r.URL.Query()
	switch strings.TrimPrefix(r.URL.Path, "/api/import/") {
	case "status":
		cmd := exec.Command(service.pythonBin, filepath.Join(service.baseDir, "importer.py"), "--dumps", service.dumpsDir, "--status-json")
		cmd.Dir = service.baseDir
		var src []map[string]any
		if b, err := cmd.Output(); err == nil {
			json.Unmarshal(bytes.TrimSpace(b), &src)
		}
		groups, _ := service.sources.Groups()
		gnames := []string{}
		placed := map[string]string{}
		for _, g := range groups {
			gnames = append(gnames, g.Name)
			for _, m := range g.Members {
				if m.SiteName() != "" && placed[m.SiteName()] == "" {
					placed[m.SiteName()] = g.Name
				}
			}
		}
		for _, s := range src {
			s["group"] = placed[fmt.Sprint(s["key"])]
		}
		service.jobMu.Lock()
		js, _ := json.Marshal(service.jobs)
		service.jobMu.Unlock()
		var free any
		if bytes, err := freeBytes(service.dumpsDir); err == nil {
			free = bytes
		}
		httpx.WriteJSON(w, 200, map[string]any{"sources": src, "groups": gnames, "jobs": json.RawMessage(js), "free": free})

	case "job":
		id, _ := strconv.Atoi(q.Get("id"))
		service.jobMu.Lock()
		defer service.jobMu.Unlock()
		for _, j := range service.jobs {
			if j.ID == id {
				b, _ := json.Marshal(j)
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Write(b)
				return
			}
		}
		fail(404, "Không tìm thấy lượt xử lý")

	case "rename":
		if r.Method != http.MethodPost {
			fail(405, "Dùng POST")
			return
		}
		var f struct{ Scope, Unit, URL string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&f); err != nil {
			fail(400, "Dữ liệu không hợp lệ")
			return
		}
		if err := service.sources.RenameScope(f.Scope, f.Unit, f.URL); err != nil {
			fail(400, err.Error())
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"ok": true})

	case "run":
		if r.Method != http.MethodPost {
			fail(405, "Dùng POST")
			return
		}
		folder := q.Get("folder")
		if !folderRe.MatchString(folder) {
			fail(400, "Tên thư mục không hợp lệ")
			return
		}
		if _, err := os.Stat(filepath.Join(service.dumpsDir, folder)); err != nil {
			fail(404, "Không có thư mục "+folder+" trong DUM_MIP")
			return
		}
		j, err := service.startImport(folder, "", q.Get("force") == "1")
		if err != nil {
			fail(409, err.Error())
			return
		}
		httpx.WriteJSON(w, 200, j)

	case "upload":
		// PUT thân là file .dump.sql.gz; ?folder=<tên website>&name=<tên file>&group=<số thứ tự nhóm>&unit=<tên hiển thị>
		if r.Method != http.MethodPut && r.Method != http.MethodPost {
			fail(405, "Dùng PUT")
			return
		}
		folder, name := strings.ToLower(strings.TrimSpace(q.Get("folder"))), q.Get("name")
		if !folderRe.MatchString(folder) {
			fail(400, "Tên website chỉ gồm chữ thường, số, dấu chấm và gạch ngang (vd: advantech.com)")
			return
		}
		if !fileNameRe.MatchString(name) {
			fail(400, "Chỉ nhận file dạng <tên>.dump.sql.gz xuất từ MIP")
			return
		}
		service.jobMu.Lock()
		busy := service.runningJob()
		service.jobMu.Unlock()
		if busy != nil {
			fail(409, "Đang xử lý "+busy.Folder+", hãy đợi xong rồi tải file khác")
			return
		}
		if r.ContentLength > 0 {
			free, err := freeBytes(service.dumpsDir)
			if err != nil {
				fail(http.StatusInternalServerError, "Không đo được dung lượng ổ lưu file dump. Kiểm tra thư mục DUM_MIP.")
				return
			}
			if free < uint64(r.ContentLength)*12+(2<<30) {
				fail(507, fmt.Sprintf("Ổ đĩa còn %.1f GB, không đủ chỗ để giải nén và xử lý file %.0f MB", float64(free)/(1<<30), float64(r.ContentLength)/(1<<20)))
				return
			}
		}
		br := bufio.NewReaderSize(r.Body, 1<<20)
		head, _ := br.Peek(2)
		if len(head) < 2 || head[0] != 0x1f || head[1] != 0x8b {
			fail(400, "File không phải định dạng .gz")
			return
		}
		dir := filepath.Join(service.dumpsDir, folder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fail(500, err.Error())
			return
		}
		tmp := filepath.Join(dir, "."+name+".uploading")
		f, err := os.Create(tmp)
		if err != nil {
			fail(500, err.Error())
			return
		}
		n, err := io.Copy(f, br)
		f.Close()
		if err != nil {
			os.Remove(tmp)
			fail(400, "Tải file bị gián đoạn: "+err.Error())
			return
		}
		final := filepath.Join(dir, name)
		if err := os.Rename(tmp, final); err != nil {
			os.Remove(tmp)
			fail(500, err.Error())
			return
		}
		key := strings.TrimSuffix(name, ".dump.sql.gz")
		if gi, err := strconv.Atoi(q.Get("group")); err == nil && gi >= 0 {
			if err := service.sources.AddToGroup(gi, key, strings.TrimSpace(q.Get("unit"))); err != nil {
				fail(500, "Đã lưu file nhưng không thêm được vào nhóm: "+err.Error())
				return
			}
		}
		j, err := service.startImport(folder, fmt.Sprintf("%s (%.1f MB)", name, float64(n)/(1<<20)), false)
		if err != nil {
			fail(409, err.Error())
			return
		}
		httpx.WriteJSON(w, 200, j)

	default:
		http.NotFound(w, r)
	}
}
