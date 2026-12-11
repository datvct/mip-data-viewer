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
	"time"
)

const manufacturerMaxPDFBytes = 12 << 20

func readManufacturerPDFText(ctx context.Context, raw string) (string, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Scheme != "https" || !documentWebURL(target) {
		return "", errors.New("invalid PDF address")
	}
	budget := 5 * time.Second
	if deep, _ := ctx.Value(manufacturerThoroughRead{}).(bool); deep {
		budget = 23 * time.Second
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
	body, err := io.ReadAll(io.LimitReader(response.Body, manufacturerMaxPDFBytes+1))
	if err != nil || len(body) > manufacturerMaxPDFBytes || !bytes.HasPrefix(body, []byte("%PDF-")) {
		return "", errors.New("invalid or oversized PDF")
	}
	text, err := extractManufacturerPDF(ctx, body, 18)
	return string(text), err
}

func extractManufacturerPDF(ctx context.Context, body []byte, pages int) ([]byte, error) {
	var command *exec.Cmd
	if binary, err := exec.LookPath("pdftotext"); err == nil {
		command = exec.CommandContext(ctx, binary, "-f", "1", "-l", strconv.Itoa(pages), "-layout", "-", "-")
	} else if runtime.GOOS == "darwin" {
		command = exec.CommandContext(ctx, "/usr/bin/swift", "-e", manufacturerPDFKitScript)
	} else {
		return nil, exec.ErrNotFound
	}
	command.Stdin = bytes.NewReader(body)
	var output manufacturerPDFOutput
	command.Stdout = &output
	err := command.Run()
	return output.Bytes(), err
}

type manufacturerPDFOutput struct{ bytes.Buffer }

func (output *manufacturerPDFOutput) Write(data []byte) (int, error) {
	if output.Len()+len(data) > 512<<10 {
		return 0, io.ErrShortWrite
	}
	return output.Buffer.Write(data)
}

const manufacturerPDFKitScript = `
import Foundation
import PDFKit
let data = FileHandle.standardInput.readDataToEndOfFile()
if let pdf = PDFDocument(data: data) {
    for index in 0..<min(18, pdf.pageCount) {
        print(String((pdf.page(at: index)?.string ?? "").prefix(24000)))
        print("\u{000C}")
    }
}
`
