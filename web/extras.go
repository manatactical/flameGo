package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/pawelmalak/flame/store"
)

func (s *Server) searchIcons(w http.ResponseWriter, r *http.Request) (any, error) {
	out := s.icons.Search(r.URL.Query().Get("q"), 60)
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// cssVersion is the mtime of flame.css, or "" when there is no custom CSS.
func (s *Server) cssVersion() string {
	fi, err := os.Stat(filepath.Join(s.dir, "flame.css"))
	if err != nil || fi.Size() == 0 {
		return ""
	}
	return strconv.FormatInt(fi.ModTime().Unix(), 10)
}

// flameCSS serves the user's CSS as a plain file; the page links it with ?v=mtime.
func (s *Server) flameCSS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=60")
	http.ServeFile(w, r, filepath.Join(s.dir, "flame.css"))
}

func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	st := s.store.Get()
	bg, _, _, _ := resolveTheme(st.Settings.Theme, st.Themes)
	if bg == "" { // Automatic: a manifest cannot follow the OS, so pick the dark splash
		bg = "#000000"
	}
	icon := func(name, size, purpose string) map[string]string {
		return map[string]string{"src": s.assetURL(name), "sizes": size, "type": "image/png", "purpose": purpose}
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]any{
		"name": st.Settings.Title, "short_name": st.Settings.Title,
		"start_url": "/", "scope": "/", "display": "standalone",
		"theme_color": bg, "background_color": bg,
		"icons": []map[string]string{
			icon("icon-192.png", "192x192", "any"),
			icon("icon-512.png", "512x512", "any"),
			icon("icon-maskable-512.png", "512x512", "maskable"),
		},
	})
}

// iconPreview renders each ?i= icon string with the server's resolver, so the editor never reimplements icon rules.
func (s *Server) iconPreview(w http.ResponseWriter, r *http.Request) (any, error) {
	out := map[string]string{}
	for _, i := range r.URL.Query()["i"] {
		if len(out) >= 80 {
			break
		}
		out[i] = string(s.icons.Render(i))
	}
	return out, nil
}

// settings renders the settings page; anonymous visitors go back to the home page, which offers the login.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	if !s.auth.authenticated(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d := s.store.Get()
	css, _ := os.ReadFile(filepath.Join(s.dir, "flame.css"))
	names := make([]string, 0, len(builtinThemes))
	for n := range builtinThemes {
		names = append(names, n)
	}
	slices.Sort(names)
	builtin := make([]store.Theme, len(names))
	for i, n := range names {
		builtin[i] = builtinThemes[n]
	}
	blob, _ := json.Marshal(map[string]any{"settings": d.Settings, "themes": map[string]any{"builtin": builtin, "custom": d.Themes},
		"queries": map[string]any{"builtin": builtinQueries, "custom": d.Queries}})
	v := struct {
		BG, FG, Accent, Scheme, Version, CSS string
		S                                    store.Settings
		Data                                 template.JS
	}{S: d.Settings, Version: s.version, CSS: string(css), Data: template.JS(blob)} // json.Marshal escapes <, > and &
	v.BG, v.FG, v.Accent, v.Scheme = resolveTheme(d.Settings.Theme, d.Themes)
	var b bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&b, "settings.html", v); err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(b.Bytes())
}
