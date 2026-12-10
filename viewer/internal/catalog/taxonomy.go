package catalog

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

//go:embed taxonomy.txt
var taxonomyRules string

type websiteCategory struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

var categoryAliases = loadCategoryAliases(taxonomyRules)

func categorySlug(value string) string {
	var slug strings.Builder
	separator := false
	for _, r := range norm.NFD.String(strings.ToLower(value)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r == 'đ' {
			r = 'd'
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if separator && slug.Len() > 0 {
				slug.WriteByte('-')
			}
			slug.WriteRune(r)
			separator = false
		} else {
			separator = true
		}
	}
	return slug.String()
}

func loadCategoryAliases(rules string) map[string][]websiteCategory {
	aliases := make(map[string][]websiteCategory)
	for _, line := range strings.Split(rules, "\n") {
		path, labels, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		group, leaf, ok := strings.Cut(path, ">")
		if !ok {
			continue
		}
		group, leaf = strings.TrimSpace(group), strings.TrimSpace(leaf)
		nodes := []websiteCategory{{group, categorySlug(group)}, {leaf, categorySlug(leaf)}}
		for _, label := range strings.Split(leaf+";"+labels, ";") {
			if key := categorySlug(label); key != "" {
				if previous, exists := aliases[key]; exists && (len(previous) != 2 || previous[1] != nodes[1] || previous[0] != nodes[0]) {
					aliases[key] = nil
				} else {
					aliases[key] = nodes
				}
			}
		}
	}
	return aliases
}

func normalizeWebsiteCategory(raw string) []websiteCategory {
	var match []websiteCategory
	for _, label := range strings.FieldsFunc(raw, func(r rune) bool { return r == '|' || r == ',' || r == ';' || r == '›' }) {
		nodes, known := categoryAliases[categorySlug(label)]
		if !known {
			continue
		}
		if len(nodes) == 0 || len(match) > 0 && (match[0] != nodes[0] || match[1] != nodes[1]) {
			return nil
		}
		match = nodes
	}
	if len(match) > 0 {
		return match
	}
	// The importer uses this separator for explicit category breadcrumbs.
	parts := strings.Split(raw, "›")
	if len(parts) < 2 || len(parts) > 4 {
		return nil
	}
	path := make([]websiteCategory, 0, len(parts))
	seen := make(map[string]bool)
	for _, name := range parts {
		name = strings.TrimSpace(name)
		slug := categorySlug(name)
		if slug == "" || seen[slug] || len(name) > 180 || strings.ContainsAny(name, "|,;<>") || strings.Contains(name, "://") {
			return nil
		}
		switch slug {
		case "trang-chu", "home", "san-pham", "tat-ca-san-pham", "san-pham-khac", "khac", "uncategorized":
			return nil
		}
		seen[slug] = true
		path = append(path, websiteCategory{name, slug})
	}
	return path
}

func websiteCategoryJSON(raw string) string {
	path := normalizeWebsiteCategory(raw)
	if len(path) == 0 {
		return "[]"
	}
	encoded, _ := json.Marshal(path)
	return string(encoded)
}

func backfillWebsiteCategories(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT DISTINCT category,COALESCE(website_category_path_json,'') FROM products")
	if err != nil {
		return err
	}
	defer rows.Close()
	type categoryChange struct{ raw, before, after string }
	var changes []categoryChange
	for rows.Next() {
		var change categoryChange
		if err := rows.Scan(&change.raw, &change.before); err != nil {
			return err
		}
		change.after = websiteCategoryJSON(change.raw)
		if change.after != change.before {
			changes = append(changes, change)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, change := range changes {
		if _, err := tx.ExecContext(ctx, "UPDATE products SET website_category_path_json=$1 WHERE category=$2 AND COALESCE(website_category_path_json,'')=$3",
			change.after, change.raw, change.before); err != nil {
			return err
		}
	}
	return nil
}
