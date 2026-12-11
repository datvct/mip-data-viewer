package server

import (
	"bufio"
	"context"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

var manufacturerDownloadSlots = make(chan struct{}, 8)

func resolveManufacturerDownloads(ctx context.Context, links []manufacturerLink) []manufacturerLink {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	resolved := make([]manufacturerLink, len(links))
	var group sync.WaitGroup
	for i, link := range links {
		if link.Kind != "download" {
			resolved[i] = link
			continue
		}
		group.Add(1)
		go func() {
			defer group.Done()
			select {
			case manufacturerDownloadSlots <- struct{}{}:
				defer func() { <-manufacturerDownloadSlots }()
			case <-ctx.Done():
				return
			}
			resolved[i] = inspectManufacturerDownload(ctx, documentPageClient, link)
		}()
	}
	group.Wait()

	files := make(map[string]bool)
	var documents []manufacturerLink
	for _, link := range resolved {
		if link.URL == "" {
			continue
		}
		address, _ := url.Parse(link.URL)
		// Attachment viewers and download buttons can link to the same file by ID.
		if link.Kind == "document" && address != nil && address.RawQuery != "" {
			resourcePath := strings.TrimRight(address.Path, "/")
			switch strings.ToLower(path.Base(resourcePath)) {
			case "view", "download":
				key := address.Hostname() + path.Dir(resourcePath) + "\x00" + address.Query().Encode() + "\x00" + link.Title
				if files[key] {
					continue
				}
				files[key] = true
			}
		}
		documents = append(documents, link)
	}
	return documents
}

func inspectManufacturerDownload(ctx context.Context, client *http.Client, link manufacturerLink) manufacturerLink {
	address, err := url.Parse(link.URL)
	if err != nil || !documentWebURL(address) {
		return manufacturerLink{}
	}
	for _, byteRange := range []string{"bytes=0-511", ""} {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
		if err != nil {
			return manufacturerLink{}
		}
		if byteRange != "" {
			request.Header.Set("Range", byteRange)
		}
		response, err := client.Do(request)
		if err != nil {
			return manufacturerLink{}
		}
		if response.StatusCode == http.StatusRequestedRangeNotSatisfiable && byteRange != "" {
			response.Body.Close()
			continue
		}
		var name string
		if response.StatusCode == http.StatusOK || response.StatusCode == http.StatusPartialContent {
			name = documentResponseFile(response, bufio.NewReader(response.Body))
		}
		response.Body.Close()
		if name != "" {
			link.Title, link.Kind = name, "document"
			return link
		}
		break
	}
	return manufacturerLink{}
}
