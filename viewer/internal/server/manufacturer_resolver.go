package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"crawlviewer/internal/source"
	"golang.org/x/net/publicsuffix"
	"golang.org/x/sync/singleflight"
)

const manufacturerSearchConcurrency = 3

type manufacturerResolver struct {
	ctx            context.Context
	batch          bool
	searchSlot     chan struct{}
	pageSlot       chan struct{}
	pdfSlot        chan struct{}
	mu             sync.Mutex
	pages          map[string]manufacturerPage
	fetch          singleflight.Group
	verified       map[string]manufacturerScanResult
	models         singleflight.Group
	documents      map[string]string
	readPDF        singleflight.Group
	searches       singleflight.Group
	searchHits     map[string]manufacturerSearchHits
	knownPages     map[string][]string
	sitemaps       map[string][]manufacturerLink
	savedSites     func(context.Context, string, string, string) []manufacturerLink
	publisherIndex func(context.Context, string, string) []publisherSearchHit
	webSearches    []manufacturerWebSearch
}

type manufacturerSearchHits struct {
	links   []manufacturerLink
	expires time.Time
}

func newManufacturerResolver(ctx context.Context) *manufacturerResolver {
	return &manufacturerResolver{
		ctx: ctx, searchSlot: make(chan struct{}, manufacturerSearchConcurrency), pageSlot: make(chan struct{}, 10), pdfSlot: make(chan struct{}, 3),
		pages:    make(map[string]manufacturerPage),
		verified: make(map[string]manufacturerScanResult), documents: make(map[string]string),
		searchHits: make(map[string]manufacturerSearchHits),
		knownPages: make(map[string][]string),
		sitemaps:   make(map[string][]manufacturerLink),
	}
}

func manufacturerProductCode(identity manufacturerIdentity) string {
	clean := func(value string) string {
		value = strings.TrimSpace(value)
		words := strings.Fields(value)
		brand := strings.Fields(identity.Brand)
		if len(brand) > 0 && len(words) > len(brand) && strings.EqualFold(strings.Join(words[:len(brand)], " "), strings.Join(brand, " ")) {
			value = strings.Join(words[len(brand):], " ")
		}
		if strings.HasSuffix(strings.ToLower(value), " series") || len(strings.Fields(value)) > 4 || manufacturerDescriptiveRange.MatchString(value) ||
			strings.IndexFunc(value, unicode.IsDigit) < 0 {
			return ""
		}
		return value
	}
	model, sku := clean(identity.Model), clean(identity.SKU)
	if model == "" {
		model = sku
	}
	if model == "" || (sku != "" && searchIdentifier(model) != searchIdentifier(sku) && !manufacturerExactCode(identity.Title, model)) {
		return ""
	}
	if !manufacturerExactCode(identity.Title, model) {
		if end := strings.LastIndexAny(model, "-._/"); end >= 3 {
			prefix := strings.ToLower(model[:end+1])
			for _, other := range manufacturerVariant.FindAllString(identity.Title, -1) {
				if strings.HasPrefix(strings.ToLower(other), prefix) && searchIdentifier(model) != searchIdentifier(other) {
					return ""
				}
			}
		}
	}
	return model
}

var manufacturerVariant = regexp.MustCompile(`(?i)\b[a-z0-9]+(?:[-._/][a-z0-9]+)+(?:\([a-z0-9]+\))?`)
var manufacturerDescriptiveRange = regexp.MustCompile(`(?i)\b\d+(?:\.\d+)?\s*[-~–]\s*\d+(?:\.\d+)?\s*(?:ghz|mhz|khz|hz)\b`)
var manufacturerAttachmentSeries = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([a-z]{1,12}[-_]?[0-9]{2,8}[a-z]?)[ _-]+series\b`)
var manufacturerDetachedSuffix = regexp.MustCompile(`(?i)^[ \t]+(?:\([a-z0-9]{1,4}\)|(?:series|family)\b)`)
var manufacturerPlusSuffix = regexp.MustCompile(`(?i)^(?:[ \t]*\+|[ \t]+plus\b)`)
var manufacturerRelatedHeading = regexp.MustCompile(`(?i)related products?|similar products?|accessories|replacement for|compatible with|product comparison|sản phẩm liên quan|sản phẩm tương tự|phụ kiện tương thích|verwandte produkte`)
var manufacturerRelatedSection = regexp.MustCompile(`(?i)^\s*(?:related products?|similar products?|compatible products?|sản phẩm liên quan|sản phẩm tương tự|verwandte produkte)\s*[:：]?\s*$`)

const manufacturerModelSeparators = "-._/+‐‑‒–—−"

func manufacturerExactCode(text, code string) bool {
	return manufacturerCodeMatcher(code)(text)
}

func manufacturerCodeMatcher(code string) func(string) bool {
	model := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' {
			return unicode.ToLower(r)
		}
		return -1
	}, manufacturerPlusSigns.Replace(code))
	if len(model) < 3 || len(model) > 64 {
		return func(string) bool { return false }
	}
	if strings.IndexFunc(model, unicode.IsLetter) < 0 {
		code = strings.TrimSpace(code)
		return func(text string) bool { return strings.EqualFold(strings.TrimSpace(text), code) }
	}
	pieces := make([]string, 0, len(model))
	for _, char := range model {
		if char == '+' {
			pieces = append(pieces, `(?:\+|plus)`)
		} else {
			pieces = append(pieces, regexp.QuoteMeta(string(char)))
		}
	}
	pattern := regexp.MustCompile(`(?i)` + strings.Join(pieces, `[-_.()/‐‑‒–—− \t]{0,3}`))
	return func(text string) bool {
		text = manufacturerPlusSigns.Replace(text)
		for _, match := range pattern.FindAllStringIndex(text, -1) {
			before := strings.TrimRight(text[:match[0]], "(")
			last, width := utf8.DecodeLastRuneInString(before)
			if strings.ContainsRune(manufacturerModelSeparators, last) {
				last, _ = utf8.DecodeLastRuneInString(before[:len(before)-width])
			}
			after := strings.TrimLeft(text[match[1]:], ")")
			first, width := utf8.DecodeRuneInString(after)
			if strings.ContainsRune(manufacturerModelSeparators+"(", first) {
				first, _ = utf8.DecodeRuneInString(after[width:])
			}
			if !unicode.IsLetter(last) && !unicode.IsDigit(last) && !unicode.IsLetter(first) && !unicode.IsDigit(first) &&
				!manufacturerDetachedSuffix.MatchString(after) && !manufacturerPlusSuffix.MatchString(after) {
				return true
			}
		}
		return false
	}
}

func registeredManufacturerDomain(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || !documentWebURL(u) {
		return ""
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(u.Hostname()))
	if err != nil {
		return ""
	}
	return domain
}

func manufacturerDomainRank(raw, brand, original string) int {
	domain := registeredManufacturerDomain(raw)
	label, _, _ := strings.Cut(domain, ".")
	key := searchIdentifier(brand)
	if len(key) < 3 || domain == "" || domain == registeredManufacturerDomain(original) || !strings.HasPrefix(raw, "https://") {
		return 0
	}
	if searchIdentifier(label) == key {
		return 2
	}
	normalized := searchIdentifier(label)
	suffix, matches := strings.CutPrefix(normalized, key)
	if !matches {
		suffix, matches = strings.CutSuffix(normalized, key)
	}
	if matches && suffix != "" {
		for _, seller := range []string{"shop", "store", "dealer", "reseller", "distributor", "sale", "parts"} {
			if strings.Contains(suffix, seller) {
				return 0
			}
		}
		return 1
	}
	return 0
}

func manufacturerOfficialPage(page manufacturerPage, brand, original string) bool {
	rank := manufacturerDomainRank(page.URL, brand, original)
	if rank == 2 {
		return true
	}
	if rank == 0 {
		return false
	}
	marker := regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])` + regexp.QuoteMeta(strings.TrimSpace(brand)) + `(?:$|[^\p{L}\p{N}])`)
	return marker.MatchString(page.Publisher)
}

func manufacturerPageEvidence(page manufacturerPage, model string) string {
	heading := page.Heading
	if heading == "" {
		heading = page.Title
	}
	if heading != "" && !manufacturerRelatedHeading.MatchString(heading) && manufacturerExactCode(heading, model) {
		return heading
	}
	for _, cell := range page.ModelCells {
		if searchIdentifier(cell) == searchIdentifier(model) {
			return "Model: " + cell
		}
	}
	return ""
}

func manufacturerAttachmentURLs(item source.M) []manufacturerLink {
	var data struct {
		Metadata struct {
			DocumentURLs []string `json:"documentUrls"`
		} `json:"metadata"`
	}
	raw, _ := item["data"].(json.RawMessage)
	_ = json.Unmarshal(raw, &data)
	original, _ := item["url"].(string)
	base, err := url.Parse(original)
	if err != nil {
		return nil
	}
	var links []manufacturerLink
	for _, raw := range data.Metadata.DocumentURLs {
		normalized := normalizeDocumentURL(raw)
		if normalized == "" {
			continue
		}
		target, err := base.Parse(normalized)
		if err == nil && manufacturerCrawlURL(target) {
			title := documentURLName(target)
			if title == "" {
				title = target.Hostname()
			}
			kind := manufacturerDocumentKind(target)
			if kind == "" {
				kind = "document"
			}
			if normalized != strings.TrimSpace(raw) && kind == "document" {
				kind = "download"
			}
			links = append(links, manufacturerLink{URL: target.String(), Title: title, Kind: kind})
		}
	}
	return mergeManufacturerLinks(nil, links)
}

func manufacturerSeriesHint(attachments []manufacturerLink) string {
	for _, link := range attachments {
		if fields := manufacturerAttachmentSeries.FindStringSubmatch(link.Title); len(fields) == 2 {
			return strings.ToUpper(fields[1])
		}
	}
	return ""
}

func (resolver *manufacturerResolver) resolve(ctx context.Context, item source.M, deep bool) manufacturerScanResult {
	identity := manufacturerIdentityFor(item)
	original, _ := item["url"].(string)
	model := manufacturerProductCode(identity)
	result := manufacturerScanResult{Brand: identity.Brand, Model: model, State: "missing", Issue: "Chưa tìm được trang hãng hoặc tài liệu có đúng mã."}
	if model == "" || len(searchIdentifier(identity.Brand)) < 3 {
		result.Issue = "Thiếu mã hãng hoặc thương hiệu đủ rõ để xác minh."
		return result
	}
	key := registeredManufacturerDomain(original) + "\x00" + searchIdentifier(identity.Brand) + "\x00" + searchIdentifier(model)
	value, _, _ := resolver.models.Do(key, func() (any, error) {
		resolver.mu.Lock()
		cached, exists := resolver.verified[key]
		resolver.mu.Unlock()
		if exists {
			return cached, nil
		}
		verified := resolver.findEvidence(ctx, item, result, original, deep)
		if verified.State == "verified" {
			resolver.mu.Lock()
			if len(resolver.verified) >= 256 {
				for oldest := range resolver.verified {
					delete(resolver.verified, oldest)
					break
				}
			}
			resolver.verified[key] = verified
			resolver.mu.Unlock()
		}
		return verified, nil
	})
	return value.(manufacturerScanResult)
}

func (resolver *manufacturerResolver) findEvidence(ctx context.Context, item source.M, result manufacturerScanResult, original string, deep bool) manufacturerScanResult {
	model, brand := result.Model, result.Brand
	budget := 11 * time.Second
	if deep {
		budget = 36 * time.Second
		ctx = context.WithValue(ctx, manufacturerThoroughRead{}, true)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if page, evidence := resolver.findKnownPage(brand, original, model); evidence != "" {
		resolver.acceptManufacturerPage(ctx, &result, page, evidence)
		return result
	}
	attachments := manufacturerAttachmentURLs(item)
	if resolver.verifyCandidates(ctx, &result, attachments, original, false) {
		return result
	}
	var issues error
	successful := false
	type searchQuery struct{ query, engines, language string }
	exact := model + " " + brand
	var queries []searchQuery
	if series := manufacturerSeriesHint(attachments); series != "" {
		title, _ := item["title"].(string)
		terms := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(title, model, ""), brand, ""))
		if terms == "" || len(strings.Fields(terms)) > 7 || strings.IndexFunc(terms, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
			terms = "specifications"
		}
		queries = append(queries, searchQuery{brand + " " + series + " Series " + terms, manufacturerPrimarySearchEngines, "all"})
	}
	queries = append(queries,
		searchQuery{exact + " datasheet", manufacturerPrimarySearchEngines, "all"},
		searchQuery{exact + " datasheet", manufacturerPrimarySearchEngines, "en-US"},
		searchQuery{exact, manufacturerPrimarySearchEngines, "all"},
		searchQuery{brand + " " + model + " official product", manufacturerPrimarySearchEngines, "en-US"})
	if deep {
		queries = append(queries, searchQuery{exact + " filetype:pdf", "bing,brave", "all"})
	}
	checked := make(map[string]bool)
	candidateSeen := make(map[string]bool)
	matches := manufacturerCodeMatcher(model)
	for _, search := range queries {
		if ctx.Err() != nil {
			break
		}
		hits, err := resolver.search(ctx, search.query, search.engines, search.language)
		if err != nil {
			issues = errors.Join(issues, err)
			continue
		}
		successful = true
		hits = slices.DeleteFunc(hits, func(hit manufacturerLink) bool {
			rank := manufacturerDomainRank(hit.URL, brand, original)
			if len(result.candidates) < 8 && !candidateSeen[hit.URL] &&
				(rank > 0 || matches(hit.Title) || matches(hit.Content)) {
				candidateSeen[hit.URL] = true
				hit.Content = ""
				result.candidates = append(result.candidates, hit)
			}
			if checked[hit.URL] || rank == 0 {
				return true
			}
			checked[hit.URL] = true
			return false
		})
		scores := make(map[string]int, len(hits))
		for _, hit := range hits {
			scores[hit.URL] = manufacturerCandidateScore(hit, result, original)
		}
		slices.SortStableFunc(hits, func(a, b manufacturerLink) int { return scores[b.URL] - scores[a.URL] })
		if resolver.verifyCandidates(ctx, &result, hits, original, false) {
			return result
		}
		if deep && ctx.Err() == nil && resolver.verifyCandidates(ctx, &result, hits[:min(2, len(hits))], original, true) {
			return result
		}
	}
	if ctx.Err() == nil {
		listing := resolver.readPage(ctx, original, false)
		candidates := append(listing.Links, listing.References...)
		if resolver.verifyCandidates(ctx, &result, candidates, original, false) {
			return result
		}
	}
	if !successful && issues != nil {
		result.State, result.Issue = "retry", strings.Split(issues.Error(), "\n")[0]
		result.providerUnavailable = ctx.Err() == nil
	} else if ctx.Err() != nil {
		result.State, result.Issue = "retry", "Lượt đối chiếu nguồn hết thời gian."
	}
	return result
}

func manufacturerCandidateScore(link manufacturerLink, result manufacturerScanResult, original string) int {
	score := manufacturerDomainRank(link.URL, result.Brand, original)
	target, err := url.Parse(link.URL)
	if err == nil && (manufacturerExactCode(link.Title, result.Model) ||
		manufacturerExactCode(strings.TrimSuffix(path.Base(target.Path), path.Ext(target.Path)), result.Model)) {
		score += 4
	}
	return score
}

func (resolver *manufacturerResolver) verifyCandidates(ctx context.Context, result *manufacturerScanResult, candidates []manufacturerLink, original string, dynamic bool) bool {
	var pages, documents []manufacturerLink
	for _, link := range candidates {
		if ctx.Err() != nil {
			break
		}
		rank := manufacturerDomainRank(link.URL, result.Brand, original)
		if rank == 0 {
			continue
		}
		target, err := url.Parse(link.URL)
		if err != nil {
			continue
		}
		if documentURLName(target) != "" {
			if rank == 2 && !dynamic && strings.EqualFold(path.Ext(documentURLName(target)), ".pdf") {
				documents = append(documents, manufacturerLink{URL: link.URL, Title: documentURLName(target), Kind: "document"})
			}
			continue
		}
		pages = append(pages, link)
	}
	verified, evidence, linkedDocuments := resolver.probePages(ctx, result, pages, original, dynamic)
	if evidence != "" {
		resolver.rememberManufacturerPage(result.Brand, original, verified.URL)
		resolver.acceptManufacturerPage(ctx, result, verified, evidence)
		return true
	}
	resolver.verifyDocuments(ctx, result, append(documents, linkedDocuments...), true)
	if len(result.Documents) > 0 {
		result.State, result.Issue = "verified", ""
		return true
	}
	return false
}

func manufacturerPageScope(brand, original string) string {
	return searchIdentifier(brand) + "\x00" + registeredManufacturerDomain(original)
}

func (resolver *manufacturerResolver) rememberManufacturerPage(brand, original, address string) {
	key := manufacturerPageScope(brand, original)
	resolver.mu.Lock()
	defer resolver.mu.Unlock()
	pages := resolver.knownPages[key]
	if slices.Contains(pages, address) {
		return
	}
	if pages == nil && len(resolver.knownPages) >= 64 {
		for old := range resolver.knownPages {
			delete(resolver.knownPages, old)
			break
		}
	}
	if len(pages) >= 4 {
		pages = pages[1:]
	}
	resolver.knownPages[key] = append(pages, address)
}

func (resolver *manufacturerResolver) findKnownPage(brand, original, model string) (manufacturerPage, string) {
	scope := manufacturerPageScope(brand, original)
	resolver.mu.Lock()
	var pages []manufacturerPage
	for _, address := range resolver.knownPages[scope] {
		if page, ok := resolver.pages[address+"\x00rendered"]; ok {
			pages = append(pages, page)
		} else if page, ok := resolver.pages[address]; ok {
			pages = append(pages, page)
		}
	}
	resolver.mu.Unlock()
	for _, page := range pages {
		if manufacturerOfficialPage(page, brand, original) {
			if evidence := manufacturerPageEvidence(page, model); evidence != "" {
				return page, evidence
			}
		}
	}
	return manufacturerPage{}, ""
}

func (resolver *manufacturerResolver) acceptManufacturerPage(ctx context.Context, result *manufacturerScanResult, page manufacturerPage, evidence string) {
	result.Sources = []manufacturerLink{{URL: page.URL, Title: page.Title, Content: evidence}}
	result.State, result.Issue = "verified", ""
	resolver.verifyDocuments(ctx, result, page.Links, false)
}

type manufacturerThoroughRead struct{}

func (resolver *manufacturerResolver) probePages(ctx context.Context, result *manufacturerScanResult, candidates []manufacturerLink, original string, dynamic bool) (manufacturerPage, string, []manufacturerLink) {
	budget := 3500 * time.Millisecond
	if deep, _ := ctx.Value(manufacturerThoroughRead{}).(bool); deep {
		budget = 5 * time.Second
	}
	if dynamic {
		budget = 12 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	const parallel = 3
	completed := make(chan manufacturerPage, parallel)
	var documents []manufacturerLink
	loaded := 0
	for loaded > 0 || len(candidates) > 0 {
		for loaded < parallel && len(candidates) > 0 && ctx.Err() == nil {
			link := candidates[0]
			candidates = candidates[1:]
			loaded++
			go func() { completed <- resolver.readPage(ctx, link.URL, dynamic) }()
		}
		select {
		case <-ctx.Done():
			return manufacturerPage{}, "", documents
		case page := <-completed:
			loaded--
			if !manufacturerOfficialPage(page, result.Brand, original) {
				continue
			}
			if evidence := manufacturerPageEvidence(page, result.Model); evidence != "" {
				return page, evidence, nil
			}
			documents = append(documents, page.Links...)
		}
	}
	return manufacturerPage{}, "", documents
}

func (resolver *manufacturerResolver) verifyDocuments(ctx context.Context, result *manufacturerScanResult, links []manufacturerLink, required bool) {
	budget := 2800 * time.Millisecond
	if required {
		budget = 4 * time.Second
	}
	if deep, _ := ctx.Value(manufacturerThoroughRead{}).(bool); deep && required {
		budget = 24 * time.Second
	}
	pdfCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	candidates := slices.Clone(links)
	slices.SortStableFunc(candidates, func(a, b manufacturerLink) int {
		return manufacturerDocumentScore(b, result.Model) - manufacturerDocumentScore(a, result.Model)
	})
	const parallel = 2
	type verifiedPDF struct {
		doc     manufacturerLink
		matched bool
	}
	completed := make(chan verifiedPDF, parallel)
	var inFlight int
	seen := make(map[string]bool)
	for inFlight > 0 || len(candidates) > 0 {
		for inFlight < parallel && len(candidates) > 0 && pdfCtx.Err() == nil {
			doc := candidates[0]
			candidates = candidates[1:]
			if seen[doc.URL] || manufacturerDocumentScore(doc, result.Model) == 0 {
				continue
			}
			seen[doc.URL] = true
			inFlight++
			go func() { completed <- verifiedPDF{doc, resolver.pdfMatches(pdfCtx, doc.URL, result.Model)} }()
		}
		if inFlight == 0 {
			return
		}
		select {
		case <-pdfCtx.Done():
			return
		case checked := <-completed:
			inFlight--
			if checked.matched {
				checked.doc.Content = result.Model
				result.Documents = append(result.Documents, checked.doc)
				return
			}
		}
	}
}

func manufacturerDocumentScore(link manufacturerLink, model string) int {
	target, err := url.Parse(link.URL)
	if err != nil || (!strings.EqualFold(path.Ext(documentURLName(target)), ".pdf") &&
		!strings.EqualFold(path.Ext(link.Title), ".pdf") &&
		!(link.Kind == "download" && downloadLabel.MatchString(link.Title))) {
		return 0
	}
	if manufacturerExactCode(link.Title, model) {
		return 3
	}
	if downloadLabel.MatchString(link.Title) {
		return 2
	}
	return 1
}

func (resolver *manufacturerResolver) pdfMatches(ctx context.Context, address, model string) bool {
	deep, _ := ctx.Value(manufacturerThoroughRead{}).(bool)
	key := address
	if deep {
		key += "\x00deep"
	}
	outcome := resolver.readPDF.DoChan(key, func() (any, error) {
		resolver.mu.Lock()
		cached, exists := resolver.documents[address]
		resolver.mu.Unlock()
		if exists {
			return cached, nil
		}
		select {
		case resolver.pdfSlot <- struct{}{}:
			defer func() { <-resolver.pdfSlot }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
		work := context.WithValue(resolver.ctx, manufacturerThoroughRead{}, deep)
		text, err := readManufacturerPDFText(work, address)
		if err != nil {
			return "", err
		}
		resolver.mu.Lock()
		if len(resolver.documents) >= 16 {
			for old := range resolver.documents {
				delete(resolver.documents, old)
				break
			}
		}
		resolver.documents[address] = text
		resolver.mu.Unlock()
		return text, nil
	})
	select {
	case <-ctx.Done():
		return false
	case result := <-outcome:
		if result.Err != nil {
			return false
		}
		return manufacturerPDFEvidence(result.Val.(string), model)
	}
}

func manufacturerPDFEvidence(text, model string) bool {
	matches := manufacturerCodeMatcher(model)
	for page := range strings.SplitSeq(text, "\f") {
		for line := range strings.SplitSeq(page, "\n") {
			if manufacturerRelatedSection.MatchString(line) {
				break
			}
			if !manufacturerRelatedHeading.MatchString(line) && matches(line) {
				return true
			}
		}
	}
	return false
}

const manufacturerPrimarySearchEngines = "google,bing"

func (resolver *manufacturerResolver) search(ctx context.Context, query, engines, language string) ([]manufacturerLink, error) {
	base := strings.TrimSpace(os.Getenv("SEARXNG_URL"))
	if base == "" {
		base = "http://127.0.0.1:8888"
	}
	endpoint, err := url.Parse(base)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil, errors.New("SEARXNG_URL không hợp lệ.")
	}
	query = strings.Join(strings.Fields(query), " ")
	key := endpoint.String() + "\x00" + engines + "\x00" + language + "\x00" + strings.ToLower(query)
	return resolver.cachedSearch(ctx, key, 5*time.Second, func(attempt context.Context) ([]manufacturerLink, error) {
		return searchManufacturerWithParams(attempt, endpoint.JoinPath("search"), url.Values{
			"q": {query}, "format": {"json"}, "engines": {engines}, "language": {language},
		})
	})
}

func (resolver *manufacturerResolver) cachedSearch(ctx context.Context, key string, timeout time.Duration,
	fetch func(context.Context) ([]manufacturerLink, error),
) ([]manufacturerLink, error) {
	outcome := resolver.searches.DoChan(key, func() (any, error) {
		resolver.mu.Lock()
		cached, exists := resolver.searchHits[key]
		resolver.mu.Unlock()
		if exists && time.Now().Before(cached.expires) {
			return cached.links, nil
		}
		select {
		case resolver.searchSlot <- struct{}{}:
			defer func() { <-resolver.searchSlot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		attempt, cancel := context.WithTimeout(resolver.ctx, timeout)
		defer cancel()
		if deadline, ok := ctx.Deadline(); ok {
			bounded, release := context.WithDeadline(attempt, deadline)
			defer release()
			attempt = bounded
		}
		links, err := fetch(attempt)
		if err != nil || len(links) == 0 {
			return links, err
		}
		var cacheBytes int
		for i := range links {
			cacheBytes += len(links[i].URL) + len(links[i].Title) + len(links[i].Content) + len(links[i].PageURL) + len(links[i].Kind)
		}
		if cacheBytes > 96<<10 {
			return links, nil
		}
		resolver.mu.Lock()
		if len(resolver.searchHits) >= 96 {
			for old := range resolver.searchHits {
				delete(resolver.searchHits, old)
				break
			}
		}
		resolver.searchHits[key] = manufacturerSearchHits{links: links, expires: time.Now().Add(2 * time.Minute)}
		resolver.mu.Unlock()
		return links, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-outcome:
		if result.Err != nil {
			return nil, result.Err
		}
		return slices.Clone(result.Val.([]manufacturerLink)), nil
	}
}

func (resolver *manufacturerResolver) readPage(ctx context.Context, raw string, dynamic bool) manufacturerPage {
	key := raw
	if dynamic {
		key += "\x00rendered"
	}
	resolver.mu.Lock()
	cached, exists := resolver.pages[key]
	resolver.mu.Unlock()
	if exists {
		return cached
	}
	outcome := resolver.fetch.DoChan(key, func() (any, error) {
		resolver.mu.Lock()
		cached, exists := resolver.pages[key]
		resolver.mu.Unlock()
		if exists {
			return cached, nil
		}
		select {
		case resolver.pageSlot <- struct{}{}:
			defer func() { <-resolver.pageSlot }()
		case <-ctx.Done():
			return manufacturerPage{}, nil
		}
		budget := 10 * time.Second
		if dynamic {
			budget = 18 * time.Second
		}
		work, release := context.WithTimeout(resolver.ctx, budget)
		defer release()
		page := fetchManufacturerPageWithMode(work, manufacturerLink{URL: raw}, dynamic)
		if (page.URL != "" && page.Text != "") || len(page.Links) > 0 {
			resolver.mu.Lock()
			if len(resolver.pages) >= 64 {
				for previous := range resolver.pages {
					delete(resolver.pages, previous)
					break
				}
			}
			resolver.pages[key] = page
			resolver.mu.Unlock()
		}
		return page, nil
	})
	select {
	case <-ctx.Done():
		return manufacturerPage{}
	case value := <-outcome:
		return value.Val.(manufacturerPage)
	}
}
