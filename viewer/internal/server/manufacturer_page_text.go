package server

import (
	"bytes"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const maxManufacturerText = 12000

var manufacturerDocumentControlLabel = regexp.MustCompile(
	`(?i)data[ -]?sheet|download|documents?|resources?|technical files?|specifications?|tài liệu|tải xuống|thông số`,
)

func readManufacturerPage(body []byte, base *url.URL) manufacturerPage {
	root, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return manufacturerPage{}
	}
	result := manufacturerPage{URL: base.String(), Title: base.Hostname(), Links: extractDocumentLinks(root, base)}
	var content, fallback *html.Node
	for node := range root.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		if !result.documentControls && (node.Data == "summary" ||
			manufacturerHTMLAttribute(node, "role") == "tab" ||
			(node.Data == "button" && manufacturerHTMLAttribute(node, "aria-controls") != "")) {
			result.documentControls = manufacturerDocumentControlLabel.MatchString(manufacturerHTMLText(node))
		}
		if strings.Contains(strings.ToLower(manufacturerHTMLAttribute(node, "class")), "copyright") {
			pageText := manufacturerHTMLText(node)
			if len(pageText) < 500 {
				result.Publisher += " " + pageText
			}
		}
		switch node.Data {
		case "title":
			if node.FirstChild != nil {
				result.Title = strings.TrimSpace(node.FirstChild.Data)
			}
		case "meta":
			if manufacturerHTMLAttribute(node, "property") == "og:site_name" {
				result.Publisher += " " + manufacturerHTMLAttribute(node, "content")
			}
		case "link":
			if manufacturerHTMLAttribute(node, "rel") == "https://api.w.org/" {
				result.SiteSearch = (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/"}).String()
			}
		case "img":
			if strings.Contains(strings.ToLower(manufacturerHTMLAttribute(node, "src")+" "+manufacturerHTMLAttribute(node, "class")), "logo") {
				result.Publisher += " " + manufacturerHTMLAttribute(node, "alt")
			}
		case "footer":
			for child := range node.Descendants() {
				if child.Type == html.TextNode && strings.Contains(strings.ToLower(child.Data), "copyright") {
					result.Publisher += " " + child.Data
				}
			}
		case "body":
			fallback = node
		case "main":
			content = node
		case "article":
			if content == nil {
				content = node
			}
		}
	}
	if content == nil {
		content = fallback
	}
	if content != nil {
		readManufacturerProductEvidence(&result, content, base)
		var text strings.Builder
		appendManufacturerText(&text, content)
		runes := []rune(strings.TrimSpace(text.String()))
		result.Truncated = len(runes) > maxManufacturerText
		result.Text = string(runes[:min(len(runes), maxManufacturerText)])
	}
	return result
}

func manufacturerHTMLAttribute(node *html.Node, key string) string {
	for _, attribute := range node.Attr {
		if attribute.Key == key {
			return attribute.Val
		}
	}
	return ""
}

func manufacturerHTMLText(node *html.Node) string {
	var text strings.Builder
	appendManufacturerText(&text, node)
	return strings.Join(strings.Fields(text.String()), " ")
}

func readManufacturerProductEvidence(page *manufacturerPage, content *html.Node, base *url.URL) {
	for node := range content.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		switch node.Data {
		case "h1", "h2", "h3", "h4":
			heading := manufacturerHTMLText(node)
			if manufacturerRelatedHeading.MatchString(heading) {
				return
			}
			if node.Data == "h1" && page.Heading == "" {
				page.Heading = heading
			}
		case "table":
			page.ModelCells = append(page.ModelCells, manufacturerModelTableCells(node)...)
		case "a":
			href := manufacturerHTMLAttribute(node, "href")
			if href == "" || strings.HasPrefix(href, "#") {
				continue
			}
			target, err := base.Parse(href)
			if err == nil && documentWebURL(target) {
				target.Fragment = ""
				title := manufacturerHTMLText(node)
				if title == "" {
					title = manufacturerHTMLAttribute(node, "aria-label")
				}
				page.References = append(page.References, manufacturerLink{URL: target.String(), Title: title})
			}
		}
	}
}

func manufacturerModelTableCells(table *html.Node) []string {
	var candidates []string
	modelColumn := -1
	rowNumber := 0
	occupiedUntil := make(map[int]int)
	type tableCell struct {
		column int
		text   string
	}
	for row := range table.Descendants() {
		if row.Type != html.ElementNode || row.Data != "tr" ||
			(row.Parent != table && row.Parent.Parent != table) {
			continue
		}
		rowNumber++
		var cells []tableCell
		column := 0
		for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
			if cell.Type != html.ElementNode || (cell.Data != "td" && cell.Data != "th") {
				continue
			}
			for occupiedUntil[column] > rowNumber {
				column++
			}
			cells = append(cells, tableCell{column, manufacturerHTMLText(cell)})
			width, height := manufacturerTableSpan(cell, "colspan"), manufacturerTableSpan(cell, "rowspan")
			if height > 1 {
				for offset := 0; offset < width; offset++ {
					occupiedUntil[column+offset] = rowNumber + height
				}
			}
			column += width
		}
		header := false
		for _, cell := range cells {
			switch searchIdentifier(cell.text) {
			case "model", "models", "productmodel", "productmodels", "productmodelnumber", "modelnumber",
				"modelno", "mpn", "partnumber", "型号", "型号规格", "产品型号":
				header = true
				if cell.column == 0 && len(cells) == 2 && manufacturerVariant.MatchString(cells[1].text) {
					candidates = append(candidates, cells[1].text)
				} else {
					modelColumn = cell.column
				}
			}
		}
		if !header && modelColumn >= 0 {
			for _, cell := range cells {
				if cell.column == modelColumn && len(cell.text) <= 96 {
					candidates = append(candidates, cell.text)
					break
				}
			}
		}
	}
	return candidates
}

func manufacturerTableSpan(cell *html.Node, attribute string) int {
	span, _ := strconv.Atoi(strings.TrimSpace(manufacturerHTMLAttribute(cell, attribute)))
	return min(128, max(1, span))
}

func appendManufacturerText(text *strings.Builder, node *html.Node) {
	if text.Len() > maxManufacturerText*4 {
		return
	}
	if node.Type == html.TextNode {
		if words := strings.Fields(node.Data); len(words) > 0 {
			text.WriteString(strings.Join(words, " "))
			text.WriteByte(' ')
		}
		return
	}
	switch node.Data {
	case "script", "style", "nav", "footer", "aside", "noscript", "template", "svg":
		return
	}
	for _, attr := range node.Attr {
		if attr.Key == "hidden" || (attr.Key == "aria-hidden" && attr.Val == "true") {
			return
		}
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		appendManufacturerText(text, child)
	}
	switch node.Data {
	case "p", "h1", "h2", "h3", "h4", "li", "tr", "br", "blockquote", "section":
		text.WriteByte('\n')
	}
}
