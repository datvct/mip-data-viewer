package source

import (
	"database/sql"
	"fmt"
	"sort"
	"sync"
)

type facetRow struct {
	Name string `json:"name"`
	N    int64  `json:"n"`
}

// facet: đếm giá trị của một cột (category/brand) theo bộ lọc hiện tại, bỏ qua bộ lọc của chính cột đó.
func (store *Store) facet(targets []target, p map[string]string, col, own string) ([]facetRow, int, error) {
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
		db, mt, err := store.Open(t.site)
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
		rows, err := cached(store, key, func() ([]facetRow, error) {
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

func (store *Store) Facets(p map[string]string) (any, error) {
	scope := p["scope"]
	if scope == "" {
		scope = "all"
	}
	targets, err := store.resolveScope(scope)
	if err != nil {
		return nil, err
	}
	var cats, brands []facetRow
	var nc, nb int
	var e1, e2 error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); cats, nc, e1 = store.facet(targets, p, "category", "category") }()
	go func() { defer wg.Done(); brands, nb, e2 = store.facet(targets, p, "brand", "brand") }()
	wg.Wait()
	if e1 != nil {
		return nil, e1
	}
	if e2 != nil {
		return nil, e2
	}
	return M{"categories": cats, "n_categories": nc, "brands": brands, "n_brands": nb}, nil
}
