package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"crawlviewer/internal/source"
)

const manufacturerScanWorkers = manufacturerSearchConcurrency

type manufacturerScan struct {
	db         *sql.DB
	store      *source.Store
	mu         sync.Mutex
	activeSite string
	cancel     context.CancelFunc
	current    map[int64]string
	resets     map[string]time.Time
	lookup     func(context.Context, source.M, bool) manufacturerScanResult
}

type manufacturerScanJob struct {
	Site      string   `json:"site"`
	Status    string   `json:"status"`
	Mode      string   `json:"mode"`
	PassKind  string   `json:"pass_kind"`
	Message   string   `json:"message,omitempty"`
	Total     int64    `json:"total"`
	Done      int64    `json:"done"`
	Verified  int64    `json:"verified"`
	Found     int64    `json:"found"`
	Attached  int64    `json:"attached"`
	Documents int64    `json:"documents_only"`
	Unchecked int64    `json:"pages_pending"`
	Missing   int64    `json:"missing"`
	Retry     int64    `json:"retry"`
	PassDone  int64    `json:"pass_done"`
	Current   []string `json:"current,omitempty"`
	Revision  int64    `json:"-"`
	Cursor    int64    `json:"-"`
	Pass      int64    `json:"-"`
}

type manufacturerScanResult struct {
	ID                  int64              `json:"id"`
	URL                 string             `json:"url"`
	Title               string             `json:"title"`
	Brand               string             `json:"brand,omitempty"`
	Model               string             `json:"model,omitempty"`
	Query               string             `json:"query,omitempty"`
	SearchProvider      string             `json:"search_provider,omitempty"`
	CollectionVersion   int                `json:"collection_version,omitempty"`
	Image               string             `json:"image,omitempty"`
	State               string             `json:"state"`
	Issue               string             `json:"issue,omitempty"`
	Sources             []manufacturerLink `json:"sources,omitempty"`
	Documents           []manufacturerLink `json:"documents,omitempty"`
	References          []manufacturerLink `json:"manufacturer_references"`
	providerUnavailable bool
	replacedAttachment  bool
	candidates          []manufacturerLink
	pages               []manufacturerPage
}

func openManufacturerScan(store *source.Store, dataDir string) (*manufacturerScan, error) {
	if err := os.MkdirAll(dataDir, 0750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", filepath.Join(dataDir, "manufacturer.db")+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS manufacturer_scan_jobs (
			site TEXT PRIMARY KEY, revision INTEGER NOT NULL, status TEXT NOT NULL, mode TEXT NOT NULL,
			pass_kind TEXT NOT NULL, pass INTEGER NOT NULL, cursor INTEGER NOT NULL DEFAULT 0,
			total INTEGER NOT NULL, message TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS manufacturer_scan_results (
			site TEXT NOT NULL, revision INTEGER NOT NULL, item_id INTEGER NOT NULL, state TEXT NOT NULL,
			pass INTEGER NOT NULL, payload TEXT NOT NULL, manufacturer_references_json TEXT NOT NULL DEFAULT '[]',
			PRIMARY KEY(site, revision, item_id)
		);
		CREATE INDEX IF NOT EXISTS manufacturer_scan_result_state
			ON manufacturer_scan_results(site, revision, state, item_id);
		UPDATE manufacturer_scan_jobs SET status = 'paused'
			WHERE status IN ('running', 'stopping');
	`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateManufacturerReferences(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := queueUnfilteredManufacturerResults(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := queueUncheckedManufacturerPages(db); err != nil {
		db.Close()
		return nil, err
	}
	return &manufacturerScan{db: db, store: store}, nil
}

func (scan *manufacturerScan) state(site string) (manufacturerScanJob, error) {
	idle := manufacturerScanJob{Site: site, Status: "idle", Mode: "fast", PassKind: "all"}
	job := idle
	err := scan.db.QueryRow(`SELECT revision,status,mode,pass_kind,pass,cursor,total,message
		FROM manufacturer_scan_jobs WHERE site=?`, site).
		Scan(&job.Revision, &job.Status, &job.Mode, &job.PassKind, &job.Pass, &job.Cursor, &job.Total, &job.Message)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return job, err
	}
	if job.Status != "running" && job.Status != "stopping" {
		_, revision, exists := scan.store.Path(site)
		if !exists {
			return idle, nil
		}
		if current := revision.UnixNano(); job.Revision != current {
			job = idle
			job.Revision = current
		}
	}
	err = scan.db.QueryRow(`SELECT count(*),coalesce(sum(state='verified'),0),coalesce(sum(state IN ('collected','verified')),0),
		coalesce(sum(state='attached'),0),coalesce(sum(state='documents'),0),coalesce(sum(state='page_pending'),0),
		coalesce(sum(state='missing'),0),coalesce(sum(state='retry'),0),coalesce(sum(pass=?),0)
		FROM manufacturer_scan_results WHERE site=? AND revision=?`, job.Pass, site, job.Revision).
		Scan(&job.Done, &job.Verified, &job.Found, &job.Attached, &job.Documents, &job.Unchecked, &job.Missing, &job.Retry, &job.PassDone)
	scan.mu.Lock()
	if scan.activeSite == site && (job.Status == "running" || job.Status == "stopping") {
		for _, title := range scan.current {
			job.Current = append(job.Current, title)
		}
	}
	scan.mu.Unlock()
	return job, err
}

func (scan *manufacturerScan) start(site, action, mode string) error {
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if scan.activeSite != "" {
		return errors.New("Đang có lượt quét hoạt động. Hãy chờ hoặc tạm dừng lượt đó.")
	}
	db, revision, err := scan.store.Open(site)
	if err != nil {
		return err
	}
	var total int64
	if err := db.QueryRow(`SELECT count(*) FROM content WHERE kind='product' AND coalesce(url,'')<>''`).Scan(&total); err != nil {
		return err
	}
	if action == "retry" {
		var pending int64
		if err := scan.db.QueryRow(`SELECT count(*) FROM manufacturer_scan_results
			WHERE site=? AND revision=? AND state IN `+manufacturerRetryStates, site, revision.UnixNano()).Scan(&pending); err != nil {
			return err
		}
		if pending == 0 {
			return errors.New("Chưa có sản phẩm cần tìm lại.")
		}
	}
	kind := "all"
	if action == "retry" {
		kind = "retry"
	}
	if _, err := scan.db.Exec(`INSERT INTO manufacturer_scan_jobs(site,revision,status,mode,pass_kind,pass,total)
		VALUES (?,?,'running',?,?,1,?)
		ON CONFLICT(site) DO UPDATE SET
		  cursor=CASE WHEN revision=excluded.revision AND status='paused' AND pass_kind=excluded.pass_kind THEN cursor ELSE 0 END,
		  pass=CASE WHEN revision=excluded.revision AND status='paused' AND pass_kind=excluded.pass_kind THEN pass ELSE pass+1 END,
		  revision=excluded.revision,status='running',mode=excluded.mode,pass_kind=excluded.pass_kind,total=excluded.total,message=''`,
		site, revision.UnixNano(), mode, kind, total); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	scan.activeSite, scan.cancel, scan.current = site, cancel, make(map[int64]string)
	go scan.run(ctx, site, db)
	return nil
}

func (scan *manufacturerScan) pause(site string) error {
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if scan.activeSite != site || scan.cancel == nil {
		return nil
	}
	if _, err := scan.db.Exec(`UPDATE manufacturer_scan_jobs SET status='stopping' WHERE site=? AND status='running'`, site); err != nil {
		return err
	}
	scan.cancel()
	return nil
}

func (scan *manufacturerScan) run(ctx context.Context, site string, db *sql.DB) {
	job, err := scan.state(site)
	if err == nil {
		err = scan.scanProducts(ctx, db, job)
	}
	status, message := "done", ""
	if err != nil {
		status = "paused"
		if !errors.Is(err, context.Canceled) {
			message = err.Error()
		}
	}
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if ctx.Err() != nil {
		status = "paused"
	}
	if _, err := scan.db.Exec(`UPDATE manufacturer_scan_jobs SET status=?,message=? WHERE site=?`, status, message, site); err != nil {
		log.Printf("manufacturer scan %s: %v", site, err)
	}
	scan.cancel()
	scan.activeSite, scan.cancel, scan.current = "", nil, nil
}

type manufacturerScanItem struct {
	ID    int64
	URL   string
	Title string
	Brand string
	Model string
	Image string
}

func (scan *manufacturerScan) scanProducts(ctx context.Context, db *sql.DB, job manufacturerScanJob) error {
	resolve := scan.lookup
	if resolve == nil {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		resolver := scan.newCrawlResolver(ctx)
		resolver.batch = true
		resolve = resolver.crawl
	}
	return scan.scanFastProducts(ctx, db, job, resolve)
}

func (scan *manufacturerScan) nextItems(ctx context.Context, db *sql.DB, job manufacturerScanJob, window int) ([]manufacturerScanItem, int64, error) {
	if job.PassKind == "retry" {
		return scan.nextRetryItems(ctx, job, window)
	}
	rows, err := db.QueryContext(ctx, `SELECT id,url,coalesce(title,''),coalesce(brand,''),coalesce(sku,''),coalesce(image,'')
		FROM content WHERE kind='product' AND coalesce(url,'')<>'' AND id>? ORDER BY id LIMIT ?`, job.Cursor, max(24, window))
	if err != nil {
		return nil, job.Cursor, err
	}
	var candidates []manufacturerScanItem
	for rows.Next() {
		var item manufacturerScanItem
		if err := rows.Scan(&item.ID, &item.URL, &item.Title, &item.Brand, &item.Model, &item.Image); err != nil {
			rows.Close()
			return nil, job.Cursor, err
		}
		candidates = append(candidates, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(candidates) == 0 {
		return nil, job.Cursor, err
	}
	saved, err := scan.db.QueryContext(ctx, `SELECT item_id FROM manufacturer_scan_results
		WHERE site=? AND revision=? AND item_id>? AND item_id<=?`, job.Site, job.Revision, job.Cursor, candidates[len(candidates)-1].ID)
	if err != nil {
		return nil, job.Cursor, err
	}
	previous := make(map[int64]bool)
	for saved.Next() {
		var id int64
		if err := saved.Scan(&id); err != nil {
			saved.Close()
			return nil, job.Cursor, err
		}
		previous[id] = true
	}
	err = saved.Err()
	saved.Close()
	if err != nil {
		return nil, job.Cursor, err
	}
	var selected []manufacturerScanItem
	end := job.Cursor
	for _, item := range candidates {
		end = item.ID
		if previous[item.ID] {
			continue
		}
		selected = append(selected, item)
		if len(selected) == window {
			break
		}
	}
	return selected, end, nil
}

func (scan *manufacturerScan) nextRetryItems(ctx context.Context, job manufacturerScanJob, window int) ([]manufacturerScanItem, int64, error) {
	rows, err := scan.db.QueryContext(ctx, `SELECT item_id,payload FROM manufacturer_scan_results
		WHERE site=? AND revision=? AND item_id>? AND state IN `+manufacturerRetryStates+` AND pass<>?
		ORDER BY item_id LIMIT ?`, job.Site, job.Revision, job.Cursor, job.Pass, window)
	if err != nil {
		return nil, job.Cursor, err
	}
	defer rows.Close()
	var items []manufacturerScanItem
	end := job.Cursor
	for rows.Next() {
		var payload string
		if err := rows.Scan(&end, &payload); err != nil {
			return nil, job.Cursor, err
		}
		saved, err := decodeManufacturerScanResult(payload, "[]")
		if err != nil {
			return nil, job.Cursor, err
		}
		items = append(items, manufacturerScanItem{ID: end, URL: saved.URL, Title: saved.Title, Brand: saved.Brand, Model: saved.Model, Image: saved.Image})
	}
	return items, end, rows.Err()
}

func (scan *manufacturerScan) scanFastProducts(ctx context.Context, db *sql.DB, job manufacturerScanJob,
	resolve func(context.Context, source.M, bool) manufacturerScanResult) error {
	type completion struct {
		id     int64
		result manufacturerScanResult
		err    error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan completion, manufacturerScanWorkers)
	active := make(map[int64]struct{}, manufacturerScanWorkers)
	readAhead := job
	var queued []manufacturerScanItem
	var runErr error
	var exhausted bool
	completedSinceCheckpoint, outages := 0, 0
	for {
		for runErr == nil && ctx.Err() == nil && len(active) < manufacturerScanWorkers {
			if len(queued) == 0 {
				if exhausted {
					break
				}
				items, end, err := scan.nextItems(ctx, db, readAhead, 64)
				if err != nil {
					runErr = err
					cancel()
					break
				}
				exhausted = end == readAhead.Cursor
				readAhead.Cursor, queued = end, items
				continue
			}
			item := queued[0]
			queued = queued[1:]
			active[item.ID] = struct{}{}
			scan.trackCurrent(item, true)
			// Worker writes its own result before releasing the checkpoint barrier.
			go func(item manufacturerScanItem, snapshot manufacturerScanJob) {
				result, err := scan.processProduct(ctx, snapshot, item, resolve)
				scan.trackCurrent(item, false)
				finished <- completion{item.ID, result, err}
			}(item, job)
		}
		if len(active) == 0 {
			if runErr != nil {
				return runErr
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			_, err := scan.db.ExecContext(ctx, `UPDATE manufacturer_scan_jobs SET cursor=? WHERE site=?`, readAhead.Cursor, job.Site)
			return err
		}
		item := <-finished
		delete(active, item.id)
		if runErr != nil {
			continue
		}
		if item.err != nil {
			runErr = item.err
			cancel()
			continue
		}
		if item.result.providerUnavailable {
			outages++
		} else {
			outages = 0
		}
		if outages >= 6 {
			runErr = errors.New("Dịch vụ tìm kiếm đang gián đoạn. Lượt quét đã lưu tiến độ.")
			cancel()
			continue
		}
		completedSinceCheckpoint++
		if completedSinceCheckpoint >= 24 && ctx.Err() == nil {
			cursor := readAhead.Cursor
			if len(queued) > 0 {
				cursor = min(cursor, queued[0].ID-1)
			}
			for id := range active {
				cursor = min(cursor, id-1)
			}
			if cursor > job.Cursor {
				if _, err := scan.db.ExecContext(ctx, `UPDATE manufacturer_scan_jobs SET cursor=? WHERE site=?`, cursor, job.Site); err != nil {
					runErr = err
					cancel()
					continue
				}
				job.Cursor = cursor
			}
			completedSinceCheckpoint = 0
		}
	}
}

func (scan *manufacturerScan) trackCurrent(item manufacturerScanItem, active bool) {
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if active {
		scan.current[item.ID] = item.Title
	} else {
		delete(scan.current, item.ID)
	}
}

func (scan *manufacturerScan) processProduct(ctx context.Context, job manufacturerScanJob, item manufacturerScanItem,
	resolve func(context.Context, source.M, bool) manufacturerScanResult) (manufacturerScanResult, error) {
	record, readErr := scan.store.Item(map[string]string{"site": job.Site, "id": strconv.FormatInt(item.ID, 10)})
	if record != nil && (record["url"] != item.URL || record["kind"] != "product") {
		return manufacturerScanResult{}, errors.New("Dữ liệu sản phẩm đã thay đổi. Hãy mở lại lượt quét.")
	}
	var result manufacturerScanResult
	var previous manufacturerScanResult
	if readErr != nil {
		result = manufacturerScanResult{State: "retry", Issue: "Không đọc được dữ liệu gốc của sản phẩm."}
	} else {
		retry := job.PassKind == "retry"
		if retry {
			var err error
			previous, err = scan.savedResult(ctx, job.Site, job.Revision, item.ID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return result, err
			}
			if previous.State == "page_pending" {
				record["manufacturer_retry_pages"] = slices.DeleteFunc(slices.Clone(previous.Sources),
					func(link manufacturerLink) bool { return link.Origin == "search" })
			}
		}
		result = resolve(ctx, record, retry)
	}
	result.Documents = mergeManufacturerLinks(result.Documents, previous.Documents)
	if previous.State == "page_pending" {
		for _, link := range previous.Sources {
			if link.Origin == "search" {
				result.Sources = mergeManufacturerLinks(result.Sources, []manufacturerLink{link})
			}
		}
		if len(result.Sources) > 0 && result.State != "collected" && result.State != "verified" {
			result.State, result.Issue = "page_pending", manufacturerSearchLinksSaved
		}
	}
	result.requirePage()
	if len(result.Sources) == 0 && len(result.Documents) > 0 && result.State != "attached" && result.State != "documents" {
		result.State = "documents"
		if previous.State == "attached" {
			result.State = "attached"
		}
	}
	result.ID, result.URL, result.Title, result.Image = item.ID, item.URL, item.Title, item.Image
	if result.Brand == "" {
		result.Brand = item.Brand
	}
	if result.Model == "" {
		result.Model = item.Model
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if _, revision, exists := scan.store.Path(job.Site); !exists || revision.UnixNano() != job.Revision {
		return result, errors.New("Danh mục đã cập nhật trong khi quét. Hãy bắt đầu lại ở dữ liệu mới.")
	}
	payload, references, err := encodeManufacturerScanResult(result)
	if err != nil {
		return result, err
	}
	_, err = scan.db.ExecContext(ctx, `INSERT INTO manufacturer_scan_results (site,revision,item_id,state,pass,payload,manufacturer_references_json)
		VALUES (?,?,?,?,?,?,?) ON CONFLICT(site,revision,item_id) DO UPDATE SET
		state=excluded.state,pass=excluded.pass,payload=excluded.payload,
		manufacturer_references_json=CASE WHEN excluded.state IN ('collected','verified','attached','documents','page_pending')
			THEN excluded.manufacturer_references_json ELSE manufacturer_scan_results.manufacturer_references_json END
		WHERE manufacturer_scan_results.state IN `+manufacturerRetryStates,
		job.Site, job.Revision, item.ID, result.State, job.Pass, payload, references)
	if err != nil {
		err = fmt.Errorf("Không lưu được kết quả tra cứu: %w", err)
	}
	return result, err
}
