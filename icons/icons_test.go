package icons

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	r := New(t.TempDir())
	svg := func(s string) bool {
		return strings.HasPrefix(s, `<svg viewBox="0 0 24 24" aria-hidden="true" class="icon"><path d="M`)
	}
	cancel := string(r.Render("mdi:cancel"))
	if !svg(cancel) {
		t.Fatalf("mdi: %s", cancel)
	}
	if got := string(r.Render("docker")); !svg(got) || got != string(r.Render("mdi:docker")) {
		t.Errorf("bare name != mdi: form: %s", got)
	}
	if got := string(r.Render("alert-box-outline")); !svg(got) {
		t.Errorf("bare hyphenated: %s", got)
	}
	if got := string(r.Render("no-such-icon-xyz")); got != cancel {
		t.Errorf("unknown should be cancel: %s", got)
	}
	if got := r.Render(""); got != "" {
		t.Errorf("empty: %q", got)
	}
	want := map[string]string{
		"di:plex":                 `<img class="icon" src="/icons/di/plex.svg" alt="" loading="lazy">`,
		"si:github":               `<img class="icon" src="/icons/si/github.svg" alt="" loading="lazy">`,
		"upload:abc.png":          `<img class="icon" src="/uploads/abc.png" alt="" loading="lazy">`,
		"abc123.svg":              `<img class="icon" src="/uploads/abc123.svg" alt="" loading="lazy">`, // Flame 2 bare upload
		"upload:../etc/passwd":    cancel,
		"di:../x":                 cancel,
		`upload:a"onerror="x.png`: `<img class="icon" src="/uploads/a%22onerror=%22x.png" alt="" loading="lazy">`,
	}
	for in, w := range want {
		if got := string(r.Render(in)); got != w {
			t.Errorf("Render(%q) = %s, want %s", in, got, w)
		}
	}
	got := string(r.Render("https://example.com/i.png"))
	if !strings.HasPrefix(got, `<img class="icon" src="/icons/url/`) {
		t.Errorf("url: %s", got)
	}
}

func TestSearch(t *testing.T) {
	r := New(t.TempDir())
	got := r.Search("weather-sunny", 3)
	if len(got) != 3 || got[0] != "weather-sunny" {
		t.Errorf("search: %v", got)
	}
	if len(r.Search("zzzzzzzz", 5)) != 0 {
		t.Error("expected no results")
	}
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestHandler(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write([]byte("<svg/>"))
	}))
	defer remote.Close()

	dir := t.TempDir()
	r := New(dir)
	r.diBase = remote.URL + "/"
	h := r.Handler()

	// di: fetched once, then served from disk.
	w := get(h, "/icons/di/ok.svg")
	if w.Code != 200 || w.Body.String() != "<svg/>" || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("di: %d %q %v", w.Code, w.Body, w.Header())
	}
	for k, v := range map[string]string{"Content-Security-Policy": "sandbox", "X-Content-Type-Options": "nosniff", "Cache-Control": "public, max-age=86400"} {
		if w.Header().Get(k) != v {
			t.Errorf("header %s = %q", k, w.Header().Get(k))
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "di-ok.svg")); err != nil {
		t.Error("not cached on disk")
	}
	remote.Close() // the second request must be served from cache
	if w := get(h, "/icons/di/ok.svg"); w.Code != 200 || w.Body.String() != "<svg/>" {
		t.Errorf("cached: %d", w.Code)
	}
}

func TestHandlerURL(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<script>"))
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(make([]byte, maxIcon+1))
		case "/edge.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(make([]byte, maxIcon))
		default:
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("png"))
		}
	}))
	defer remote.Close()
	r := New(t.TempDir())
	h := r.Handler()
	src := func(u string) string {
		s := string(r.Render(u))
		return strings.SplitN(strings.SplitN(s, `src="`, 2)[1], `"`, 2)[0]
	}
	if w := get(h, src(remote.URL+"/a.png")); w.Code != 200 || w.Body.String() != "png" {
		t.Errorf("url image: %d %q", w.Code, w.Body)
	}
	if w := get(h, src(remote.URL+"/html")); w.Code != http.StatusBadGateway {
		t.Errorf("non-image: %d", w.Code)
	}
	if w := get(h, src(remote.URL+"/big.png")); w.Code != http.StatusBadGateway {
		t.Errorf(">1MB: %d", w.Code)
	}
	if w := get(h, src(remote.URL+"/edge.png")); w.Code != 200 {
		t.Errorf("exactly 1MB: %d", w.Code)
	}
	if w := get(h, "/icons/url/"+strings.Repeat("a", 64)); w.Code != http.StatusNotFound {
		t.Errorf("unknown hash: %d", w.Code)
	}
	if w := get(New(t.TempDir()).Handler(), src(remote.URL+"/a.png")); w.Code != http.StatusNotFound {
		t.Errorf("unseen url must not be fetched: %d", w.Code)
	}
}

func TestHandlerTraversal(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cache")
	os.WriteFile(filepath.Join(root, "secret.svg"), []byte("secret"), 0o644)
	h := New(dir).Handler()
	for _, p := range []string{
		"/icons/di/../secret.svg", "/icons/di/..%2Fsecret.svg", "/icons/si/..%2F..%2Fsecret.svg",
		"/icons/url/../secret", "/icons/di/a/b.svg", "/icons/other/x.svg", "/icons/di/.svg", "/icons/di/%2e%2e.svg",
	} {
		u, err := url.Parse(p)
		if err != nil {
			continue
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, &http.Request{Method: "GET", URL: u})
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("%s: %d %q", p, w.Code, w.Body)
		}
	}
}
