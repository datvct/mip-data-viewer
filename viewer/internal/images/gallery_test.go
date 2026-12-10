package images

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"crawlviewer/internal/imageprocessor"
	"crawlviewer/internal/source"
)

func TestProductGallerySourcesExcludesPageChromeAndRecommendations(t *testing.T) {
	data := []byte(`{"imageUrls":["/first.jpg","/second.jpg","/icons/help.png","/related.jpg"],
		"metadata":{"mainHeading":"Waterun S5331R","inlineImages":[
		{"url":"/first.jpg","alt":"Waterun S5331R"},{"url":"/second.jpg","alt":"Waterun S5331R"},
		{"url":"/second.jpg#full","alt":"Waterun S5331R"},{"url":"/icons/help.png","alt":"Waterun S5331R"},
		{"url":"/related.jpg","alt":"Another device"}]}}`)
	got := productGallerySources("https://shop.example/p/waterun", "/first.jpg", "Robot Waterun S5331R", data)
	want := []string{"https://shop.example/first.jpg", "https://shop.example/second.jpg"}
	if !slices.Equal(got, want) {
		t.Fatalf("gallery = %v, want %v", got, want)
	}
}

func TestProductGalleryReusesSavedPhotoAndRetriesRemainingPhoto(t *testing.T) {
	dir := t.TempDir()
	sites := filepath.Join(dir, "sites")
	media := filepath.Join(dir, "fixture", "images")
	for _, folder := range []string{sites, media} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, filename := range []string{"first.png", "second.png"} {
		if err := os.WriteFile(filepath.Join(media, filename), []byte("\x89PNG\r\n\x1a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite3", filepath.Join(sites, "fixture.test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE content (id INTEGER PRIMARY KEY,title TEXT,image TEXT,url TEXT,cid TEXT,kind TEXT,visible INTEGER);
		CREATE TABLE body (id INTEGER PRIMARY KEY,blob BLOB);
		INSERT INTO content VALUES (1,'Waterun S5331R','/media/fixture/images/first.png','https://example.test/product','waterun','product',1)`); err != nil {
		t.Fatal(err)
	}
	var blob bytes.Buffer
	writer := zlib.NewWriter(&blob)
	_, _ = writer.Write([]byte(`{"imageUrls":["/media/fixture/images/first.png","/media/fixture/images/second.png"],
		"metadata":{"source_format":"products.jsonl"}}`))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO body VALUES (1,?)", blob.Bytes()); err != nil {
		t.Fatal(err)
	}

	webp := []byte("RIFF0000WEBPpayload")
	objects := make(map[string]bool)
	var mu sync.Mutex
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			_, _ = io.Copy(io.Discard, r.Body)
			objects[r.URL.Path] = true
			w.Header().Set("ETag", `"test-etag"`)
		case http.MethodGet:
			if !objects[r.URL.Path] {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/webp")
			w.Header().Set("Last-Modified", "Wed, 09 Dec 2026 00:00:00 GMT")
			w.Header().Set("ETag", `"test-etag"`)
			_, _ = w.Write(webp)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer storage.Close()
	for key, value := range map[string]string{
		"S3_ENDPOINT": storage.URL, "S3_PUBLIC_URL": storage.URL, "S3_BUCKET": "images",
		"S3_ACCESS_KEY": "fixture-user", "S3_SECRET_KEY": "fixture-secret", "S3_REGION": "us-east-1",
		"S3_PREFIX": "", "STORAGE_DRIVER": "s3",
	} {
		t.Setenv(key, value)
	}
	var calls atomic.Int32
	processor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "image/webp")
		review := "clear"
		if calls.Add(1) == 2 {
			review = "review"
		}
		w.Header().Set("X-Watermark-Review", review)
		_, _ = w.Write(webp)
	}))
	defer processor.Close()
	service := New(source.New(sites, ""), imageprocessor.New(processor.URL), dir, dir, nil)
	input := ProductInput{Site: "fixture.test", ID: 1}
	code, first := service.ProcessProduct(context.Background(), input)
	if code != http.StatusOK || first.Status != "review" || first.Saved || len(first.Images) != 2 ||
		first.URL == "" || first.Images[0].Status != "ready" || first.Images[1].URL != "" {
		t.Fatalf("initial gallery = %d %+v", code, first)
	}
	code, second := service.ProcessProduct(context.Background(), input)
	if code != http.StatusOK || !second.Saved || second.URL != first.URL || len(second.Images) != 2 ||
		second.Images[1].Status != "ready" || second.Images[1].URL == second.URL || calls.Load() != 3 {
		t.Fatalf("retried gallery = %d %+v, calls=%d", code, second, calls.Load())
	}
	code, alreadySaved := service.ProcessProduct(context.Background(), input)
	if code != http.StatusOK || !alreadySaved.Skipped || calls.Load() != 3 {
		t.Fatalf("reused gallery = %d %+v, calls=%d", code, alreadySaved, calls.Load())
	}
	data, err := json.Marshal(alreadySaved.Images)
	if err != nil || strings.Contains(string(data), "objectKey") {
		t.Fatalf("gallery output = %s, err = %v", data, err)
	}
	for _, image := range alreadySaved.Images {
		request := httptest.NewRequest(http.MethodGet, "/api/image/product-result?site=fixture.test&id=1&image="+image.ID, nil)
		response := httptest.NewRecorder()
		service.productImageResultAPI(response, request)
		if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), webp) {
			t.Fatalf("preview image %s = HTTP %d", image.ID, response.Code)
		}
	}
}
