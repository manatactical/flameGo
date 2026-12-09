package web

import (
	"bytes"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pawelmalak/flame/store"
)

const maxUpload = 2 << 20

// allowed maps a file extension to the content types http.DetectContentType may report for it.
var allowed = map[string][]string{
	".png":  {"image/png"},
	".jpg":  {"image/jpeg"},
	".jpeg": {"image/jpeg"},
	".gif":  {"image/gif"},
	".webp": {"image/webp"},
	".ico":  {"image/x-icon"},
	".svg":  {"text/xml", "text/plain"}, // the sniffer has no SVG type; "<svg" is checked separately
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+1<<10)
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return nil, &apiErr{http.StatusBadRequest, "multipart field \"file\" is required"}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxUpload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxUpload {
		return nil, &apiErr{http.StatusRequestEntityTooLarge, "file larger than 2 MB"}
	}
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	types, ok := allowed[ext]
	sniffed, _, _ := strings.Cut(http.DetectContentType(data), ";")
	if !ok || !slices.Contains(types, sniffed) || (ext == ".svg" && !bytes.Contains(bytes.ToLower(data), []byte("<svg"))) {
		return nil, &apiErr{http.StatusUnsupportedMediaType, "unsupported image type"}
	}
	name := store.NewID() + ext
	if err := s.uploads.WriteFile(name, data, 0o644); err != nil {
		return nil, err
	}
	return map[string]string{"icon": "upload:" + name}, nil
}

func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request) {
	// os.Root rejects ".." and escaping symlinks.
	f, err := s.uploads.Open(r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}
