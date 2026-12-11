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

var downloadLabel = regexp.MustCompile(`(?i)\b(?:pdf|data[ -]?sheet|brochure|catalogue|catalog|user manual|installation manual)\b|tài liệu|hướng dẫn`)
var documentEndpoint = regexp.MustCompile(`(?i)(?:^|[/_.-])(?:attachments?|files?|downloads?|documents?|data[-_]?sheets?|pdf)(?:$|[/_.-])`)
var documentIDParameter = regexp.MustCompile(`(?i)^(?:attach(?:ment)?|file|document|download|asset|media|pdf)[_-]?id$`)

func documentFileName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods":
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
	_, params, _ := mime.ParseMediaType(header.Get("Content-Disposition"))
	if name := path.Base(strings.ReplaceAll(params["filename"], "\\", "/")); documentFileName(name) {
		return name
	}
	switch mediaType {
	case "application/pdf", "application/x-pdf":
		if name := documentURLName(u); name != "" {
			return name
		}
		return "Tài liệu PDF"
	case "application/msword", "application/vnd.ms-excel", "application/vnd.ms-powerpoint",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.spreadsheet",
		"application/vnd.oasis.opendocument.presentation":
		if name := documentURLName(u); name != "" {
			return name
		}
		return "Tài liệu tải xuống"
	}
	return ""
}

func documentResponseFile(response *http.Response, body *bufio.Reader) string {
	if name := documentResponseName(response.Header, response.Request.URL); name != "" {
		return name
	}
	prefix, _ := body.Peek(512)
	if bytes.HasPrefix(bytes.TrimSpace(prefix), []byte("%PDF-")) {
		return "Tài liệu PDF"
	}
	return ""
}

func sharedDocumentLink(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.dropbox.com", "dropbox.com":
		return strings.HasPrefix(u.Path, "/s/") || strings.HasPrefix(u.Path, "/scl/fi/")
	case "1drv.ms":
		return strings.HasPrefix(u.Path, "/b/") || strings.HasPrefix(u.Path, "/w/") ||
			strings.HasPrefix(u.Path, "/x/") || strings.HasPrefix(u.Path, "/p/")
	}
	return false
}
