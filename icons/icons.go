// Package icons resolves icon strings ("mdi:name", "di:name", "si:name", URLs, uploads)
// to HTML, and serves/caches remote icons so browsers never call a CDN.
package icons

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed mdi.txt.gz
var mdiGz []byte

const maxIcon = 1 << 20

var (
	mdiOnce  sync.Once
	mdiPaths map[string]string
	mdiNames []string // sorted, for Search

	nameRe = regexp.MustCompile(`^[a-z0-9_-]+$`)
	hashRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// Flame 2 stored uploaded icons as bare filenames.
	uploadExt = []string{".svg", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".avif"}
)

func loadMDI() {
	mdiOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(mdiGz))
		if err != nil {
			panic(err) // embedded data is corrupt: a build bug
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			panic(err)
		}
		// Names and paths are substrings of one string: no per-icon allocations.
		text := string(raw)
		mdiPaths = make(map[string]string, 8000)
		for line, rest, _ := strings.Cut(text, "\n"); line != ""; line, rest, _ = strings.Cut(rest, "\n") {
			name, path, _ := strings.Cut(line, " ")
			mdiPaths[name] = path
			mdiNames = append(mdiNames, name)
		}
	})
}

type Resolver struct {
	dir    string
	client *http.Client
	diBase string // overridable in tests
	siBase string
	mu     sync.Mutex
	urls   map[string]string      // sha256(url) -> url, filled by Render
	locks  map[string]*sync.Mutex // per cache file, so a remote is fetched once
}

func New(cacheDir string) *Resolver {
	return &Resolver{
		dir:    cacheDir,
		client: &http.Client{Timeout: 10 * time.Second},
		diBase: "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/",
		siBase: "https://cdn.jsdelivr.net/npm/simple-icons/icons/",
		urls:   map[string]string{},
		locks:  map[string]*sync.Mutex{},
	}
}

func mdiSVG(name string) template.HTML {
	loadMDI()
	p, ok := mdiPaths[name]
	if !ok {
		p = mdiPaths["cancel"] // Flame 2 fell back to mdiCancel
	}
	return template.HTML(`<svg viewBox="0 0 24 24" aria-hidden="true" class="icon"><path d="` + p + `"/></svg>`)
}

func img(src string) template.HTML {
	return template.HTML(`<img class="icon" src="` + template.HTMLEscapeString(src) + `" alt="" loading="lazy">`)
}

func (r *Resolver) Render(icon string) template.HTML {
	switch {
	case icon == "":
		return ""
	case strings.HasPrefix(icon, "http://"), strings.HasPrefix(icon, "https://"):
		sum := sha256.Sum256([]byte(icon))
		h := hex.EncodeToString(sum[:])
		r.mu.Lock()
		r.urls[h] = icon
		r.mu.Unlock()
		return img("/icons/url/" + h)
	case strings.HasPrefix(icon, "upload:"):
		return uploadImg(strings.TrimPrefix(icon, "upload:"))
	case strings.HasPrefix(icon, "di:"), strings.HasPrefix(icon, "si:"):
		kind, name, _ := strings.Cut(icon, ":")
		if !nameRe.MatchString(name) {
			return mdiSVG("cancel")
		}
		return img("/icons/" + kind + "/" + name + ".svg")
	case strings.HasPrefix(icon, "mdi:"):
		return mdiSVG(strings.TrimPrefix(icon, "mdi:"))
	}
	lower := strings.ToLower(icon)
	for _, ext := range uploadExt {
		if strings.HasSuffix(lower, ext) {
			return uploadImg(icon)
		}
	}
	return mdiSVG(icon) // bare name: Flame 2 compatibility
}

func uploadImg(file string) template.HTML {
	if file == "" || file != filepath.Base(file) || strings.Contains(file, "\\") || file == ".." {
		return mdiSVG("cancel")
	}
	return img("/uploads/" + url.PathEscape(file))
}

// Search returns up to limit MDI names containing q (limit <= 0: no cap).
func (r *Resolver) Search(q string, limit int) []string {
	loadMDI()
	q = strings.ToLower(strings.TrimSpace(q))
	var out []string
	for _, n := range mdiNames {
		if strings.Contains(n, q) {
			out = append(out, n)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out
}

// Handler serves GET /icons/<di|si>/<name>.svg and /icons/url/<sha256>; mount it at "/icons/".
func (r *Resolver) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		kind, name, _ := strings.Cut(strings.TrimPrefix(req.URL.Path, "/icons/"), "/")
		var src, file string // upstream URL and flat cache file name; both validated, so no path traversal
		switch kind {
		case "di", "si":
			n, ok := strings.CutSuffix(name, ".svg")
			if !ok || !nameRe.MatchString(n) {
				http.NotFound(w, req)
				return
			}
			base := r.diBase
			if kind == "si" {
				base = r.siBase
			}
			src, file = base+n+".svg", kind+"-"+n+".svg"
		case "url":
			if !hashRe.MatchString(name) {
				http.NotFound(w, req)
				return
			}
			r.mu.Lock()
			src = r.urls[name] // only URLs seen by Render: this is not an open proxy
			r.mu.Unlock()
			file = "url-" + name
		default:
			http.NotFound(w, req)
			return
		}
		path := filepath.Join(r.dir, file)
		if err := r.ensure(src, path, file); err != nil {
			code := http.StatusBadGateway
			if src == "" {
				code = http.StatusNotFound
			}
			http.Error(w, "icon unavailable", code)
			return
		}
		ct, _ := os.ReadFile(path + ".ct")
		f, err := os.Open(path)
		if err != nil {
			http.NotFound(w, req)
			return
		}
		defer f.Close()
		st, _ := f.Stat()
		h := w.Header()
		h.Set("Content-Type", string(ct))
		h.Set("Content-Security-Policy", "sandbox")
		h.Set("Cache-Control", "public, max-age=86400")
		http.ServeContent(w, req, "", st.ModTime(), f)
	})
}

// ensure fetches src into path unless it is already cached. Two files per icon:
// path (the body, written last, so it marks completion) and path+".ct".
func (r *Resolver) ensure(src, path, key string) error {
	r.mu.Lock()
	l := r.locks[key]
	if l == nil {
		l = &sync.Mutex{}
		r.locks[key] = l
	}
	r.mu.Unlock()
	l.Lock()
	defer l.Unlock()

	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if src == "" {
		return os.ErrNotExist
	}
	if u, err := url.Parse(src); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("unsupported url scheme")
	}
	resp, err := r.client.Get(src)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upstream %s", resp.Status)
	}
	ct, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(ct, "image/") {
		return fmt.Errorf("not an image: %q", resp.Header.Get("Content-Type"))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIcon+1))
	if err != nil {
		return err
	}
	if len(body) > maxIcon {
		return fmt.Errorf("icon larger than 1 MB")
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".ct", []byte(ct), 0o644); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(r.dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(body)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return werr
	}
	return os.Rename(tmp.Name(), path)
}
