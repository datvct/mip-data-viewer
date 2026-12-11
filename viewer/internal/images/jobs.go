package images

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"log"
	"net/http"
	"sync"
	"time"

	"crawlviewer/internal/auth"
	"crawlviewer/internal/httpx"
)

const (
	maxActiveImageJobs = 4
	maxImageJobs       = 16
	imageJobRetention  = 3 * time.Minute
)

type imageJobs struct {
	mu     sync.Mutex
	active int
	items  map[string]*imageJob
}

type imageJob struct {
	owner    [sha256.Size]byte
	finished time.Time
	result   imageJobResponse
}

type imageJobResponse struct {
	headers http.Header
	status  int
	bytes.Buffer
}

func (r *imageJobResponse) Header() http.Header { return r.headers }
func (r *imageJobResponse) WriteHeader(status int) {
	r.status = status
}

func (jobs *imageJobs) run(w http.ResponseWriter, r *http.Request, timeout time.Duration,
	operation func(context.Context, http.ResponseWriter),
) {
	if r.Header.Get("Prefer") != "respond-async" {
		operation(r.Context(), w)
		return
	}
	owner := auth.SessionFingerprint(r)
	if owner == ([sha256.Size]byte{}) {
		httpx.WriteJSON(w, http.StatusUnauthorized, M{"error": "Hãy đăng nhập lại để xử lý ảnh."})
		return
	}
	id, job := jobs.add(owner)
	if job == nil {
		httpx.WriteJSON(w, http.StatusTooManyRequests, M{"error": "Dịch vụ ảnh đang bận. Hãy thử lại sau."})
		return
	}
	go jobs.process(id, job, timeout, operation)
	w.Header().Set("Location", "/api/image/jobs/"+id)
	httpx.WriteJSON(w, http.StatusAccepted, M{"id": id})
}

func (jobs *imageJobs) add(owner [sha256.Size]byte) (string, *imageJob) {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	if jobs.active >= maxActiveImageJobs {
		return "", nil
	}
	if jobs.items == nil {
		jobs.items = make(map[string]*imageJob)
	}
	if len(jobs.items) >= maxImageJobs {
		var oldest string
		var finished time.Time
		for id, job := range jobs.items {
			if !job.finished.IsZero() && (finished.IsZero() || job.finished.Before(finished)) {
				oldest, finished = id, job.finished
			}
		}
		delete(jobs.items, oldest)
	}
	id := rand.Text()
	job := &imageJob{owner: owner}
	jobs.items[id] = job
	jobs.active++
	return id, job
}

func (jobs *imageJobs) process(id string, job *imageJob, timeout time.Duration,
	operation func(context.Context, http.ResponseWriter),
) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := imageJobResponse{headers: make(http.Header), status: http.StatusOK}
	defer func() {
		if err := recover(); err != nil {
			log.Printf("Xử lý ảnh nền thất bại: %v", err)
			result = imageJobResponse{headers: make(http.Header)}
			httpx.WriteJSON(&result, http.StatusInternalServerError, M{"error": "Dịch vụ xử lý ảnh gặp lỗi."})
		}
		jobs.mu.Lock()
		job.finished, job.result = time.Now(), result
		jobs.active--
		jobs.mu.Unlock()
		time.AfterFunc(imageJobRetention, func() {
			jobs.mu.Lock()
			delete(jobs.items, id)
			jobs.mu.Unlock()
		})
	}()
	operation(ctx, &result)
}

func (jobs *imageJobs) serve(w http.ResponseWriter, r *http.Request) {
	owner := auth.SessionFingerprint(r)
	jobs.mu.Lock()
	job := jobs.items[r.PathValue("id")]
	authorized := job != nil && job.owner == owner
	var result imageJobResponse
	if authorized && !job.finished.IsZero() {
		result = job.result
	}
	jobs.mu.Unlock()

	w.Header().Set("Cache-Control", "no-store")
	if !authorized {
		httpx.WriteJSON(w, http.StatusNotFound, M{"error": "Lượt xử lý ảnh đã hết hạn hoặc không còn tồn tại."})
		return
	}
	if result.status == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	for key, values := range result.headers {
		w.Header()[key] = values
	}
	w.WriteHeader(result.status)
	_, _ = w.Write(result.Bytes())
}
