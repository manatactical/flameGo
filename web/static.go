package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed static
var staticFS embed.FS

type asset struct {
	raw, gz []byte // gz is nil for binary types
	hash    string
	ctype   string
}

var textExt = map[string]bool{".css": true, ".js": true, ".mjs": true, ".svg": true, ".json": true, ".webmanifest": true, ".html": true}

// loadAssets hashes every embedded file and gzips the text ones once.
func loadAssets() (map[string]*asset, error) {
	out := map[string]*asset{}
	sub, _ := fs.Sub(staticFS, "static")
	err := fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		ext := strings.ToLower(path.Ext(p))
		a := &asset{raw: raw, hash: hex.EncodeToString(sum[:])[:8], ctype: mime.TypeByExtension(ext)}
		if a.ctype == "" {
			a.ctype = http.DetectContentType(raw)
		}
		if textExt[ext] {
			var b bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
			zw.Write(raw)
			zw.Close()
			a.gz = b.Bytes()
		}
		out[p] = a
		return nil
	})
	return out, err
}

func (s *Server) assetURL(name string) string {
	if a, ok := s.assets[name]; ok {
		return "/static/" + name + "?v=" + a.hash
	}
	return "/static/" + name
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	a, ok := s.assets[r.PathValue("name")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("Vary", "Accept-Encoding")
	// Fonts are referenced from CSS without ?v=; their file names are stable, so they are immutable too.
	if r.URL.Query().Get("v") != "" || strings.HasSuffix(a.ctype, "woff2") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	body, etag := a.raw, `"`+a.hash+`"`
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		body, etag = a.gz, `"`+a.hash+`-gz"`
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
