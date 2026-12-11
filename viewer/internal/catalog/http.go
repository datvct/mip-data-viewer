package catalog

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"

	"crawlviewer/internal/httpx"
)

func (service *Service) serveAdmin(w http.ResponseWriter, r *http.Request) {
	if !service.isAdmin(r) {
		httpx.WriteJSON(w, http.StatusForbidden, M{"error": "Cần tài khoản quản trị để tạo catalog."})
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/start":
		var input struct {
			Site string `json:"site"`
		}
		if !readCatalogJSON(w, r, &input) {
			return
		}
		service.start(w, r, input.Site, []string{imageTask}, nil, false)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/dispatch":
		service.dispatch(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/pause":
		service.pauseTask(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/save":
		service.save(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/pending":
		service.pending(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/status":
		service.status(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/sites":
		service.sites(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/issues":
		service.issues(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/document":
		service.downloadDocument(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/api/catalog/preview":
		service.preview(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/retry-images":
		service.retryImages(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/process-product-images":
		service.startProductImages(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/api/catalog/process-product-content":
		service.startProductContent(w, r)
	default:
		http.NotFound(w, r)
	}
}

func readCatalogJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		httpx.WriteJSON(w, http.StatusUnsupportedMediaType, M{"error": "Gửi dữ liệu JSON."})
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil || !catalogJSONEnd(decoder) {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Dữ liệu catalog không hợp lệ."})
		return false
	}
	return true
}

func (service *Service) start(w http.ResponseWriter, r *http.Request, site string, tasks []string, dispatcher *catalogDispatcher, retryReview bool) {
	source, _, err := service.sources.Open(site)
	if err != nil {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Không tìm thấy website đã nạp."})
		return
	}
	db, err := service.open(r.Context(), site, true)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	var startTasks []string
	for _, task := range tasks {
		run := service.jobs[catalogRunKey{site, task}]
		if run == nil {
			startTasks = append(startTasks, task)
		} else if run.pause.Err() != nil {
			httpx.WriteJSON(w, http.StatusConflict, M{"error": "Hàng đợi đang hoàn tất tác vụ cuối trước khi tạm dừng."})
			return
		} else if task == contentTask && retryReview {
			httpx.WriteJSON(w, http.StatusConflict, M{"error": "Website này đang có lượt xử lý nội dung."})
			return
		}
	}
	if service.jobs[catalogRunKey{site, imageTask}] == nil && service.jobs[catalogRunKey{site, contentTask}] == nil {
		if err := seedCatalog(r.Context(), source, db, site); err != nil {
			catalogFailure(w, err)
			return
		}
	}
	if err := prepareCatalogRun(r.Context(), db, startTasks, retryReview); err != nil {
		catalogFailure(w, err)
		return
	}
	for _, task := range startTasks {
		run := service.registerRun(site, task)
		if task == imageTask {
			go service.runImages(run, db, 0)
		} else {
			go service.runContent(run, db, dispatcher)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	statusPath := "/api/catalog/status"
	if r.URL.Path == JobPath {
		statusPath = JobStatusPath
	}
	statusURL := statusPath + "?site=" + url.QueryEscape(site)
	w.Header().Set("Location", statusURL)
	httpx.WriteJSON(w, http.StatusAccepted, M{
		"site": site, "status_url": statusURL, "database": db.location(), "publish_view": db.publishView(),
	})
}

func (service *Service) pending(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	db, err := service.open(r.Context(), query.Get("site"), false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	after := httpx.IntParam(map[string]string{"after": query.Get("after")}, "after", 0, 0, 1<<40)
	limit := httpx.IntParam(map[string]string{"limit": query.Get("limit")}, "limit", 8, 1, 24)
	items, err := pendingCatalogContent(r.Context(), db, after, limit)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	if len(items) > 0 {
		after = items[len(items)-1].ID
		recordCatalogActivity(r.Context(), db, "content")
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, M{"items": items, "after": after})
}

func (service *Service) save(w http.ResponseWriter, r *http.Request) {
	var input catalogContentResult
	if !readCatalogJSON(w, r, &input) {
		return
	}
	if !input.valid() {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Bản nháp hoặc mã sản phẩm không hợp lệ."})
		return
	}
	db, err := service.open(r.Context(), input.Site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	saved, err := saveCatalogContent(r.Context(), db, input)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, M{"saved": saved, "product_key": input.Key, "after": input.After})
}

func catalogFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Chưa có catalog cho website này."})
		return
	}
	log.Printf("Catalog: %v", err)
	httpx.WriteJSON(w, http.StatusInternalServerError, M{"error": "Không đọc hoặc ghi được catalog."})
}

func (service *Service) serveJob(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(os.Getenv("CATALOG_JOB_TOKEN"))
	if token == "" {
		http.NotFound(w, r)
		return
	}
	expected := sha256.Sum256([]byte("Bearer " + token))
	provided := sha256.Sum256([]byte(r.Header.Get("Authorization")))
	if subtle.ConstantTimeCompare(expected[:], provided[:]) != 1 {
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpx.WriteJSON(w, http.StatusUnauthorized, M{"error": "API token không hợp lệ."})
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == JobPath:
		service.dispatch(w, r)
	case r.Method == http.MethodGet && r.URL.Path == JobStatusPath:
		service.status(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (service *Service) dispatch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Site        string `json:"site"`
		Task        string `json:"task"`
		RetryReview bool   `json:"retry_review"`
	}
	if !readCatalogJSON(w, r, &input) {
		return
	}
	tasks := []string{contentTask, imageTask}
	switch input.Task {
	case "", "all":
	case imageTask, contentTask:
		tasks = []string{input.Task}
	default:
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Tác vụ catalog không hợp lệ."})
		return
	}
	var dispatcher *catalogDispatcher
	if input.Task != imageTask {
		dispatcher = configuredCatalogDispatcher()
		if dispatcher == nil {
			httpx.WriteJSON(w, http.StatusServiceUnavailable, M{"error": "Chưa cấu hình CATALOG_N8N_WEBHOOK_URL và CATALOG_N8N_TOKEN."})
			return
		}
	}
	service.start(w, r, input.Site, tasks, dispatcher, input.RetryReview)
}

func (service *Service) pauseTask(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Site string `json:"site"`
		Task string `json:"task"`
	}
	if !readCatalogJSON(w, r, &input) {
		return
	}
	if input.Task != contentTask && input.Task != imageTask {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Chọn tác vụ nội dung hoặc ảnh để tạm dừng."})
		return
	}
	db, err := service.open(r.Context(), input.Site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	run := service.jobs[catalogRunKey{input.Site, input.Task}]
	if run == nil {
		httpx.WriteJSON(w, http.StatusOK, M{"active": false})
		return
	}
	if _, err := db.ExecContext(r.Context(), "INSERT INTO catalog_task_pauses(task) VALUES($1) ON CONFLICT DO NOTHING", db.taskKey(input.Task)); err != nil {
		catalogFailure(w, err)
		return
	}
	run.stop()
	httpx.WriteJSON(w, http.StatusAccepted, M{"active": true})
}

func (service *Service) retryImages(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Site string `json:"site"`
	}
	if !readCatalogJSON(w, r, &input) {
		return
	}
	if _, _, ok := service.sources.Path(input.Site); !ok {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Website nguồn chưa có trong viewer."})
		return
	}
	db, err := service.open(r.Context(), input.Site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	if service.jobs[catalogRunKey{input.Site, imageTask}] != nil {
		httpx.WriteJSON(w, http.StatusConflict, M{"error": "Website này đang có lượt xử lý ảnh."})
		return
	}
	if err := prepareCatalogRun(r.Context(), db, []string{imageTask}, false); err != nil {
		catalogFailure(w, err)
		return
	}
	var pending int64
	if err := db.QueryRowContext(r.Context(), "SELECT count(*) FROM products WHERE site=$1 AND current=1 AND "+pendingCatalogImages, db.site).Scan(&pending); err != nil {
		catalogFailure(w, err)
		return
	}
	if pending > 0 {
		go service.runImages(service.registerRun(input.Site, imageTask), db, 0)
	}
	httpx.WriteJSON(w, http.StatusAccepted, M{"queued": pending})
}

func (service *Service) startProductImages(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Site string `json:"site"`
		ID   int64  `json:"id"`
	}
	if !readCatalogJSON(w, r, &input) {
		return
	}
	if input.ID <= 0 {
		httpx.WriteJSON(w, http.StatusBadRequest, M{"error": "Chọn sản phẩm để xử lý ảnh."})
		return
	}
	db, err := service.open(r.Context(), input.Site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
	if service.jobs[catalogRunKey{input.Site, imageTask}] != nil {
		httpx.WriteJSON(w, http.StatusConflict, M{"error": "Website này đang có lượt xử lý ảnh."})
		return
	}
	var item catalogWorkItem
	err = db.QueryRowContext(r.Context(), `SELECT source_id,content_id,source_url,source_revision FROM products
		WHERE id=$1 AND site=$2 AND current=1`, input.ID, input.Site).Scan(&item.SourceID, &item.ContentID, &item.SourceURL, &item.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Không tìm thấy sản phẩm trong catalog."})
		return
	}
	if err != nil {
		catalogFailure(w, err)
		return
	}
	if _, err := service.loadProductSource(input.Site, item); err != nil {
		httpx.WriteJSON(w, http.StatusConflict, M{"error": "Bản ghi nguồn đã đổi. Mở Tiến độ catalog để đồng bộ sản phẩm rồi thử lại."})
		return
	}
	go service.runImages(service.registerRun(input.Site, imageTask), db, input.ID)
	httpx.WriteJSON(w, http.StatusAccepted, M{"queued": 1})
}
