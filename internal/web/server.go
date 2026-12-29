package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"slices"
	"strings"

	"github.com/PBH-BTN/SwarmShaker/internal/config"
	"github.com/PBH-BTN/SwarmShaker/internal/swarm"
)

//go:embed static
var content embed.FS

func equal(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func authorized(r *http.Request, a config.Auth) bool {
	switch a.Mode {
	case "none":
		return true
	case "basic":
		u, p, ok := r.BasicAuth()
		return ok && equal(u, a.Username) && equal(p, a.Password)
	case "bearer":
		return equal(r.Header.Get("Authorization"), "Bearer "+a.BearerToken)
	}
	return false
}

func Handler(m *swarm.Manager, c config.Web) http.Handler {
	mux := http.NewServeMux()
	files, _ := fs.Sub(content, "static")
	mux.Handle("GET /", http.FileServerFS(files))
	api := func(path string, get func() any) {
		mux.HandleFunc("GET /api/v1/"+path, func(w http.ResponseWriter, r *http.Request) { respond(w, get()) })
	}
	api("health", func() any { return map[string]string{"status": "ok"} })
	api("overview", func() any { return m.Overview() })
	api("previous", func() any { return m.Previous() })
	api("swarms", func() any { return m.Swarms("") })
	api("abuse/bans", func() any { return m.Bans() })
	api("abuse/events", func() any { return m.Events() })
	mux.HandleFunc("GET /api/v1/swarms/{hash}", func(w http.ResponseWriter, r *http.Request) {
		h := strings.ToLower(r.PathValue("hash"))
		if len(h) == 40 {
			rows := m.Swarms(h)
			if len(rows) > 0 {
				respond(w, rows[0])
				return
			}
		}
		http.NotFound(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		// In bearer mode only the empty login shell and bundled assets are public.
		public := c.Auth.Mode == "bearer" && slices.Contains([]string{"/", "/index.html", "/app.js", "/app.css", "/icon.svg"}, r.URL.Path)
		if !public && !authorized(r, c.Auth) {
			if c.Auth.Mode == "basic" {
				w.Header().Set("WWW-Authenticate", `Basic realm="SwarmShaker"`)
			} else {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func respond(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}
