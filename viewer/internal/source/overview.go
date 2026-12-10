package source

import (
	"database/sql"
	"fmt"
	"strings"
)

func num(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	}
	return 0
}

func (store *Store) siteSummary(site string) (M, error) {
	m, err := store.siteMeta(site)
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
func (store *Store) completeness(t target) (M, error) {
	db, mt, err := store.Open(t.site)
	if err != nil {
		return nil, err
	}
	q := buildWhere(t.filter, map[string]string{"kind": "product"})
	key := fmt.Sprintf("complete|%s|%d|%s|%v", t.site, mt.UnixNano(), q.where, q.args)
	return cached(store, key, func() (M, error) {
		var n, img, price, sku, brand, cat sql.NullInt64
		err := db.QueryRow(`SELECT count(*), sum(c.image IS NOT NULL), sum(c.price IS NOT NULL), sum(c.sku IS NOT NULL),
			sum(c.brand IS NOT NULL), sum(c.category IS NOT NULL) FROM `+q.from+q.where, q.args...).Scan(&n, &img, &price, &sku, &brand, &cat)
		return M{"n": n.Int64, "img": img.Int64, "price": price.Int64, "sku": sku.Int64, "brand": brand.Int64, "cat": cat.Int64}, err
	})
}

func (store *Store) Overview(_ map[string]string) (any, error) {
	all := store.AvailableSites()
	have := map[string]bool{}
	for _, s := range all {
		have[s] = true
	}
	groups, err := store.Groups()
	if err != nil {
		return nil, err
	}
	out := []M{}
	grouped := map[string]bool{}
	for gi, g := range groups {
		members := []M{}
		for mi, mem := range g.Members {
			grouped[mem.SiteName()] = true
			e := M{"unit": mem.Unit, "url": mem.URL, "site": mem.Site, "filter": mem.Filter, "note": mem.Note,
				"scope": fmt.Sprintf("member:%d:%d", gi, mi), "ready": have[mem.SiteName()]}
			if have[mem.SiteName()] {
				if e["stats"], err = store.siteSummary(mem.SiteName()); err != nil {
					return nil, err
				}
				full, err := store.completeness(target{mem.SiteName(), mem.Filter, ""})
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
	labels := store.loadLabels()
	for _, s := range all {
		if !grouped[s] {
			st, err := store.siteSummary(s)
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
			full, err := store.completeness(target{s, "", ""})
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
		m, err := store.siteMeta(s)
		if err != nil {
			return nil, err
		}
		tc += num(m["n_content"])
		tp += num(m["n_product"])
		tv += num(m["n_visible"])
		full, err := store.completeness(target{s, "", ""})
		if err != nil {
			return nil, err
		}
		for k := range tf {
			tf[k] = tf[k].(int64) + full[k].(int64)
		}
	}
	return M{"groups": out, "totals": M{"sites": len(all), "content": tc, "product": tp, "visible": tv, "full": tf}}, nil
}

func (store *Store) Site(p map[string]string) (any, error) {
	site := p["site"]
	meta, err := store.siteMeta(site)
	if err != nil {
		return nil, err
	}
	db, _, _ := store.Open(site)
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
