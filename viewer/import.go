// Mục "Nạp dữ liệu": tải file dump lên (hoặc chọn thư mục có sẵn trong DUM_MIP),
// chạy importer.py ở nền và theo dõi tiến trình. Chỉ tài khoản quản trị dùng được.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	pythonBin  = "python3"
	fileNameRe = regexp.MustCompile(`^[\w.\-]+\.dump\.sql\.gz$`)
	folderRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]{1,80}$`)
)

type importJob struct {
	ID       int       `json:"id"`
	Folder   string    `json:"folder"`
	File     string    `json:"file,omitempty"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitempty"`
	State    string    `json:"state"` // running | ok | error
	Stage    string    `json:"stage"`
	Log      []string  `json:"log"`
}

var (
	jobMu  sync.Mutex
	jobs   = []*importJob{}
	nextID = 1
)

func runningJob() *importJob {
	for _, j := range jobs {
		if j.State == "running" {
			return j
		}
	}
	return nil
}

func (j *importJob) add(line string) {
	jobMu.Lock()
	defer jobMu.Unlock()
	line = strings.TrimRight(line, "\r\n ")
	if line == "" {
		return
	}
	j.Log = append(j.Log, line)
	if len(j.Log) > 400 {
		j.Log = j.Log[len(j.Log)-400:]
	}
	switch {
	case strings.Contains(line, "nguồn dữ liệu"):
		j.Stage = "Đang đọc file dump"
	case strings.Contains(line, "đang tìm trang trùng"):
		j.Stage = "Đang lọc nội dung và tìm trang trùng"
	case strings.Contains(line, "đang tạo chỉ mục"):
		j.Stage = "Đang tạo chỉ mục tìm kiếm"
	case strings.Contains(line, "Đồng bộ hãng"):
		j.Stage = "Đang đồng bộ tên hãng giữa các website"
	}
}

// startImport chạy importer.py cho một thư mục trong DUM_MIP.
func startImport(folder, file string, force bool) (*importJob, error) {
	jobMu.Lock()
	if r := runningJob(); r != nil {
		jobMu.Unlock()
		return nil, fmt.Errorf("đang xử lý %s, hãy đợi xong rồi thử lại", r.Folder)
	}
	j := &importJob{ID: nextID, Folder: folder, File: file, Started: time.Now(), State: "running", Stage: "Đang chuẩn bị", Log: []string{}}
	nextID++
	jobs = append(jobs, j)
	if len(jobs) > 20 {
		jobs = jobs[len(jobs)-20:]
	}
	jobMu.Unlock()

	args := []string{"-u", filepath.Join(baseDir, "importer.py"), "--dumps", dumpsDir, "--folder", folder}
	if force {
		args = append(args, "--force")
	}
	cmd := exec.Command(pythonBin, args...)
	cmd.Dir = baseDir
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		jobMu.Lock()
		j.State, j.Stage, j.Finished = "error", "Không chạy được importer.py: "+err.Error(), time.Now()
		jobMu.Unlock()
		return j, nil
	}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			j.add(sc.Text())
		}
		err := cmd.Wait()
		jobMu.Lock()
		defer jobMu.Unlock()
		j.Finished = time.Now()
		if err != nil {
			j.State, j.Stage = "error", "Xử lý bị lỗi, xem nhật ký bên dưới"
		} else {
			j.State, j.Stage = "ok", "Hoàn tất"
		}
		cache.Range(func(k, _ any) bool { cache.Delete(k); return true }) // số liệu tổng quan đổi
		go apiOverview(nil)
	}()
	return j, nil
}

// isLocal: yêu cầu đến từ chính máy chạy server (không qua proxy).
func isLocal(r *http.Request) bool {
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

func freeBytes(dir string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
}

func importAPI(w http.ResponseWriter, r *http.Request) {
	// quyền: chỉ tài khoản quản trị (kiểm tra trong requireLogin)
	fail := func(code int, msg string) { writeJSON(w, code, M{"error": msg}) }
	q := r.URL.Query()
	switch strings.TrimPrefix(r.URL.Path, "/api/import/") {
	case "status":
		cmd := exec.Command(pythonBin, filepath.Join(baseDir, "importer.py"), "--dumps", dumpsDir, "--status-json")
		cmd.Dir = baseDir
		var src []M
		if b, err := cmd.Output(); err == nil {
			json.Unmarshal(bytes.TrimSpace(b), &src)
		}
		groups, _ := loadGroups()
		gnames := []string{}
		placed := map[string]string{}
		for _, g := range groups {
			gnames = append(gnames, g.Name)
			for _, m := range g.Members {
				if m.site() != "" && placed[m.site()] == "" {
					placed[m.site()] = g.Name
				}
			}
		}
		for _, s := range src {
			s["group"] = placed[fmt.Sprint(s["key"])]
		}
		jobMu.Lock()
		js, _ := json.Marshal(jobs)
		jobMu.Unlock()
		writeJSON(w, 200, M{"sources": src, "groups": gnames, "jobs": json.RawMessage(js), "free": freeBytes(dumpsDir)})

	case "job":
		id, _ := strconv.Atoi(q.Get("id"))
		jobMu.Lock()
		defer jobMu.Unlock()
		for _, j := range jobs {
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
		if err := renameScope(f.Scope, f.Unit, f.URL); err != nil {
			fail(400, err.Error())
			return
		}
		writeJSON(w, 200, M{"ok": true})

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
		if _, err := os.Stat(filepath.Join(dumpsDir, folder)); err != nil {
			fail(404, "Không có thư mục "+folder+" trong DUM_MIP")
			return
		}
		j, err := startImport(folder, "", q.Get("force") == "1")
		if err != nil {
			fail(409, err.Error())
			return
		}
		writeJSON(w, 200, j)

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
		jobMu.Lock()
		busy := runningJob()
		jobMu.Unlock()
		if busy != nil {
			fail(409, "Đang xử lý "+busy.Folder+", hãy đợi xong rồi tải file khác")
			return
		}
		if r.ContentLength > 0 && freeBytes(dumpsDir) < uint64(r.ContentLength)*12+2<<30 {
			fail(507, fmt.Sprintf("Ổ đĩa còn %.1f GB, không đủ chỗ để giải nén và xử lý file %.0f MB", float64(freeBytes(dumpsDir))/(1<<30), float64(r.ContentLength)/(1<<20)))
			return
		}
		br := bufio.NewReaderSize(r.Body, 1<<20)
		head, _ := br.Peek(2)
		if len(head) < 2 || head[0] != 0x1f || head[1] != 0x8b {
			fail(400, "File không phải định dạng .gz")
			return
		}
		dir := filepath.Join(dumpsDir, folder)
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
			if err := addToGroup(gi, key, strings.TrimSpace(q.Get("unit"))); err != nil {
				fail(500, "Đã lưu file nhưng không thêm được vào nhóm: "+err.Error())
				return
			}
		}
		j, err := startImport(folder, fmt.Sprintf("%s (%.1f MB)", name, float64(n)/(1<<20)), false)
		if err != nil {
			fail(409, err.Error())
			return
		}
		writeJSON(w, 200, j)

	default:
		http.NotFound(w, r)
	}
}

// addToGroup thêm website vào nhóm ngành trong groups.json (giữ nguyên các phần khác của file).
// Nếu trong nhóm đã có đơn vị chưa có dữ liệu trùng tên miền thì gán vào đơn vị đó.
func addToGroup(gi int, site, unit string) error {
	groupsMu.Lock()
	defer groupsMu.Unlock()
	b, err := os.ReadFile(groupsFile)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var groups []map[string]any
	if err := json.Unmarshal(doc["groups"], &groups); err != nil {
		return err
	}
	if gi >= len(groups) {
		return errors.New("không có nhóm này")
	}
	members, _ := groups[gi]["members"].([]any)
	bare := strings.TrimPrefix(site, "www.")
	for _, m := range members {
		mm, _ := m.(map[string]any)
		if mm["site"] == site {
			return nil // đã có
		}
	}
	// gán vào đơn vị "chưa cào" có sẵn nếu trùng tên miền hoặc trùng tên hiển thị
	for _, m := range members {
		mm, _ := m.(map[string]any)
		sameUnit := unit != "" && strings.EqualFold(strings.TrimSpace(fmt.Sprint(mm["unit"])), unit)
		if mm["site"] == nil && (strings.Contains(fmt.Sprint(mm["url"]), bare) || sameUnit) {
			mm["site"] = site
			if !strings.Contains(fmt.Sprint(mm["url"]), bare) {
				mm["note"] = "Dữ liệu được cào từ " + site
			}
			return saveGroups(doc, groups)
		}
	}
	if unit == "" {
		unit = site
	}
	groups[gi]["members"] = append(members, map[string]any{"unit": unit, "url": "https://" + site, "site": site})
	return saveGroups(doc, groups)
}

var groupsMu sync.Mutex

// renameScope đổi tên hiển thị (và đường dẫn website) của một nhóm, một đơn vị trong nhóm,
// hoặc một website chưa xếp nhóm (lưu ở mục "labels" của groups.json).
func renameScope(scope, unit, url string) error {
	unit = strings.Join(strings.Fields(unit), " ")
	url = strings.TrimSpace(url)
	if unit == "" || len([]rune(unit)) > 120 {
		return errors.New("Tên phải có từ 1 đến 120 ký tự")
	}
	if url != "" {
		if !strings.Contains(url, "://") {
			url = "https://" + url
		}
		u, err := neturl.Parse(url)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(url) > 500 {
			return errors.New("Đường dẫn website không hợp lệ (vd: https://hoplongtech.com)")
		}
	}
	groupsMu.Lock()
	defer groupsMu.Unlock()
	b, err := os.ReadFile(groupsFile)
	if err != nil {
		return err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return err
	}
	var groups []map[string]any
	if err := json.Unmarshal(doc["groups"], &groups); err != nil {
		return err
	}
	var gi, mi int
	switch {
	case strings.HasPrefix(scope, "member:"):
		if _, err := fmt.Sscanf(scope, "member:%d:%d", &gi, &mi); err != nil || gi < 0 || gi >= len(groups) {
			return errors.New("phạm vi không hợp lệ")
		}
		ms, _ := groups[gi]["members"].([]any)
		if mi < 0 || mi >= len(ms) {
			return errors.New("phạm vi không hợp lệ")
		}
		mm, _ := ms[mi].(map[string]any)
		mm["unit"] = unit
		if url != "" {
			mm["url"] = url
		}
	case strings.HasPrefix(scope, "group:"):
		if _, err := fmt.Sscanf(scope, "group:%d", &gi); err != nil || gi < 0 || gi >= len(groups) {
			return errors.New("phạm vi không hợp lệ")
		}
		groups[gi]["name"] = unit
	case strings.HasPrefix(scope, "site:"):
		site := scope[5:]
		known := false
		for _, s := range availableSites() {
			known = known || s == site
		}
		if !known {
			return errors.New("Không có website này")
		}
		labels := map[string]Label{}
		if raw, ok := doc["labels"]; ok {
			json.Unmarshal(raw, &labels)
		}
		l := labels[site]
		l.Unit = unit
		if url != "" {
			l.URL = url
		}
		labels[site] = l
		lb, _ := json.Marshal(labels)
		doc["labels"] = lb
	default:
		return errors.New("phạm vi không hợp lệ")
	}
	return saveGroups(doc, groups)
}

func saveGroups(doc map[string]json.RawMessage, groups []map[string]any) error {
	type member struct {
		Unit   any `json:"unit"`
		URL    any `json:"url"`
		Site   any `json:"site"`
		Filter any `json:"filter,omitempty"`
		Note   any `json:"note,omitempty"`
	}
	type group struct {
		Name    any      `json:"name"`
		Members []member `json:"members"`
	}
	var gs []group
	for _, g := range groups {
		ng := group{Name: g["name"]}
		ms, _ := g["members"].([]any)
		for _, m := range ms {
			mm, _ := m.(map[string]any)
			ng.Members = append(ng.Members, member{mm["unit"], mm["url"], mm["site"], mm["filter"], mm["note"]})
		}
		gs = append(gs, ng)
	}
	g, _ := json.Marshal(gs)
	doc["groups"] = g
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	// giữ "_help" ở đầu file cho dễ đọc
	type ordered struct {
		Help   json.RawMessage `json:"_help,omitempty"`
		Groups json.RawMessage `json:"groups"`
		Labels json.RawMessage `json:"labels,omitempty"`
	}
	if err := enc.Encode(ordered{doc["_help"], doc["groups"], doc["labels"]}); err != nil {
		return err
	}
	tmp := groupsFile + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, groupsFile)
}
