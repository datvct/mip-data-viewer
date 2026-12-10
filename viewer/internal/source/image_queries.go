package source

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type productImageQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

var productImageColumns = []string{"processed_image_url", "processed_image_key", "processed_image_source"}

func HasProductImageColumns(ctx context.Context, db productImageQueryer) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('content') WHERE name IN
		('processed_image_url','processed_image_key','processed_image_source')`).Scan(&n)
	return n == len(productImageColumns), err
}

// EnsureProductImageColumns adds result columns to older site databases.
func EnsureProductImageColumns(ctx context.Context, tx *sql.Tx) error {
	hasColumns, err := HasProductImageColumns(ctx, tx)
	if err != nil || hasColumns {
		return err
	}
	for _, column := range productImageColumns {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE content ADD COLUMN "+column+" TEXT"); err != nil {
			return err
		}
	}
	return nil
}

type ProductImage struct {
	Site        string `json:"site"`
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	SourceURL   string `json:"source_url"`
	ResultURL   string `json:"processed_image_url,omitempty"`
	Processed   bool   `json:"processed"`
	ProcessedAt string `json:"processed_at,omitempty"`
	PageURL     string `json:"-"`
	SavedSource string `json:"-"`
}

// ProductsWithImages pages the product rows used by the image review dashboard.
func (store *Store) ProductsWithImages(ctx context.Context, db *sql.DB, mtime time.Time, site string, page, per int64, processedFirst bool) (int64, []ProductImage, error) {
	q := buildWhere("", map[string]string{"kind": "product"})
	q.where += " AND (c.image <> '' OR c.n_images > 0)"
	total, err := cached(store, fmt.Sprintf("product-images|%s|%d", site, mtime.UnixNano()), func() (int64, error) {
		var count int64
		err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+q.from+q.where, q.args...).Scan(&count)
		return count, err
	})
	if err != nil {
		return 0, nil, errors.New("Không đếm được sản phẩm có ảnh của website.")
	}
	items, err := fetchProductImages(ctx, db, site, q, (page-1)*per, per, processedFirst)
	if err != nil {
		return 0, nil, errors.New("Không đọc được sản phẩm của website.")
	}
	return total, items, nil
}

func fetchProductImages(ctx context.Context, db *sql.DB, site string, q query, offset, limit int64, processedFirst bool) ([]ProductImage, error) {
	hasColumns, err := HasProductImageColumns(ctx, db)
	if err != nil {
		return nil, err
	}
	resultFields := ", '', ''"
	order := "c.id"
	if hasColumns {
		resultFields = ", COALESCE(c.processed_image_source,''), COALESCE(c.processed_image_url,'')"
		if processedFirst {
			order = "(COALESCE(c.processed_image_url,'') <> '') DESC, c.id"
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT c.id,COALESCE(c.title,''),COALESCE(c.image,''),COALESCE(c.url,'')"+resultFields+" FROM "+q.from+q.where+
		" ORDER BY "+order+" LIMIT ? OFFSET ?", append(q.args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]ProductImage, 0, limit)
	for rows.Next() {
		var item ProductImage
		item.Site = site
		if err := rows.Scan(&item.ID, &item.Title, &item.SourceURL, &item.PageURL, &item.SavedSource, &item.ResultURL); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
