package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tealprint/internal/api"
)

// Every method the desktop's client sends must pass the browser's preflight:
// a PATCH left out made every project setting fail to save ("Failed to fetch").
func TestCORSAllowsEveryMethod(t *testing.T) {
	h := api.WithCORS(http.NotFoundHandler(), []string{"wails://wails"})
	req := httptest.NewRequest(http.MethodOptions, "/v1/projects/p", nil)
	req.Header.Set("Origin", "wails://wails")
	req.Header.Set("Access-Control-Request-Method", "PATCH")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	allowed := w.Header().Get("Access-Control-Allow-Methods")
	for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		if !strings.Contains(allowed, m) {
			t.Errorf("%s is not allowed: %q", m, allowed)
		}
	}
}
