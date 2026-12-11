package server

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

func (resolver *manufacturerResolver) manufacturerSitemap(ctx context.Context, raw string) []manufacturerLink {
	domain, err := url.Parse(raw)
	if err != nil || !manufacturerCrawlURL(domain) {
		return nil
	}
	sitemap := (&url.URL{Scheme: domain.Scheme, Host: domain.Host, Path: "/sitemap.xml"}).String()
	resolver.mu.Lock()
	cached, exists := resolver.sitemaps[sitemap]
	resolver.mu.Unlock()
	if exists {
		return cached
	}
	pending := resolver.fetch.DoChan("sitemap\x00"+sitemap, func() (any, error) {
		pages, err := fetchManufacturerSitemap(ctx, sitemap)
		if err != nil {
			return nil, err
		}
		resolver.mu.Lock()
		if len(resolver.sitemaps) >= 16 {
			for previous := range resolver.sitemaps {
				delete(resolver.sitemaps, previous)
				break
			}
		}
		resolver.sitemaps[sitemap] = pages
		resolver.mu.Unlock()
		return pages, nil
	})
	select {
	case <-ctx.Done():
		return nil
	case result := <-pending:
		pages, _ := result.Val.([]manufacturerLink)
		return pages
	}
}

func fetchManufacturerSitemap(ctx context.Context, sitemap string) ([]manufacturerLink, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sitemap, nil)
	if err != nil {
		return nil, err
	}
	response, err := documentPageClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	domain := registeredManufacturerDomain(sitemap)
	if response.StatusCode != http.StatusOK || domain == "" ||
		domain != registeredManufacturerDomain(response.Request.URL.String()) {
		return nil, nil
	}
	return readManufacturerSitemap(response.Body, domain)
}

func readManufacturerSitemap(body io.Reader, domain string) ([]manufacturerLink, error) {
	var sitemap struct {
		XMLName xml.Name `xml:"urlset"`
		URLs    []string `xml:"url>loc"`
	}
	if err := xml.NewDecoder(io.LimitReader(body, 512<<10)).Decode(&sitemap); err != nil {
		return nil, err
	}
	var pages []manufacturerLink
	for _, raw := range sitemap.URLs {
		address, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || !manufacturerCrawlURL(address) || registeredManufacturerDomain(address.String()) != domain {
			continue
		}
		address.Fragment = ""
		pages = append(pages, manufacturerLink{URL: address.String(), Title: strings.ReplaceAll(path.Base(address.Path), "-", " ")})
	}
	return pages, nil
}
