package source

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

const listCols = `c.id, c.url, c.title, c.sku, c.brand, c.category, c.price, c.currency, c.price_raw, c.image, c.kind, c.n_images, c.n_tables, c.n_docs, c.crawled_at, c.removed_at, c.lang, c.issues, c.dup_of, c.dup_reason, c.clean_len, c.n_specs, c.visible`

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

func (store *Store) countTarget(t target, p map[string]string) (int64, error) {
	q := buildWhere(t.filter, p)
	if q.where == "" {
		m, err := store.siteMeta(t.site)
		if err != nil {
			return 0, err
		}
		return num(m["n_content"]), nil
	}
	db, mt, err := store.Open(t.site)
	if err != nil {
		return 0, err
	}
	key := fmt.Sprintf("count|%s|%d|%s|%s|%v", t.site, mt.UnixNano(), q.from, q.where, q.args)
	return cached(store, key, func() (int64, error) {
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

func (store *Store) fetchTarget(t target, p map[string]string, offset, limit, total int64) ([]M, error) {
	q := buildWhere(t.filter, p)
	order, ok := sorts[p["sort"]]
	if !ok {
		order = "c.id"
		if q.hasFTS && p["q"] != "" && total < 60000 {
			order = "fts.rank"
		}
	}
	db, _, err := store.Open(t.site)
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
