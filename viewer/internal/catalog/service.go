package catalog

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"strings"
	"sync"

	"crawlviewer/internal/images"
	"crawlviewer/internal/source"
)

const (
	JobPath       = "/api/jobs/catalog"
	JobStatusPath = JobPath + "/status"
)

type M = map[string]any
type ManufacturerResearch interface {
	CatalogCandidateURLs(context.Context, source.M) ([]string, error)
	CatalogPDFMatches(context.Context, []byte, string) bool
}

// Service coordinates catalog content and image jobs for the imported sites.
type Service struct {
	sources      *source.Store
	images       *images.Service
	baseDir      string
	isAdmin      func(*http.Request) bool
	manufacturer ManufacturerResearch

	dbMu        sync.Mutex
	databases   map[string]*catalogDatabase
	postgresURL string
	postgres    *sql.DB
	jobMu       sync.Mutex
	jobs        map[catalogRunKey]*catalogRun
	imageSlot   chan struct{}
	contentSlot chan struct{}
}

func New(sources *source.Store, images *images.Service, baseDir string, isAdmin func(*http.Request) bool, manufacturer ManufacturerResearch) *Service {
	return &Service{
		sources: sources, images: images, baseDir: baseDir, isAdmin: isAdmin,
		manufacturer: manufacturer,
		databases:    make(map[string]*catalogDatabase),
		postgresURL:  strings.TrimSpace(os.Getenv("CATALOG_DATABASE_URL")),
		jobs:         make(map[catalogRunKey]*catalogRun),
		imageSlot:    make(chan struct{}, 1), contentSlot: make(chan struct{}, 1),
	}
}

// InitializePostgres publishes the catalog schema and views even before a site is imported.
func (service *Service) InitializePostgres(ctx context.Context) error {
	if service.postgresURL == "" {
		return nil
	}
	service.dbMu.Lock()
	defer service.dbMu.Unlock()
	_, err := service.postgresPool(ctx)
	return err
}

func (service *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/catalog/", service.serveAdmin)
	mux.HandleFunc(JobPath, service.serveJob)
	mux.HandleFunc(JobStatusPath, service.serveJob)
}
