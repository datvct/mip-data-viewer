package catalog

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var catalogLinkOrHTML = regexp.MustCompile(`(?i)https?://|\bwww\.|<\s*/?\s*[a-z][a-z0-9-]*[\s/>]|<!--|\]\s*\(|(?m)^\s*\[[^\]\n]+\]:`)
var catalogH1 = regexp.MustCompile(`(?m)^ {0,3}#(?:[ \t]|$)`)

// reviewCatalogCopy records format problems alongside the AI's factual review notes.
func reviewCatalogCopy(result catalogContentResult) catalogContentResult {
	notes := make([]string, 0, len(result.ReviewNotes))
	for _, note := range result.ReviewNotes {
		if note = catalogText(note, 300); note != "" {
			notes = append(notes, note)
		}
	}
	fields := []struct {
		text  *string
		label string
		limit int
	}{
		{&result.Title, "Tiêu đề", 180},
		{&result.SEOTitle, "Tiêu đề SEO", 90},
		{&result.MetaDescription, "Mô tả SEO", 220},
		{&result.ShortDescription, "Mô tả ngắn", 420},
	}
	for _, field := range fields {
		*field.text = strings.TrimSpace(*field.text)
		if utf8.RuneCountInString(*field.text) > field.limit {
			notes = append(notes, field.label+" vượt giới hạn biên tập.")
		}
		if strings.ContainsAny(*field.text, "\r\n") {
			notes = append(notes, field.label+" cần trình bày trên một dòng.")
		}
	}
	result.Description = strings.TrimSpace(result.Description)
	if catalogH1.MatchString(result.Description) {
		notes = append(notes, "Mô tả chính chứa H1. Trang sản phẩm đã dùng tiêu đề riêng.")
	}
	for _, text := range []string{result.Title, result.SEOTitle, result.MetaDescription, result.ShortDescription, result.Description} {
		if catalogLinkOrHTML.MatchString(text) {
			notes = append(notes, "Nội dung chứa liên kết hoặc HTML cần kiểm tra.")
			break
		}
	}
	result.ReviewNotes = notes
	return result
}
