package catalog

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/source"
)

type catalogStageProgress struct {
	Total       int64   `json:"total"`
	Done        int64   `json:"done"`
	Ready       int64   `json:"ready"`
	Review      int64   `json:"review"`
	Errors      int64   `json:"errors"`
	Pending     int64   `json:"pending"`
	Missing     int64   `json:"missing,omitempty"`
	NoMatch     int64   `json:"no_match,omitempty"`
	Percent     float64 `json:"percent"`
	State       string  `json:"state"`
	ActivityAt  string  `json:"activity_at,omitempty"`
	Engine      string  `json:"engine,omitempty"`
	CurrentItem string  `json:"current_item,omitempty"`
	Error       string  `json:"error,omitempty"`
}

type catalogIssue struct {
	SourceID      int64    `json:"source_id"`
	Title         string   `json:"title"`
	SKU           string   `json:"sku"`
	ContentStatus string   `json:"content_status"`
	ImageStatus   string   `json:"image_status"`
	ContentError  string   `json:"content_error,omitempty"`
	ImageError    string   `json:"image_error,omitempty"`
	ReviewNotes   []string `json:"review_notes,omitempty"`
	WebsiteNote   string   `json:"website_note,omitempty"`
}

const catalogIssueFilter = `content_status IN ('review','error') OR image_status IN ('review','error','no_match','missing')
	OR ((` + publishableCatalogRow + `) AND NOT (` + websiteMetadataComplete + `))`

func recordCatalogActivity(ctx context.Context, db *catalogDatabase, task string) {
	_, _ = db.ExecContext(ctx, `INSERT INTO catalog_activity(task,updated_at) VALUES($1,$2)
		ON CONFLICT(task) DO UPDATE SET updated_at=excluded.updated_at`, db.taskKey(task), time.Now().Unix())
}

func progressPercent(done, total int64) float64 {
	if total == 0 {
		return 0
	}
	return math.Floor(float64(done)*1000/float64(total)) / 10
}

func (p *catalogStageProgress) summarize(total, activity int64) {
	p.Total = total
	p.Done = total - p.Pending
	p.Percent = progressPercent(p.Done, total)
	if activity > 0 {
		p.ActivityAt = time.Unix(activity, 0).UTC().Format(time.RFC3339)
	}
	switch {
	case total == 0:
		p.State = "empty"
	case p.Pending > 0:
		p.State = "waiting"
	case p.Ready == total:
		p.State = "complete"
	default:
		p.State = "attention"
	}
}

func (service *Service) status(w http.ResponseWriter, r *http.Request) {
	site := r.URL.Query().Get("site")
	db, err := service.open(r.Context(), site, false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	var total, publishable, websiteReady, issues, contentAt, imageAt int64
	var content, images catalogStageProgress
	var contentHeld, imageHeld bool
	err = db.QueryRowContext(r.Context(), `SELECT count(*),
		count(CASE WHEN `+publishableCatalogRow+` THEN 1 END),
		count(CASE WHEN (`+publishableCatalogRow+`) AND (`+websiteMetadataComplete+`) THEN 1 END),
		count(CASE WHEN `+catalogIssueFilter+` THEN 1 END),
		count(CASE WHEN content_status='ready' THEN 1 END),
		count(CASE WHEN content_status='review' THEN 1 END),
		count(CASE WHEN content_status='error' THEN 1 END),
		count(CASE WHEN content_status='pending' THEN 1 END),
		count(CASE WHEN image_status='ready' AND image_gallery_json IS NOT NULL THEN 1 END),
		count(CASE WHEN image_status='review' THEN 1 END),
		count(CASE WHEN image_status='error' THEN 1 END),
		count(CASE WHEN `+pendingCatalogImages+` THEN 1 END),
		count(CASE WHEN image_status='no_match' THEN 1 END),
		count(CASE WHEN image_status='missing' THEN 1 END),
		COALESCE((SELECT updated_at FROM catalog_activity WHERE task=$1),0),
		COALESCE((SELECT updated_at FROM catalog_activity WHERE task=$2),0),
		COALESCE((SELECT error FROM catalog_job_errors WHERE task=$1),''),
		COALESCE((SELECT error FROM catalog_job_errors WHERE task=$2),''),
		EXISTS(SELECT 1 FROM catalog_task_pauses WHERE task=$1),
		EXISTS(SELECT 1 FROM catalog_task_pauses WHERE task=$2)
		FROM products WHERE site=$3 AND current=1`, db.taskKey(contentTask), db.taskKey(imageTask), site).
		Scan(&total, &publishable, &websiteReady, &issues, &content.Ready, &content.Review, &content.Errors,
			&content.Pending, &images.Ready, &images.Review, &images.Errors, &images.Pending, &images.NoMatch, &images.Missing,
			&contentAt, &imageAt, &content.Error, &images.Error, &contentHeld, &imageHeld)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	content.summarize(total, contentAt)
	images.summarize(total, imageAt)
	images.Engine = catalogImageEngine
	if content.Pending > 0 && contentAt > time.Now().Add(-5*time.Minute).Unix() {
		content.State = "recent"
	}
	service.jobMu.Lock()
	contentRun := service.jobs[catalogRunKey{site, contentTask}]
	imageRun := service.jobs[catalogRunKey{site, imageTask}]
	content.applyRun(contentRun, contentHeld)
	images.applyRun(imageRun, imageHeld)
	service.jobMu.Unlock()
	done := content.Done + images.Done
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, M{
		"site": site, "total": total, "publishable": publishable, "website_ready": websiteReady, "issue_products": issues,
		"content_pending": content.Pending, "image_pending": images.Pending, "content_review": content.Review,
		"image_review_or_missing": images.Review + images.NoMatch + images.Missing,
		"content_errors":          content.Errors, "image_errors": images.Errors, "image_running": imageRun != nil, "content_running": contentRun != nil,
		"database": db.location(), "publish_view": db.publishView(),
		"progress": M{
			"content": content, "images": images,
			"overall": M{"done": done, "total": 2 * total, "percent": progressPercent(done, 2*total)},
		},
	})
}

func (p *catalogStageProgress) applyRun(run *catalogRun, held bool) {
	if run != nil {
		p.CurrentItem = run.current
		p.Error = ""
		switch {
		case run.pause.Err() != nil:
			p.State = "pausing"
		case p.CurrentItem != "":
			p.State = "running"
		default:
			p.State = "queued"
		}
	} else if p.Pending > 0 || p.Errors > 0 {
		if held {
			p.State = "paused"
		} else if p.Error != "" {
			p.State = "blocked"
		}
	}
}

func (service *Service) sites(w http.ResponseWriter, r *http.Request) {
	sites, err := service.listSites(r.Context())
	if err != nil {
		catalogFailure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, M{"sites": sites, "sources": service.sources.AvailableSites(), "dispatch_configured": configuredCatalogDispatcher() != nil})
}

func (service *Service) listSites(ctx context.Context) ([]string, error) {
	if service.postgresURL != "" {
		return service.postgresSites(ctx)
	}
	entries, err := os.ReadDir(filepath.Join(service.baseDir, "data", "catalogs"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sites := []string{}
	for _, entry := range entries {
		name := entry.Name()
		site := strings.TrimSuffix(name, ".db")
		if !entry.IsDir() && site != name && source.ValidSite(site) {
			sites = append(sites, site)
		}
	}
	return sites, nil
}

func (service *Service) issues(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	db, err := service.open(r.Context(), query.Get("site"), false)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	page := httpx.IntParam(map[string]string{"page": query.Get("page")}, "page", 1, 1, 1<<30)
	const size = 12
	rows, err := db.QueryContext(r.Context(), `SELECT source_id,original_title,sku,content_status,image_status,
		COALESCE(content_error,''), COALESCE(image_error,''), COALESCE(review_notes_json,'[]'),
		CASE WHEN (`+publishableCatalogRow+`) THEN
			CASE
				WHEN COALESCE(website_category_path_json,'[]')='[]' THEN 'Chưa xác định được danh mục website từ nguồn.'
				WHEN TRIM(sku)='' THEN 'Thiếu mã hàng từ nguồn.'
				WHEN TRIM(brand)='' THEN 'Thiếu thương hiệu từ nguồn.'
				ELSE ''
			END
			ELSE ''
		END
		FROM products WHERE site=$1 AND current=1 AND (`+catalogIssueFilter+`)
		ORDER BY id LIMIT $2 OFFSET $3`, db.site, size+1, (page-1)*size)
	if err != nil {
		catalogFailure(w, err)
		return
	}
	defer rows.Close()
	issues := []catalogIssue{}
	for rows.Next() {
		var issue catalogIssue
		var notes string
		if err := rows.Scan(&issue.SourceID, &issue.Title, &issue.SKU, &issue.ContentStatus, &issue.ImageStatus,
			&issue.ContentError, &issue.ImageError, &notes, &issue.WebsiteNote); err != nil {
			catalogFailure(w, err)
			return
		}
		_ = json.Unmarshal([]byte(notes), &issue.ReviewNotes)
		issues = append(issues, issue)
	}
	if err := rows.Err(); err != nil {
		catalogFailure(w, err)
		return
	}
	hasNext := len(issues) > size
	if hasNext {
		issues = issues[:size]
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, M{"items": issues, "page": page, "has_next": hasNext})
}
