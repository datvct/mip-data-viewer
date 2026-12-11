package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestSeedCatalogReusesSavedImageAndSkipsUnchangedRows(t *testing.T) {
	ctx := context.Background()
	src, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	src.SetMaxOpenConns(1)
	mustExecCatalogSQL(t, src, `CREATE TABLE content (
		id INTEGER PRIMARY KEY, cid TEXT, url TEXT, title TEXT, image TEXT, sku TEXT, brand TEXT, category TEXT,
		chash TEXT, crawled_at TEXT, n_images INTEGER, kind TEXT, visible INTEGER,
		processed_image_source TEXT, processed_image_url TEXT, processed_image_key TEXT
	);
	INSERT INTO content (id,cid,url,title,image,kind,visible,processed_image_source,processed_image_url)
	VALUES
		(1,'a','https://site.test/p/a','A','/a.png','product',1,'https://site.test/a.png','http://minio.test:9000/clean/a.png'),
		(2,'b','https://site.test/p/b','B','/b-new.png','product',1,'https://site.test/b-old.png','http://minio.test:9000/clean/b.png'),
		(3,'c','https://site.test/p/c','C',NULL,'product',1,NULL,NULL),
		(4,'post','https://site.test/blog/post','Bài viết','/post.png','page',1,NULL,NULL),
		(5,'list','https://site.test/catalog','Danh sách','/list.png','listing',1,NULL,NULL),
		(6,'hidden','https://site.test/p/hidden','Sản phẩm ẩn','/hidden.png','product',0,NULL,NULL)`)

	dest, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer dest.Close()
	dest.SetMaxOpenConns(1)
	mustExecCatalogSQL(t, dest, catalogTables+"CREATE VIEW IF NOT EXISTS "+publishableProducts)
	mustExecCatalogSQL(t, dest, `CREATE TABLE writes (source_id BIGINT);
		CREATE TRIGGER track_write AFTER UPDATE ON products BEGIN INSERT INTO writes VALUES (NEW.source_id); END`)
	db := &catalogDatabase{DB: dest, site: "site.test"}
	seed := func() {
		t.Helper()
		if err := seedCatalog(ctx, src, db, db.site); err != nil {
			t.Fatal(err)
		}
	}
	seed()
	assertImage := func(id int64, wantState, wantURL string) {
		t.Helper()
		var state, url string
		err := dest.QueryRow(`SELECT image_status,COALESCE(processed_image_url,'') FROM products WHERE source_id=$1`, id).Scan(&state, &url)
		if err != nil || state != wantState || url != wantURL {
			t.Fatalf("product %d: image state %q, URL %q, err %v", id, state, url, err)
		}
	}
	assertImage(1, "ready", "http://minio.test:9000/clean/a.png")
	assertImage(2, "pending", "")
	assertImage(3, "missing", "")
	var queued int
	if err := dest.QueryRow("SELECT count(*) FROM products").Scan(&queued); err != nil || queued != 3 {
		t.Fatalf("catalog contains %d rows, want 3 visible products, err %v", queued, err)
	}
	mustExecCatalogSQL(t, dest, `UPDATE products SET content_status='ready',title='A',description='Mô tả A',
		short_description='Mô tả ngắn A',seo_title='Tiêu đề SEO A',meta_description='Mô tả SEO A' WHERE source_id=1`)
	mustExecCatalogSQL(t, dest, "DELETE FROM writes")

	seed()
	var writes int
	if err := dest.QueryRow("SELECT count(*) FROM writes").Scan(&writes); err != nil || writes != 0 {
		t.Fatalf("unchanged catalog run made %d writes, err %v", writes, err)
	}
	var publishable int
	if err := dest.QueryRow("SELECT count(*) FROM publishable_products").Scan(&publishable); err != nil || publishable != 1 {
		t.Fatalf("publishable products = %d, err %v", publishable, err)
	}

	mustExecCatalogSQL(t, src, "UPDATE content SET image='/a-new.png' WHERE id=1")
	mustExecCatalogSQL(t, src, "UPDATE content SET visible=0 WHERE id=3")
	seed()
	assertImage(1, "pending", "")
	var contentState string
	if err := dest.QueryRow("SELECT content_status FROM products WHERE source_id=1").Scan(&contentState); err != nil || contentState != "ready" {
		t.Fatalf("content after image change: %q, err %v", contentState, err)
	}
	var current int
	if err := dest.QueryRow("SELECT current FROM products WHERE source_id=3").Scan(&current); err != nil || current != 0 {
		t.Fatalf("removed source product is current=%d, err %v", current, err)
	}

	mustExecCatalogSQL(t, src, `UPDATE content SET processed_image_source='https://site.test/a-new.png',
		processed_image_url='http://minio.test:9000/clean/a-new.png' WHERE id=1`)
	seed()
	assertImage(1, "ready", "http://minio.test:9000/clean/a-new.png")
}

func TestCatalogOutputRequiresReadyContentAndImage(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := initSQLiteCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}

	revision := strings.Repeat("r", 64)
	draft := catalogContentResult{
		Site: "fixture.test", Revision: revision, Status: "draft",
		Title: " Cảm biến áp suất XP-24 ", Description: "## Đặc điểm\n\nDùng nguồn 24 V.",
		ShortDescription: "Cảm biến XP-24 dùng nguồn 24 V.", SEOTitle: "Cảm biến áp suất XP-24",
		MetaDescription: "Thông tin cảm biến áp suất XP-24 với nguồn cấp 24 V.",
		Parts: []catalogPart{
			{Name: "Đầu nối M12", Details: "Đi kèm", Kind: "included_accessory"},
		},
		Specs: []catalogSpec{
			{Name: "Nguồn cấp", Value: "24 V"},
			{Name: "Model", Value: "XP‑24"},
			{Name: "Xuất xứ", Value: "Trung Quốc"},
			{Name: "Hãng sản xuất", Value: "Tonghui"},
			{Name: "Bảo hành", Value: "12 tháng"},
		},
		Snapshot: &catalogProductSnapshot{
			Product: catalogOriginalProduct{
				Title: "Tên gốc XP-24", Price: 590000, ImageURLs: []string{"https://fixture.test/xp.png"},
				Documents: []string{"/pdf/manual.pdf?download=1", "https://fixture.test/pdf/manual.pdf?download=1", "javascript:alert(1)"},
				SourceParts: []catalogSourceParts{
					{Accessories: json.RawMessage(`[{"sku":"M12","quantity":2}]`)},
				},
			},
			Source: catalogProductSource{Site: "fixture.test", ID: 1, URL: "https://fixture.test/xp-24"},
			sourceRecord: M{
				"data":                json.RawMessage(`{"metadata":{"variants":[{"code":"XP-24-L"}],"documentUrls":["/pdf/manual.pdf?download=1"]}}`),
				"clean":               json.RawMessage(`{"text":"Đo áp suất","specs":[["Nguồn cấp","24 V"]]}`),
				"processed_image_key": "private/object.webp",
			},
		},
	}
	draft.Snapshot.Product.Specs = draft.Specs
	for _, tc := range []struct {
		name       string
		imageState string
		imageURL   string
		change     func(*catalogContentResult)
		wantState  string
	}{
		{"ok", "ready", "https://minio.test/ok.webp", nil, "ready"},
		{"invalid-format", "ready", "https://minio.test/review.webp", func(result *catalogContentResult) {
			result.Description = "# Mô tả\n[Trang liên hệ](https://fixture.test/contact)"
			result.SEOTitle = strings.Repeat("á", 91)
		}, "review"},
		{"retains-factual-notes", "ready", "https://minio.test/notes.webp", func(result *catalogContentResult) {
			result.ReviewNotes = []string{"Nguồn có hai mức điện áp."}
		}, "review"},
		{"image-needs-review", "review", "", nil, "ready"},
		{"missing-image-url", "ready", "", nil, "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := draft
			result.Key = tc.name
			if tc.change != nil {
				tc.change(&result)
			}
			_, err := db.Exec(`INSERT INTO products (product_key,site,source_id,content_id,source_url,original_title,
					original_image,source_revision,sku,brand,category,image_status,processed_image_url)
				VALUES ($1,$2,1,'','https://fixture.test/xp-24', 'XP-24','',$3,'XP-24','','',$4,$5)`,
				result.Key, result.Site, revision, tc.imageState, tc.imageURL)
			if err != nil {
				t.Fatal(err)
			}
			if saved, err := updateCatalogContent(ctx, db, result); err != nil || !saved {
				t.Fatalf("save: %v, %v", saved, err)
			}
			var state, notes string
			if err := db.QueryRow("SELECT content_status,review_notes_json FROM products WHERE product_key=$1", result.Key).Scan(&state, &notes); err != nil || state != tc.wantState {
				t.Fatalf("content state %q, notes %s, err %v", state, notes, err)
			}
			if tc.name == "ok" {
				const crawledManual = `["https://fixture.test/pdf/manual.pdf?download=1"]`
				var documents string
				if err := db.QueryRow("SELECT document_urls_json FROM products WHERE product_key='ok'").Scan(&documents); err != nil || documents != crawledManual {
					t.Fatalf("documents from crawl = %s, err %v", documents, err)
				}
				mustExecCatalogSQL(t, db, `UPDATE products SET
					manufacturer_sources_json='["https://manufacturer.test/XP-24.pdf"]',
					manufacturer_references_json='[{"url":"https://manufacturer.test/XP-24.pdf","specifications":[{"name":"Nguồn cấp","value":"12 V","context":"XP-24-L"}]}]',
					document_urls_json='["https://manufacturer.test/XP-24.pdf","https://fixture.test/pdf/manual.pdf?download=1"]',
					product_parts_json='[{"name":"Đầu nối M12","kind":"included_accessory"},{"name":"Giá lắp","details":"XP-14","kind":"optional_accessory"}]'
					WHERE product_key='ok'`)
			}
			if tc.name == "retains-factual-notes" && !strings.Contains(notes, result.ReviewNotes[0]) {
				t.Fatalf("missing factual note in %s", notes)
			}
			if tc.name == "invalid-format" {
				for _, want := range []string{"vượt giới hạn", "chứa H1", "liên kết"} {
					if !strings.Contains(notes, want) {
						t.Fatalf("missing %q in %s", want, notes)
					}
				}
			}
		})
	}

	var count int
	if err := db.QueryRow("SELECT count(*) FROM publishable_products").Scan(&count); err != nil || count != 1 {
		t.Fatalf("publishable rows = %d, err %v", count, err)
	}
	const expectedDocuments = `["https://manufacturer.test/XP-24.pdf","https://fixture.test/pdf/manual.pdf?download=1"]`
	const expectedDetails = `[{"key":"model","name":"Model","value":"XP‑24"},{"key":"origin","name":"Xuất xứ","value":"Trung Quốc"},{"key":"manufacturer","name":"Hãng sản xuất","value":"Tonghui"},{"key":"warranty","name":"Bảo hành","value":"12 tháng"}]`
	var title, specs, image, snapshot, documents, details, primaryDocument, manufacturerSource string
	if err := db.QueryRow("SELECT title,specifications_json,image_url,source_snapshot_json,document_urls_json,product_details_json,primary_document_url,manufacturer_source_url FROM publishable_products").
		Scan(&title, &specs, &image, &snapshot, &documents, &details, &primaryDocument, &manufacturerSource); err != nil ||
		title != strings.TrimSpace(draft.Title) || !strings.Contains(specs, "24 V") || image != "https://minio.test/ok.webp" ||
		!strings.Contains(snapshot, "Tên gốc XP-24") || !strings.Contains(snapshot, "https://fixture.test/xp-24") ||
		documents != expectedDocuments || details != expectedDetails || primaryDocument != "https://manufacturer.test/XP-24.pdf" ||
		manufacturerSource != primaryDocument {
		t.Fatalf("publishable output title=%q specs=%s image=%q documents=%s primary=%q manufacturer=%q details=%s snapshot=%s err=%v", title, specs, image, documents, primaryDocument, manufacturerSource, details, snapshot, err)
	}
	mustExecCatalogSQL(t, db, "UPDATE products SET document_urls_json=NULL,product_details_json=NULL WHERE product_key='ok'")
	if err := initSQLiteCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT document_urls_json FROM publishable_products").Scan(&documents); err != nil || documents != expectedDocuments {
		t.Fatalf("backfilled documents = %q, err %v", documents, err)
	}
	mustExecCatalogSQL(t, db, `UPDATE products SET document_urls_json='["https://fixture.test/pdf/manual.pdf?download=1"]' WHERE product_key='ok'`)
	if err := initSQLiteCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT document_urls_json FROM publishable_products").Scan(&documents); err != nil || documents != expectedDocuments {
		t.Fatalf("existing documents with official link = %q, err %v", documents, err)
	}
	if err := db.QueryRow("SELECT product_details_json FROM publishable_products").Scan(&details); err != nil || details != expectedDetails {
		t.Fatalf("backfilled product details = %q, err %v", details, err)
	}
	var archive string
	if err := db.QueryRow("SELECT source_payload_json FROM products WHERE product_key='ok'").Scan(&archive); err != nil ||
		!strings.Contains(archive, `"variants":[{"code":"XP-24-L"}]`) || !strings.Contains(archive, "Đo áp suất") ||
		!strings.Contains(archive, "/pdf/manual.pdf?download=1") || strings.Contains(archive, "private/object.webp") {
		t.Fatalf("source payload = %q, err %v", archive, err)
	}
	request, err := json.Marshal(catalogDispatchInput{catalogProductSnapshot: *draft.Snapshot})
	if err != nil || strings.Contains(string(request), "XP-24-L") || strings.Contains(string(request), "Đo áp suất") {
		t.Fatalf("unexpected crawler payload sent to n8n: %s, err %v", request, err)
	}

	catalog := &catalogDatabase{DB: db, site: draft.Site}
	if err := prepareCatalogRun(ctx, catalog, []string{contentTask}, true); err != nil {
		t.Fatal(err)
	}
	pending, err := pendingCatalogContent(ctx, catalog, 0, 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("expected only the two review drafts to be queued, got %d, err %v", len(pending), err)
	}
	retryFailure := catalogContentResult{Site: draft.Site, Revision: revision, Key: "retains-factual-notes", Status: "error", Error: "Webhook unavailable"}
	if saved, err := updateCatalogContent(ctx, db, retryFailure); err != nil || !saved {
		t.Fatalf("save retry failure: %v, %v", saved, err)
	}
	var state, description, notes string
	if err := db.QueryRow("SELECT content_status,description,review_notes_json FROM products WHERE product_key=$1", retryFailure.Key).
		Scan(&state, &description, &notes); err != nil || state != "error" || description != draft.Description ||
		!strings.Contains(notes, "Nguồn có hai mức điện áp.") {
		t.Fatalf("retry failure state=%q description=%q notes=%s err=%v", state, description, notes, err)
	}
	refresh := draft
	refresh.Key, refresh.refresh = "ok", true
	refresh.Description = "Cảm biến XP-24 sử dụng nguồn 24 V."
	if saved, err := updateCatalogContent(ctx, db, refresh); err != nil || !saved {
		t.Fatalf("refresh ready content: %v, %v", saved, err)
	}
	var sources, parts, references, rawParts string
	if err := db.QueryRow(`SELECT description,manufacturer_sources_json,product_parts_json,manufacturer_references_json,source_parts_json,document_urls_json
		FROM publishable_products WHERE product_key='ok'`).
		Scan(&description, &sources, &parts, &references, &rawParts, &documents); err != nil || description != refresh.Description ||
		sources != `["https://manufacturer.test/XP-24.pdf"]` || !strings.Contains(parts, "Đầu nối M12") ||
		!strings.Contains(parts, "XP-14") || !strings.Contains(references, `"value":"12 V","context":"XP-24-L"`) ||
		documents != expectedDocuments || rawParts != `[{"accessories":[{"sku":"M12","quantity":2}]}]` {
		t.Fatalf("refresh description=%q sources=%s parts=%s references=%s source parts=%s err=%v", description, sources, parts, references, rawParts, err)
	}
}

func TestCatalogProductDetailsKeepsSourceMetadataAndWarrantyTerms(t *testing.T) {
	var body catalogSourceBody
	raw := `{"metadata":{"product":{"model":"XP-24","brand":"Tonghui","origin":"Trung Quốc","warranty":{"months":12,"terms":"Tính từ ngày giao, riêng đầu dò bảo hành 6 tháng."}},"record":{"warranty_terms":"Cần số sê-ri khi bảo hành."}}}`
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	details := body.productDetails([]catalogSpec{{Name: "Thông số khác", Value: "24 V"}, {Name: "Hãng sản xuất", Value: "Tonghui"}}, "Hãng khác")
	want := []catalogProductDetail{
		{Key: "manufacturer", Name: "Hãng sản xuất", Value: "Tonghui"},
		{Key: "model", Name: "Model", Value: "XP-24"},
		{Key: "origin", Name: "Xuất xứ", Value: "Trung Quốc"},
		{Key: "warranty", Name: "Điều kiện bảo hành", Value: "Tính từ ngày giao, riêng đầu dò bảo hành 6 tháng."},
		{Key: "warranty", Name: "Thời gian bảo hành", Value: "12 tháng"},
		{Key: "warranty", Name: "Điều kiện bảo hành", Value: "Cần số sê-ri khi bảo hành."},
	}
	if !slices.Equal(details, want) {
		t.Fatalf("details = %#v, want %#v", details, want)
	}
}

func mustExecCatalogSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}
