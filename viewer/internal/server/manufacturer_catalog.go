package server

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"strings"

	"crawlviewer/internal/source"
)

func (scan *manufacturerScan) CatalogCandidateURLs(ctx context.Context, item source.M) ([]string, error) {
	site, _ := item["site"].(string)
	id, _ := item["id"].(int64)
	original, _ := item["url"].(string)
	_, revision, exists := scan.store.Path(site)
	if !exists || id <= 0 || original == "" {
		return nil, nil
	}

	result, err := scan.savedResult(ctx, site, revision.UnixNano(), id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	identity := manufacturerIdentityFor(item)
	expected := newManufacturerCrawlResult(identity)
	if result.URL != original || (result.Model != "" && expected.Model != "" &&
		searchIdentifier(result.Model) != searchIdentifier(expected.Model)) {
		result = expected
	}

	pages, documents := result.Sources, result.Documents
	for _, link := range reviewedLinksFor(identity) {
		target, err := url.Parse(link.URL)
		if err != nil {
			continue
		}
		if manufacturerDocumentKind(target) != "" {
			documents = append(documents, link)
		} else {
			pages = append(pages, link)
		}
	}
	for _, document := range documents {
		if document.PageURL != "" && document.Origin != "attachment" {
			pages = append(pages, manufacturerLink{URL: document.PageURL})
		}
	}
	slices.SortStableFunc(pages, func(a, b manufacturerLink) int {
		return manufacturerCandidateScore(b, result, original) - manufacturerCandidateScore(a, result, original)
	})
	documentScore := func(link manufacturerLink) int {
		score := manufacturerDocumentScore(link, result.Model) + manufacturerDomainRank(link.URL, result.Brand, original)
		if result.Model != "" && strings.EqualFold(link.Content, result.Model) {
			score += 20
		}
		return score
	}
	slices.SortStableFunc(documents, func(a, b manufacturerLink) int {
		return documentScore(b) - documentScore(a)
	})
	pages, documents = mergeManufacturerLinks(nil, pages), mergeManufacturerLinks(nil, documents)
	var candidates []string
	for len(pages) > 0 || len(documents) > 0 {
		for _, links := range []*[]manufacturerLink{&pages, &documents} {
			if len(*links) == 0 {
				continue
			}
			link := (*links)[0]
			*links = (*links)[1:]
			target, err := url.Parse(link.URL)
			if err == nil && target.Scheme == "https" && target.Port() == "" && documentWebURL(target) {
				target.Fragment = ""
				candidates = append(candidates, target.String())
			}
		}
	}
	return candidates, nil
}

func (scan *manufacturerScan) CatalogPDFMatches(ctx context.Context, data []byte, model string) bool {
	text, err := extractManufacturerPDF(ctx, data, 18)
	return err == nil && manufacturerPDFEvidence(string(text), model)
}
