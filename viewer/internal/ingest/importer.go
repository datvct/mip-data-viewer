package ingest

import (
	"bufio"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"crawlviewer/internal/source"
)

// Service runs the Python importer and tracks upload/import jobs for linked datasets.
type Service struct {
	sources                      *source.Store
	baseDir, dumpsDir, pythonBin string
	jobMu                        sync.Mutex
	jobs                         []*importJob
	nextID                       int
}

func New(sources *source.Store, baseDir, dumpsDir, pythonBin string) *Service {
	return &Service{
		sources: sources, baseDir: baseDir, dumpsDir: dumpsDir, pythonBin: pythonBin,
		jobs: []*importJob{}, nextID: 1,
	}
}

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

func (service *Service) runningJob() *importJob {
	for _, j := range service.jobs {
		if j.State == "running" {
			return j
		}
	}
	return nil
}

func (service *Service) addLog(j *importJob, line string) {
	service.jobMu.Lock()
	defer service.jobMu.Unlock()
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
func (service *Service) startImport(folder, file string, force bool) (*importJob, error) {
	service.jobMu.Lock()
	if r := service.runningJob(); r != nil {
		service.jobMu.Unlock()
		return nil, fmt.Errorf("đang xử lý %s, hãy đợi xong rồi thử lại", r.Folder)
	}
	j := &importJob{ID: service.nextID, Folder: folder, File: file, Started: time.Now(), State: "running", Stage: "Đang chuẩn bị", Log: []string{}}
	service.nextID++
	service.jobs = append(service.jobs, j)
	if len(service.jobs) > 20 {
		service.jobs = service.jobs[len(service.jobs)-20:]
	}
	service.jobMu.Unlock()

	args := []string{"-u", filepath.Join(service.baseDir, "importer.py"), "--dumps", service.dumpsDir, "--folder", folder}
	if force {
		args = append(args, "--force")
	}
	cmd := exec.Command(service.pythonBin, args...)
	cmd.Dir = service.baseDir
	out, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		service.jobMu.Lock()
		j.State, j.Stage, j.Finished = "error", "Không chạy được importer.py: "+err.Error(), time.Now()
		service.jobMu.Unlock()
		return j, nil
	}
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			service.addLog(j, sc.Text())
		}
		err := cmd.Wait()
		service.jobMu.Lock()
		defer service.jobMu.Unlock()
		j.Finished = time.Now()
		if err != nil {
			j.State, j.Stage = "error", "Xử lý bị lỗi, xem nhật ký bên dưới"
		} else {
			j.State, j.Stage = "ok", "Hoàn tất"
		}
		service.sources.ClearCache() // số liệu tổng quan đổi
		go service.sources.Overview(nil)
	}()
	return j, nil
}
