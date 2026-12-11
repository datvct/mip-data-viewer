package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func readManufacturerPDFText(ctx context.Context, raw string) (string, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Scheme != "https" || !documentWebURL(target) {
		return "", errors.New("invalid PDF address")
	}
	budget := 5 * time.Second
	maxBytes, firstPage, lastPage, maxText := 12<<20, 1, 18, 512<<10
	if deep, _ := ctx.Value(manufacturerThoroughRead{}).(bool); deep {
		budget = 23 * time.Second
		maxBytes, lastPage, maxText = 32<<20, 120, 2<<20
		hint, _ := strings.CutPrefix(target.Fragment, "page=")
		if page, err := strconv.Atoi(hint); err == nil && page > 0 && page <= 1000 {
			firstPage, lastPage = max(1, page-2), page+2
		}
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/pdf")
	client := *documentPageClient
	client.Timeout = budget
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Request.URL.Scheme != "https" ||
		registeredManufacturerDomain(raw) != registeredManufacturerDomain(response.Request.URL.String()) {
		return "", errors.New("unexpected PDF response")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(maxBytes)+1))
	if err != nil || len(body) > maxBytes || !bytes.HasPrefix(body, []byte("%PDF-")) {
		return "", errors.New("invalid or oversized PDF")
	}
	text, err := extractManufacturerPDF(ctx, body, firstPage, lastPage, maxText)
	return string(text), err
}

func extractManufacturerPDF(ctx context.Context, body []byte, firstPage, lastPage, maxText int) ([]byte, error) {
	var command *exec.Cmd
	if binary, err := exec.LookPath("pdftotext"); err == nil {
		command = exec.CommandContext(ctx, binary, "-f", strconv.Itoa(firstPage), "-l", strconv.Itoa(lastPage), "-layout", "-", "-")
	} else if runtime.GOOS == "darwin" {
		command = exec.CommandContext(ctx, "/usr/bin/swift", "-e", manufacturerPDFKitScript)
		command.Env = append(command.Environ(), "MIP_PDF_FIRST_PAGE="+strconv.Itoa(firstPage), "MIP_PDF_LAST_PAGE="+strconv.Itoa(lastPage))
	} else {
		return nil, exec.ErrNotFound
	}
	command.Stdin = bytes.NewReader(body)
	output := manufacturerPDFOutput{limit: maxText}
	command.Stdout = &output
	err := command.Run()
	return output.Bytes(), err
}

type manufacturerPDFOutput struct {
	bytes.Buffer
	limit int
}

func (output *manufacturerPDFOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > output.limit {
		return 0, io.ErrShortWrite
	}
	return output.Buffer.Write(data)
}

const manufacturerPDFKitScript = `
import Foundation
import PDFKit
let data = FileHandle.standardInput.readDataToEndOfFile()
if let pdf = PDFDocument(data: data) {
    let first = Int(ProcessInfo.processInfo.environment["MIP_PDF_FIRST_PAGE"] ?? "") ?? 1
    let last = Int(ProcessInfo.processInfo.environment["MIP_PDF_LAST_PAGE"] ?? "") ?? 18
    for index in min(first - 1, pdf.pageCount)..<min(last, pdf.pageCount) {
        print(String((pdf.page(at: index)?.string ?? "").prefix(24000)))
        print("\u{000C}")
    }
}
`
