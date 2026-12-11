package server

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"crawlviewer/internal/auth"
	"crawlviewer/internal/catalog"
	"crawlviewer/internal/imageprocessor"
	"crawlviewer/internal/images"
	"crawlviewer/internal/ingest"
	"crawlviewer/internal/source"
)

// Run configures the viewer and starts its HTTP server.
func Run(assets fs.FS) {
	exe, _ := os.Executable()
	defaultDir := filepath.Dir(exe)
	if _, err := os.Stat(filepath.Join(defaultDir, "groups.json")); err != nil {
		defaultDir, _ = os.Getwd()
	}
	if len(os.Args) > 1 && os.Args[1] == "password" {
		auth.New(defaultDir, false).PasswordCLI(os.Args[2:])
		return
	}

	host := flag.String("host", "127.0.0.1", "địa chỉ lắng nghe (0.0.0.0 để chia sẻ trong mạng LAN)")
	port := flag.Int("port", 8765, "cổng")
	baseDir := flag.String("dir", defaultDir, "thư mục viewer (chứa groups.json và data/sites)")
	dumpsDir := flag.String("dumps", "", "thư mục DUM_MIP (mặc định: <dir>/../DUM_MIP)")
	pythonBin := flag.String("python", "python3", "lệnh python dùng để chạy importer.py")
	groupsFile := flag.String("groups", "", "file nhóm ngành (mặc định: <dir>/groups.json)")
	trustProxy := flag.Bool("trust-proxy", false, "tin header X-Forwarded-For từ proxy trong mạng nội bộ (dùng khi chạy Docker sau Caddy/nginx)")
	flag.Parse()

	accounts := auth.New(*baseDir, *trustProxy)
	created, err := accounts.BootstrapAdmin(os.Getenv("ADMIN_PASSWORD"))
	if err != nil {
		log.Fatalf("ADMIN_PASSWORD: %v", err)
	}
	if created {
		log.Print("Đã đặt mật khẩu quản trị từ biến ADMIN_PASSWORD")
	}
	if *dumpsDir == "" {
		*dumpsDir = filepath.Join(*baseDir, "..", "DUM_MIP")
	}
	*dumpsDir, _ = filepath.Abs(*dumpsDir)
	if *groupsFile == "" {
		*groupsFile = filepath.Join(*baseDir, "groups.json")
	}

	sitesDir := filepath.Join(*baseDir, "data", "sites")
	sources := source.New(sitesDir, *groupsFile)
	manufacturer, err := openManufacturerScan(sources, filepath.Join(*baseDir, "data"))
	if err != nil {
		log.Fatalf("Không mở được dữ liệu quét nguồn hãng: %v", err)
	}
	processor := imageprocessor.NewWithBackground(
		os.Getenv("IMAGE_PROCESSOR_URL"), os.Getenv("WITHOUTBG_PROCESSOR_URL"),
	)
	productImages := images.New(sources, processor, *baseDir, *dumpsDir, accounts.IsAdmin)
	catalogs := catalog.New(sources, productImages, *baseDir, accounts.IsAdmin, manufacturer)
	catalogInit, cancelCatalogInit := context.WithTimeout(context.Background(), 2*time.Minute)
	err = catalogs.InitializePostgres(catalogInit)
	cancelCatalogInit()
	if err != nil {
		log.Fatalf("Không khởi tạo được PostgreSQL cho catalog: %v", err)
	}
	importer := ingest.New(sources, *baseDir, *dumpsDir, *pythonBin)

	mux := http.NewServeMux()
	registerBrowseRoutes(mux, sources, productImages, manufacturer)
	manufacturer.register(mux, accounts.IsAdmin)
	mux.HandleFunc("/api/item/manufacturer", manufacturer.lookupHandler)
	productImages.RegisterRoutes(mux)
	catalogs.RegisterRoutes(mux)
	mux.Handle("/api/import/", importer)
	accounts.RegisterRoutes(mux, assets)
	mux.HandleFunc("/media/", serveMedia(*dumpsDir))
	mux.HandleFunc("/", serveUI(assets))

	addr := fmt.Sprintf("%s:%d", *host, *port)
	shown := *host
	if shown == "127.0.0.1" || shown == "0.0.0.0" {
		shown = "localhost"
	}
	log.Printf("Dữ liệu: %s (%d site)", sitesDir, len(sources.AvailableSites()))
	log.Printf("Đang chạy: http://%s:%d  (Ctrl+C để dừng)", shown, *port)
	if !accounts.HasUsers() {
		log.Printf("Chưa có tài khoản: mở http://%s:%d trên máy này để tạo tài khoản quản trị, hoặc chạy ./crawl-viewer password admin", shown, *port)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if n, err := productImages.MigrateLegacyResults(ctx); err != nil {
			log.Printf("Không đọc được danh sách ảnh đã lưu để đồng bộ: %v", err)
		} else if n > 0 {
			log.Printf("Đã chép %d URL ảnh từ kho cũ vào dòng sản phẩm.", n)
		}
	}()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		catalogs.BackfillSourcePayloads(ctx)
	}()
	go sources.Overview(nil) // tính sẵn số liệu tổng quan để lần mở đầu tiên không phải chờ
	srv := &http.Server{
		Addr:              addr,
		Handler:           accounts.RequireLogin(mux, catalog.JobPath, catalog.JobStatusPath),
		ReadHeaderTimeout: 20 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
