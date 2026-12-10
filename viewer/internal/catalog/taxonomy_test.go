package catalog

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
)

func TestNormalizeWebsiteCategory(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want []websiteCategory
	}{
		{
			"Nguồn DC | Bộ Nguồn Đa Năng, DC lập trình | Linear | Switching",
			[]websiteCategory{{"Nguồn và tải điện tử", "nguon-va-tai-dien-tu"}, {"Nguồn DC", "nguon-dc"}},
		},
		{
			"Máy Phân Tích Phổ, Spectrum Analyzer, Máy Phân Tích Phổ Cầm Tay",
			[]websiteCategory{{"RF và viễn thông", "rf-va-vien-thong"}, {"Máy phân tích phổ", "may-phan-tich-pho"}},
		},
		{
			"Thiết bị đóng gói › Máy dán nhãn",
			[]websiteCategory{{"Thiết bị đóng gói", "thiet-bi-dong-goi"}, {"Máy dán nhãn", "may-dan-nhan"}},
		},
		{"Nguồn DC, Nguồn AC", nil},
		{"Sản phẩm ngưng sản xuất, Sản phẩm khác", nil},
		{"Bộ nguồn đa năng", nil},
	} {
		if got := normalizeWebsiteCategory(tc.raw); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("normalize %q = %+v, want %+v", tc.raw, got, tc.want)
		}
	}
}

func TestWebsiteProductsRequireCategoryAndSourceIdentifiers(t *testing.T) {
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
	for _, product := range []struct{ key, sku, brand, category string }{
		{"ready", "ANEVT1000-800C(F)", "Ainuo", "Nguồn DC | Bộ Nguồn Đa Năng, DC lập trình | Linear | Switching"},
		{"ambiguous", "DC-AC", "Test", "Nguồn DC, Nguồn AC"},
		{"missing-brand", "DC", "", "Nguồn DC"},
		{"missing-sku", "", "Test", "Nguồn DC"},
	} {
		_, err := db.Exec(`INSERT INTO products(product_key,site,source_id,content_id,source_url,original_title,original_image,
			source_revision,sku,brand,category,title,description,short_description,seo_title,meta_description,
			processed_image_url,content_status,image_status)
			VALUES($1,'fixture',1,'cid','https://fixture.test/a','Nguồn','', 'r1',$2,$3,$4,
			'Nguồn','Mô tả','Mô tả ngắn','Tiêu đề','SEO','https://minio.test/a.webp','ready','ready')`,
			product.key, product.sku, product.brand, product.category)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := initSQLiteCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM website_products").Scan(&count); err != nil || count != 1 {
		t.Fatalf("website products = %d, err %v", count, err)
	}
	var sku, brand, path string
	if err := db.QueryRow("SELECT sku,brand,website_category_path_json FROM website_products").Scan(&sku, &brand, &path); err != nil ||
		sku != "ANEVT1000-800C(F)" || brand != "Ainuo" || path != websiteCategoryJSON("Nguồn DC") {
		t.Fatalf("unexpected website product %q %q %s, err %v", sku, brand, path, err)
	}
}
