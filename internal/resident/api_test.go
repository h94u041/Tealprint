package resident

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tealprint/internal/api"
)

func TestRoutes(t *testing.T) {
	home := t.TempDir()
	started := 0
	k := &Keeper{Home: home, Desktop: "tealprint-desktop.exe", Token: "user-token",
		Start: func(path string, env []string) (int, func(), error) {
			started++
			return 42, func() { select {} }, nil
		}}
	s := api.New(nil, "user-token")
	Mount(s, k)
	do := func(method, path, token, header, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if header != "" {
			req.Header.Set("X-TealPrint", header)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w.Code
	}
	// A web page cannot send the header without a preflight.
	if code := do("POST", "/v1/desktop/open", "", "", ""); code != http.StatusForbidden || started != 0 {
		t.Fatalf("open without the header: %d, started %d", code, started)
	}
	if code := do("POST", "/v1/desktop/open", "", "desktop", ""); code != http.StatusOK || started != 1 {
		t.Fatalf("open: %d, started %d", code, started)
	}
	// One window is enough.
	if do("POST", "/v1/desktop/open", "", "desktop", ""); started != 1 {
		t.Fatalf("started %d windows", started)
	}
	if code := do("PUT", "/v1/core/settings", "", "desktop", `{"resident":true}`); code != http.StatusUnauthorized {
		t.Fatalf("settings without the token: %d", code)
	}
	if code := do("PUT", "/v1/core/settings", "user-token", "", `{"resident":true}`); code != http.StatusOK || !LoadSettings(home).Resident {
		t.Fatalf("settings: %d", code)
	}
}
