package server

import (
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"crawlviewer/internal/httpx"
	"crawlviewer/internal/source"
)

func (scan *manufacturerScan) register(mux *http.ServeMux, isAdmin func(*http.Request) bool) {
	mux.HandleFunc("/api/manufacturer/batch", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !isAdmin(r) {
			httpx.WriteJSON(w, http.StatusForbidden, source.M{"error": "Cần quyền quản trị."})
			return
		}
		site := r.URL.Query().Get("site")
		if r.Method == http.MethodGet && site == "" {
			httpx.WriteJSON(w, http.StatusOK, source.M{"sites": scan.store.AvailableSites()})
			return
		}
		if !source.ValidSite(site) {
			httpx.WriteJSON(w, http.StatusBadRequest, source.M{"error": "Website không hợp lệ."})
			return
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Has("results") || r.URL.Query().Has("dump") {
				scan.serveResults(w, r, site)
				return
			}
		case http.MethodPost:
			if err := scan.applyAction(r, site); err != nil {
				httpx.WriteJSON(w, http.StatusConflict, source.M{"error": err.Error()})
				return
			}
		default:
			w.Header().Set("Allow", "GET, POST")
			httpx.WriteJSON(w, http.StatusMethodNotAllowed, source.M{"error": "Phương thức không hỗ trợ."})
			return
		}
		job, err := scan.state(site)
		if err == nil && job.Status == "idle" {
			var db *sql.DB
			db, _, err = scan.store.Open(site)
			if err == nil {
				err = db.QueryRowContext(r.Context(), `SELECT count(*) FROM content WHERE kind='product' AND coalesce(url,'')<>''`).Scan(&job.Total)
			}
		}
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không đọc được tiến độ quét."})
			return
		}
		httpx.WriteJSON(w, http.StatusOK, job)
	})
}

func (scan *manufacturerScan) applyAction(r *http.Request, site string) error {
	var input struct {
		Action string `json:"action"`
		Mode   string `json:"mode"`
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") ||
		json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2048)).Decode(&input) != nil {
		return errors.New("Yêu cầu không hợp lệ.")
	}
	switch input.Action {
	case "start", "retry":
		if input.Mode == "" {
			input.Mode = "fast"
		}
		if input.Mode != "fast" && input.Mode != "strict" {
			return errors.New("Chế độ quét không hợp lệ.")
		}
		return scan.start(site, input.Action, "fast")
	case "pause":
		return scan.pause(site)
	case "reset":
		return scan.reset(site)
	default:
		return errors.New("Thao tác không hợp lệ.")
	}
}

func (scan *manufacturerScan) reset(site string) error {
	scan.mu.Lock()
	defer scan.mu.Unlock()
	if scan.activeSite != "" {
		return errors.New("Hãy tạm dừng lượt quét đang chạy trước khi xóa.")
	}
	tx, err := scan.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM manufacturer_scan_results WHERE site=?`, site); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM manufacturer_scan_jobs WHERE site=?`, site); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if scan.resets == nil {
		scan.resets = make(map[string]time.Time)
	}
	scan.resets[site] = time.Now()
	if _, err := scan.db.Exec(`VACUUM`); err == nil {
		_, _ = scan.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	return nil
}

func (scan *manufacturerScan) serveResults(w http.ResponseWriter, r *http.Request, site string) {
	query := r.URL.Query()
	var revision int64
	if _, current, exists := scan.store.Path(site); exists {
		revision = current.UnixNano()
	}
	if query.Has("dump") {
		scan.downloadResults(w, r, site, revision)
		return
	}
	before, _ := strconv.ParseInt(query.Get("before"), 10, 64)
	filter := query.Get("filter")
	if !strings.Contains("|found|collected|verified|attached|documents|page_pending|missing|retry|", "|"+filter+"|") {
		filter = ""
	}
	const pageSize = 30
	sql := `SELECT payload, manufacturer_references_json FROM manufacturer_scan_results WHERE site=? AND revision=?`
	args := []any{site, revision}
	if filter == "found" {
		sql += ` AND state IN ('collected','verified')`
	} else if filter != "" {
		sql += ` AND state=?`
		args = append(args, filter)
	}
	if before > 0 {
		sql += ` AND item_id<?`
		args = append(args, before)
	}
	rows, err := scan.db.QueryContext(r.Context(), sql+` ORDER BY item_id DESC LIMIT ?`, append(args, pageSize+1)...)
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không đọc được kết quả quét."})
		return
	}
	defer rows.Close()
	items := make([]manufacturerScanResult, 0, pageSize+1)
	for rows.Next() {
		row, err := readManufacturerResultRow(rows)
		if err != nil {
			httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không đọc được kết quả quét."})
			return
		}
		items = append(items, row)
	}
	if rows.Err() != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không đọc được kết quả quét."})
		return
	}
	var next int64
	if len(items) > pageSize {
		items = items[:pageSize]
		next = items[len(items)-1].ID
	}
	httpx.WriteJSON(w, http.StatusOK, source.M{"items": items, "next": next})
}

func (scan *manufacturerScan) downloadResults(w http.ResponseWriter, r *http.Request, site string, revision int64) {
	file, err := os.CreateTemp("", "mip-manufacturer-*.dump.sql.gz")
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không xuất được dữ liệu tra cứu."})
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	compressed := gzip.NewWriter(file)
	writeErr := scan.writeManufacturerDump(r.Context(), compressed, site, revision)
	err = errors.Join(writeErr, compressed.Close())
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		httpx.WriteJSON(w, http.StatusInternalServerError, source.M{"error": "Không xuất được dữ liệu tra cứu."})
		return
	}
	filename := "nguon-hang-" + site + ".dump.sql.gz"
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	http.ServeContent(w, r, filename, time.Time{}, file)
}

var manufacturerCopyEscaper = strings.NewReplacer("\\", "\\\\", "\t", "\\t", "\n", "\\n", "\r", "\\r")

func (scan *manufacturerScan) writeManufacturerDump(ctx context.Context, out io.Writer, site string, revision int64) error {
	rows, err := scan.db.QueryContext(ctx, `SELECT payload, manufacturer_references_json FROM manufacturer_scan_results
		WHERE site=? AND revision=? ORDER BY item_id`, site, revision)
	if err != nil {
		return err
	}
	defer rows.Close()
	const header = `BEGIN;
CREATE TABLE public.manufacturer_scan_results (
    site text NOT NULL,
    source_revision bigint NOT NULL,
    item_id bigint NOT NULL,
    state text NOT NULL,
    payload jsonb NOT NULL,
    manufacturer_references jsonb NOT NULL,
    PRIMARY KEY (site, source_revision, item_id)
);
COPY public.manufacturer_scan_results (site, source_revision, item_id, state, payload, manufacturer_references) FROM stdin;
`
	if _, err := io.WriteString(out, header); err != nil {
		return err
	}
	for rows.Next() {
		item, err := readManufacturerResultRow(rows)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(item)
		if err != nil {
			return err
		}
		references, err := json.Marshal(item.References)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "%s\t%d\t%d\t%s\t%s\t%s\n",
			manufacturerCopyEscaper.Replace(site), revision, item.ID,
			manufacturerCopyEscaper.Replace(item.State), manufacturerCopyEscaper.Replace(string(payload)),
			manufacturerCopyEscaper.Replace(string(references))); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(out, "\\.\nCOMMIT;\n")
	return err
}

func (scan *manufacturerScan) attach(item source.M) {
	item["manufacturer_references"] = []manufacturerLink{}
	site, _ := item["site"].(string)
	id, _ := item["id"].(int64)
	if !source.ValidSite(site) || id <= 0 {
		return
	}
	_, revision, exists := scan.store.Path(site)
	if !exists {
		return
	}
	if saved, err := scan.savedResult(context.Background(), site, revision.UnixNano(), id); err == nil {
		item["manufacturer_references"] = saved.References
		item["manufacturer_scan_reference"] = saved
	}
}

const savedManufacturerResult = `SELECT payload, manufacturer_references_json FROM manufacturer_scan_results
	WHERE site=? AND revision=? AND item_id=? AND state IN ('collected','verified','attached','documents','page_pending')`

func (scan *manufacturerScan) savedResult(ctx context.Context, site string, revision, id int64) (manufacturerScanResult, error) {
	return readManufacturerResultRow(scan.db.QueryRowContext(ctx, savedManufacturerResult, site, revision, id))
}

func readManufacturerResultRow(row interface{ Scan(dest ...any) error }) (manufacturerScanResult, error) {
	var payload, references string
	if err := row.Scan(&payload, &references); err != nil {
		return manufacturerScanResult{}, err
	}
	return decodeManufacturerScanResult(payload, references)
}
