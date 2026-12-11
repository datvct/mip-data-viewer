package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crawlviewer/internal/images"
	"crawlviewer/internal/source"
)

const catalogTables = `
CREATE TABLE IF NOT EXISTS products (
	id INTEGER PRIMARY KEY,
	product_key TEXT NOT NULL UNIQUE,
	site TEXT NOT NULL, source_id BIGINT NOT NULL, content_id TEXT NOT NULL,
	source_url TEXT NOT NULL, original_title TEXT NOT NULL, original_image TEXT NOT NULL,
	source_revision TEXT NOT NULL,
	sku TEXT NOT NULL, brand TEXT NOT NULL, category TEXT NOT NULL,
	title TEXT, description TEXT, short_description TEXT, seo_title TEXT, meta_description TEXT,
	specifications_json TEXT, review_notes_json TEXT, source_snapshot_json TEXT,
	website_category_path_json TEXT, document_urls_json TEXT, source_payload_json TEXT, product_details_json TEXT,
	manufacturer_sources_json TEXT, product_parts_json TEXT, manufacturer_references_json TEXT, source_parts_json TEXT,
	processed_image_url TEXT, content_status TEXT NOT NULL DEFAULT 'pending',
	image_gallery_json TEXT, processed_image_urls_json TEXT,
	image_status TEXT NOT NULL DEFAULT 'pending', content_error TEXT, image_error TEXT,
	current INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS ix_catalog_site_content ON products(site, current, content_status, id);
CREATE INDEX IF NOT EXISTS ix_catalog_site_image ON products(site, current, image_status, id);
CREATE INDEX IF NOT EXISTS ix_catalog_site_progress ON products(site, current, content_status, image_status);
CREATE TABLE IF NOT EXISTS catalog_activity (
	task TEXT PRIMARY KEY, updated_at BIGINT NOT NULL
);
CREATE TABLE IF NOT EXISTS catalog_job_errors (
	task TEXT PRIMARY KEY, error TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS catalog_task_pauses (
	task TEXT PRIMARY KEY
);
`

const publishableCatalogRow = `content_status='ready' AND image_status='ready'
	AND TRIM(COALESCE(title,''))<>'' AND TRIM(COALESCE(description,''))<>''
	AND TRIM(COALESCE(short_description,''))<>'' AND TRIM(COALESCE(seo_title,''))<>''
	AND TRIM(COALESCE(meta_description,''))<>''
	AND (LOWER(processed_image_url) LIKE 'https://_%' OR LOWER(processed_image_url) LIKE 'http://_%')`

const publishableProductColumns = `publishable_products AS
	SELECT product_key, site, source_id, content_id, source_url, sku, brand, category,
		title, description, short_description, seo_title, meta_description,
		specifications_json, processed_image_url AS image_url, source_snapshot_json, website_category_path_json,
		COALESCE(document_urls_json,'[]') AS document_urls_json,
		COALESCE(processed_image_urls_json,'[]') AS processed_image_urls_json,
		COALESCE(product_details_json,'[]') AS product_details_json,
		COALESCE(manufacturer_sources_json,'[]') AS manufacturer_sources_json,
		COALESCE(product_parts_json,'[]') AS product_parts_json,
		COALESCE(manufacturer_references_json,'[]') AS manufacturer_references_json,
		COALESCE(source_parts_json,'[]') AS source_parts_json,`

const publishableProductFilter = ` FROM products WHERE current=1 AND ` + publishableCatalogRow + `;`

const publishableProducts = publishableProductColumns +
	` CASE WHEN json_valid(document_urls_json) THEN json_extract(document_urls_json,'$[0]') END AS primary_document_url,
	CASE WHEN json_valid(manufacturer_sources_json) THEN json_extract(manufacturer_sources_json,'$[0]') END AS manufacturer_source_url` +
	publishableProductFilter

const postgresPublishableProducts = publishableProductColumns +
	` (NULLIF(document_urls_json,'')::jsonb ->> 0) AS primary_document_url,
	(NULLIF(manufacturer_sources_json,'')::jsonb ->> 0) AS manufacturer_source_url` + publishableProductFilter

const websiteMetadataComplete = `COALESCE(website_category_path_json,'[]')<>'[]'
	AND TRIM(sku)<>'' AND TRIM(brand)<>''`

const websiteProducts = `website_products AS
	SELECT * FROM publishable_products WHERE ` + websiteMetadataComplete + `;`

type catalogWorkItem struct {
	ID            int64  `json:"queue_id"`
	SourceID      int64  `json:"source_id"`
	Key           string `json:"product_key"`
	ContentID     string `json:"content_id"`
	SourceURL     string `json:"source_url"`
	Revision      string `json:"revision"`
	OriginalTitle string `json:"-"`
}

type catalogSpec struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type catalogPart struct {
	Name    string `json:"name"`
	Details string `json:"details"`
	Kind    string `json:"kind"`
}

type catalogManufacturerSpec struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	Context string `json:"context"`
}

type catalogManufacturerReference struct {
	DownloadPage   string                    `json:"download_page,omitempty"`
	IsPDF          bool                      `json:"is_pdf,omitempty"`
	URL            string                    `json:"url"`
	Title          string                    `json:"title"`
	Facts          string                    `json:"facts"`
	Specifications []catalogManufacturerSpec `json:"specifications"`
	Parts          []catalogPart             `json:"parts"`
}

type catalogContentResult struct {
	Site                   string                         `json:"site"`
	Key                    string                         `json:"product_key"`
	Revision               string                         `json:"revision"`
	After                  int64                          `json:"after"`
	Status                 string                         `json:"status"`
	Error                  string                         `json:"error"`
	Title                  string                         `json:"title"`
	Description            string                         `json:"description"`
	ShortDescription       string                         `json:"short_description"`
	SEOTitle               string                         `json:"seo_title"`
	MetaDescription        string                         `json:"meta_description"`
	Specs                  []catalogSpec                  `json:"specifications"`
	ReviewNotes            []string                       `json:"review_notes"`
	ManufacturerSources    []string                       `json:"manufacturer_sources"`
	ManufacturerReferences []catalogManufacturerReference `json:"manufacturer_references"`
	Parts                  []catalogPart                  `json:"product_parts"`
	Snapshot               *catalogProductSnapshot        `json:"-"`
	refresh                bool
	checkedDocuments       []string
	manufacturerCandidates []string
	alternativeDocuments   []string
}

func (input catalogContentResult) valid() bool {
	if len(input.Key) != 64 || len(input.Revision) != 64 {
		return false
	}
	if input.Status == "error" {
		return true
	}
	if input.Status != "draft" {
		return false
	}
	for _, field := range []string{input.Title, input.Description, input.ShortDescription, input.SEOTitle, input.MetaDescription} {
		if strings.TrimSpace(field) == "" {
			return false
		}
	}
	return true
}

type catalogDatabase struct {
	*sql.DB
	site   string
	shared bool
}

func (db *catalogDatabase) taskKey(task string) string {
	if db.shared {
		return db.site + ":" + task
	}
	return task
}

func (db *catalogDatabase) location() string {
	if db.shared {
		return "PostgreSQL · " + postgresSchema
	}
	return "viewer/data/catalogs/" + db.site + ".db"
}

func (db *catalogDatabase) publishView() string {
	if db.shared {
		return postgresSchema + ".publishable_products"
	}
	return "publishable_products"
}

func (service *Service) open(ctx context.Context, site string, create bool) (*catalogDatabase, error) {
	if !source.ValidSite(site) {
		return nil, errors.New("Website không hợp lệ.")
	}
	service.dbMu.Lock()
	defer service.dbMu.Unlock()
	if db := service.databases[site]; db != nil {
		return db, nil
	}
	if service.postgresURL != "" {
		db, err := service.openPostgresSite(ctx, site, create)
		if err != nil {
			return nil, err
		}
		service.databases[site] = db
		return db, nil
	}
	dir := filepath.Join(service.baseDir, "data", "catalogs")
	p := filepath.Join(dir, site+".db")
	if create {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(p); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", "file:"+p+"?_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initSQLiteCatalog(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	catalog := &catalogDatabase{DB: db, site: site}
	service.databases[site] = catalog
	return catalog, nil
}

func initSQLiteCatalog(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, catalogTables); err != nil {
		return err
	}
	for _, column := range []string{"source_snapshot_json", "website_category_path_json", "document_urls_json", "source_payload_json", "image_gallery_json", "processed_image_urls_json", "product_details_json", "manufacturer_sources_json", "product_parts_json", "manufacturer_references_json", "source_parts_json"} {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('products') WHERE name=$1)", column).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE products ADD COLUMN "+column+" TEXT"); err != nil {
				return err
			}
		}
	}
	if err := backfillWebsiteCategories(ctx, tx); err != nil {
		return err
	}
	if err := backfillDocumentURLs(ctx, tx); err != nil {
		return err
	}
	if err := backfillProcessedImageURLs(ctx, tx); err != nil {
		return err
	}
	if err := backfillProductDetails(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DROP VIEW IF EXISTS website_products; DROP VIEW IF EXISTS publishable_products; CREATE VIEW "+
		publishableProducts+"CREATE VIEW "+websiteProducts); err != nil {
		return err
	}
	return tx.Commit()
}

func seedCatalog(ctx context.Context, src *sql.DB, db *catalogDatabase, site string) error {
	hasImageResults, err := source.HasProductImageColumns(ctx, src)
	if err != nil {
		return err
	}
	imageResultColumns := "'',''"
	if hasImageResults {
		imageResultColumns = "COALESCE(processed_image_source,''),COALESCE(processed_image_url,'')"
	}
	rows, err := src.QueryContext(ctx, `SELECT id,COALESCE(cid,''),COALESCE(url,''),COALESCE(title,''),
		COALESCE(image,''),COALESCE(sku,''),COALESCE(brand,''),COALESCE(category,''),
		COALESCE(chash,crawled_at,''),COALESCE(n_images,0), `+imageResultColumns+`
		FROM content WHERE kind='product' AND visible=1 ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := currentCatalogProducts(ctx, tx, site)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO products(product_key,site,source_id,content_id,source_url,
		original_title,original_image,sku,brand,category,source_revision,image_status,processed_image_url,website_category_path_json,processed_image_urls_json)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,NULLIF($13,''),$14,$15)
		ON CONFLICT(product_key) DO UPDATE SET current=1,source_id=excluded.source_id,
		content_status=CASE WHEN products.source_revision<>excluded.source_revision THEN 'pending' ELSE products.content_status END,
		image_status=CASE WHEN products.original_image<>excluded.original_image OR products.source_revision<>excluded.source_revision
			OR products.source_id<>excluded.source_id THEN excluded.image_status
			WHEN products.image_gallery_json IS NOT NULL THEN products.image_status
			WHEN products.image_status='missing' OR excluded.processed_image_url IS NOT NULL THEN excluded.image_status ELSE products.image_status END,
		processed_image_url=CASE WHEN products.original_image<>excluded.original_image OR products.source_revision<>excluded.source_revision
			OR products.source_id<>excluded.source_id THEN excluded.processed_image_url
			WHEN products.image_gallery_json IS NOT NULL THEN products.processed_image_url
			WHEN products.image_status<>'ready' THEN excluded.processed_image_url ELSE products.processed_image_url END,
		processed_image_urls_json=CASE WHEN products.original_image<>excluded.original_image OR products.source_revision<>excluded.source_revision
			OR products.source_id<>excluded.source_id THEN excluded.processed_image_urls_json
			WHEN products.image_gallery_json IS NULL AND products.image_status<>'ready' THEN excluded.processed_image_urls_json
			ELSE products.processed_image_urls_json END,
		image_gallery_json=CASE WHEN products.original_image<>excluded.original_image OR products.source_revision<>excluded.source_revision
			OR products.source_id<>excluded.source_id THEN NULL ELSE products.image_gallery_json END,
		source_snapshot_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.source_snapshot_json END,
		document_urls_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.document_urls_json END,
		source_payload_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.source_payload_json END,
		product_details_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.product_details_json END,
		manufacturer_sources_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.manufacturer_sources_json END,
		product_parts_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.product_parts_json END,
		manufacturer_references_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.manufacturer_references_json END,
		source_parts_json=CASE WHEN products.source_revision<>excluded.source_revision THEN NULL ELSE products.source_parts_json END,
		original_image=excluded.original_image,source_revision=excluded.source_revision,
		original_title=excluded.original_title,sku=excluded.sku,brand=excluded.brand,category=excluded.category,
		website_category_path_json=excluded.website_category_path_json`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	categoryPaths := make(map[string]string)
	for rows.Next() {
		var id, nImages int64
		var cid, page, title, image, sku, brand, category, revision, savedSource, savedURL string
		if err := rows.Scan(&id, &cid, &page, &title, &image, &sku, &brand, &category, &revision, &nImages, &savedSource, &savedURL); err != nil {
			return err
		}
		identity := cid + "\x00" + page
		if cid == "" && page == "" {
			identity = fmt.Sprintf("row:%d", id)
		}
		key := sha256.Sum256([]byte(site + "\x00" + identity))
		imageURL := images.ReusableProductImageURL(page, image, savedSource, savedURL)
		imageState := "pending"
		if !validCatalogImageURL(imageURL) {
			imageURL = ""
		}
		if imageURL != "" {
			imageState = "ready"
		} else if image == "" && nImages == 0 {
			imageState = "missing"
		}
		productKey := hex.EncodeToString(key[:])
		revision = catalogRevision(revision, title, sku, brand, category)
		path, classified := categoryPaths[category]
		if !classified {
			path = websiteCategoryJSON(category)
			categoryPaths[category] = path
		}
		previous, found := current[productKey]
		delete(current, productKey)
		if found && !previous.needsSync(id, revision, image, imageState, path) {
			continue
		}
		if _, err := stmt.ExecContext(ctx, productKey, site, id, cid, page, title, image, sku, brand, category, revision, imageState, imageURL, path, primaryImageURLsJSON(imageURL)); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for key := range current {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET current=0 WHERE product_key=$1", key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type catalogSyncState struct {
	sourceID      int64
	revision      string
	originalImage string
	imageStatus   string
	categoryPath  string
	hasGallery    bool
}

func (product catalogSyncState) needsSync(id int64, revision, originalImage, imageState, categoryPath string) bool {
	return product.sourceID != id || product.revision != revision || product.originalImage != originalImage ||
		product.categoryPath != categoryPath ||
		(product.imageStatus == "missing" && imageState != "missing") ||
		(!product.hasGallery && product.imageStatus != "ready" && imageState == "ready")
}

func currentCatalogProducts(ctx context.Context, tx *sql.Tx, site string) (map[string]catalogSyncState, error) {
	rows, err := tx.QueryContext(ctx, `SELECT product_key,source_id,source_revision,original_image,image_status,COALESCE(website_category_path_json,''),image_gallery_json IS NOT NULL
		FROM products WHERE site=$1 AND current=1`, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current := make(map[string]catalogSyncState)
	for rows.Next() {
		var key string
		var product catalogSyncState
		if err := rows.Scan(&key, &product.sourceID, &product.revision, &product.originalImage, &product.imageStatus, &product.categoryPath, &product.hasGallery); err != nil {
			return nil, err
		}
		current[key] = product
	}
	return current, rows.Err()
}

func catalogRevision(revision, title, sku, brand, category string) string {
	hash := sha256.Sum256([]byte(strings.Join([]string{revision, title, sku, brand, category}, "\x00")))
	return hex.EncodeToString(hash[:])
}

func pendingCatalogContent(ctx context.Context, db *catalogDatabase, after, limit int64) ([]catalogWorkItem, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,source_id,product_key,content_id,source_url,source_revision,original_title
		FROM products WHERE site=$1 AND current=1 AND content_status='pending' AND id>$2 ORDER BY id LIMIT $3`, db.site, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []catalogWorkItem{}
	for rows.Next() {
		var item catalogWorkItem
		if err := rows.Scan(&item.ID, &item.SourceID, &item.Key, &item.ContentID, &item.SourceURL, &item.Revision, &item.OriginalTitle); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func saveCatalogContent(ctx context.Context, db *catalogDatabase, input catalogContentResult) (bool, error) {
	saved, err := updateCatalogContent(ctx, db, input)
	if saved {
		recordCatalogActivity(ctx, db, "content")
	}
	return saved, err
}

func saveCatalogBatch(ctx context.Context, db *catalogDatabase, results []catalogContentResult) error {
	if len(results) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changed := false
	for _, result := range results {
		saved, err := updateCatalogContent(ctx, tx, result)
		if err != nil {
			return err
		}
		changed = changed || saved
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if changed {
		recordCatalogActivity(ctx, db, "content")
	}
	return nil
}

type catalogContentWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func updateCatalogContent(ctx context.Context, db catalogContentWriter, input catalogContentResult) (bool, error) {
	state := input.Status
	if state == "draft" {
		input = reviewCatalogCopy(input)
		state = "ready"
		if len(input.ReviewNotes) > 0 {
			state = "review"
		}
	}
	specs, _ := json.Marshal(input.Specs)
	notes, _ := json.Marshal(input.ReviewNotes)
	officialSources := normalizeDocumentURLs("", input.ManufacturerSources)
	references := make([]catalogManufacturerReference, 0, len(input.ManufacturerReferences))
	parts := append([]catalogPart{}, input.Parts...)
	for _, reference := range input.ManufacturerReferences {
		reference.URL = strings.TrimSpace(reference.URL)
		if !slices.Contains(officialSources, reference.URL) {
			continue
		}
		specifications := make([]catalogManufacturerSpec, 0, len(reference.Specifications))
		for _, spec := range reference.Specifications {
			spec.Name, spec.Value, spec.Context = strings.TrimSpace(spec.Name), strings.TrimSpace(spec.Value), strings.TrimSpace(spec.Context)
			if spec.Name != "" || spec.Value != "" {
				specifications = append(specifications, spec)
			}
		}
		reference.Specifications = specifications
		reference.Parts = normalizeCatalogParts(reference.Parts)
		parts = append(parts, reference.Parts...)
		references = append(references, reference)
	}
	partsJSON, _ := json.Marshal(normalizeCatalogParts(parts))
	referencesJSON, _ := json.Marshal(references)
	sourcesJSON, _ := json.Marshal(officialSources)
	snapshot, err := snapshotJSON(input.Snapshot)
	if err != nil {
		return false, err
	}
	var documents, details, sourceParts any
	var archive string
	if input.Snapshot != nil {
		if input.checkedDocuments != nil {
			documents = documentURLsJSON("", input.checkedDocuments)
		} else {
			ordered, _ := json.Marshal(preferredCatalogDocuments(input.Snapshot.Source.URL, input.Snapshot.Product.Documents, officialSources, references))
			documents = string(ordered)
		}
		details = sourceProductDetailsJSON(input.Snapshot.Product.productDetails())
		sourceParts = sourcePartsJSON(input.Snapshot.Product.SourceParts)
		archive, err = catalogSourceJSON(input.Snapshot.sourceRecord)
		if err != nil {
			return false, err
		}
	}
	result, err := db.ExecContext(ctx, `UPDATE products SET content_status=$1,content_error=NULLIF($2,''),
		title=CASE WHEN $1='error' THEN title ELSE $3 END,
		description=CASE WHEN $1='error' THEN description ELSE $4 END,
		short_description=CASE WHEN $1='error' THEN short_description ELSE $5 END,
		seo_title=CASE WHEN $1='error' THEN seo_title ELSE $6 END,
		meta_description=CASE WHEN $1='error' THEN meta_description ELSE $7 END,
		specifications_json=CASE WHEN $1='error' THEN specifications_json ELSE $8 END,
		review_notes_json=CASE WHEN $1='error' THEN review_notes_json ELSE $9 END,
		source_snapshot_json=COALESCE(NULLIF($10,''),source_snapshot_json),
		document_urls_json=CASE WHEN $1='error' THEN document_urls_json ELSE COALESCE($11,document_urls_json) END,
		source_payload_json=COALESCE(NULLIF($12,''),source_payload_json),
		product_details_json=COALESCE($13,product_details_json),
		manufacturer_sources_json=CASE WHEN $1='error' THEN manufacturer_sources_json ELSE $14 END,
		product_parts_json=CASE WHEN $1='error' THEN product_parts_json ELSE $15 END,
		manufacturer_references_json=CASE WHEN $1='error' THEN manufacturer_references_json ELSE $16 END,
		source_parts_json=COALESCE($17,source_parts_json)
		WHERE product_key=$18 AND source_revision=$19 AND site=$20 AND current=1
		AND (content_status='pending' OR ($21 AND $1<>'error'))`,
		state, input.Error, input.Title, input.Description, input.ShortDescription, input.SEOTitle, input.MetaDescription, string(specs), string(notes), snapshot, documents, archive, details,
		string(sourcesJSON), string(partsJSON), string(referencesJSON), sourceParts, input.Key, input.Revision, input.Site, input.refresh)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func normalizeCatalogParts(input []catalogPart) []catalogPart {
	parts := make([]catalogPart, 0, len(input))
	seenParts := make(map[catalogPart]bool, len(input))
	for _, part := range input {
		part.Name, part.Details = strings.TrimSpace(part.Name), strings.TrimSpace(part.Details)
		switch part.Kind {
		case "component", "included_accessory", "optional_accessory", "accessory":
			if part.Name != "" && !seenParts[part] {
				parts = append(parts, part)
				seenParts[part] = true
			}
		}
	}
	return parts
}
