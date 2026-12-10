package source

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Store opens the read-only SQLite datasets produced by the importer.
type Store struct {
	sitesDir   string
	groupsFile string
	connMu     sync.Mutex
	conns      map[string]*siteConn
	cache      sync.Map
	nCache     int64
	cacheMu    sync.Mutex
	groupsMu   sync.Mutex
}

func New(sitesDir, groupsFile string) *Store {
	return &Store{sitesDir: sitesDir, groupsFile: groupsFile, conns: make(map[string]*siteConn)}
}

func (store *Store) ClearCache() {
	store.cache.Range(func(key, _ any) bool {
		store.cache.Delete(key)
		return true
	})
}

type M = map[string]any

type NotFound struct{ Message string }

func (e NotFound) Error() string { return e.Message }

var siteNameRe = regexp.MustCompile(`^[\w.\-]+$`)

func ValidSite(site string) bool { return siteNameRe.MatchString(site) }

type siteConn struct {
	db    *sql.DB
	mtime time.Time
}

func (store *Store) Path(site string) (string, time.Time, bool) {
	if !siteNameRe.MatchString(site) {
		return "", time.Time{}, false
	}
	p := filepath.Join(store.sitesDir, site+".db")
	st, err := os.Stat(p)
	if err != nil {
		return "", time.Time{}, false
	}
	return p, st.ModTime(), true
}

func (store *Store) Open(site string) (*sql.DB, time.Time, error) {
	p, mt, ok := store.Path(site)
	if !ok {
		return nil, mt, NotFound{"Chưa có dữ liệu cho " + site}
	}
	store.connMu.Lock()
	defer store.connMu.Unlock()
	if c, ok := store.conns[site]; ok && c.mtime.Equal(mt) {
		return c.db, mt, nil
	} else if ok {
		c.db.Close()
	}
	db, err := sql.Open("sqlite3", "file:"+p+"?mode=ro&_query_only=1&cache=private")
	if err != nil {
		return nil, mt, err
	}
	db.SetMaxOpenConns(8)
	store.conns[site] = &siteConn{db, mt}
	return db, mt, nil
}

func (store *Store) AvailableSites() []string {
	files, _ := filepath.Glob(filepath.Join(store.sitesDir, "*.db"))
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".db"))
	}
	sort.Strings(out)
	return out
}

func (store *Store) siteMeta(site string) (M, error) {
	db, mt, err := store.Open(site)
	if err != nil {
		return nil, err
	}
	return cached(store, fmt.Sprintf("meta|%s|%d", site, mt.UnixNano()), func() (M, error) {
		rows, err := db.Query(`SELECT key, value FROM meta`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := M{}
		for rows.Next() {
			var k, v string
			rows.Scan(&k, &v)
			var x any
			json.Unmarshal([]byte(v), &x)
			m[k] = x
		}
		return m, rows.Err()
	})
}

func cached[T any](store *Store, key string, fn func() (T, error)) (T, error) {
	if v, ok := store.cache.Load(key); ok {
		return v.(T), nil
	}
	v, err := fn()
	if err != nil {
		return v, err
	}
	store.cacheMu.Lock()
	store.nCache++
	if store.nCache > 5000 {
		store.cache.Range(func(k, _ any) bool { store.cache.Delete(k); return true })
		store.nCache = 0
	}
	store.cacheMu.Unlock()
	store.cache.Store(key, v)
	return v, nil
}
