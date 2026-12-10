package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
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

// Recover older document links and promote previously saved manufacturer links.
func backfillDocumentURLs(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,source_url,COALESCE(source_snapshot_json,''),
		COALESCE(document_urls_json,''),COALESCE(manufacturer_sources_json,'[]') FROM products
		WHERE (document_urls_json IS NULL AND COALESCE(source_snapshot_json,'')<>'')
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
		var sourceURL, snapshotJSON, documentsJSON, officialJSON string
		if err := rows.Scan(&item.id, &sourceURL, &snapshotJSON, &documentsJSON, &officialJSON); err != nil {
			return err
		}
		var documents, official []string
		_ = json.Unmarshal([]byte(documentsJSON), &documents)
		_ = json.Unmarshal([]byte(officialJSON), &official)
		var snapshot struct {
			Product struct {
				Documents []string `json:"document_urls"`
			} `json:"product"`
		}
		if documentsJSON == "" {
			_ = json.Unmarshal([]byte(snapshotJSON), &snapshot)
			documents = snapshot.Product.Documents
		}
		item.json = documentURLsJSON(sourceURL, append(normalizeDocumentURLs("", official), documents...))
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
