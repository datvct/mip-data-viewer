package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const maxDocumentPageBytes = 2 << 20

var manufacturerBrowserSlots = make(chan struct{}, 2)

const manufacturerReaderPython = "manufacturer-browser/.venv/bin/python"
const manufacturerReaderScript = "manufacturer-browser/reader.py"

func manufacturerReaderInstalled() bool {
	_, err := os.Stat(manufacturerReaderPython)
	return err == nil
}

func extractManufacturerPreview(ctx context.Context, html []byte, modelCells []string) string {
	if !manufacturerReaderInstalled() {
		return ""
	}
	work, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(work, manufacturerReaderPython, manufacturerReaderScript, "text")
	cmd.Stdin = bytes.NewReader(html)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	var text string
	if json.Unmarshal(output, &text) != nil {
		return ""
	}
	// The general extractor can omit specification tables on some product pages.
	for _, model := range modelCells {
		if !strings.Contains(text, model) {
			return ""
		}
	}
	return strings.TrimSpace(text)
}

func renderDocumentPage(ctx context.Context, page *url.URL, mimeType string, body []byte) manufacturerPage {
	if !manufacturerReaderInstalled() {
		return manufacturerPage{}
	}
	select {
	case manufacturerBrowserSlots <- struct{}{}:
		defer func() { <-manufacturerBrowserSlots }()
	case <-ctx.Done():
		return manufacturerPage{}
	}

	renderCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return manufacturerPage{}
	}
	token := rand.Text()
	gateway := &http.Server{
		ReadHeaderTimeout: 2 * time.Second,
		Handler:           documentResourceGateway(page, mimeType, body, token),
	}
	go gateway.Serve(listener)
	defer gateway.Close()

	temporaryDir, err := os.MkdirTemp("", "mip-manufacturer-browser-")
	if err != nil {
		return manufacturerPage{}
	}
	defer os.RemoveAll(temporaryDir)
	cmd := exec.CommandContext(renderCtx, manufacturerReaderPython, manufacturerReaderScript,
		"render", page.String(), "http://"+listener.Addr().String(), token)
	cmd.Env = append(cmd.Environ(), "TMPDIR="+temporaryDir, "TEMP="+temporaryDir, "TMP="+temporaryDir)
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(syscall.SIGTERM); err == nil || errors.Is(err, os.ErrProcessDone) {
			return err
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil {
		if renderCtx.Err() == nil {
			log.Printf("manufacturer browser: %v", err)
		}
		return manufacturerPage{}
	}
	var snapshots []string
	if err := json.Unmarshal(output, &snapshots); err != nil {
		return manufacturerPage{}
	}
	result := manufacturerPage{}
	bestSnapshot := ""
	for _, snapshot := range snapshots {
		read := readManufacturerPage([]byte(snapshot), page)
		result.Links = append(result.Links, read.Links...)
		result.ModelCells = append(result.ModelCells, read.ModelCells...)
		result.References = append(result.References, read.References...)
		if len(read.Text) >= len(result.Text) {
			bestSnapshot = snapshot
			result.Title, result.Text, result.Truncated = read.Title, read.Text, read.Truncated
			result.Heading, result.Publisher = read.Heading, read.Publisher
		}
	}
	if bestSnapshot != "" {
		result.previewText = extractManufacturerPreview(ctx, []byte(bestSnapshot), result.ModelCells)
	}
	return result
}

func documentResourceGateway(page *url.URL, mimeType string, body []byte, token string) http.Handler {
	sameOrigin := func(candidate *url.URL) bool {
		return documentWebURL(candidate) && candidate.Scheme == page.Scheme &&
			strings.EqualFold(candidate.Host, page.Host)
	}
	client := *documentPageClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(token)) != 1 {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		resource, err := url.Parse(r.URL.Query().Get("url"))
		if err != nil || !sameOrigin(resource) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if resource.String() == page.String() {
			w.Header().Set("Content-Type", mimeType)
			_, _ = io.Copy(w, bytes.NewReader(body))
			return
		}
		contentType, data, err := fetchDocumentResource(r.Context(), &client, resource)
		if err != nil {
			http.Error(w, "Resource unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
	})
}

func fetchDocumentResource(ctx context.Context, client *http.Client, resource *url.URL) (string, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, resource.String(), nil)
	if err != nil {
		return "", nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return "", nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", nil, errors.New("resource did not return HTTP 200")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxDocumentPageBytes+1))
	if len(data) > maxDocumentPageBytes {
		return "", nil, errors.New("resource exceeds size limit")
	}
	return response.Header.Get("Content-Type"), data, err
}
