package server

import (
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

var documentStateURL = regexp.MustCompile(`(?i)"(?:pdfUrl|datasheetUrl|documentUrl|downloadUrl)"\s*:\s*("(?:[^"\\]|\\.)+")`)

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
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		DialContext: (&net.Dialer{Timeout: 3 * time.Second, Control: publicOnly}).DialContext,
	},
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 4 || !documentWebURL(r.URL) {
			return errors.New("invalid document page redirect")
		}
		return nil
	},
}

type manufacturerPage struct {
	URL       string             `json:"url"`
	Title     string             `json:"title"`
	Text      string             `json:"text"`
	Truncated bool               `json:"truncated,omitempty"`
	Links     []manufacturerLink `json:"-"`
}

type manufacturerResearch struct {
	Pages     []manufacturerPage `json:"pages"`
	Documents []manufacturerLink `json:"documents"`
}

func fetchManufacturerPage(ctx context.Context, page manufacturerLink, model string) manufacturerPage {
	u, err := url.Parse(page.URL)
	if err != nil || !documentWebURL(u) {
		return manufacturerPage{}
	}
	u.Fragment = ""
	if isDriveFile(u) {
		return readDriveDocument(ctx, u)
	}
	if name := documentURLName(u); name != "" {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: name, Kind: "document"}}}
	}
	if sharedDocumentLink(u) {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: "Tài liệu chia sẻ", Kind: "shared"}}}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return manufacturerPage{}
	}
	request.Header.Set("Accept", "text/html, application/xhtml+xml, application/pdf, */*;q=0.5")
	response, err := documentPageClient.Do(request)
	if err != nil {
		return manufacturerPage{}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return manufacturerPage{}
	}
	if name := documentResponseName(response.Header, response.Request.URL); name != "" {
		return manufacturerPage{Links: []manufacturerLink{{URL: u.String(), Title: name, Kind: "document"}}}
	}
	mimeType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mimeType != "text/html" && mimeType != "application/xhtml+xml" {
		return manufacturerPage{}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxDocumentPageBytes+1))
	if err != nil || len(body) > maxDocumentPageBytes {
		return manufacturerPage{}
	}
	base := response.Request.URL
	result := readManufacturerPage(body, base)
	for _, link := range result.Links {
		if matchesDocumentModel(link, model) && (result.Truncated || len(result.Text) >= 240) {
			return result
		}
	}
	rendered := renderDocumentPage(ctx, base, response.Header.Get("Content-Type"), body)
	result.Links = append(result.Links, rendered.Links...)
	if len(rendered.Text) > len(result.Text) {
		result.Title, result.Text, result.Truncated = rendered.Title, rendered.Text, rendered.Truncated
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
	seen := make(map[string]bool)
	add := func(href, title string, explicit bool) {
		href = strings.TrimSpace(href)
		if len(links) >= 12 || href == "" || len(href) > 2048 || strings.HasPrefix(href, "#") {
			return
		}
		u, err := base.Parse(href)
		if err != nil || !documentWebURL(u) || u.String() == base.String() || seen[u.String()] {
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
		} else if documentURLName(u) == "" && !explicit {
			if !downloadLabel.MatchString(title) || !strings.Contains(strings.ToLower(u.Path), "download") {
				return
			}
			kind = "download"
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
		if len(links) >= 12 {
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
		add(href, title, strings.EqualFold(attrs["type"], "application/pdf") ||
			documentFileName(attrs["download"]))
		for _, name := range []string{"data-download-url", "data-document-url", "data-pdf-url"} {
			add(attrs[name], title, true)
		}
	}
	for _, state := range states {
		if len(links) >= 12 {
			break
		}
		for _, match := range documentStateURL.FindAllStringSubmatch(state, 12-len(links)) {
			var value string
			if len(match[1]) <= 2050 && json.Unmarshal([]byte(match[1]), &value) == nil {
				add(value, "", true)
			}
		}
	}
	return links
}

func discoverManufacturerPages(ctx context.Context, pages []manufacturerLink, model string) manufacturerResearch {
	found := make([]manufacturerPage, min(4, len(pages)))
	var group sync.WaitGroup
	for i, page := range pages[:len(found)] {
		group.Add(1)
		go func() {
			defer group.Done()
			found[i] = fetchManufacturerPage(ctx, page, model)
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
			if len(result.Documents) >= 8 || seen[link.URL] || (link.PageURL != "" && !matchesDocumentModel(link, model)) {
				continue
			}
			seen[link.URL] = true
			result.Documents = append(result.Documents, link)
		}
	}
	return result
}
