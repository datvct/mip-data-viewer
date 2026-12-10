package server

import (
	"bytes"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

const maxManufacturerText = 12000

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
		switch node.Data {
		case "title":
			if node.FirstChild != nil {
				result.Title = strings.TrimSpace(node.FirstChild.Data)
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
		var text strings.Builder
		appendManufacturerText(&text, content)
		runes := []rune(strings.TrimSpace(text.String()))
		result.Truncated = len(runes) > maxManufacturerText
		result.Text = string(runes[:min(len(runes), maxManufacturerText)])
	}
	return result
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
