package images

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"crawlviewer/internal/source"
)

type productImageRef struct {
	source, url, key string
}

func (service *Service) imageResults() (*sql.DB, error) {
	service.imageResultMu.Lock()
	defer service.imageResultMu.Unlock()
	if service.imageResultDB != nil {
		return service.imageResultDB, nil
	}
	if err := os.MkdirAll(filepath.Join(service.baseDir, "data"), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(service.baseDir, "data", "processed-images.db")+"?_busy_timeout=5000&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS processed_images (
		site TEXT NOT NULL,
		content_id INTEGER NOT NULL,
		source_url TEXT NOT NULL,
		minio_url TEXT NOT NULL,
		object_key TEXT NOT NULL,
		engine TEXT NOT NULL,
		processed_at TEXT NOT NULL,
		PRIMARY KEY (site, content_id)
	);
	CREATE TABLE IF NOT EXISTS processed_product_gallery (
		site TEXT NOT NULL,
		page_url TEXT NOT NULL,
		source_content_id TEXT NOT NULL,
		source_url TEXT NOT NULL,
		minio_url TEXT NOT NULL,
		object_key TEXT NOT NULL,
		status TEXT NOT NULL,
		error TEXT NOT NULL,
		PRIMARY KEY (site, page_url, source_content_id, source_url)
	)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	service.imageResultDB = db
	return db, nil
}

func (service *Service) processedImageLink(site string, id int64, pageURL, primary string, data []byte) string {
	db, err := service.imageResults()
	if err != nil {
		return ""
	}
	var savedSource, resultURL string
	if err := db.QueryRow(`SELECT source_url,minio_url FROM processed_images WHERE site=? AND content_id=?`, site, id).Scan(&savedSource, &resultURL); err != nil {
		return ""
	}
	if savedSource != primary && savedSource != productImageSource(pageURL, primary, data) {
		return ""
	}
	return resultURL
}

func productImageRow(ctx context.Context, db productImageQueryer, id int64) (productImageRef, error) {
	var ref productImageRef
	hasColumns, err := source.HasProductImageColumns(ctx, db)
	if err != nil || !hasColumns {
		return ref, err
	}
	err = db.QueryRowContext(ctx, `SELECT COALESCE(processed_image_source,''), COALESCE(processed_image_url,''), COALESCE(processed_image_key,'')
		FROM content WHERE id=? AND kind='product'`, id).Scan(&ref.source, &ref.url, &ref.key)
	return ref, err
}

func (service *Service) writeProductImageRow(ctx context.Context, site string, id int64, expected ProductIdentity, ref productImageRef, fromLegacy bool) error {
	p, _, ok := service.sources.Path(site)
	if !ok {
		return source.NotFound{Message: "Không tìm thấy dữ liệu website."}
	}
	lock, err := os.OpenFile(p+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}

	db, err := sql.Open("sqlite3", "file:"+p+"?mode=rw&_busy_timeout=5000&_txlock=immediate")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var title, primary string
	var current ProductIdentity
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(title,''),COALESCE(image,''),COALESCE(url,''),COALESCE(cid,'') FROM content
		WHERE id=? AND kind='product' AND visible=1`, id).Scan(&title, &primary, &current.PageURL, &current.ContentID); err != nil {
		return err
	}
	if current != expected {
		return errors.New("Sản phẩm đã thay đổi trong lúc xử lý ảnh.")
	}
	sourceMatches := fromLegacy && ref.source == primary
	if !sourceMatches {
		sources := productGallerySources(current.PageURL, primary, title, productImageData(ctx, tx, id))
		sourceMatches = len(sources) > 0 && ref.source == sources[0]
	}
	if !sourceMatches {
		return errors.New("Ảnh nguồn đã thay đổi trong lúc xử lý.")
	}
	if err := source.EnsureProductImageColumns(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE content SET processed_image_source=?, processed_image_url=?, processed_image_key=?
		WHERE id=? AND (NOT ? OR COALESCE(processed_image_url,'')='')
		AND (COALESCE(processed_image_source,'')<>? OR COALESCE(processed_image_url,'')<>? OR COALESCE(processed_image_key,'')<>?)`,
		ref.source, ref.url, ref.key, id, fromLegacy, ref.source, ref.url, ref.key); err != nil {
		return err
	}
	return tx.Commit()
}

func (service *Service) MigrateLegacyResults(ctx context.Context) (int, error) {
	if _, err := os.Stat(filepath.Join(service.baseDir, "data", "processed-images.db")); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	store, err := service.imageResults()
	if err != nil {
		return 0, err
	}
	rows, err := store.QueryContext(ctx, `SELECT site, content_id, source_url, minio_url, object_key FROM processed_images`)
	if err != nil {
		return 0, err
	}
	type legacyImage struct {
		site string
		id   int64
		ref  productImageRef
	}
	var entries []legacyImage
	for rows.Next() {
		var entry legacyImage
		if err := rows.Scan(&entry.site, &entry.id, &entry.ref.source, &entry.ref.url, &entry.ref.key); err != nil {
			rows.Close()
			return 0, err
		}
		entries = append(entries, entry)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var migrated int
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return migrated, err
		}
		db, _, err := service.sources.Open(entry.site)
		if err != nil {
			continue
		}
		var primary string
		var identity ProductIdentity
		err = db.QueryRowContext(ctx, `SELECT COALESCE(url,''),COALESCE(cid,''),COALESCE(image,'') FROM content
			WHERE id=? AND kind='product' AND visible=1`, entry.id).Scan(&identity.PageURL, &identity.ContentID, &primary)
		if err != nil || (entry.ref.source != primary && entry.ref.source != storedProductImageSource(ctx, db, entry.id, identity.PageURL, primary)) {
			continue
		}
		ref, err := productImageRow(ctx, db, entry.id)
		if err != nil || ref.url != "" {
			continue
		}
		if err := service.writeProductImageRow(ctx, entry.site, entry.id, identity, entry.ref, true); err != nil {
			log.Printf("Không chép được URL ảnh đã lưu vào %s, dòng %d: %v", entry.site, entry.id, err)
			continue
		}
		migrated++
	}
	return migrated, nil
}
