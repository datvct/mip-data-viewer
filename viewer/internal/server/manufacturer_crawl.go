package server

import (
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"crawlviewer/internal/source"
)

const manufacturerSearchNoMatch = "Chưa tìm thấy nguồn khớp mã thiết bị trong lượt này."

var errManufacturerSearchDeferred = errors.New("Truy vấn OpenSERP chưa hoàn tất trong lượt này.")

const manufacturerSearchLinksSaved = "Đã lưu liên kết từ kết quả tìm kiếm. Nội dung trang chưa được kiểm tra."

var unavailableManufacturerHeading = regexp.MustCompile(`(?i)^\s*(?:(?:error\s+)?(?:403|404|410)\b|page not found\b|access denied\b|just a moment\b|verify (?:that )?you are human\b|không tìm thấy trang\b)`)
var publisherProductIDSuffix = regexp.MustCompile(`-\d+$`)

func (resolver *manufacturerResolver) crawl(ctx context.Context, item source.M, retry bool) manufacturerScanResult {
	identity := manufacturerIdentityFor(item)
	result := newManufacturerCrawlResult(identity)
	result.Query = identity.datasheetQuery()
	if result.Query == "" {
		return result
	}

	original, _ := item["url"].(string)
	result.URL = original
	attachments := manufacturerAttachmentURLs(item)
	series := manufacturerCrawlSeries(identity.lookupTerm(), attachments)
	relevant := manufacturerSearchRelevance(identity, original, series)
	if previous, _ := item["manufacturer_retry_pages"].([]manufacturerLink); len(previous) > 0 {
		resolver.crawlLinks(ctx, &result, previous, relevant)
	}
	var err error
	if len(result.Sources) == 0 {
		budget := 36 * time.Second
		if resolver.batch {
			budget = 55*time.Second + openSERPBatchTimeout
		}
		search, cancel := context.WithTimeout(ctx, budget)
		site, _ := item["site"].(string)
		err = resolver.searchCrawlPages(search, &result, identity, site, original, series, attachments, relevant, retry)
		cancel()
	}
	if len(result.Sources) == 0 && len(result.Documents) == 0 && len(attachments) == 0 && ctx.Err() == nil {
		if original != "" {
			page := resolver.readPage(ctx, original, false)
			if page.URL == "" || registeredManufacturerDomain(page.URL) == registeredManufacturerDomain(original) {
				attachments = manufacturerPageDocuments(page.Links, relevant)
			}
		}
	}
	if result.State != "page_pending" && slices.ContainsFunc(attachments, func(link manufacturerLink) bool { return link.Kind == "download" }) {
		working := resolveManufacturerDownloads(ctx, attachments)
		if len(working) < len(attachments) && len(result.Sources) > 0 {
			resolver.preferReplacementDatasheet(ctx, &result, identity.lookupTerm())
		}
		attachments = working
	}
	hasWebDocuments := len(result.Documents) > 0
	for i := range attachments {
		attachments[i].Origin = "attachment"
	}
	result.Documents = mergeManufacturerLinks(result.Documents, attachments)
	if len(result.Sources) > 0 {
		return result
	}
	if err != nil {
		result.State, result.Issue = "retry", err.Error()
	}
	if len(result.Documents) > 0 {
		result.State, result.providerUnavailable = "attached", false
		if hasWebDocuments {
			result.State = "documents"
		}
	}
	return result
}

func (resolver *manufacturerResolver) preferReplacementDatasheet(ctx context.Context, result *manufacturerScanResult, model string) {
	exactPages := make(map[string]bool)
	for _, page := range result.pages {
		if manufacturerPageEvidence(page, model) != "" || manufacturerExactCode(page.Text, model) {
			exactPages[manufacturerLinkKey(page.URL)] = true
		}
	}
	var candidates []manufacturerLink
	for _, link := range result.Documents {
		if link.PageURL != "" && slices.ContainsFunc(result.Sources, func(page manufacturerLink) bool {
			return manufacturerLinkKey(page.URL) == manufacturerLinkKey(link.PageURL)
		}) {
			candidates = append(candidates, link)
		}
	}
	match := manufacturerScanResult{Model: model}
	resolver.verifyDocuments(ctx, &match, candidates, true)
	if len(exactPages) == 0 && len(match.Documents) == 0 {
		return
	}
	if len(match.Documents) > 0 {
		exactPages[manufacturerLinkKey(match.Documents[0].PageURL)] = true
		result.Documents = match.Documents
		result.replacedAttachment = true
	} else {
		result.Documents = slices.DeleteFunc(result.Documents, func(link manufacturerLink) bool {
			return link.PageURL != "" && !exactPages[manufacturerLinkKey(link.PageURL)]
		})
	}
	result.Sources = slices.DeleteFunc(result.Sources, func(page manufacturerLink) bool {
		return !exactPages[manufacturerLinkKey(page.URL)]
	})
	result.pages = slices.DeleteFunc(result.pages, func(page manufacturerPage) bool {
		return !exactPages[manufacturerLinkKey(page.URL)]
	})
}

func (resolver *manufacturerResolver) searchCrawlPages(ctx context.Context, result *manufacturerScanResult, identity manufacturerIdentity, site, original, series string,
	attachments []manufacturerLink,
	relevant func(manufacturerLink) bool, retry bool) error {
	type attempt struct {
		query, engines, language string
		provider                 manufacturerWebSearch
		supplement               bool
	}
	query := result.Query
	subject := strings.TrimSuffix(query, " datasheet")
	if manufacturerDescriptiveRange.MatchString(identity.lookupTerm()) {
		subject = identity.describeProductQuery()
		query = subject
	}
	var attempts, queuedAttempts []attempt
	if resolver.batch {
		attempts = append(attempts,
			attempt{query: query, engines: "bing", language: "all"},
			attempt{query: subject + " product", engines: "bing", language: "all"},
		)
	}
	for _, provider := range resolver.webSearches {
		entry := attempt{query: query, provider: provider}
		if resolver.batch && provider.name == "openserp" {
			queuedAttempts = append(queuedAttempts, entry)
		} else {
			attempts = append(attempts, entry)
		}
	}
	attempts = append(attempts,
		attempt{query: query, engines: manufacturerPrimarySearchEngines, language: "all"},
		attempt{query: query, engines: manufacturerPrimarySearchEngines, language: "en-US"},
		attempt{query: subject + " product", engines: manufacturerPrimarySearchEngines, language: "all"},
		attempt{query: query, engines: "bing,brave,mojeek,qwant", language: "all"},
	)
	if retry && series != "" && !strings.EqualFold(series, identity.lookupTerm()) {
		attempts = append(attempts, attempt{query: series + " " + identity.Brand + " product series", engines: manufacturerPrimarySearchEngines, language: "all"})
	}
	attempts = append(attempts, queuedAttempts...)
	var lastError, providerErrors error
	official := manufacturerAttachmentSites(attachments, identity.Brand, original)
	attached := make(map[string]bool, len(attachments))
	for _, link := range attachments {
		attached[manufacturerLinkKey(link.URL)] = true
	}
	originalDomain := registeredManufacturerDomain(original)
	productCode := identity.lookupTerm()
	if strings.HasSuffix(strings.ToLower(productCode), " series") {
		productCode = strings.TrimSpace(productCode[:len(productCode)-len(" series")])
	}
	exactProduct := manufacturerCodeMatcher(productCode)
	exactSeries := manufacturerCodeMatcher(productCode + " Series")
	checked := make(map[string]bool)
	var responded bool
	var pageCandidates []manufacturerLink
	var catalogCandidates []manufacturerLink
	seenCatalogs := make(map[string]bool)
	budget := 21 * time.Second
	if resolver.batch {
		budget = 40 * time.Second
	}
	search, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	for i := 0; i < len(attempts); i++ {
		attempt := attempts[i]
		attemptCtx := search
		waitForProvider := resolver.batch && attempt.provider.name == "openserp" && !attempt.supplement
		if waitForProvider {
			attemptCtx = ctx
			attempt.provider.timeout = openSERPBatchTimeout
		} else if search.Err() != nil {
			continue
		}
		var links []manufacturerLink
		var err error
		if attempt.provider.search != nil {
			links, err = resolver.cachedSearch(attemptCtx, attempt.provider.name+"\x00"+strings.ToLower(attempt.query),
				attempt.provider.timeout,
				func(ctx context.Context) ([]manufacturerLink, error) {
					if waitForProvider {
						ctx = context.WithValue(ctx, waitForOpenSERP{}, true)
					}
					return attempt.provider.search(ctx, attempt.query)
				})
			if errors.Is(err, context.DeadlineExceeded) {
				if waitForProvider {
					err = errOpenSERPQueue
				} else {
					err = manufacturerSearchTimeout(attempt.provider.name)
				}
			}
			if err != nil {
				providerErrors = errors.Join(providerErrors, err)
			}
		} else {
			links, err = resolver.search(search, attempt.query, attempt.engines, attempt.language)
			if errors.Is(err, context.DeadlineExceeded) {
				err = manufacturerSearchTimeout("SearXNG")
			}
			lastError = err
		}
		if err != nil {
			if attempt.supplement {
				return nil
			}
			continue
		}
		responded = true
		var matches []manufacturerLink
		var publisherMatches []manufacturerLink
		for _, link := range links {
			key := manufacturerLinkKey(link.URL)
			if attached[key] || checked[key] ||
				(originalDomain != "" && registeredManufacturerDomain(link.URL) == originalDomain) {
				continue
			}
			isRelevant := relevant(link)
			if !isRelevant && manufacturerCatalogNeedsModelCheck(link) {
				if !seenCatalogs[key] {
					seenCatalogs[key] = true
					catalogCandidates = append(catalogCandidates, link)
				}
				continue
			}
			if (attempt.provider.search != nil || attempt.engines == "bing") && manufacturerDomainRank(link.URL, identity.Brand, original) > 0 &&
				manufacturerPageCandidate(link) {
				address, _ := url.Parse(link.URL)
				if strings.Trim(address.Path, "/") != "" {
					publisherMatches = append(publisherMatches, link)
				}
			}
			if isRelevant {
				checked[key] = true
				matches = append(matches, link)
				if manufacturerPageCandidate(link) {
					pageCandidates = append(pageCandidates, link)
				}
			} else {
				if manufacturerDomainRank(link.URL, identity.Brand, original) > 0 {
					official = append(official, link)
				}
			}
		}
		if resolver.saveIndexedManufacturerLinks(result, matches, identity.Brand, original, productCode) {
			result.SearchProvider = attempt.provider.name
			return nil
		}
		if len(publisherMatches) > 0 {
			resolver.crawlMatchingLinks(attemptCtx, result, publisherMatches, relevant, func(_ context.Context, page *manufacturerPage) bool {
				if manufacturerDomainRank(page.URL, identity.Brand, original) == 0 {
					return false
				}
				heading := page.Title + " " + page.Heading
				return manufacturerPageEvidence(*page, productCode) != "" || exactProduct(page.Text) ||
					exactSeries(heading) || exactSeries(page.Text)
			})
		}
		if len(matches) != 0 {
			opened := make(map[string]bool, len(result.Sources))
			for _, source := range result.Sources {
				opened[manufacturerLinkKey(source.URL)] = true
			}
			matches = slices.DeleteFunc(matches, func(link manufacturerLink) bool {
				return opened[manufacturerLinkKey(link.URL)]
			})
			slices.SortStableFunc(matches, func(a, b manufacturerLink) int {
				return manufacturerDomainRank(b.URL, identity.Brand, original) - manufacturerDomainRank(a.URL, identity.Brand, original)
			})
			resolver.crawlLinks(attemptCtx, result, matches, relevant)
		}
		if len(result.Sources) > 0 {
			if attempt.supplement {
				return nil
			}
			result.SearchProvider = attempt.provider.name
			attempt.query = subject + " (product OR manual OR downloads)"
			attempt.supplement = true
			attempt.provider.timeout = min(attempt.provider.timeout, 4*time.Second)
			attempts = append(attempts[:i+1], attempt)
		}
	}
	cancel()
	if len(result.Sources) > 0 {
		return nil
	}
	if len(result.Documents) == 0 && len(catalogCandidates) > 0 {
		for i := range catalogCandidates {
			catalogCandidates[i].Kind, catalogCandidates[i].Origin = "document", "web"
		}
		var verified manufacturerScanResult
		verified.Model = productCode
		resolver.verifyDocuments(context.WithValue(ctx, manufacturerThoroughRead{}, true), &verified, catalogCandidates, true)
		result.Documents = verified.Documents
	}
	newSource := func(link manufacturerLink) bool {
		return !attached[manufacturerLinkKey(link.URL)] && relevant(link)
	}
	if saveUnreadManufacturerLinks(result, pageCandidates, newSource) {
		return nil
	}
	if page, evidence := resolver.findKnownPage(identity.Brand, original, identity.lookupTerm()); evidence != "" {
		resolver.crawlLinks(ctx, result, []manufacturerLink{{URL: page.URL, Title: page.Title}}, relevant)
		if len(result.Sources) > 0 {
			return nil
		}
	}
	official = append(official, manufacturerAttachmentSites(result.Documents, identity.Brand, original)...)
	if resolver.savedSites != nil {
		saved := resolver.savedSites(ctx, site, identity.Brand, original)
		official = mergeManufacturerLinks(official, saved)
	}
	if len(official) == 0 && strings.TrimSpace(identity.Brand) != "" {
		engines := manufacturerPrimarySearchEngines
		if resolver.batch {
			engines = "bing"
		}
		candidates, _ := resolver.search(ctx, identity.Brand+" official website", engines, "all")
		official = manufacturerAttachmentSites(candidates, identity.Brand, original)
	}
	refs := resolver.findManufacturerSiteLinks(ctx, identity, original, series, official, newSource)
	resolver.crawlLinks(ctx, result, refs, relevant)
	if len(result.Sources) > 0 {
		return nil
	}
	indexed := resolver.searchPublisherIndexes(ctx, identity, original, official)
	code := manufacturerProductCode(identity)
	model := manufacturerCodeMatcher(code)
	resolver.crawlMatchingLinks(ctx, result, indexed, relevant, func(ctx context.Context, page *manufacturerPage) bool {
		if !manufacturerOfficialPage(*page, identity.Brand, original) {
			return false
		}
		if manufacturerPageEvidence(*page, code) != "" || model(page.Text) {
			return true
		}
		// Some series pages render the model table in the browser and link a public datasheet.
		var datasheets []manufacturerLink
		for _, link := range page.Links {
			if strings.Contains(searchIdentifier(link.Title+" "+link.URL), "datasheet") {
				datasheets = append(datasheets, link)
			}
		}
		match := manufacturerScanResult{Model: code}
		resolver.verifyDocuments(ctx, &match, datasheets, true)
		if len(match.Documents) == 0 {
			return false
		}
		page.Links = mergeManufacturerLinks(match.Documents, page.Links)
		return true
	})
	if len(result.Sources) > 0 {
		return nil
	}
	if saveUnreadManufacturerLinks(result, mergeManufacturerLinks(refs, indexed), newSource) {
		return nil
	}
	if errors.Is(providerErrors, errOpenSERPCooldown) || errors.Is(providerErrors, errOpenSERPQueue) {
		return errManufacturerSearchDeferred
	}
	if responded {
		return providerErrors
	}
	err := errors.Join(providerErrors, lastError)
	result.providerUnavailable = err != nil && ctx.Err() == nil
	return err
}

func manufacturerCatalogNeedsModelCheck(link manufacturerLink) bool {
	if manufacturerDocumentScore(link, "") == 0 {
		return false
	}
	address, err := url.Parse(link.URL)
	if err != nil || address.Scheme != "https" || !manufacturerCrawlURL(address) {
		return false
	}
	name := link.Title + " " + documentURLName(address)
	return downloadLabel.MatchString(strings.NewReplacer("_", " ", "-", " ").Replace(name))
}

func saveUnreadManufacturerLinks(result *manufacturerScanResult, candidates []manufacturerLink, relevant func(manufacturerLink) bool) bool {
	var pages []manufacturerLink
	for _, link := range candidates {
		address, err := url.Parse(link.URL)
		if err != nil || !manufacturerPageCandidate(link) || googleSearchLink(address) ||
			strings.Trim(address.Path, "/") == "" || documentURLHint(address) || !relevant(link) ||
			unavailableManufacturerHeading.MatchString(link.Title) {
			continue
		}
		link.Content, link.Origin = "", "search"
		pages = append(pages, link)
	}
	if len(pages) == 0 {
		return false
	}
	result.Sources = mergeManufacturerLinks(result.Sources, pages)
	result.State, result.Issue = "page_pending", manufacturerSearchLinksSaved
	return true
}

func (resolver *manufacturerResolver) saveIndexedManufacturerLinks(result *manufacturerScanResult, links []manufacturerLink, brand, original, code string) bool {
	matchesCode := manufacturerCodeMatcher(code)
	matchesBrand := manufacturerCodeMatcher(brand)
	var pages, documents []manufacturerLink
	for _, link := range links {
		address, err := url.Parse(link.URL)
		if err != nil || !manufacturerCrawlURL(address) || googleSearchLink(address) ||
			unavailableManufacturerHeading.MatchString(link.Title) {
			continue
		}
		indexedPath := manufacturerSearchPath(address.Path)
		if !matchesCode(manufacturerSearchPath(link.Title)) && !matchesCode(indexedPath) &&
			!publisherProductPathMatches(link, matchesCode) {
			continue
		}
		if manufacturerDomainRank(link.URL, brand, original) == 0 && (brand == "" || !matchesBrand(link.Title)) {
			continue
		}
		link.Content, link.Origin = "", "search"
		if link.Kind = manufacturerDocumentKind(address); link.Kind != "" {
			documents = append(documents, link)
		} else if strings.Trim(address.Path, "/") != "" && !documentURLHint(address) {
			// Existing page previews can still supply their extracted content.
			resolver.mu.Lock()
			_, alreadyRead := resolver.pages[link.URL]
			resolver.mu.Unlock()
			if !alreadyRead {
				pages = append(pages, link)
			}
		}
	}
	if len(pages) == 0 {
		return false
	}
	result.Sources = mergeManufacturerLinks(result.Sources, pages)
	result.Documents = mergeManufacturerLinks(result.Documents, documents)
	if result.State != "collected" {
		result.State, result.Issue = "page_pending", manufacturerSearchLinksSaved
	}
	return true
}

func (resolver *manufacturerResolver) findManufacturerSiteLinks(ctx context.Context, identity manufacturerIdentity, original, series string,
	official []manufacturerLink, relevant func(manufacturerLink) bool) []manufacturerLink {
	if strings.TrimSpace(identity.Brand) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resolver.mu.Lock()
	for _, address := range resolver.knownPages[manufacturerPageScope(identity.Brand, original)] {
		official = append(official, manufacturerLink{URL: address})
	}
	resolver.mu.Unlock()
	official = mergeManufacturerLinks(nil, official)
	pages := collectManufacturerPages(official, func(link manufacturerLink) manufacturerPage {
		return resolver.readPage(ctx, link.URL, false)
	})
	modelMatches := manufacturerCodeMatcher(identity.lookupTerm())
	var matches []manufacturerLink
	for _, page := range pages.Pages {
		if !manufacturerOfficialPage(page, identity.Brand, original) {
			continue
		}
		if manufacturerPageEvidence(page, identity.lookupTerm()) != "" {
			matches = append(matches, manufacturerLink{URL: page.URL, Title: page.Title})
		}
		for _, link := range page.References {
			if registeredManufacturerDomain(link.URL) != registeredManufacturerDomain(page.URL) {
				continue
			}
			// Publisher CMS URLs can append an internal numeric ID. This only
			// queues the page; its content must still match the product.
			if relevant(link) || publisherProductPathMatches(link, modelMatches) {
				matches = append(matches, link)
			}
		}
	}
	if !slices.ContainsFunc(matches, manufacturerPageCandidate) {
		for _, page := range pages.Pages {
			if page.SiteSearch != "" && manufacturerOfficialPage(page, identity.Brand, original) {
				matches = append(matches, resolver.searchManufacturerSite(ctx, page.SiteSearch, identity.lookupTerm(), series, relevant)...)
			}
		}
	}
	if !slices.ContainsFunc(matches, manufacturerPageCandidate) {
		visited := make(map[string]bool)
		for _, link := range official {
			address, _ := url.Parse(link.URL)
			if address == nil || visited[address.Host] || ctx.Err() != nil {
				continue
			}
			visited[address.Host] = true
			for _, page := range resolver.manufacturerSitemap(ctx, link.URL) {
				if relevant(page) {
					matches = append(matches, page)
				}
			}
			if slices.ContainsFunc(matches, manufacturerPageCandidate) {
				break
			}
		}
	}
	return mergeManufacturerLinks(nil, matches)
}

func publisherProductPathMatches(link manufacturerLink, matches func(string) bool) bool {
	address, err := url.Parse(link.URL)
	if err != nil || !manufacturerPageCandidate(link) {
		return false
	}
	name := path.Base(address.Path)
	name = strings.TrimSuffix(name, path.Ext(name))
	product := publisherProductIDSuffix.ReplaceAllString(name, "")
	return product != name && matches(product)
}

func manufacturerPageCandidate(link manufacturerLink) bool {
	address, err := url.Parse(link.URL)
	return err == nil && manufacturerCrawlURL(address) && manufacturerDocumentKind(address) == ""
}

func manufacturerSearchRelevance(identity manufacturerIdentity, original, series string) func(manufacturerLink) bool {
	model := identity.lookupTerm()
	if strings.HasSuffix(strings.ToLower(model), " series") {
		model = strings.TrimSpace(model[:len(model)-len(" series")])
	}
	modelKey := searchIdentifier(model)
	brandKey := searchIdentifier(identity.Brand)
	matchesModel := manufacturerCodeMatcher(model)
	matchesSeries := manufacturerCodeMatcher(model + " Series")
	matchesBrand := manufacturerCodeMatcher(identity.Brand)
	stem, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(model)), "-")
	return func(link manufacturerLink) bool {
		address, err := url.Parse(link.URL)
		if err != nil || !manufacturerCrawlURL(address) {
			return false
		}
		addressPath := manufacturerSearchPath(address.Path)
		text := link.Title + " " + link.Content
		if matchesModel(manufacturerSearchPath(link.Title)) || matchesModel(addressPath) || matchesModel(path.Base(addressPath)) {
			return true
		}
		brandInLink := matchesBrand(link.Title+" "+address.Path) || manufacturerSeriesWord(link.Title+" "+address.Path, identity.Brand)
		brandMentioned := brandKey != "" && (brandInLink || matchesBrand(text) ||
			manufacturerDomainRank(link.URL, identity.Brand, original) > 0)
		if !brandMentioned {
			return false
		}
		if manufacturerDomainRank(link.URL, identity.Brand, original) > 0 &&
			(matchesSeries(link.Title) || matchesSeries(addressPath)) {
			return true
		}
		if matchesModel(link.Content) && (brandInLink ||
			manufacturerDomainRank(link.URL, identity.Brand, original) > 0 || manufacturerDocumentKind(address) != "" || documentURLHint(address)) {
			return true
		}
		if modelKey != "" && (manufacturerDescriptiveRange.MatchString(model) || (identity.Model == "" && identity.SKU == "")) &&
			(strings.Contains(searchIdentifier(text), modelKey) || strings.Contains(searchIdentifier(address.Path), modelKey)) {
			return true
		}
		for _, variant := range manufacturerVariant.FindAllString(strings.ToLower(link.Title), -1) {
			if stem != "" && strings.HasPrefix(variant, stem+"-") {
				return false
			}
		}
		// A series reference can be useful even when indexed text omits the individual models.
		if manufacturerSeriesWord(link.Title+" "+addressPath, series) || manufacturerFamilyInTitle(link.Title, stem) {
			return true
		}
		if documentURLHint(address) && manufacturerFamilyInTitle(link.Content, stem) {
			return true
		}
		name := strings.ToLower(link.Title + " " + path.Base(address.Path))
		return (manufacturerDocumentKind(address) != "" || documentURLHint(address)) &&
			(strings.Contains(name, "catalog") || strings.Contains(name, "brochure"))
	}
}

func manufacturerCrawlSeries(model string, attachments []manufacturerLink) string {
	if series := manufacturerSeriesHint(attachments); series != "" {
		return series
	}
	prefix := strings.TrimSpace(model)
	end := strings.IndexFunc(prefix, func(r rune) bool { return !unicode.IsLetter(r) })
	if end >= 0 {
		prefix = prefix[:end]
	}
	if len(prefix) < 3 || len(prefix) > 12 || !strings.ContainsAny(model, "0123456789") {
		return ""
	}
	for _, link := range attachments {
		if manufacturerSeriesWord(link.Title+" "+link.URL, prefix) {
			return prefix
		}
	}
	return ""
}

func (resolver *manufacturerResolver) searchManufacturerSite(ctx context.Context, site, model, series string,
	relevant func(manufacturerLink) bool) []manufacturerLink {
	address, err := url.Parse(site)
	if err != nil {
		return nil
	}
	domain := registeredManufacturerDomain(site)
	for _, term := range []string{model, series} {
		if term == "" || ctx.Err() != nil {
			continue
		}
		address.RawQuery = url.Values{"s": {term}}.Encode()
		page := resolver.readPage(ctx, address.String(), false)
		if registeredManufacturerDomain(page.URL) != domain {
			continue
		}
		var matches []manufacturerLink
		for _, link := range page.References {
			target, err := url.Parse(link.URL)
			if err == nil && target.RawQuery == "" && target.Path != "/" &&
				registeredManufacturerDomain(link.URL) == domain && relevant(link) {
				matches = append(matches, link)
			}
		}
		if len(matches) > 0 {
			return matches
		}
	}
	return nil
}

func manufacturerSeriesWord(text, series string) bool {
	if series == "" {
		return false
	}
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return slices.ContainsFunc(words, func(word string) bool { return strings.EqualFold(word, series) })
}

func manufacturerAttachmentSites(links []manufacturerLink, brand, original string) []manufacturerLink {
	var sites []manufacturerLink
	for _, link := range links {
		if manufacturerDomainRank(link.URL, brand, original) == 0 {
			continue
		}
		address, _ := url.Parse(link.URL)
		label, _, _ := strings.Cut(strings.ToLower(address.Hostname()), ".")
		switch label {
		case "api", "assets", "cdn", "download", "downloads", "files", "static":
			if domain := registeredManufacturerDomain(link.URL); domain != address.Hostname() {
				root := (&url.URL{Scheme: address.Scheme, Host: domain, Path: "/"}).String()
				sites = append(sites, manufacturerLink{URL: root, Title: brand})
			}
		}
		root := (&url.URL{Scheme: address.Scheme, Host: address.Host, Path: "/"}).String()
		sites = append(sites, manufacturerLink{URL: root, Title: brand})
	}
	return mergeManufacturerLinks(nil, sites)
}

func manufacturerSearchPath(value string) string {
	ext := path.Ext(value)
	switch strings.ToLower(ext) {
	case ".html", ".htm", ".php", ".aspx":
		return strings.TrimSuffix(value, ext)
	}
	if documentFileName(value) {
		return strings.TrimSuffix(value, ext)
	}
	return value
}

func manufacturerFamilyInTitle(title, stem string) bool {
	if len(stem) < 5 || strings.ContainsAny(stem, " \t") || !strings.ContainsAny(stem, "0123456789") {
		return false
	}
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, word := range words {
		series := len(word) == 3 && i+1 < len(words) && words[i+1] == "series"
		if (len(word) >= 4 || series) && len(word) < len(stem) && strings.HasPrefix(stem, word) &&
			strings.IndexFunc(word, unicode.IsLetter) >= 0 {
			return true
		}
	}
	return false
}

func newManufacturerCrawlResult(identity manufacturerIdentity) manufacturerScanResult {
	model := identity.Model
	if model == "" {
		model = identity.SKU
	}
	return manufacturerScanResult{Brand: identity.Brand, Model: model, State: "missing",
		CollectionVersion: manufacturerCollectionVersion, Issue: manufacturerSearchNoMatch}
}

func (resolver *manufacturerResolver) crawlLinks(ctx context.Context, result *manufacturerScanResult, links []manufacturerLink, relevant func(manufacturerLink) bool) {
	resolver.crawlMatchingLinks(ctx, result, links, relevant, nil)
}

func (resolver *manufacturerResolver) crawlMatchingLinks(ctx context.Context, result *manufacturerScanResult, links []manufacturerLink,
	relevant func(manufacturerLink) bool, accept func(context.Context, *manufacturerPage) bool,
) {
	manual := relevant == nil
	origin := "web"
	if manual {
		origin = "manual"
	}
	var pages []manufacturerLink
	for _, link := range links {
		u, err := url.Parse(link.URL)
		if err != nil || !manufacturerCrawlURL(u) {
			continue
		}
		link.Content = ""
		link.Origin = origin
		if kind := manufacturerDocumentKind(u); kind != "" {
			link.Kind = kind
			result.Documents = append(result.Documents, link)
		} else {
			pages = append(pages, link)
		}
	}
	pageBudget := 10 * time.Second
	if manual || accept != nil {
		pageBudget = 18 * time.Second
	}
	preview, cancel := context.WithTimeout(ctx, pageBudget)
	defer cancel()
	read := func(page manufacturerLink) manufacturerPage {
		found := resolver.readPage(preview, page.URL, manual)
		usable := func(candidate *manufacturerPage) bool {
			return !unavailableManufacturerHeading.MatchString(candidate.Title) &&
				!unavailableManufacturerHeading.MatchString(candidate.Heading) &&
				(accept == nil || accept(preview, candidate))
		}
		accepted := usable(&found)
		needsDocuments := accepted && found.documentControls && len(found.Links) == 0
		publisher := accept != nil && manufacturerDomainRank(page.URL, result.Brand, result.URL) > 0
		if !manual && (needsDocuments || (!accepted && publisher)) {
			rendered := resolver.readPage(preview, page.URL, true)
			if rendered.URL != "" && usable(&rendered) {
				found, accepted = rendered, true
			}
		}
		if !accepted {
			return manufacturerPage{}
		}
		if text := []rune(found.Text); len(text) > maxManufacturerText {
			found.Text, found.Truncated = string(text[:maxManufacturerText]), true
		}
		if !manual {
			if domain := registeredManufacturerDomain(result.URL); domain != "" && domain == registeredManufacturerDomain(found.URL) {
				return manufacturerPage{}
			}
			if modelMatches := manufacturerCodeMatcher(result.Model); publisherProductPathMatches(page, modelMatches) &&
				!relevant(page) && !modelMatches(found.Title+" "+found.Heading+" "+found.Text) &&
				manufacturerPageEvidence(found, result.Model) == "" {
				return manufacturerPage{}
			}
			if accept == nil && found.URL != "" && !relevant(manufacturerLink{URL: found.URL, Title: found.Title + " " + found.Heading, Content: found.Text}) &&
				manufacturerPageEvidence(found, result.Model) == "" &&
				!slices.ContainsFunc(found.Links, relevant) {
				return manufacturerPage{}
			}
			found.Links = manufacturerPageDocuments(found.Links, relevant)
			if manufacturerOfficialPage(found, result.Brand, result.URL) && found.URL == page.URL {
				resolver.rememberManufacturerPage(result.Brand, result.URL, found.URL)
			}
		}
		return found
	}
	seenPages := make(map[string]bool, len(result.pages))
	for _, page := range result.pages {
		seenPages[manufacturerLinkKey(page.URL)] = true
	}
	for len(pages) > 0 && preview.Err() == nil {
		n := min(4, len(pages))
		research := collectManufacturerPages(pages[:n], read)
		pages = pages[n:]
		for _, page := range research.Pages {
			key := manufacturerLinkKey(page.URL)
			if seenPages[key] {
				continue
			}
			seenPages[key] = true
			result.pages = append(result.pages, page)
			result.Sources = append(result.Sources, manufacturerLink{URL: page.URL, Title: page.Title, Origin: origin})
		}
		for _, document := range research.Documents {
			document.Origin = origin
			result.Documents = append(result.Documents, document)
		}
	}
	result.Documents = mergeManufacturerLinks(nil, result.Documents)
	result.Sources = mergeManufacturerLinks(nil, result.Sources)
	if len(result.Sources) > 0 {
		result.State, result.Issue = "collected", ""
	} else if len(result.Documents) > 0 {
		result.State = "documents"
	}
}

func manufacturerCrawlURL(u *url.URL) bool {
	return documentWebURL(u) && !strings.Contains(u.Path, "://")
}

func manufacturerPageDocuments(links []manufacturerLink, relevant func(manufacturerLink) bool) []manufacturerLink {
	var documents []manufacturerLink
	for _, link := range links {
		u, err := url.Parse(link.URL)
		if err != nil || !manufacturerCrawlURL(u) {
			continue
		}
		if !relevant(link) {
			sameSite := link.PageURL != "" && registeredManufacturerDomain(link.URL) == registeredManufacturerDomain(link.PageURL)
			title := strings.ToLower(link.Title)
			catalog := strings.Contains(title, "catalog") || strings.Contains(title, "brochure")
			sharedTechnicalFile := (isDriveFile(u) || sharedDocumentLink(u)) && downloadLabel.MatchString(link.Title) && !catalog
			if (!sameSite || catalog) && !sharedTechnicalFile {
				continue
			}
		}
		documents = append(documents, link)
	}
	return documents
}

func manufacturerDocumentKind(u *url.URL) string {
	switch {
	case isDriveFile(u):
		return "drive"
	case sharedDocumentLink(u):
		return "shared"
	case documentPathName(u) != "":
		return "document"
	default:
		return ""
	}
}
