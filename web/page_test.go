package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pawelmalak/flame/discover"
	"github.com/pawelmalak/flame/store"
)

func seed(t *testing.T, e *env, c *http.Cookie) {
	t.Helper()
	post := func(path, body string) string {
		w := e.call(c, "POST", path, body)
		if w.Code != 201 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return decodeBody[map[string]any](t, w)["id"].(string)
	}
	post("/api/apps", `{"name":"PubApp","url":"https://a.test","icon":"docker","public":true}`)
	post("/api/apps", `{"name":"PrivApp","url":"https://b.test","public":false}`)
	post("/api/apps", `{"name":"HidApp","url":"https://c.test","public":true,"hidden":true}`)
	cid := post("/api/categories", `{"name":"PubCat","public":true}`)
	post("/api/categories/"+cid+"/bookmarks", `{"name":"PubMark","url":"https://d.test","public":true}`)
	post("/api/categories/"+cid+"/bookmarks", `{"name":"PrivMark","url":"https://e.test","public":false}`)
	post("/api/categories", `{"name":"PrivCat","public":false}`)
	// layout: bookmarks before apps
	w := e.call(c, "PUT", "/api/layout", `[{"id":"bookmarks","kind":"bookmarks","span":"half","columns":2},{"id":"header","kind":"header","span":"full"},{"id":"apps","kind":"apps","span":"full","columns":3}]`)
	if w.Code != 200 {
		t.Fatalf("layout: %d %s", w.Code, w.Body)
	}
}

func TestIndex(t *testing.T) {
	e := newEnv(t, "pw")
	e.srv.discover = func(context.Context, discover.Options) []discover.App {
		return []discover.App{{Name: "Found", URL: "http://found.test", Icon: "", Running: true}, {Name: "Evil", URL: "javascript:alert(1)"}}
	}
	c := e.login()
	seed(t, e, c)
	e.call(c, "PUT", "/api/settings", `{"title":"My <Home>","theme":"paper","greetings":"E;A;M;N","days":"Sun;Mon;Tue;Wed;Thu;Fri;Sat","months":"Jan;Feb;Mar;Apr;May;Jun;Jul;Aug;Sep;Oct;Nov;Dec","dockerApps":true,"defaultSearch":"l","secondarySearch":"d"}`)
	e.call(c, "POST", "/api/themes", `{"name":"mine","background":"#101010","primary":"#eeeeee","accent":"#ff0000"}`)

	anon := e.do("GET", "/", "", nil).Body.String()
	for _, want := range []string{"PubApp", "PubMark", "PubCat", "Found", "data-discovered", "--bg:#F8F6F1", "color-scheme:light", "My &lt;Home&gt;", `rel="manifest"`, "/static/app.css?v="} {
		if !strings.Contains(anon, want) {
			t.Errorf("anonymous page lacks %q", want)
		}
	}
	for _, bad := range []string{"PrivApp", "HidApp", "PrivMark", "PrivCat", "data-auth", "hidden-item", "Evil", "javascript:"} {
		if strings.Contains(anon, bad) {
			t.Errorf("anonymous page leaks %q", bad)
		}
	}
	if b, a, h := strings.Index(anon, `data-section="bookmarks"`), strings.Index(anon, `data-section="apps"`), strings.Index(anon, `data-section="header"`); !(b < h && h < a) || b < 0 {
		t.Errorf("sections not in layout order: bookmarks=%d header=%d apps=%d", b, h, a)
	}
	if strings.Contains(anon, `data-section="search"`) {
		t.Error("search section is not in the layout but was rendered")
	}

	priv := e.call(c, "GET", "/", "").Body.String()
	for _, want := range []string{"PrivApp", "HidApp", "PrivMark", "PrivCat", `data-auth="1"`, "hidden-item", "data-hidden", "data-private", `data-kind="category"`} {
		if !strings.Contains(priv, want) {
			t.Errorf("logged-in page lacks %q", want)
		}
	}

	// custom theme + custom CSS
	e.call(c, "PUT", "/api/settings", `{"title":"T","theme":"mine","greetings":"a;b;c;d"}`)
	if p := e.do("GET", "/", "", nil).Body.String(); !strings.Contains(p, "--bg:#101010") || !strings.Contains(p, "color-scheme:dark") || strings.Contains(p, "/flame.css") {
		t.Error("custom theme not applied, or flame.css linked without a file")
	}
	os.WriteFile(filepath.Join(e.srv.dir, "flame.css"), []byte("body{color:red}"), 0o644)
	p := e.do("GET", "/", "", nil).Body.String()
	if i, j := strings.Index(p, "/flame.css?v="), strings.LastIndex(p, "<link"); i < 0 || i < strings.Index(p, "app.css") || j > i {
		t.Error("flame.css must be the last <link>")
	}
	if w := e.do("GET", "/flame.css", "", nil); w.Code != 200 || w.Body.String() != "body{color:red}" {
		t.Errorf("flame.css: %d %q", w.Code, w.Body)
	}
}

func TestHeaderText(t *testing.T) {
	st := store.Settings{Greetings: "E;A;M;N", Days: "Sun;Mon;Tue;Wed;Thu;Fri;Sat", Months: "Jan;Feb;Mar;Apr;May;Jun;Jul;Aug;Sep;Oct;Nov;Dec", ShowTime: true}
	now := time.Date(2026, 12, 9, 7, 5, 9, 0, time.UTC) // Wednesday
	if g, d := headerText(st, now); g != "M" || d != "Wed, 9 Dec 2026 - 07:05" {
		t.Errorf("got %q %q", g, d)
	}
	st.AmericanDate, st.ShowTime = true, false
	if _, d := headerText(st, now); d != "Wed, Dec 9 2026" {
		t.Errorf("american: %q", d)
	}
	st.HideDate = true
	if _, d := headerText(st, now); d != "" {
		t.Errorf("hidden date: %q", d)
	}
}

func TestManifestAndPWA(t *testing.T) {
	e := newEnv(t, "pw")
	w := e.do("GET", "/manifest.webmanifest", "", nil)
	var m struct {
		Name       string
		ThemeColor string `json:"theme_color"`
		Icons      []struct{ Src, Sizes, Purpose string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("manifest is not valid JSON: %v", err)
	}
	if m.Name != "Flame" || m.ThemeColor != "#000000" || len(m.Icons) != 3 {
		t.Errorf("unexpected manifest: %+v", m)
	}
	for _, i := range m.Icons {
		if r := e.do("GET", i.Src, "", nil); r.Code != 200 || r.Header().Get("Content-Type") != "image/png" {
			t.Errorf("icon %s: %d %s", i.Src, r.Code, r.Header().Get("Content-Type"))
		}
	}
	if sw := e.do("GET", "/sw.js", "", nil); sw.Code != 200 || sw.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js: %d %q", sw.Code, sw.Header().Get("Cache-Control"))
	}
	c := e.login()
	if w := e.call(c, "GET", "/api/icons?q=docker", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"docker"`) {
		t.Errorf("icon search: %d %s", w.Code, w.Body)
	}
}

func TestSettingsPage(t *testing.T) {
	e := newEnv(t, "pw")
	e.srv.version = "9.9.9"
	if w := e.do("GET", "/settings", "", nil); w.Code != 303 || w.Header().Get("Location") != "/" {
		t.Fatalf("anonymous: %d %q", w.Code, w.Header().Get("Location"))
	}
	c := e.login()
	e.call(c, "POST", "/api/themes", `{"name":"mine","background":"#101010","primary":"#eeeeee","accent":"#ff0000"}`)
	e.call(c, "POST", "/api/queries", `{"name":"Mine","prefix":"mi","template":"https://m.test/?q=%s"}`)
	w := e.call(c, "GET", "/settings", "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("logged in: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	body := w.Body.String()
	for _, want := range []string{`id="general"`, `id="appearance"`, `id="search"`, `id="integrations"`, `id="data"`, `id="session"`,
		"pawelmalak/flame:migrate", "flame.pawelmalak/name", "docker-socket-proxy", "9.9.9", `"custom":[{"name":"mine"`, `"builtin":[`, "/static/settings.js?v=", "/static/edit.css?v=", "/static/settings.css?v=", `role="switch"`} {
		if !strings.Contains(body, want) {
			t.Errorf("settings page lacks %q", want)
		}
	}
}

func TestIconPreview(t *testing.T) {
	e := newEnv(t, "pw")
	if w := e.do("GET", "/api/icon-preview?i=docker", "", nil); w.Code != 401 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	c := e.login()
	w := e.call(c, "GET", "/api/icon-preview?i=docker&i=di:plex&i=upload:a.png", "")
	m := decodeBody[map[string]string](t, w)
	if w.Code != 200 || !strings.Contains(m["docker"], "<svg") || !strings.Contains(m["di:plex"], "/icons/di/plex.svg") || !strings.Contains(m["upload:a.png"], "/uploads/a.png") {
		t.Fatalf("%d %v", w.Code, m)
	}
}

func TestEditHooks(t *testing.T) {
	e := newEnv(t, "pw")
	body := e.do("GET", "/", "", nil).Body.String()
	for _, want := range []string{`data-css="/static/edit.css?v=`, "flame-edit", "edit.js?v="} {
		if !strings.Contains(body, want) {
			t.Errorf("home page lacks %q", want)
		}
	}
}

func TestAutoTheme(t *testing.T) {
	e := newEnv(t, "pw")
	p := e.do("GET", "/", "", nil).Body.String()
	if strings.Contains(p, "--bg:") || !strings.Contains(p, "color-scheme:light dark") || strings.Count(p, `name="theme-color"`) != 2 {
		t.Error("the default theme must be Automatic: no inline colors, light and dark theme-color")
	}
	if !strings.Contains(p, "data-add") {
		t.Error("an empty page must offer Add app")
	}
	if bg, _, _, scheme := resolveTheme("nope", nil); bg != "" || scheme != "light dark" {
		t.Errorf("unknown theme should fall back to Automatic, got %q %q", bg, scheme)
	}
	if bg, _, _, _ := resolveTheme("tron", nil); bg != "#14181D" {
		t.Errorf("tron: %q", bg)
	}
}

func TestSectionTitles(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	seed(t, e, c)
	body := func() string { return e.do("GET", "/", "", nil).Body.String() }
	if p := body(); !strings.Contains(p, `id="h-apps">Applications<`) || !strings.Contains(p, `id="h-bm">Bookmarks<`) {
		t.Error("default section titles missing")
	}
	w := e.call(c, "PUT", "/api/layout", `[{"id":"apps","kind":"apps","span":"full","title":"  My <tools> "},{"id":"bookmarks","kind":"bookmarks","span":"full"}]`)
	if w.Code != 200 {
		t.Fatalf("layout: %d %s", w.Code, w.Body)
	}
	if p := body(); !strings.Contains(p, `id="h-apps">My &lt;tools&gt;<`) || !strings.Contains(p, `id="h-bm">Bookmarks<`) {
		t.Error("custom title not rendered (escaped and trimmed), or the other section lost its default")
	}
	if w := e.call(c, "PUT", "/api/layout", `[{"id":"apps","kind":"apps","span":"full","title":"`+strings.Repeat("x", 41)+`"}]`); w.Code != 400 {
		t.Errorf("41-char title: %d", w.Code)
	}
}
