package source

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"

	"crawlviewer/internal/httpx"
)

func (store *Store) Items(p map[string]string) (any, error) {
	scope := p["scope"]
	if scope == "" {
		scope = "all"
	}
	targets, err := store.resolveScope(scope)
	if err != nil {
		return nil, err
	}
	page := httpx.IntParam(p, "page", 1, 1, 1<<40)
	per := httpx.IntParam(p, "per", 48, 1, 200)

	counts := make([]int64, len(targets))
	var wg sync.WaitGroup
	errs := make([]error, len(targets))
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t target) {
			defer wg.Done()
			counts[i], errs[i] = store.countTarget(t, p)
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
		got, err := store.fetchTarget(t, p, offset, per-int64(len(items)), n)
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

func (store *Store) Item(p map[string]string) (M, error) {
	site := p["site"]
	id, err := strconv.ParseInt(p["id"], 10, 64)
	if err != nil {
		return nil, errors.New("id không hợp lệ")
	}
	db, _, err := store.Open(site)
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
		return nil, NotFound{"Không tìm thấy trang"}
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
	if cid, _ := d["cid"].(string); d["kind"] == "product" && cid != "" {
		rows, err := db.Query(`SELECT url FROM manufacturer_lookup_links WHERE content_id = ?
			ORDER BY priority DESC, updated_at DESC, url LIMIT 4`, cid)
		if err != nil && !strings.Contains(err.Error(), "no such table: manufacturer_lookup_links") {
			return nil, err
		}
		if err == nil {
			links, err := scanRows(rows)
			if err != nil {
				return nil, err
			}
			urls := make([]string, 0, len(links))
			for _, link := range links {
				urls = append(urls, link["url"].(string))
			}
			if len(urls) > 0 {
				d["manufacturer_candidate_urls"] = urls
			}
		}
	}
	return d, nil
}

func (store *Store) Failed(p map[string]string) (any, error) {
	db, _, err := store.Open(p["site"])
	if err != nil {
		return nil, err
	}
	kind := p["kind"]
	if kind == "" {
		kind = "url"
	}
	page := httpx.IntParam(p, "page", 1, 1, 1<<40)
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
