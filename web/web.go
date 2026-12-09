// Package web holds the HTTP handlers, auth and embedded assets.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/pawelmalak/flame/discover"
	"github.com/pawelmalak/flame/icons"
	"github.com/pawelmalak/flame/store"
)

//go:embed templates
var templateFS embed.FS

type Config struct {
	Dir        string // data directory
	Password   string // empty disables login
	Secret     []byte // HMAC key for session cookies
	LoginDelay time.Duration
	Version    string // shown on the settings page
	// TrustedProxies are reverse proxies whose X-Forwarded-For is believed for rate limiting.
	TrustedProxies []netip.Prefix
}

type Server struct {
	store   *store.Store
	dir     string
	version string
	auth    *auth
	assets  map[string]*asset
	tmpl    *template.Template
	uploads *os.Root
	mux     *http.ServeMux
	icons   *icons.Resolver
	// discover is a field so tests can fake Docker/Kubernetes.
	discover func(context.Context, discover.Options) []discover.App
}

type apiErr struct {
	code int
	msg  string
}

func (e *apiErr) Error() string { return e.msg }

var errNotFound = &apiErr{http.StatusNotFound, "not found"}

// created makes route answer 201 instead of 200.
type created struct{ v any }

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

func New(st *store.Store, c Config) (*Server, error) {
	s := &Server{store: st, dir: c.Dir, version: c.Version, auth: newAuth(c.Password, c.Secret, c.LoginDelay, c.TrustedProxies), mux: http.NewServeMux()}
	var err error
	if s.assets, err = loadAssets(); err != nil {
		return nil, err
	}
	s.tmpl, err = template.New("").Funcs(template.FuncMap{"asset": s.assetURL}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(c.Dir, "uploads"), 0o755); err != nil {
		return nil, err
	}
	if s.uploads, err = os.OpenRoot(filepath.Join(c.Dir, "uploads")); err != nil {
		return nil, err
	}
	s.icons = icons.New(filepath.Join(c.Dir, "icons"))
	s.discover = new(discover.Cache).Get
	s.routes()
	return s, nil
}

func (s *Server) Close() error {
	return s.uploads.Close()
}

// Handler adds the CSRF check in front of the mux.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if crossSite(r) {
				writeErr(w, &apiErr{http.StatusForbidden, "cross-site request rejected"})
				return
			}
		}
		s.mux.ServeHTTP(w, r)
	})
}

// crossSite trusts Sec-Fetch-Site when present (browsers set it, and it survives proxies that
// rewrite Host), else compares Origin. Requests with neither (curl, scripts) pass.
func crossSite(r *http.Request) bool {
	if sf := r.Header.Get("Sec-Fetch-Site"); sf != "" {
		return sf != "same-origin" && sf != "none"
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		fwd := r.Header.Get("X-Forwarded-Host")
		return err != nil || u.Host == "" || (u.Host != r.Host && u.Host != fwd)
	}
	return false
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	m.HandleFunc("GET /static/{name...}", s.static)
	m.HandleFunc("GET /uploads/{name}", s.serveUpload)
	m.HandleFunc("GET /{$}", s.index)
	m.Handle("GET /icons/", s.icons.Handler())
	m.HandleFunc("GET /flame.css", s.flameCSS)
	m.HandleFunc("GET /manifest.webmanifest", s.manifest)
	m.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("name", "sw.js") // no ?v=, so static answers no-cache; root path gives root scope
		s.static(w, r)
	})

	pub := func(p string, h handler) { m.HandleFunc(p, s.json(false, h)) }
	prot := func(p string, h handler) { m.HandleFunc(p, s.json(true, h)) }

	pub("POST /api/login", s.login)
	pub("POST /api/logout", s.logout)
	pub("GET /api/me", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return map[string]bool{"authenticated": s.auth.authenticated(r)}, nil
	})
	pub("GET /api/data", s.getData)
	prot("GET /api/icons", s.searchIcons)
	prot("GET /api/icon-preview", s.iconPreview)
	m.HandleFunc("GET /settings", s.settings)
	m.HandleFunc("GET /api/css", s.getCSS)
	m.HandleFunc("PUT /api/css", s.guard(s.putCSS))

	prot("PUT /api/settings", s.putSettings)
	prot("PUT /api/layout", s.putLayout)

	prot("POST /api/apps", s.createApp)
	prot("PUT /api/apps/order", s.orderApps)
	prot("PUT /api/apps/{id}", s.putApp)
	prot("DELETE /api/apps/{id}", s.deleteApp)

	prot("POST /api/app-categories", s.createAppCategory)
	prot("PUT /api/app-categories/order", s.orderAppCategories)
	prot("PUT /api/app-categories/{id}", s.putAppCategory)
	prot("DELETE /api/app-categories/{id}", s.deleteAppCategory)

	prot("POST /api/categories", s.createCategory)
	prot("PUT /api/categories/order", s.orderCategories)
	prot("PUT /api/categories/{id}", s.putCategory)
	prot("DELETE /api/categories/{id}", s.deleteCategory)
	prot("POST /api/categories/{id}/bookmarks", s.createBookmark)
	prot("PUT /api/categories/{id}/bookmarks/order", s.orderBookmarks)
	prot("PUT /api/bookmarks/{id}", s.putBookmark)
	prot("DELETE /api/bookmarks/{id}", s.deleteBookmark)

	prot("POST /api/queries", s.createQuery)
	prot("PUT /api/queries/{prefix}", s.putQuery)
	prot("DELETE /api/queries/{prefix}", s.deleteQuery)
	prot("POST /api/themes", s.createTheme)
	prot("PUT /api/themes/{name}", s.putTheme)
	prot("DELETE /api/themes/{name}", s.deleteTheme)

	prot("POST /api/uploads", s.upload)
	prot("POST /api/import", s.importData)
	m.HandleFunc("GET /api/export", s.guard(s.export))
}

func (s *Server) guard(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.authenticated(r) {
			writeErr(w, &apiErr{http.StatusUnauthorized, "login required"})
			return
		}
		h(w, r)
	}
}

// json adapts a handler returning a value to an http.HandlerFunc.
func (s *Server) json(protected bool, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if protected && !s.auth.authenticated(r) {
			writeErr(w, &apiErr{http.StatusUnauthorized, "login required"})
			return
		}
		v, err := h(w, r)
		if err != nil {
			writeErr(w, err)
			return
		}
		code := http.StatusOK
		if c, ok := v.(created); ok {
			v, code = c.v, http.StatusCreated
		}
		writeJSON(w, code, v)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var (
		ae  *apiErr
		inv *store.InvalidError
		mbe *http.MaxBytesError
	)
	code, msg := http.StatusInternalServerError, "internal error"
	switch {
	case errors.As(err, &ae):
		code, msg = ae.code, ae.msg
	case errors.As(err, &inv):
		code, msg = http.StatusBadRequest, inv.Error()
	case errors.As(err, &mbe):
		code, msg = http.StatusRequestEntityTooLarge, "request body too large"
	default:
		slog.Error("request failed", "err", err)
	}
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return &apiErr{http.StatusBadRequest, fmt.Sprintf("invalid JSON: %v", err)}
	}
	return nil
}
