package images

import (
	"database/sql"
	"net/http"
	"sync"

	"crawlviewer/internal/imageprocessor"
	"crawlviewer/internal/source"
)

// Service processes image previews and saves accepted product images.
type Service struct {
	sources           *source.Store
	baseDir, dumpsDir string
	processor         *imageprocessor.Client
	isAdmin           func(*http.Request) bool
	imageResultMu     sync.Mutex
	imageResultDB     *sql.DB
	productSlot       chan struct{}
	imageJobs         imageJobs
}

func New(sources *source.Store, processor *imageprocessor.Client, baseDir, dumpsDir string, isAdmin func(*http.Request) bool) *Service {
	return &Service{
		sources: sources, processor: processor, baseDir: baseDir, dumpsDir: dumpsDir, isAdmin: isAdmin,
		productSlot: make(chan struct{}, 1),
	}
}

type M = map[string]any

func (service *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/image/process", service.imageProcessAPI)
	mux.HandleFunc("/api/image/background", service.imageBackgroundAPI)
	mux.HandleFunc("GET /api/image/jobs/{id}", service.imageJobs.serve)
	mux.HandleFunc("/api/image/capabilities", service.imageCapabilitiesAPI)
	mux.HandleFunc("/api/image/source", imageSourceAPI)
	mux.HandleFunc("/api/image/sites", service.imageSitesAPI)
	mux.HandleFunc("/api/image/products", service.imageProductAPI)
	mux.HandleFunc("/api/image/process-product", service.processProductImageAPI)
	mux.HandleFunc("/api/image/product-result", service.productImageResultAPI)
}
