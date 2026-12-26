package desktopclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestMetricsRouteAnswersOnTheListener checks that the runtime counters are
// published on the same HTTP surface the workbench uses, so a host can read
// them without opening the profile port.
func TestMetricsRouteAnswersOnTheListener(t *testing.T) {
	current := EndpointSource(func() *Endpoint {
		return &Endpoint{State: &State{}, Origin: "http://localhost:17777", Token: "t", Session: "s"}
	})
	mux := current.Routes()
	request := httptest.NewRequest(http.MethodGet, "http://localhost:17777/api/metrics", nil)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("metrics returned %d", response.Code)
	}
	var metrics map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &metrics); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"heap_alloc", "heap_inuse", "num_goroutine", "sys", "total_alloc"} {
		if _, ok := metrics[field]; !ok {
			t.Errorf("metrics lack %q: %s", field, response.Body.String())
		}
	}
}
