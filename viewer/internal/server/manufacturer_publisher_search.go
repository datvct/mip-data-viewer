package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var publisherDomainLabel = regexp.MustCompile(`^[a-z0-9]{3,40}$`)

type publisherSearchHit struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Subtype string `json:"subtype"`
}

func (scan *manufacturerScan) newCrawlResolver(ctx context.Context) *manufacturerResolver {
	resolver := newManufacturerResolver(ctx)
	resolver.savedSites = scan.savedManufacturerSites
	resolver.publisherIndex = queryPublisherIndex
	resolver.webSearches = configuredManufacturerWebSearches()
	return resolver
}

func (scan *manufacturerScan) savedManufacturerSites(ctx context.Context, site, brand, original string) []manufacturerLink {
	if site == "" || brand == "" {
		return nil
	}
	_, revision, exists := scan.store.Path(site)
	if !exists {
		return nil
	}
	rows, err := scan.db.QueryContext(ctx, `SELECT manufacturer_references_json FROM manufacturer_scan_results
		WHERE site = ? AND revision = ? AND state IN ('verified','collected') AND lower(json_extract(payload,'$.brand')) = lower(?)
		ORDER BY item_id DESC LIMIT 24`, site, revision.UnixNano(), brand)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var links []manufacturerLink
	for rows.Next() {
		var raw string
		var references []manufacturerLink
		if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &references) == nil {
			for _, ref := range references {
				if ref.Kind == "page" {
					links = append(links, ref)
				}
			}
		}
	}
	return manufacturerAttachmentSites(links, brand, original)
}

func (resolver *manufacturerResolver) searchPublisherIndexes(ctx context.Context, identity manufacturerIdentity, original string,
	hints []manufacturerLink,
) []manufacturerLink {
	model := manufacturerProductCode(identity)
	if resolver.publisherIndex == nil || model == "" {
		return nil
	}
	roots := manufacturerAttachmentSites(hints, identity.Brand, original)
	slices.SortStableFunc(roots, func(a, b manufacturerLink) int {
		return manufacturerDomainRank(b.URL, identity.Brand, original) - manufacturerDomainRank(a.URL, identity.Brand, original)
	})
	const maxSites = 4
	if label := searchIdentifier(identity.Brand); publisherDomainLabel.MatchString(label) {
		address := "https://www." + label + ".com/"
		if manufacturerDomainRank(address, identity.Brand, original) > 0 {
			roots = mergeManufacturerLinks(roots[:min(len(roots), maxSites-1)], []manufacturerLink{{URL: address}})
		}
	}
	roots = roots[:min(len(roots), maxSites)]
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hitsBySite := make([][]publisherSearchHit, len(roots))
	var group sync.WaitGroup
	for index, root := range roots {
		group.Add(1)
		go func() {
			defer group.Done()
			hitsBySite[index] = resolver.publisherIndex(ctx, root.URL, model)
		}()
	}
	group.Wait()
	var hits []publisherSearchHit
	for _, siteHits := range hitsBySite {
		hits = append(hits, siteHits...)
	}
	slices.SortStableFunc(hits, func(a, b publisherSearchHit) int {
		return publisherHitPriority(b) - publisherHitPriority(a)
	})
	var candidates []manufacturerLink
	for _, hit := range hits {
		link := manufacturerLink{URL: hit.URL, Title: hit.Title}
		if manufacturerDomainRank(link.URL, identity.Brand, original) > 0 && manufacturerPageCandidate(link) {
			candidates = append(candidates, link)
		}
	}
	return mergeManufacturerLinks(nil, candidates)
}

func publisherHitPriority(hit publisherSearchHit) int {
	switch hit.Subtype {
	case "product":
		return 4
	case "page":
		return 2
	case "spec":
		address, err := url.Parse(hit.URL)
		if err == nil {
			name := path.Base(address.Path)
			for _, suffix := range []string{"general", "overview", "lineup", "specifications", "output"} {
				if strings.HasSuffix(name, suffix) {
					return 3
				}
			}
		}
		return 1
	}
	return 0
}

func queryPublisherIndex(ctx context.Context, root, model string) []publisherSearchHit {
	target, err := url.Parse(root)
	if err != nil || !manufacturerCrawlURL(target) {
		return nil
	}
	target.Path = "/wp-json/wp/v2/search"
	target.RawQuery = url.Values{"search": {model}, "per_page": {"30"}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil
	}
	request.Header.Set("Accept", "application/json")
	response, err := documentPageClient.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	domain := registeredManufacturerDomain(root)
	if response.StatusCode != http.StatusOK || registeredManufacturerDomain(response.Request.URL.String()) != domain {
		return nil
	}
	var hits []publisherSearchHit
	if json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&hits) != nil {
		return nil
	}
	return slices.DeleteFunc(hits, func(hit publisherSearchHit) bool {
		return registeredManufacturerDomain(hit.URL) != domain
	})
}
