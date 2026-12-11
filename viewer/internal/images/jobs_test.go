package images

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"crawlviewer/internal/imageprocessor"
)

func TestBackgroundJobPollsWithoutKeepingUploadOpen(t *testing.T) {
	release := make(chan struct{})
	var unblock sync.Once
	finish := func() { unblock.Do(func() { close(release) }) }
	processor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("cutout"))
	}))
	defer processor.Close()
	defer finish()
	service := New(nil, imageprocessor.New(processor.URL), "", "", nil)
	mux := http.NewServeMux()
	service.RegisterRoutes(mux)
	invoke := func(method, path, cookie, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(&http.Cookie{Name: "cv_session", Value: cookie})
		if method == http.MethodPost {
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Prefer", "respond-async")
		}
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		return response
	}

	const route = "/api/image/background"
	pending := invoke(http.MethodPost, route, "owner", `{"image":"eA==","background":"transparent"}`)
	var ticket struct{ ID string }
	if pending.Code != http.StatusAccepted || json.Unmarshal(pending.Body.Bytes(), &ticket) != nil || ticket.ID == "" {
		t.Fatalf("expected accepted job, got %d %s", pending.Code, pending.Body)
	}
	path := "/api/image/jobs/" + ticket.ID
	if response := invoke(http.MethodGet, path, "other-session", ""); response.Code != http.StatusNotFound {
		t.Fatalf("another session received HTTP %d", response.Code)
	}
	if response := invoke(http.MethodGet, path, "owner", ""); response.Code != http.StatusAccepted {
		t.Fatalf("pending job returned HTTP %d", response.Code)
	}

	finish()
	deadline := time.Now().Add(2 * time.Second)
	for {
		response := invoke(http.MethodGet, path, "owner", "")
		if response.Code != http.StatusAccepted {
			if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/png" ||
				response.Body.String() != "cutout" {
				t.Fatalf("unexpected result: %d %s", response.Code, response.Body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cutout never became available")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
