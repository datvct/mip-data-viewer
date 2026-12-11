package catalog

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"
)

type catalogSourceTable struct {
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Caption string `json:"caption"`
	Rows    []struct {
		Cells []struct {
			Text    string `json:"text"`
			ColSpan int    `json:"colSpan"`
			RowSpan int    `json:"rowSpan"`
		} `json:"cells"`
	} `json:"rows"`
}

var escapeTableText = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "~", "&#126;",
	`\`, `\\`, "|", `\|`, "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "`", "\\`",
)

func tableText(value string) string {
	return escapeTableText.Replace(strings.Join(strings.Fields(value), " "))
}

func (table catalogSourceTable) markdown() string {
	if len(table.Rows) < 2 {
		return ""
	}
	// Repeat the labels or values of merged cells across the slots they cover.
	// Markdown tables need a rectangular grid and cannot carry span attributes.
	rows := make([]map[int]string, len(table.Rows))
	for i := range rows {
		rows[i] = make(map[int]string)
	}
	width := 0
	for i, row := range table.Rows {
		col := 0
		for _, cell := range row.Cells {
			for {
				if _, filled := rows[i][col]; !filled {
					break
				}
				col++
			}
			w, h := max(1, cell.ColSpan), max(1, cell.RowSpan)
			if w > 120-col {
				return ""
			}
			value := tableText(cell.Text)
			for r := i; r < i+min(h, len(rows)-i); r++ {
				for c := col; c < col+w; c++ {
					if _, filled := rows[r][c]; !filled {
						rows[r][c] = value
					}
				}
			}
			col += w
			width = max(width, col)
		}
	}
	if width < 2 {
		return ""
	}
	var out strings.Builder
	if caption := tableText(table.Caption); caption != "" {
		fmt.Fprintf(&out, "**%s**\n\n", caption)
	}
	for i, row := range rows {
		out.WriteString("|")
		for col := range width {
			fmt.Fprintf(&out, " %s |", row[col])
		}
		out.WriteByte('\n')
		if i == 0 {
			out.WriteString("|" + strings.Repeat(" --- |", width) + "\n")
		}
	}
	return strings.TrimSpace(out.String())
}

func tableMarker(index int) string {
	return fmt.Sprintf("[[BANG_NGUON_%d]]", index+1)
}

// Replace the table's flattened text with a marker for the editor. Some
// cleaning passes remove repeated or empty lines, so match the table boundary
// as well as the exact source text.
func replaceDescriptionTable(description, source, marker string) (string, bool) {
	if description == "" || source == "" {
		return description, false
	}
	if strings.Contains(description, source) {
		return strings.Replace(description, source, "\n\n"+marker+"\n\n", 1), true
	}
	words := strings.Fields(source)
	if len(words) < 10 {
		return description, false
	}
	anchor := func(fields []string) string {
		var escaped []string
		for _, field := range fields {
			escaped = append(escaped, regexp.QuoteMeta(field))
		}
		return strings.Join(escaped, `[[:space:]]+`)
	}
	pattern := regexp.MustCompile(`(?s)` + anchor(words[:5]) + `.*?` + anchor(words[len(words)-5:]))
	for _, match := range pattern.FindAllStringIndex(description, -1) {
		if match[1]-match[0] <= len(source)*2+128 {
			return description[:match[0]] + "\n\n" + marker + "\n\n" + description[match[1]:], true
		}
	}
	return description, false
}

func (evidence *catalogEvidence) prepareDescriptionTables(body catalogSourceBody) {
	if len(body.Metadata.Tables) == 0 || body.Body == "" {
		return
	}
	// The crawler records DOM text offsets in UTF-16 units.
	source := utf16.Encode([]rune(body.Body))
	for _, table := range body.Metadata.Tables {
		if table.Start < 0 || table.End <= table.Start || table.End > len(source) {
			continue
		}
		flattened := strings.TrimSpace(string(utf16.Decode(source[table.Start:table.End])))
		marker := tableMarker(len(evidence.descriptionTables))
		description, matched := replaceDescriptionTable(evidence.Description, flattened, marker)
		if !matched {
			continue
		}
		markdown := table.markdown()
		if markdown == "" {
			continue
		}
		evidence.Description = description
		evidence.SourceBody, _ = replaceDescriptionTable(evidence.SourceBody, flattened, marker)
		evidence.TableMarkers = append(evidence.TableMarkers, marker)
		evidence.descriptionTables = append(evidence.descriptionTables, markdown)
	}
}

func (evidence catalogEvidence) restoreDescriptionTables(description string) string {
	if len(evidence.descriptionTables) == 0 {
		return description
	}
	for index, table := range evidence.descriptionTables {
		marker := tableMarker(index)
		if before, after, found := strings.Cut(description, marker); found {
			description = before + "\n\n" + table + "\n\n" + strings.ReplaceAll(after, marker, "")
		} else {
			description = strings.TrimRight(description, "\n") + "\n\n" + table
		}
	}
	return strings.TrimSpace(description)
}
