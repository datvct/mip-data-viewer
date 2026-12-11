package server

import (
	"bufio"
	"bytes"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var downloadLabel = regexp.MustCompile(`(?i)\b(?:pdf|data[ -]?sheet|brochure|catalogue|catalog|user manual|installation manual|technical drawing|wiring diagram|excel|spreadsheet|csv|rtf|dxf|dwg|cad files?)\b|tài liệu|hướng dẫn|bản vẽ`)
var documentEndpoint = regexp.MustCompile(`(?i)(?:^|[/_.-])(?:attachments?|files?|downloads?|documents?|data[-_]?sheets?|pdf)(?:$|[/_.-])`)
var documentIDParameter = regexp.MustCompile(`(?i)^(?:attach(?:ment)?|file|document|download|asset|media|pdf)[_-]?id$`)

var documentMediaFormats = map[string]string{
	"application/pdf":               "PDF",
	"application/x-pdf":             "PDF",
	"application/msword":            "Word",
	"application/vnd.ms-excel":      "Excel",
	"application/vnd.ms-powerpoint": "PowerPoint",
	"application/rtf":               "RTF",
	"text/rtf":                      "RTF",
	"text/csv":                      "CSV",
	"application/csv":               "CSV",
	"text/tab-separated-values":     "TSV",
	"text/markdown":                 "Markdown",
	"application/epub+zip":          "EPUB",
	"application/zip":               "ZIP",
	"application/x-zip-compressed":  "ZIP",
	"application/x-7z-compressed":   "7z",
	"application/vnd.rar":           "RAR",
	"application/x-rar-compressed":  "RAR",
	"application/x-tar":             "TAR",
	"application/gzip":              "GZip",
	"application/x-gzip":            "GZip",
	"application/step":              "STEP",
	"model/step":                    "STEP",
	"model/iges":                    "IGES",
	"model/stl":                     "STL",
	"image/vnd.dwg":                 "DWG",
	"image/vnd.dxf":                 "DXF",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   "Word",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         "Excel",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": "PowerPoint",
	"application/vnd.ms-word.document.macroenabled.12":                          "Word",
	"application/vnd.ms-excel.sheet.macroenabled.12":                            "Excel",
	"application/vnd.ms-excel.sheet.binary.macroenabled.12":                     "Excel",
	"application/vnd.ms-powerpoint.presentation.macroenabled.12":                "PowerPoint",
	"application/vnd.oasis.opendocument.text":                                   "OpenDocument",
	"application/vnd.oasis.opendocument.spreadsheet":                            "OpenDocument",
	"application/vnd.oasis.opendocument.presentation":                           "OpenDocument",
}

func documentFileName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf", ".doc", ".docx", ".docm", ".rtf", ".odt",
		".xls", ".xlsx", ".xlsm", ".xlsb", ".ods", ".csv", ".tsv",
		".ppt", ".pptx", ".pptm", ".pps", ".ppsx", ".odp",
		".txt", ".md", ".epub", ".chm", ".json", ".xml", ".yaml", ".yml",
		".zip", ".7z", ".rar", ".tar", ".gz", ".tgz",
		".dwg", ".dxf", ".step", ".stp", ".iges", ".igs", ".stl", ".ifc":
		return true
	}
	return false
}

func documentURLName(u *url.URL) string {
	if name := documentPathName(u); name != "" {
		return name
	}
	for _, key := range []string{"file", "filename", "name", "document", "download"} {
		if name := path.Base(u.Query().Get(key)); documentFileName(name) {
			return name
		}
	}
	return ""
}

func documentPathName(u *url.URL) string {
	if name := path.Base(u.Path); documentFileName(name) {
		return name
	}
	return ""
}

func normalizeDocumentURL(raw string) string {
	raw = strings.TrimSpace(raw)
	// Some imported entries contain the same absolute URL twice without a delimiter.
	mid := len(raw) / 2
	if len(raw)%2 == 0 && raw[:mid] == raw[mid:] {
		single := raw[:mid]
		if address, err := url.Parse(single); err == nil && manufacturerCrawlURL(address) {
			return single
		}
	}
	return raw
}

func documentURLHint(u *url.URL) bool {
	if documentURLName(u) != "" || documentEndpoint.MatchString(u.Path) {
		return true
	}
	for key, values := range u.Query() {
		if documentIDParameter.MatchString(key) && len(values) > 0 && values[0] != "" {
			return true
		}
	}
	return false
}

func documentResponseName(header http.Header, u *url.URL) string {
	mediaType, _, _ := mime.ParseMediaType(header.Get("Content-Type"))
	if mediaType == "text/html" || mediaType == "application/xhtml+xml" {
		return ""
	}
	disposition, params, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	name := strings.TrimSpace(params["filename"])
	if name != "" {
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	}
	if documentFileName(name) || (disposition == "attachment" && name != "" && name != ".") {
		return name
	}
	if format := documentMediaFormats[mediaType]; format != "" {
		if name := documentURLName(u); name != "" {
			return name
		}
		return "Tài liệu " + format
	}
	if disposition == "attachment" {
		return "Tệp đính kèm"
	}
	switch mediaType {
	case "image/tiff", "image/png", "image/jpeg", "image/webp":
		if documentURLHint(u) {
			if name != "" {
				return name
			}
			return "Ảnh tài liệu"
		}
	}
	return ""
}

func documentResponseFile(response *http.Response, body *bufio.Reader) string {
	if name := documentResponseName(response.Header, response.Request.URL); name != "" {
		mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if mediaType == "" || mediaType == "application/octet-stream" || mediaType == "text/plain" {
			prefix, _ := body.Peek(512)
			if http.DetectContentType(prefix) == "text/html; charset=utf-8" {
				return ""
			}
		}
		return name
	}
	prefix, _ := body.Peek(512)
	header := bytes.TrimSpace(prefix)
	switch {
	case bytes.HasPrefix(header, []byte("%PDF-")):
		return "Tài liệu PDF"
	case bytes.HasPrefix(header, []byte("{\\rtf")):
		return "Tài liệu RTF"
	case bytes.HasPrefix(header, []byte("ISO-10303-21;")):
		return "Bản vẽ STEP"
	case bytes.HasPrefix(prefix, []byte("PK\x03\x04")):
		return "Tệp dạng ZIP"
	case bytes.HasPrefix(prefix, []byte("7z\xbc\xaf\x27\x1c")):
		return "Tài liệu 7z"
	case bytes.HasPrefix(prefix, []byte("Rar!\x1a\x07")):
		return "Tài liệu RAR"
	case bytes.HasPrefix(prefix, []byte("\x1f\x8b\x08")):
		return "Tài liệu GZip"
	}
	return ""
}

var googleEditorFile = regexp.MustCompile(`^/(?:document|spreadsheets|presentation|drawings)/(?:u/\d+/)?d/[A-Za-z0-9_-]{10,}(?:/|$)`)

func sharedDocumentLink(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "docs.google.com":
		return googleEditorFile.MatchString(u.Path)
	case "www.dropbox.com", "dropbox.com":
		return strings.HasPrefix(u.Path, "/s/") || strings.HasPrefix(u.Path, "/scl/fi/")
	case "1drv.ms":
		return strings.HasPrefix(u.Path, "/b/") || strings.HasPrefix(u.Path, "/w/") ||
			strings.HasPrefix(u.Path, "/x/") || strings.HasPrefix(u.Path, "/p/")
	}
	return false
}
