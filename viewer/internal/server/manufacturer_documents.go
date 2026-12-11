package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
)

var driveFilePath = regexp.MustCompile(`^/file/d/[A-Za-z0-9_-]+(?:/(?:view|preview|edit))?/?$`)
var driveFileID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func isDriveFile(u *url.URL) bool {
	return u.Scheme == "https" && strings.EqualFold(u.Hostname(), "drive.google.com") &&
		(driveFilePath.MatchString(u.Path) ||
			((u.Path == "/open" || u.Path == "/uc") && driveFileID.MatchString(u.Query().Get("id"))))
}

var documentStateURL = regexp.MustCompile(`(?i)"(?:pdf|datasheet|document|download|attachment|file)[_-]?url"\s*:\s*("(?:[^"\\]|\\.)+")`)

func documentWebURL(u *url.URL) bool {
	if u == nil || u.User != nil || u.Hostname() == "" || len(u.String()) > 2048 {
		return false
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && (!ip.IsGlobalUnicast() || ip.IsPrivate()) {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Port() == "" || u.Port() == "443"
	case "http":
		return u.Port() == "" || u.Port() == "80"
	}
	return false
}

var documentPageClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &manufacturerPacedTransport{
		base: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 3 * time.Second, Control: publicOnly}).DialContext,
		},
		next: make(map[string]time.Time),
	},
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 4 || !documentWebURL(r.URL) {
			return errors.New("invalid document page redirect")
		}
		return nil
	},
}

type manufacturerPage struct {
	URL              string             `json:"url"`
	Title            string             `json:"title"`
	Text             string             `json:"text"`
	Truncated        bool               `json:"truncated,omitempty"`
	Links            []manufacturerLink `json:"-"`
	Heading          string             `json:"-"`
	Publisher        string             `json:"-"`
	ModelCells       []string           `json:"-"`
	References       []manufacturerLink `json:"-"`
	SiteSearch       string             `json:"-"`
	previewText      string
	documentControls bool
}

type manufacturerResearch struct {
	Pages     []manufacturerPage `json:"pages"`
	Documents []manufacturerLink `json:"documents"`
}

func fetchManufacturerPageWithMode(ctx context.Context, page manufacturerLink, render bool) manufacturerPage {
	u, err := url.Parse(page.URL)
	if err != nil || !documentWebURL(u) {
		return manufacturerPage{}
	}
	u.Fragment = ""
	if isDriveFile(u) {
		return readDriveDocument(ctx, u)
	}
	if name := documentPathName(u); name != "" {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: name, Kind: "document"}}}
	}
	if sharedDocumentLink(u) {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: "Tài liệu chia sẻ", Kind: "shared"}}}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return manufacturerPage{}
	}
	request.Header.Set("Accept", "text/html, application/xhtml+xml, */*;q=0.8")
	response, err := documentPageClient.Do(request)
	if err != nil {
		return manufacturerPage{}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return manufacturerPage{}
	}
	reader := bufio.NewReader(response.Body)
	if name := documentResponseFile(response, reader); name != "" {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: name, Kind: "document"}}}
	}
	mimeType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mimeType != "text/html" && mimeType != "application/xhtml+xml" {
		return manufacturerPage{}
	}
	// Publisher templates can bundle several megabytes of scripts before the specification table.
	const maxPublisherHTMLBytes = 6 << 20
	body, err := io.ReadAll(io.LimitReader(reader, maxPublisherHTMLBytes+1))
	response.Body.Close()
	if err != nil || len(body) > maxPublisherHTMLBytes {
		return manufacturerPage{}
	}
	base := response.Request.URL
	result := readManufacturerPage(body, base)
	result.Links = resolveManufacturerDownloads(ctx, result.Links)
	if !render || (len(result.Links) > 0 && len(result.Text) >= 240 && !result.documentControls) {
		result.previewText = extractManufacturerPreview(ctx, body, result.ModelCells)
		return result
	}
	rendered := renderDocumentPage(ctx, base, response.Header.Get("Content-Type"), body)
	var added []manufacturerLink
	for _, link := range rendered.Links {
		if !slices.ContainsFunc(result.Links, func(existing manufacturerLink) bool { return existing.URL == link.URL }) {
			added = append(added, link)
		}
	}
	result.Links = mergeManufacturerLinks(result.Links, resolveManufacturerDownloads(ctx, added))
	result.ModelCells = append(result.ModelCells, rendered.ModelCells...)
	result.References = append(result.References, rendered.References...)
	if result.Heading == "" {
		result.Heading = rendered.Heading
	}
	if result.Publisher == "" {
		result.Publisher = rendered.Publisher
	}
	if len(rendered.Text) > len(result.Text) {
		result.Title, result.Text, result.Truncated = rendered.Title, rendered.Text, rendered.Truncated
	}
	result.previewText = rendered.previewText
	if result.previewText == "" {
		result.previewText = extractManufacturerPreview(ctx, body, result.ModelCells)
	}
	return result
}

// A Drive file URL is a file viewer. Its page metadata can expose the name,
// while the original link preserves Drive sharing and sign-in behavior.
func readDriveDocument(ctx context.Context, u *url.URL) manufacturerPage {
	link := manufacturerLink{URL: u.String(), Title: "Tài liệu Google Drive", Kind: "drive"}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return manufacturerPage{Links: []manufacturerLink{link}}
	}
	response, err := documentPageClient.Do(request)
	if err != nil {
		return manufacturerPage{Links: []manufacturerLink{link}}
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusOK && isDriveFile(response.Request.URL) {
		root, err := html.Parse(io.LimitReader(response.Body, 256<<10))
		if err == nil {
			for node := range root.Descendants() {
				if node.Type != html.ElementNode || node.Data != "meta" {
					continue
				}
				var property, title string
				for _, attr := range node.Attr {
					switch attr.Key {
					case "property":
						property = attr.Val
					case "content":
						title = strings.TrimSpace(attr.Val)
					}
				}
				if property == "og:title" && title != "" {
					link.Title = title
					break
				}
			}
		}
	}
	return manufacturerPage{Links: []manufacturerLink{link}}
}

func matchesDocumentModel(link manufacturerLink, model string) bool {
	return link.Kind == "drive" || link.Kind == "shared" || len(model) < 4 || strings.Contains(searchIdentifier(link.Title+" "+link.URL), model)
}

func extractPageDocuments(body io.Reader, base *url.URL) []manufacturerLink {
	root, err := html.Parse(body)
	if err != nil {
		return nil
	}
	return extractDocumentLinks(root, base)
}

func extractDocumentLinks(root *html.Node, base *url.URL) []manufacturerLink {
	var links []manufacturerLink
	var states []string
	known, candidates := 0, 0
	seen := make(map[string]bool)
	add := func(href, title string, explicit bool) {
		href = strings.TrimSpace(href)
		if href == "" || len(href) > 2048 || strings.HasPrefix(href, "#") {
			return
		}
		u, err := base.Parse(href)
		if err != nil || !documentWebURL(u) {
			return
		}
		if u.String() == base.String() || seen[u.String()] {
			return
		}
		kind := "document"
		if isDriveFile(u) {
			kind = "drive"
			if title == "" || title == href {
				title = "Tài liệu Google Drive"
			}
		} else if sharedDocumentLink(u) {
			kind = "shared"
		} else if documentPathName(u) == "" {
			if !explicit && !documentURLHint(u) && !downloadLabel.MatchString(title) {
				return
			}
			kind = "download"
		}
		if kind == "download" {
			if candidates >= 12 {
				return
			}
			candidates++
		} else {
			if known >= 24 {
				return
			}
			known++
		}
		if title == "" {
			title = documentURLName(u)
			if title == "" {
				title = path.Base(u.Path)
			}
		}
		seen[u.String()] = true
		links = append(links, manufacturerLink{URL: u.String(), Title: title, PageURL: base.String(), Kind: kind})
	}
	for node := range root.Descendants() {
		if known >= 24 && candidates >= 12 {
			break
		}
		if node.Type != html.ElementNode {
			continue
		}
		attrs := make(map[string]string, len(node.Attr))
		for _, attr := range node.Attr {
			attrs[attr.Key] = attr.Val
		}
		title := attrs["aria-label"]
		if title == "" {
			title = attrs["title"]
		}
		href := ""
		switch node.Data {
		case "a", "area":
			href = attrs["href"]
		case "iframe", "embed":
			href = attrs["src"]
		case "object":
			href = attrs["data"]
		case "script":
			if attrs["src"] == "" && node.FirstChild != nil {
				states = append(states, node.FirstChild.Data)
			}
		}
		if title == "" && href != "" && node.Data == "a" {
			var words []string
			for child := range node.Descendants() {
				if child.Type == html.TextNode {
					words = append(words, child.Data)
				}
			}
			title = strings.Join(strings.Fields(strings.Join(words, " ")), " ")
		}
		filename, download := attrs["download"]
		if title == "" && filename != "" {
			title = filename
		}
		add(href, title, strings.EqualFold(attrs["type"], "application/pdf") || download)
		for _, name := range []string{"data-download-url", "data-document-url", "data-pdf-url", "data-attachment-url", "data-file-url"} {
			add(attrs[name], title, true)
		}
	}
	for _, state := range states {
		if known >= 24 && candidates >= 12 {
			break
		}
		for _, match := range documentStateURL.FindAllStringSubmatch(state, 36) {
			var value string
			if len(match[1]) <= 2050 && json.Unmarshal([]byte(match[1]), &value) == nil {
				add(value, "", true)
			}
		}
	}
	return links
}

func collectManufacturerPages(pages []manufacturerLink, read func(manufacturerLink) manufacturerPage) manufacturerResearch {
	found := make([]manufacturerPage, min(4, len(pages)))
	var group sync.WaitGroup
	for i, page := range pages[:len(found)] {
		group.Add(1)
		go func() {
			defer group.Done()
			found[i] = read(page)
		}()
	}
	group.Wait()
	result := manufacturerResearch{}
	seenPages := make(map[string]bool)
	seen := make(map[string]bool)
	for _, page := range found {
		if page.Text != "" && !seenPages[page.URL] {
			seenPages[page.URL] = true
			result.Pages = append(result.Pages, page)
		}
		for _, link := range page.Links {
			if seen[link.URL] {
				continue
			}
			seen[link.URL] = true
			result.Documents = append(result.Documents, link)
		}
	}
	return result
}
