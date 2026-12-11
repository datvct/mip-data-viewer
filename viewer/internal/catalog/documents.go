package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

func normalizeDocumentURLs(sourceURL string, links []string) []string {
	base, _ := url.Parse(sourceURL)
	documents := make([]string, 0, len(links))
	seen := make(map[string]bool, len(links))
	for _, link := range links {
		link = strings.TrimSpace(link)
		if link == "" || strings.HasPrefix(link, "#") {
			continue
		}
		resolved, err := url.Parse(link)
		if err != nil {
			continue
		}
		if base != nil && !resolved.IsAbs() {
			resolved = base.ResolveReference(resolved)
		}
		if (resolved.Scheme != "https" && resolved.Scheme != "http") || resolved.Hostname() == "" || resolved.User != nil {
			continue
		}
		key := resolved.String()
		if !seen[key] {
			seen[key] = true
			documents = append(documents, key)
		}
	}
	return documents
}

func documentURLsJSON(sourceURL string, links []string) string {
	encoded, _ := json.Marshal(normalizeDocumentURLs(sourceURL, links))
	return string(encoded)
}

var datasheetLabel = regexp.MustCompile(`(?i)data[\s_-]*sheet`)
var manualOrCatalogLabel = regexp.MustCompile(`(?i)manual|user[\s_-]*guide|catalog(?:ue)?`)

func catalogPDFPriority(link, title string) int {
	if parsed, err := url.Parse(link); err == nil {
		title += " " + path.Base(parsed.Path)
	}
	switch {
	case datasheetLabel.MatchString(title):
		return 0
	case manualOrCatalogLabel.MatchString(title):
		return 1
	default:
		return 2
	}
}

func catalogDocumentPDF(link string) bool {
	parsed, err := url.Parse(link)
	return err == nil && strings.EqualFold(path.Ext(parsed.Path), ".pdf")
}

func preferredCatalogDocuments(sourceURL string, documents, official []string, references []catalogManufacturerReference) []string {
	official = normalizeDocumentURLs("", official)
	links := normalizeDocumentURLs(sourceURL, append(append([]string{}, documents...), official...))
	rank := make(map[string]int, len(links))
	for _, link := range links {
		if !slices.Contains(official, link) {
			rank[link] = 3
			continue
		}
		isPDF, priority := catalogDocumentPDF(link), catalogPDFPriority(link, "")
		for _, reference := range references {
			if reference.URL == link {
				isPDF = isPDF || reference.IsPDF || reference.DownloadPage != ""
				priority = min(priority, catalogPDFPriority("", reference.Title))
			}
		}
		rank[link] = 4
		if isPDF {
			rank[link] = priority
		}
	}
	slices.SortStableFunc(links, func(a, b string) int { return rank[a] - rank[b] })
	return links
}

var sourceLinkPattern = regexp.MustCompile(`(?i)https?://[^\s<>"'\[\])]+`)
var markdownURLUnescaper = strings.NewReplacer(`\_`, `_`, `\-`, `-`, `\+`, `+`)

func (body catalogSourceBody) documentURLs(sourceURL string) []string {
	links := append([]string{}, body.Metadata.DocumentURLs...)
	for _, text := range []string{body.Metadata.Markdown, body.Description, body.Body} {
		for _, match := range sourceLinkPattern.FindAllString(text, -1) {
			link := strings.TrimRight(markdownURLUnescaper.Replace(html.UnescapeString(match)), ".,;:!")
			parsed, err := url.Parse(link)
			if err != nil {
				continue
			}
			switch strings.ToLower(path.Ext(parsed.Path)) {
			case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx":
				links = append(links, link)
			default:
				if strings.EqualFold(parsed.Hostname(), "drive.google.com") &&
					(strings.HasPrefix(parsed.Path, "/file/d/") || (parsed.Path == "/open" && parsed.Query().Get("id") != "")) {
					links = append(links, link)
				}
			}
		}
	}
	return normalizeDocumentURLs(sourceURL, links)
}

// Recover older document links and promote previously saved manufacturer links.
func backfillDocumentURLs(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,source_url,COALESCE(source_snapshot_json,''),
		COALESCE(document_urls_json,''),COALESCE(manufacturer_sources_json,'[]'),COALESCE(source_payload_json,''),
		COALESCE(manufacturer_references_json,'[]') FROM products
		WHERE (COALESCE(document_urls_json,'') IN ('','[]') AND (COALESCE(source_snapshot_json,'')<>'' OR COALESCE(source_payload_json,'')<>''))
			OR COALESCE(manufacturer_sources_json,'[]')<>'[]'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type update struct {
		id   int64
		json string
	}
	var updates []update
	for rows.Next() {
		var item update
		var sourceURL, snapshotJSON, documentsJSON, officialJSON, payloadJSON, referencesJSON string
		if err := rows.Scan(&item.id, &sourceURL, &snapshotJSON, &documentsJSON, &officialJSON, &payloadJSON, &referencesJSON); err != nil {
			return err
		}
		var documents, official []string
		var references []catalogManufacturerReference
		_ = json.Unmarshal([]byte(documentsJSON), &documents)
		_ = json.Unmarshal([]byte(officialJSON), &official)
		_ = json.Unmarshal([]byte(referencesJSON), &references)
		hasOfficialPDF := false
		for _, link := range official {
			if catalogDocumentPDF(link) || slices.ContainsFunc(references, func(ref catalogManufacturerReference) bool {
				return ref.URL == link && (ref.IsPDF || ref.DownloadPage != "")
			}) {
				hasOfficialPDF = true
				break
			}
		}
		if !hasOfficialPDF || len(documents) == 0 {
			var snapshot catalogProductSnapshot
			_ = json.Unmarshal([]byte(snapshotJSON), &snapshot)
			documents = append(documents, snapshot.Product.Documents...)
			var payload struct {
				Data catalogSourceBody `json:"data"`
			}
			if json.Unmarshal([]byte(payloadJSON), &payload) == nil {
				documents = append(documents, payload.Data.documentURLs(sourceURL)...)
			}
		}
		ordered, _ := json.Marshal(preferredCatalogDocuments(sourceURL, documents, official, references))
		item.json = string(ordered)
		if item.json == documentsJSON {
			continue
		}
		updates = append(updates, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range updates {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET document_urls_json=$1 WHERE id=$2", item.json, item.id); err != nil {
			return err
		}
	}
	return nil
}
