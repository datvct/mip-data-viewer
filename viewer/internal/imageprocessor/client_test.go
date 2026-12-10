package imageprocessor

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChangeBackgroundRoutesModelAndGuidedRequestsSeparately(t *testing.T) {
	processor := func(label string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var input BackgroundInput
			if r.URL.Path != "/background" || json.NewDecoder(r.Body).Decode(&input) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Processor", label)
			w.Header().Set("X-Engine", input.Engine)
		}))
	}
	general, model := processor("general"), processor("model")
	defer general.Close()
	defer model.Close()
	client := NewWithBackground(general.URL, model.URL)

	for _, tc := range []struct {
		name, engine, processor, sentEngine string
		region                              []float64
	}{
		{name: "default", processor: "model", sentEngine: "withoutbg"},
		{name: "explicit model", engine: "withoutbg", processor: "model", sentEngine: "withoutbg"},
		{name: "explicit OpenCV", engine: "opencv", processor: "general", sentEngine: "opencv"},
		{name: "guided region", processor: "general", sentEngine: "opencv", region: []float64{.1, .2, .7, .8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := client.ChangeBackground(t.Context(), BackgroundInput{
				Engine: tc.engine, Region: tc.region,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK || response.Header.Get("X-Processor") != tc.processor ||
				response.Header.Get("X-Engine") != tc.sentEngine {
				t.Fatalf("unexpected routing: status %d, headers %v", response.StatusCode, response.Header)
			}
		})
	}
}
