// Website xem dữ liệu crawl: một file chạy duy nhất (giao diện được nhúng sẵn).
//
//	go build -tags sqlite_fts5 -o crawl-viewer .   (xem build.sh)
//	./crawl-viewer                    # http://localhost:8765
//	./crawl-viewer -host 0.0.0.0      # cho máy khác trong mạng LAN truy cập
package main

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	_ "github.com/mattn/go-sqlite3"
)

//go:embed static
var staticFS embed.FS

var (
	dumpsDir   string
	mediaRe    = regexp.MustCompile(`(?i)^/media/([\w.\-]+)/images/(.+\.(jpe?g|png|gif|webp|svg|bmp))$`)
	baseDir    string
	sitesDir   string
	groupsFile string
	siteNameRe = regexp.MustCompile(`^[\w.\-]+$`)
)

const listCols = `c.id, c.url, c.title, c.sku, c.brand, c.category, c.price, c.currency, c.price_raw, c.image, c.kind, c.n_images, c.n_tables, c.n_docs, c.crawled_at, c.removed_at, c.lang, c.issues, c.dup_of, c.dup_reason, c.clean_len, c.n_specs, c.visible`

type M = map[string]any

type notFound struct{ msg string }

func (e notFound) Error() string { return e.msg }

/* ---------------- kết nối & cache ---------------- */

type siteConn struct {
	db    *sql.DB
	mtime time.Time
}

var (
	connMu  sync.Mutex
	conns   = map[string]*siteConn{}
	cache   sync.Map // string -> any
	nCache  int64
	cacheMu sync.Mutex
)

func sitePath(site string) (string, time.Time, bool) {
	if !siteNameRe.MatchString(site) {
		return "", time.Time{}, false
	}
	p := filepath.Join(sitesDir, site+".db")
	st, err := os.Stat(p)
	if err != nil {
		return "", time.Time{}, false
	}
	return p, st.ModTime(), true
}

func conn(site string) (*sql.DB, time.Time, error) {
	p, mt, ok := sitePath(site)
	if !ok {
		return nil, mt, notFound{"Chưa có dữ liệu cho " + site}
	}
	connMu.Lock()
	defer connMu.Unlock()
	if c, ok := conns[site]; ok && c.mtime.Equal(mt) {
		return c.db, mt, nil
	} else if ok {
		c.db.Close()
	}
	db, err := sql.Open("sqlite3", "file:"+p+"?mode=ro&_query_only=1&cache=private")
	if err != nil {
		return nil, mt, err
	}
	db.SetMaxOpenConns(8)
	conns[site] = &siteConn{db, mt}
	return db, mt, nil
}

func cached[T any](key string, fn func() (T, error)) (T, error) {
	if v, ok := cache.Load(key); ok {
		return v.(T), nil
	}
	v, err := fn()
	if err != nil {
		return v, err
	}
	cacheMu.Lock()
	nCache++
	if nCache > 5000 {
		cache.Range(func(k, _ any) bool { cache.Delete(k); return true })
		nCache = 0
	}
	cacheMu.Unlock()
	cache.Store(key, v)
	return v, nil
}

func availableSites() []string {
	files, _ := filepath.Glob(filepath.Join(sitesDir, "*.db"))
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".db"))
	}
	sort.Strings(out)
	return out
}

func siteMeta(site string) (M, error) {
	db, mt, err := conn(site)
	if err != nil {
		return nil, err
	}
	return cached(fmt.Sprintf("meta|%s|%d", site, mt.UnixNano()), func() (M, error) {
		rows, err := db.Query(`SELECT key, value FROM meta`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := M{}
		for rows.Next() {
			var k, v string
			rows.Scan(&k, &v)
			var x any
			json.Unmarshal([]byte(v), &x)
			m[k] = x
		}
		return m, rows.Err()
	})
}

func num(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	}
	return 0
}

/* ---------------- nhóm ngành ---------------- */

type Member struct {
	Unit   string  `json:"unit"`
	URL    string  `json:"url"`
	Site   *string `json:"site"`
	Filter string  `json:"filter,omitempty"`
	Note   string  `json:"note,omitempty"`
}
type Group struct {
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}

// Label = tên hiển thị tự đặt cho website chưa xếp nhóm (mục "labels" trong groups.json).
type Label struct {
	Unit string `json:"unit,omitempty"`
	URL  string `json:"url,omitempty"`
}

func loadLabels() map[string]Label {
	out := map[string]Label{}
	if b, err := os.ReadFile(groupsFile); err == nil {
		var g struct{ Labels map[string]Label }
		if json.Unmarshal(b, &g) == nil && g.Labels != nil {
			out = g.Labels
		}
	}
	return out
}

func loadGroups() ([]Group, error) {
	b, err := os.ReadFile(groupsFile)
	if err != nil {
		return nil, err
	}
	var g struct{ Groups []Group }
	return g.Groups, json.Unmarshal(b, &g)
}

func (m Member) site() string {
	if m.Site == nil {
		return ""
	}
	return *m.Site
}

type target struct{ site, filter, label string }

func resolveScope(scope string) ([]target, error) {
	have := map[string]bool{}
	all := availableSites()
	for _, s := range all {
		have[s] = true
	}
	groups, err := loadGroups()
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasPrefix(scope, "site:"):
		s := scope[5:]
		if have[s] {
			return []target{{s, "", s}}, nil
		}
		return nil, nil
	case strings.HasPrefix(scope, "member:"):
		var gi, mi int
		if _, err := fmt.Sscanf(scope, "member:%d:%d", &gi, &mi); err != nil || gi >= len(groups) || mi >= len(groups[gi].Members) {
			return nil, errors.New("phạm vi không hợp lệ")
		}
		m := groups[gi].Members[mi]
		if have[m.site()] {
			return []target{{m.site(), m.Filter, m.Unit}}, nil
		}
		return nil, nil
	case strings.HasPrefix(scope, "group:"):
		gi, err := strconv.Atoi(scope[6:])
		if err != nil || gi >= len(groups) {
			return nil, errors.New("phạm vi không hợp lệ")
		}
		var out []target
		seen, full := map[string]bool{}, map[string]bool{}
		for _, m := range groups[gi].Members {
			k := m.site() + "|" + m.Filter
			if have[m.site()] && !seen[k] {
				seen[k] = true
				out = append(out, target{m.site(), m.Filter, m.Unit})
				if m.Filter == "" {
					full[m.site()] = true
				}
			}
		}
		res := out[:0]
		for _, t := range out {
			if !(t.filter != "" && full[t.site]) {
				res = append(res, t)
			}
		}
		return res, nil
	case scope == "ungrouped":
		grouped := map[string]bool{}
		for _, g := range groups {
			for _, m := range g.Members {
				grouped[m.site()] = true
			}
		}
		var out []target
		for _, s := range all {
			if !grouped[s] {
				out = append(out, target{s, "", s})
			}
		}
		return out, nil
	}
	var out []target
	for _, s := range all {
		out = append(out, target{s, "", s})
	}
	return out, nil
}

/* ---------------- truy vấn danh sách ---------------- */

var wordRe = regexp.MustCompile(`[^\s"]+`)

func ftsExpr(q string) string {
	words := wordRe.FindAllString(q, -1)
	var parts []string
	for i, w := range words {
		toks := strings.FieldsFunc(w, func(r rune) bool { return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') })
		if len(toks) == 0 {
			continue
		}
		p := `"` + strings.Join(toks, " ") + `"`
		if i == len(words)-1 {
			p += "*"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, " ")
}

type query struct {
	from, where string
	args        []any
	hasFTS      bool
}

func buildWhere(filter string, p map[string]string) query {
	q := strings.TrimSpace(p["q"])
	var conds, match []string
	var args []any
	if filter != "" {
		match = append(match, "("+filter+")")
	}
	if strings.HasPrefix(q, "http://") || strings.HasPrefix(q, "https://") {
		conds = append(conds, "c.url LIKE ?")
		args = append(args, strings.TrimRight(q, "/")+"%")
	} else if e := ftsExpr(q); e != "" {
		match = append(match, "("+e+")")
	}
	from := "content c"
	if len(match) > 0 {
		from = "fts CROSS JOIN content c ON c.id = fts.rowid"
		conds = append([]string{"fts MATCH ?"}, conds...)
		args = append([]any{strings.Join(match, " AND ")}, args...)
	}
	if p["dup"] != "1" {
		conds = append(conds, "c.visible = 1")
	}
	if k := p["kind"]; k == "product" || k == "page" || k == "listing" || k == "junk" {
		conds = append(conds, "c.kind = ?")
		args = append(args, k)
	}
	if v := p["lang"]; v != "" {
		conds = append(conds, "c.lang = ?")
		args = append(args, v)
	}
	if v := p["issue"]; v != "" {
		conds = append(conds, "c.issues LIKE ?")
		args = append(args, "%"+v+"%")
	}
	if p["onlydup"] == "1" {
		conds = append(conds, "c.dup_of IS NOT NULL")
	}
	if v := p["category"]; v != "" {
		conds = append(conds, "c.category = ?")
		args = append(args, v)
	}
	if v := p["catp"]; v != "" { // cả nhánh: chính danh mục đó và mọi danh mục con "v › …"
		conds = append(conds, "(c.category = ? OR (c.category >= ? AND c.category < ?))")
		args = append(args, v, v+" › ", v+" ›!")
	}
	if v := p["brand"]; v != "" {
		conds = append(conds, "c.brand = ?")
		args = append(args, v)
	}
	if p["img"] == "1" {
		conds = append(conds, "c.image IS NOT NULL")
	}
	if p["price"] == "1" || p["sort"] == "price_asc" || p["sort"] == "price_desc" {
		conds = append(conds, "c.price IS NOT NULL")
	}
	if p["specs"] == "1" {
		conds = append(conds, "c.n_tables > 0")
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	return query{from, where, args, len(match) > 0}
}

func countTarget(t target, p map[string]string) (int64, error) {
	q := buildWhere(t.filter, p)
	if q.where == "" {
		m, err := siteMeta(t.site)
		if err != nil {
			return 0, err
		}
		return num(m["n_content"]), nil
	}
	db, mt, err := conn(t.site)
	if err != nil {
		return 0, err
	}
	key := fmt.Sprintf("count|%s|%d|%s|%s|%v", t.site, mt.UnixNano(), q.from, q.where, q.args)
	return cached(key, func() (int64, error) {
		var n int64
		err := db.QueryRow("SELECT count(*) FROM "+q.from+q.where, q.args...).Scan(&n)
		return n, err
	})
}

var sorts = map[string]string{
	"price_asc":  "c.price ASC",
	"price_desc": "c.price DESC",
	"title":      "c.title COLLATE NOCASE",
	"new":        "c.crawled_at DESC",
}

func scanRows(rows *sql.Rows) ([]M, error) {
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []M
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := M{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok && c != "blob" && c != "clean" {
				m[c] = string(b)
			} else {
				m[c] = vals[i]
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func fetchTarget(t target, p map[string]string, offset, limit, total int64) ([]M, error) {
	q := buildWhere(t.filter, p)
	order, ok := sorts[p["sort"]]
	if !ok {
		order = "c.id"
		if q.hasFTS && p["q"] != "" && total < 60000 {
			order = "fts.rank"
		}
	}
	db, _, err := conn(t.site)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT "+listCols+" FROM "+q.from+q.where+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(q.args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	items, err := scanRows(rows)
	for _, it := range items {
		it["site"] = t.site
	}
	return items, err
}

/* ---------------- API ---------------- */

func intParam(p map[string]string, k string, def, lo, hi int64) int64 {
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

func apiItems(p map[string]string) (any, error) {
	scope := p["scope"]
	if scope == "" {
		scope = "all"
	}
	targets, err := resolveScope(scope)
	if err != nil {
		return nil, err
	}
	page := intParam(p, "page", 1, 1, 1<<40)
	per := intParam(p, "per", 48, 1, 200)

	counts := make([]int64, len(targets))
	var wg sync.WaitGroup
	errs := make([]error, len(targets))
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t target) {
			defer wg.Done()
			counts[i], errs[i] = countTarget(t, p)
		}(i, t)
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	var total int64
	bySite := []M{}
	for i, t := range targets {
		total += counts[i]
		bySite = append(bySite, M{"site": t.site, "label": t.label, "filtered": t.filter != "", "n": counts[i]})
	}
	offset := (page - 1) * per
	items := []M{}
	for i, t := range targets {
		n := counts[i]
		if offset >= n {
			offset -= n
			continue
		}
		got, err := fetchTarget(t, p, offset, per-int64(len(items)), n)
		if err != nil {
			return nil, err
		}
		items = append(items, got...)
		offset = 0
		if int64(len(items)) >= per {
			break
		}
	}
	return M{"total": total, "page": page, "per": per, "items": items, "by_site": bySite}, nil
}

func apiItem(p map[string]string) (any, error) {
	site := p["site"]
	id, err := strconv.ParseInt(p["id"], 10, 64)
	if err != nil {
		return nil, errors.New("id không hợp lệ")
	}
	db, _, err := conn(site)
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT c.*, b.blob, b.clean FROM content c LEFT JOIN body b ON b.id = c.id WHERE c.id = ?`, id)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		rows, err = db.Query(`SELECT * FROM content WHERE id = ?`, id) // db kiểu cũ, chưa tách bảng body
	}
	if err != nil {
		return nil, err
	}
	res, err := scanRows(rows)
	if err != nil {
		return nil, err
	}
	if len(res) == 0 {
		return nil, notFound{"Không tìm thấy trang"}
	}
	d := res[0]
	blob, _ := d["blob"].([]byte)
	delete(d, "blob")
	zr, err := zlib.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	d["data"] = json.RawMessage(raw)
	d["site"] = site
	if cb, ok := d["clean"].([]byte); ok && len(cb) > 0 {
		if zr, err := zlib.NewReader(bytes.NewReader(cb)); err == nil {
			if raw, err := io.ReadAll(zr); err == nil {
				d["clean"] = json.RawMessage(raw)
			}
		}
	} else {
		delete(d, "clean")
	}
	if dupOf, ok := d["dup_of"].(int64); ok {
		var t, u sql.NullString
		db.QueryRow(`SELECT title, url FROM content WHERE id = ?`, dupOf).Scan(&t, &u)
		d["dup_title"], d["dup_url"] = t.String, u.String
	}
	return d, nil
}

func siteSummary(site string) (M, error) {
	m, err := siteMeta(site)
	if err != nil {
		return nil, err
	}
	job := M{}
	if jobs, ok := m["jobs"].([]any); ok && len(jobs) > 0 {
		job, _ = jobs[len(jobs)-1].(M)
		if job == nil {
			job, _ = jobs[len(jobs)-1].(map[string]any)
		}
	}
	var sources []any
	if ss, ok := m["sources"].([]any); ok {
		for _, s := range ss {
			if sm, ok := s.(map[string]any); ok {
				sources = append(sources, sm["url"])
			}
		}
	}
	return M{
		"site": site, "n_content": m["n_content"], "n_product": m["n_product"], "n_page": m["n_page"],
		"n_visible": m["n_visible"], "n_listing": m["n_listing"], "quality": m["quality"],
		"url_status": m["url_status"], "job_status": job["status"], "job_started": job["startedAt"],
		"job_completed": job["completedAt"], "sources": sources, "imported_at": m["imported_at"],
	}, nil
}

// completeness: số sản phẩm đang hiện và bao nhiêu trong đó có ảnh/giá/mã/hãng/danh mục (lưu cache theo mtime).
func completeness(t target) (M, error) {
	db, mt, err := conn(t.site)
	if err != nil {
		return nil, err
	}
	q := buildWhere(t.filter, map[string]string{"kind": "product"})
	key := fmt.Sprintf("complete|%s|%d|%s|%v", t.site, mt.UnixNano(), q.where, q.args)
	return cached(key, func() (M, error) {
		var n, img, price, sku, brand, cat sql.NullInt64
		err := db.QueryRow(`SELECT count(*), sum(c.image IS NOT NULL), sum(c.price IS NOT NULL), sum(c.sku IS NOT NULL),
			sum(c.brand IS NOT NULL), sum(c.category IS NOT NULL) FROM `+q.from+q.where, q.args...).Scan(&n, &img, &price, &sku, &brand, &cat)
		return M{"n": n.Int64, "img": img.Int64, "price": price.Int64, "sku": sku.Int64, "brand": brand.Int64, "cat": cat.Int64}, err
	})
}

func apiOverview(_ map[string]string) (any, error) {
	all := availableSites()
	have := map[string]bool{}
	for _, s := range all {
		have[s] = true
	}
	groups, err := loadGroups()
	if err != nil {
		return nil, err
	}
	out := []M{}
	grouped := map[string]bool{}
	for gi, g := range groups {
		members := []M{}
		for mi, mem := range g.Members {
			grouped[mem.site()] = true
			e := M{"unit": mem.Unit, "url": mem.URL, "site": mem.Site, "filter": mem.Filter, "note": mem.Note,
				"scope": fmt.Sprintf("member:%d:%d", gi, mi), "ready": have[mem.site()]}
			if have[mem.site()] {
				if e["stats"], err = siteSummary(mem.site()); err != nil {
					return nil, err
				}
				full, err := completeness(target{mem.site(), mem.Filter, ""})
				if err != nil {
					return nil, err
				}
				e["full"] = full
				if mem.Filter != "" {
					e["n_filtered"] = full["n"] // chỉ đếm sản phẩm, giống trang duyệt
				}
			}
			members = append(members, e)
		}
		out = append(out, M{"name": g.Name, "scope": fmt.Sprintf("group:%d", gi), "members": members})
	}
	var extra []M
	labels := loadLabels()
	for _, s := range all {
		if !grouped[s] {
			st, err := siteSummary(s)
			if err != nil {
				return nil, err
			}
			unit, host := s, s
			if strings.HasSuffix(s, "-products") {
				host = strings.TrimSuffix(s, "-products")
				unit = host + " (bản sản phẩm đã làm sạch)"
			}
			url := "https://" + host
			if l := labels[s]; l.Unit != "" {
				unit = l.Unit
			}
			if l := labels[s]; l.URL != "" {
				url = l.URL
			}
			full, err := completeness(target{s, "", ""})
			if err != nil {
				return nil, err
			}
			extra = append(extra, M{"unit": unit, "url": url, "site": s, "scope": "site:" + s, "ready": true, "stats": st, "full": full})
		}
	}
	if len(extra) > 0 {
		out = append(out, M{"name": "Chưa xếp nhóm", "scope": "ungrouped", "members": extra})
	}
	var tc, tp, tv int64
	tf := M{"n": int64(0), "img": int64(0), "price": int64(0), "sku": int64(0), "brand": int64(0), "cat": int64(0)}
	for _, s := range all {
		m, err := siteMeta(s)
		if err != nil {
			return nil, err
		}
		tc += num(m["n_content"])
		tp += num(m["n_product"])
		tv += num(m["n_visible"])
		full, err := completeness(target{s, "", ""})
		if err != nil {
			return nil, err
		}
		for k := range tf {
			tf[k] = tf[k].(int64) + full[k].(int64)
		}
	}
	return M{"groups": out, "totals": M{"sites": len(all), "content": tc, "product": tp, "visible": tv, "full": tf}}, nil
}

func apiSite(p map[string]string) (any, error) {
	site := p["site"]
	meta, err := siteMeta(site)
	if err != nil {
		return nil, err
	}
	db, _, _ := conn(site)
	m := M{}
	for k, v := range meta {
		m[k] = v
	}
	q := func(key, sqlq string) error {
		rows, err := db.Query(sqlq)
		if err != nil {
			return err
		}
		r, err := scanRows(rows)
		if r == nil {
			r = []M{}
		}
		m[key] = r
		return err
	}
	if err := q("categories", `SELECT name, n, n_product FROM categories LIMIT 400`); err != nil {
		return nil, err
	}
	if err := q("brands", `SELECT name, n FROM brands LIMIT 300`); err != nil {
		return nil, err
	}
	if err := q("failed", `SELECT kind, status, count(*) AS n FROM failed GROUP BY 1, 2`); err != nil {
		return nil, err
	}
	var nc, nb int64
	db.QueryRow(`SELECT count(*) FROM categories`).Scan(&nc)
	db.QueryRow(`SELECT count(*) FROM brands`).Scan(&nb)
	m["n_categories"], m["n_brands"] = nc, nb
	return m, nil
}

func apiFailed(p map[string]string) (any, error) {
	db, _, err := conn(p["site"])
	if err != nil {
		return nil, err
	}
	kind := p["kind"]
	if kind == "" {
		kind = "url"
	}
	page := intParam(p, "page", 1, 1, 1<<40)
	conds, args := "kind = ?", []any{kind}
	if s := p["status"]; s != "" {
		conds += " AND status = ?"
		args = append(args, s)
	}
	var total int64
	if err := db.QueryRow("SELECT count(*) FROM failed WHERE "+conds, args...).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT url, status, attempts, error, final_url FROM failed WHERE "+conds+" LIMIT 100 OFFSET ?", append(args, (page-1)*100)...)
	if err != nil {
		return nil, err
	}
	r, err := scanRows(rows)
	if r == nil {
		r = []M{}
	}
	return M{"total": total, "page": page, "rows": r}, err
}

type facetRow struct {
	Name string `json:"name"`
	N    int64  `json:"n"`
}

// facet: đếm giá trị của một cột (category/brand) theo bộ lọc hiện tại, bỏ qua bộ lọc của chính cột đó.
func facet(targets []target, p map[string]string, col, own string) ([]facetRow, int, error) {
	q := map[string]string{}
	for k, v := range p {
		q[k] = v
	}
	delete(q, own)
	if own == "category" {
		delete(q, "catp")
	}
	counts := map[string]int64{}
	simple := q["q"] == "" && q["brand"] == "" && q["category"] == "" && q["catp"] == "" && q["issue"] == "" && q["lang"] == "" &&
		q["img"] == "" && q["price"] == "" && q["specs"] == "" && q["dup"] == "" && q["onlydup"] == "" &&
		(q["kind"] == "product" || q["kind"] == "")
	for _, t := range targets {
		db, mt, err := conn(t.site)
		if err != nil {
			return nil, 0, err
		}
		var sqlq string
		var args []any
		if simple && t.filter == "" {
			table, cnt := "categories", "n_product"
			if col == "brand" {
				table = "brands"
			}
			if q["kind"] == "" {
				cnt = "n"
			}
			sqlq = "SELECT name, " + cnt + " FROM " + table + " WHERE " + cnt + " > 0"
		} else {
			w := buildWhere(t.filter, q)
			// dấu + chặn SQLite dùng chỉ mục của chính cột đang gom nhóm (nếu dùng sẽ phải quét cả bảng)
			cond := "+c." + col + " IS NOT NULL AND +c." + col + " <> ''"
			where := w.where
			if where == "" {
				where = " WHERE " + cond
			} else {
				where += " AND " + cond
			}
			sqlq = "SELECT +c." + col + ", count(*) FROM " + w.from + where + " GROUP BY 1"
			args = w.args
		}
		key := fmt.Sprintf("facet|%s|%d|%s|%v", t.site, mt.UnixNano(), sqlq, args)
		rows, err := cached(key, func() ([]facetRow, error) {
			r, err := db.Query(sqlq, args...)
			if err != nil {
				return nil, err
			}
			defer r.Close()
			var out []facetRow
			for r.Next() {
				var f facetRow
				var name sql.NullString
				if err := r.Scan(&name, &f.N); err != nil {
					return nil, err
				}
				f.Name = name.String
				out = append(out, f)
			}
			return out, r.Err()
		})
		if err != nil {
			return nil, 0, err
		}
		for _, f := range rows {
			counts[f.Name] += f.N
		}
	}
	out := make([]facetRow, 0, len(counts))
	for k, v := range counts {
		out = append(out, facetRow{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Name < out[j].Name
	})
	total := len(out)
	limit := 1000
	if col == "category" {
		limit = 3000 // đủ để dựng cây danh mục
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

func apiFacets(p map[string]string) (any, error) {
	scope := p["scope"]
	if scope == "" {
		scope = "all"
	}
	targets, err := resolveScope(scope)
	if err != nil {
		return nil, err
	}
	var cats, brands []facetRow
	var nc, nb int
	var e1, e2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); cats, nc, e1 = facet(targets, p, "category", "category") }()
	go func() { defer wg.Done(); brands, nb, e2 = facet(targets, p, "brand", "brand") }()
	wg.Wait()
	if e1 != nil {
		return nil, e1
	}
	if e2 != nil {
		return nil, e2
	}
	return M{"categories": cats, "n_categories": nc, "brands": brands, "n_brands": nb}, nil
}

/* ---------------- HTTP ---------------- */

/* ---------------- xem trực tiếp trang gốc ---------------- */

var (
	frameCache  sync.Map // host -> M
	frameClient = &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{
		Proxy:       nil,
		DialContext: (&net.Dialer{Timeout: 6 * time.Second, Control: publicOnly}).DialContext,
	}}
	frameAncRe = regexp.MustCompile(`(?i)frame-ancestors\s+([^;]*)`)
)

// publicOnly chặn kết nối tới địa chỉ nội bộ (127.0.0.1, mạng LAN, metadata đám mây…),
// kiểm tra sau khi phân giải tên miền và ở mọi lần chuyển hướng, để không bị lợi dụng dò mạng nội bộ.
func publicOnly(_, address string, _ syscall.RawConn) error {
	h, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(h)
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.ParseIP("100.100.100.200")) || (ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64) {
		return fmt.Errorf("không kết nối tới địa chỉ nội bộ %s", h)
	}
	return nil
}

// apiFrame cho biết trang gốc có cho phép nhúng vào khung (iframe) hay không,
// bằng cách đọc header X-Frame-Options / CSP frame-ancestors của website đó.
// Chỉ kiểm tra đường dẫn đã lưu trong dữ liệu, không nhận URL tuỳ ý.
func apiFrame(p map[string]string) (any, error) {
	id, err := strconv.ParseInt(p["id"], 10, 64)
	if err != nil {
		return nil, errors.New("id không hợp lệ")
	}
	db, _, err := conn(p["site"])
	if err != nil {
		return nil, err
	}
	var u string
	if err := db.QueryRow(`SELECT url FROM content WHERE id = ?`, id).Scan(&u); err != nil {
		return nil, notFound{"Không tìm thấy trang"}
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return M{"url": u, "embeddable": false, "reason": "Đường dẫn không hợp lệ"}, nil
	}
	host := u
	if i := strings.Index(u[8:], "/"); i >= 0 {
		host = u[:8+i]
	}
	if v, ok := frameCache.Load(host); ok {
		r := v.(M)
		return M{"url": u, "embeddable": r["embeddable"], "reason": r["reason"]}, nil
	}
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124 Safari/537.36")
	resp, err := frameClient.Do(req)
	if err != nil {
		// không kết nối được thì vẫn thử nhúng; trình duyệt sẽ tự báo lỗi
		return M{"url": u, "embeddable": true, "reason": "Không kiểm tra được website"}, nil
	}
	resp.Body.Close()
	ok, reason := true, ""
	if xfo := strings.ToLower(resp.Header.Get("X-Frame-Options")); xfo == "deny" || xfo == "sameorigin" {
		ok, reason = false, "Website gốc chặn hiển thị trong khung (X-Frame-Options)"
	}
	if m := frameAncRe.FindStringSubmatch(resp.Header.Get("Content-Security-Policy")); m != nil {
		v := strings.TrimSpace(m[1])
		if v != "*" && !strings.Contains(v, "*") {
			ok, reason = false, "Website gốc chặn hiển thị trong khung (frame-ancestors)"
		}
	}
	frameCache.Store(host, M{"embeddable": ok, "reason": reason})
	return M{"url": u, "embeddable": ok, "reason": reason}, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func handle(fn func(map[string]string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := map[string]string{}
		for k, v := range r.URL.Query() {
			p[k] = v[len(v)-1]
		}
		t0 := time.Now()
		res, err := fn(p)
		if err != nil {
			code := http.StatusBadRequest
			var nf notFound
			if errors.As(err, &nf) {
				code = http.StatusNotFound
			}
			writeJSON(w, code, M{"error": err.Error()})
			return
		}
		if d := time.Since(t0); d > 2*time.Second {
			log.Printf("chậm %s: %s %v", d.Round(time.Millisecond), r.URL.Path, p)
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func main() {
	exe, _ := os.Executable()
	defBase := filepath.Dir(exe)
	if _, err := os.Stat(filepath.Join(defBase, "groups.json")); err != nil {
		defBase, _ = os.Getwd()
	}
	if len(os.Args) > 1 && os.Args[1] == "password" { // ./crawl-viewer password admin|viewer
		baseDir = defBase
		initAuth()
		userCLI(os.Args[2:])
		return
	}
	host := flag.String("host", "127.0.0.1", "địa chỉ lắng nghe (0.0.0.0 để chia sẻ trong mạng LAN)")
	port := flag.Int("port", 8765, "cổng")
	flag.StringVar(&baseDir, "dir", defBase, "thư mục viewer (chứa groups.json và data/sites)")
	flag.StringVar(&dumpsDir, "dumps", "", "thư mục DUM_MIP (mặc định: <dir>/../DUM_MIP)")
	flag.StringVar(&pythonBin, "python", "python3", "lệnh python dùng để chạy importer.py")
	flag.StringVar(&groupsFile, "groups", "", "file nhóm ngành (mặc định: <dir>/groups.json)")
	flag.BoolVar(&trustProxy, "trust-proxy", false, "tin header X-Forwarded-For từ proxy trong mạng nội bộ (dùng khi chạy Docker sau Caddy/nginx)")
	flag.Parse()
	initAuth()
	// đặt mật khẩu quản trị lần đầu từ biến môi trường (tiện cho Docker); đã có mật khẩu thì bỏ qua
	if pw := os.Getenv("ADMIN_PASSWORD"); pw != "" && findUser("admin") == nil {
		if err := setRolePassword("admin", pw); err != nil {
			log.Fatalf("ADMIN_PASSWORD: %v", err)
		}
		log.Print("Đã đặt mật khẩu quản trị từ biến ADMIN_PASSWORD")
	}
	sitesDir = filepath.Join(baseDir, "data", "sites")
	if dumpsDir == "" {
		dumpsDir = filepath.Join(baseDir, "..", "DUM_MIP")
	}
	dumpsDir, _ = filepath.Abs(dumpsDir)
	if groupsFile == "" {
		groupsFile = filepath.Join(baseDir, "groups.json")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/overview", handle(apiOverview))
	mux.HandleFunc("/api/items", handle(apiItems))
	mux.HandleFunc("/api/item", handle(apiItem))
	mux.HandleFunc("/api/site", handle(apiSite))
	mux.HandleFunc("/api/failed", handle(apiFailed))
	mux.HandleFunc("/api/facets", handle(apiFacets))
	mux.HandleFunc("/api/frame", handle(apiFrame))
	mux.HandleFunc("/api/import/", importAPI)
	mux.HandleFunc("/media/", func(w http.ResponseWriter, r *http.Request) {
		// chỉ phục vụ file ảnh nằm trong DUM_MIP/<site>/images/
		m := mediaRe.FindStringSubmatch(r.URL.Path)
		if m == nil || strings.Contains(r.URL.Path, "..") {
			http.NotFound(w, r)
			return
		}
		root := filepath.Join(dumpsDir, m[1], "images")
		f := filepath.Join(root, filepath.FromSlash(m[2]))
		if !strings.HasPrefix(f, root+string(os.PathSeparator)) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=86400")
		// ảnh lấy từ website khác: không cho chạy script (ảnh SVG có thể chứa script)
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; sandbox")
		http.ServeFile(w, r, f)
	})
	sub, _ := fs.Sub(staticFS, "static")
	files := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			if _, err := fs.Stat(sub, strings.TrimPrefix(r.URL.Path, "/")); err == nil {
				w.Header().Set("Cache-Control", "no-cache") // luôn lấy giao diện mới sau khi build lại
				files.ServeHTTP(w, r)
				return
			}
		}
		b, _ := fs.ReadFile(sub, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})

	addr := fmt.Sprintf("%s:%d", *host, *port)
	shown := *host
	if shown == "127.0.0.1" || shown == "0.0.0.0" {
		shown = "localhost"
	}
	log.Printf("Dữ liệu: %s (%d site)", sitesDir, len(availableSites()))
	log.Printf("Đang chạy: http://%s:%d  (Ctrl+C để dừng)", shown, *port)
	authRoutes(mux)
	if len(loadUsers()) == 0 {
		log.Printf("Chưa có tài khoản: mở http://%s:%d trên máy này để tạo tài khoản quản trị, hoặc chạy ./crawl-viewer password admin", shown, *port)
	}
	go apiOverview(nil) // tính sẵn số liệu tổng quan để lần mở đầu tiên không phải chờ
	srv := &http.Server{Addr: addr, Handler: requireLogin(mux), ReadHeaderTimeout: 20 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
