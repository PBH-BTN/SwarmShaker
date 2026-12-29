package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
)

func TestAuthentication(t *testing.T) {
	for _, a := range []config.Auth{
		{Mode: "basic", Username: "admin", Password: "test"},
		{Mode: "bearer", BearerToken: "test-token"},
	} {
		handler := Handler(nil, config.Web{Auth: a})
		req := httptest.NewRequest("GET", "/api/v1/health", nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatal(a.Mode, w.Code)
		}
		if a.Mode == "basic" {
			req.SetBasicAuth(a.Username, a.Password)
		} else {
			req.Header.Set("Authorization", "Bearer "+a.BearerToken)
		}
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatal(a.Mode, w.Code)
		}
	}
}
