package web

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pawelmalak/flame/store"
)

type env struct {
	t   *testing.T
	srv *Server
	h   http.Handler
}

func newEnv(t *testing.T, password string) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(st, Config{Dir: dir, Password: password, Secret: []byte("test-secret")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return &env{t, s, s.Handler()}
}

func (e *env) do(method, path, body string, hdr map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = "10.0.0.1:1234"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) login() *http.Cookie {
	w := e.do("POST", "/api/login", `{"password":"pw"}`, nil)
	if w.Code != 200 {
		e.t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return w.Result().Cookies()[0]
}

func (e *env) call(c *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	return e.do(method, path, body, nil, c)
}

func decodeBody[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body, err)
	}
	return v
}

func TestAuth(t *testing.T) {
	e := newEnv(t, "pw")
	if w := e.do("POST", "/api/login", `{"password":"nope"}`, nil); w.Code != 401 {
		t.Fatalf("bad password: %d", w.Code)
	}
	c := e.login()
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure || !c.Expires.IsZero() {
		t.Fatalf("unexpected cookie flags: %+v", c)
	}
	if w := e.call(c, "GET", "/api/me", ""); !strings.Contains(w.Body.String(), "true") {
		t.Fatalf("me: %s", w.Body)
	}
	// Tampered: flip the last hex digit of the signature.
	bad := *c
	bad.Value = c.Value[:len(c.Value)-1] + map[bool]string{true: "1", false: "0"}[c.Value[len(c.Value)-1] == '0']
	if w := e.call(&bad, "PUT", "/api/layout", "[]"); w.Code != 401 {
		t.Fatalf("tampered cookie accepted: %d", w.Code)
	}
	// Expired but correctly signed.
	exp := &http.Cookie{Name: cookieName, Value: e.srv.auth.sign(time.Now().Add(-time.Minute).Unix())}
	if w := e.call(exp, "PUT", "/api/layout", "[]"); w.Code != 401 {
		t.Fatalf("expired cookie accepted: %d", w.Code)
	}
	if w := e.do("PUT", "/api/layout", "[]", nil); w.Code != 401 {
		t.Fatalf("anonymous write accepted: %d", w.Code)
	}
	// remember => persistent cookie, Secure behind a TLS proxy.
	w := e.do("POST", "/api/login", `{"password":"pw","remember":true}`, map[string]string{"X-Forwarded-Proto": "https"})
	if rc := w.Result().Cookies()[0]; rc.Expires.IsZero() || !rc.Secure {
		t.Fatalf("remember cookie: %+v", rc)
	}
}

func TestPasswordUnset(t *testing.T) {
	e := newEnv(t, "")
	w := e.do("POST", "/api/login", `{"password":""}`, nil)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "PASSWORD is not set") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRateLimit(t *testing.T) {
	e := newEnv(t, "pw")
	for i := 0; i < maxFailures; i++ {
		if w := e.do("POST", "/api/login", `{"password":"x"}`, map[string]string{"X-Forwarded-For": "1.1.1." + string(rune('0'+i))}); w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	// X-Forwarded-For must not buy a fresh budget, and even the right password is blocked.
	if w := e.do("POST", "/api/login", `{"password":"pw"}`, map[string]string{"X-Forwarded-For": "9.9.9.9"}); w.Code != 429 {
		t.Fatalf("want 429, got %d", w.Code)
	}
}

func TestCrossSite(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	put := func(h map[string]string) int { return e.do("PUT", "/api/layout", "[]", h, c).Code }
	if code := put(map[string]string{"Origin": "https://evil.example"}); code != 403 {
		t.Fatalf("cross origin: %d", code)
	}
	if code := put(map[string]string{"Sec-Fetch-Site": "cross-site"}); code != 403 {
		t.Fatalf("cross sec-fetch-site: %d", code)
	}
	if code := put(map[string]string{"Origin": "null"}); code != 403 {
		t.Fatalf("null origin: %d", code)
	}
	if code := put(map[string]string{"Origin": "http://example.com"}); code != 200 { // httptest host is example.com
		t.Fatalf("same origin: %d", code)
	}
	if code := put(nil); code != 200 {
		t.Fatalf("no headers: %d", code)
	}
}

func TestAnonymousFiltering(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	for _, b := range []string{
		`{"name":"pub","url":"https://a.io","public":true}`,
		`{"name":"priv","url":"https://b.io","public":false}`,
		`{"name":"hid","url":"https://c.io","public":true,"hidden":true}`,
	} {
		if w := e.call(c, "POST", "/api/apps", b); w.Code != 201 {
			t.Fatal(w.Body)
		}
	}
	cat := decodeBody[store.Category](t, e.call(c, "POST", "/api/categories", `{"name":"c","public":true}`))
	e.call(c, "POST", "/api/categories", `{"name":"private","public":false}`)
	e.call(c, "POST", "/api/categories/"+cat.ID+"/bookmarks", `{"name":"yes","url":"https://y.io","public":true}`)
	e.call(c, "POST", "/api/categories/"+cat.ID+"/bookmarks", `{"name":"no","url":"https://n.io"}`)

	anon := decodeBody[store.Data](t, e.do("GET", "/api/data", "", nil))
	if len(anon.Apps) != 1 || anon.Apps[0].Name != "pub" {
		t.Fatalf("apps: %+v", anon.Apps)
	}
	if len(anon.Categories) != 1 || len(anon.Categories[0].Bookmarks) != 1 || anon.Categories[0].Bookmarks[0].Name != "yes" {
		t.Fatalf("categories: %+v", anon.Categories)
	}
	full := decodeBody[store.Data](t, e.call(c, "GET", "/api/data", ""))
	if len(full.Apps) != 3 || len(full.Categories) != 2 {
		t.Fatalf("authenticated view filtered: %+v", full)
	}
}

func TestAppsCRUDAndOrder(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	mk := func(name string) string {
		w := e.call(c, "POST", "/api/apps", `{"name":"`+name+`","url":"https://`+name+`.io"}`)
		return decodeBody[store.App](t, w).ID
	}
	a, b, d := mk("a"), mk("b"), mk("d")
	if w := e.call(c, "PUT", "/api/apps/"+b, `{"name":"b2","url":"https://b2.io"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := e.call(c, "POST", "/api/apps", `{"name":"x","url":"javascript:alert(1)"}`); w.Code != 400 {
		t.Fatalf("javascript url: %d", w.Code)
	}
	if w := e.call(c, "PUT", "/api/apps/nope", `{"name":"x","url":"https://x.io"}`); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
	if w := e.call(c, "PUT", "/api/apps/order", `{"ids":["`+d+`","`+a+`"]}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	apps := e.srv.store.Get().Apps
	if len(apps) != 3 || apps[0].ID != d || apps[1].ID != a || apps[2].ID != b || apps[2].Name != "b2" {
		t.Fatalf("order: %+v", apps)
	}
	if w := e.call(c, "DELETE", "/api/apps/"+a, ""); w.Code != 200 || len(e.srv.store.Get().Apps) != 2 {
		t.Fatal("delete failed")
	}
}

func TestAppCategories(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	mkCat := func(body string) string {
		w := e.call(c, "POST", "/api/app-categories", body)
		if w.Code != 201 {
			t.Fatalf("create %s: %d %s", body, w.Code, w.Body)
		}
		return decodeBody[store.AppCategory](t, w).ID
	}
	dev, ops := mkCat(`{"name":"  Dev  ","span":"half"}`), mkCat(`{"name":"Ops"}`)
	if got := e.srv.store.Get().AppCategories; got[0].Name != "Dev" || got[0].Span != "half" || got[1].Span != "full" {
		t.Fatalf("created (name trimmed, span defaults to full): %+v", got)
	}
	for _, bad := range []string{`{"name":""}`, `{"name":"   "}`, `{"name":"` + strings.Repeat("é", 101) + `"}`, `{"name":"x","span":"wide"}`, `{"name":"dev"}`} {
		if w := e.call(c, "POST", "/api/app-categories", bad); w.Code != 400 {
			t.Errorf("create %.30s: %d", bad, w.Code)
		}
	}
	if w := e.call(c, "PUT", "/api/app-categories/"+ops, `{"name":"Operations","span":"fill"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := e.call(c, "PUT", "/api/app-categories/"+ops, `{"name":"x","span":"wide"}`); w.Code != 400 {
		t.Errorf("invalid span on rename: %d", w.Code)
	}
	if w := e.call(c, "PUT", "/api/app-categories/nope", `{"name":"x","span":"full"}`); w.Code != 404 {
		t.Errorf("missing: %d", w.Code)
	}
	if w := e.call(c, "PUT", "/api/app-categories/order", `{"ids":["`+ops+`","`+dev+`"]}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if got := e.srv.store.Get().AppCategories; got[0].ID != ops || got[0].Name != "Operations" || got[0].Span != "fill" || got[1].ID != dev {
		t.Fatalf("rename/reorder: %+v", got)
	}

	w := e.call(c, "POST", "/api/apps", `{"name":"Gitea","url":"https://g.io","public":true,"categoryId":"`+dev+`"}`)
	if w.Code != 201 {
		t.Fatal(w.Body)
	}
	gitea := decodeBody[store.App](t, w).ID
	if e.srv.store.Get().Apps[0].CategoryID != dev {
		t.Fatal("categoryId not persisted")
	}
	for _, m := range []string{"POST /api/apps", "PUT /api/apps/" + gitea} {
		meth, path, _ := strings.Cut(m, " ")
		if w := e.call(c, meth, path, `{"name":"x","url":"https://x.io","categoryId":"nope"}`); w.Code != 400 {
			t.Errorf("%s with unknown categoryId: %d", m, w.Code)
		}
	}

	// Deleting a category keeps its apps, now uncategorised.
	if w := e.call(c, "DELETE", "/api/app-categories/"+dev, ""); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if d := e.srv.store.Get(); len(d.AppCategories) != 1 || len(d.Apps) != 1 || d.Apps[0].CategoryID != "" {
		t.Fatalf("delete: %+v", d)
	}
	if w := e.call(c, "DELETE", "/api/app-categories/"+dev, ""); w.Code != 404 {
		t.Errorf("delete twice: %d", w.Code)
	}
}

func TestMoveAppBetweenCategories(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	cat := func(n string) string {
		return decodeBody[store.AppCategory](t, e.call(c, "POST", "/api/app-categories", `{"name":"`+n+`"}`)).ID
	}
	app := func(n, cid string) string {
		return decodeBody[store.App](t, e.call(c, "POST", "/api/apps", `{"name":"`+n+`","url":"https://`+n+`.io","categoryId":"`+cid+`"}`)).ID
	}
	one, two := cat("one"), cat("two")
	x, y, z := app("x", one), app("y", one), app("z", "")
	body := func(g string) string { return `{"groups":` + g + `}` }
	// x moves to "two" ahead of nothing, z joins "one" before y; the plain id list form keeps working.
	if w := e.call(c, "PUT", "/api/apps/order", body(`{"`+two+`":["`+x+`"],"`+one+`":["`+z+`","`+y+`"],"":[]}`)); w.Code != 200 {
		t.Fatal(w.Body)
	}
	got := map[string][]string{}
	for _, a := range e.srv.store.Get().Apps {
		got[a.CategoryID] = append(got[a.CategoryID], a.ID)
	}
	if strings.Join(got[one], ",") != z+","+y || strings.Join(got[two], ",") != x || len(got[""]) != 0 {
		t.Fatalf("after move: %v", got)
	}
	// Back to uncategorised through the "" group.
	if w := e.call(c, "PUT", "/api/apps/order", body(`{"":["`+y+`"]}`)); w.Code != 200 || e.srv.store.Get().Apps[0].CategoryID != "" {
		t.Fatalf("to no category: %d %+v", w.Code, e.srv.store.Get().Apps)
	}
	if w := e.call(c, "PUT", "/api/apps/order", body(`{"nope":["`+x+`"]}`)); w.Code != 400 {
		t.Errorf("unknown group: %d", w.Code)
	}
	if w := e.call(c, "PUT", "/api/apps/order", `{"ids":["`+x+`"]}`); w.Code != 200 || e.srv.store.Get().Apps[0].ID != x {
		t.Errorf("plain order: %d", w.Code)
	}
}

func TestAppCategoriesRendered(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	id := func(w *httptest.ResponseRecorder) string { return decodeBody[struct{ ID string }](t, w).ID }
	dev := id(e.call(c, "POST", "/api/app-categories", `{"name":"Dev","span":"half"}`))
	e.call(c, "POST", "/api/app-categories", `{"name":"Secret","span":"third"}`)
	e.call(c, "POST", "/api/app-categories", `{"name":"Gap","span":"fill"}`)
	e.call(c, "POST", "/api/apps", `{"name":"Gitea","url":"https://g.io","public":true,"categoryId":"`+dev+`"}`)
	e.call(c, "POST", "/api/apps", `{"name":"Plain","url":"https://p.io","public":true}`)
	e.call(c, "POST", "/api/apps", `{"name":"Hidden","url":"https://h.io","public":false,"categoryId":"`+dev+`"}`)
	priv := id(e.call(c, "POST", "/api/app-categories", `{"name":"Private only"}`))
	e.call(c, "POST", "/api/apps", `{"name":"Mine","url":"https://m.io","public":false,"categoryId":"`+priv+`"}`)

	guest := e.do("GET", "/", "", nil).Body.String()
	for _, want := range []string{"<h3>Dev</h3>", `<div class="grp span-half" data-kind="appcat" data-id="` + dev + `">`, "Gitea", "Plain"} {
		if !strings.Contains(guest, want) {
			t.Errorf("guest page lacks %q", want)
		}
	}
	for _, no := range []string{"Secret", "Gap", "Private only", "Mine", "span-third", "span-fill"} {
		if strings.Contains(guest, no) {
			t.Errorf("guest page leaks %q", no)
		}
	}
	if n := strings.Count(guest, `<div class="grp `); n != 2 {
		t.Errorf("guest groups: %d, want the uncategorised one plus Dev", n)
	}
	if d := decodeBody[store.Data](t, e.do("GET", "/api/data", "", nil)); len(d.AppCategories) != 1 || d.AppCategories[0].Name != "Dev" {
		t.Errorf("guest /api/data categories: %+v", d.AppCategories)
	}

	auth := e.call(c, "GET", "/", "").Body.String()
	for _, want := range []string{"<h3>Secret</h3>", "<h3>Gap</h3>", "<h3>Private only</h3>", "span-third", "span-fill", "Mine"} {
		if !strings.Contains(auth, want) {
			t.Errorf("authenticated page lacks %q", want)
		}
	}
	if strings.Index(auth, "Plain") > strings.Index(auth, "<h3>Dev</h3>") {
		t.Error("uncategorised apps must come first")
	}
	if i := strings.Index(auth, "<h3>Dev</h3>"); i > strings.Index(auth, "<h3>Secret</h3>") || strings.Index(auth, "<h3>Secret</h3>") > strings.Index(auth, "<h3>Gap</h3>") {
		t.Error("categories out of stored order")
	}

	// Without categories the page is the single grid it always was.
	e2 := newEnv(t, "pw")
	e2.call(e2.login(), "POST", "/api/apps", `{"name":"Solo","url":"https://s.io","public":true}`)
	if page := e2.do("GET", "/", "", nil).Body.String(); strings.Count(page, `<div class="grp span-full">`) != 1 || strings.Contains(page, "<h3>") {
		t.Errorf("no-category page:\n%s", page)
	}
}

func TestMoveBookmarkBetweenCategories(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	cat := func(n string) string {
		return decodeBody[store.Category](t, e.call(c, "POST", "/api/categories", `{"name":"`+n+`"}`)).ID
	}
	bm := func(cid, n string) string {
		return decodeBody[store.Bookmark](t, e.call(c, "POST", "/api/categories/"+cid+"/bookmarks", `{"name":"`+n+`","url":"https://`+n+`.io"}`)).ID
	}
	c1, c2 := cat("one"), cat("two")
	x, y := bm(c1, "x"), bm(c1, "y")
	z := bm(c2, "z")
	if w := e.call(c, "PUT", "/api/categories/"+c2+"/bookmarks/order", `{"ids":["`+x+`","`+z+`"]}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	d := e.srv.store.Get()
	if len(d.Categories[0].Bookmarks) != 1 || d.Categories[0].Bookmarks[0].ID != y {
		t.Fatalf("source: %+v", d.Categories[0].Bookmarks)
	}
	if got := d.Categories[1].Bookmarks; len(got) != 2 || got[0].ID != x || got[1].ID != z {
		t.Fatalf("target: %+v", got)
	}
}

func TestQueryPrefixWithSlash(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	e.call(c, "POST", "/api/queries", `{"name":"g","prefix":"/g","template":"https://g.io/?q=%s"}`)
	if w := e.call(c, "DELETE", "/api/queries/%2Fg", ""); w.Code != 200 || len(e.srv.store.Get().Queries) != 0 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}

func upload(e *env, c *http.Cookie, filename string, data []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filename+`"`)
	p, _ := mw.CreatePart(h)
	p.Write(data)
	mw.Close()
	r := httptest.NewRequest("POST", "/api/uploads", &buf)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.AddCookie(c)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestUploads(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	if w := upload(e, c, "evil.exe", []byte("MZ\x90\x00 not an image")); w.Code != 415 {
		t.Fatalf("exe: %d", w.Code)
	}
	if w := upload(e, c, "fake.png", []byte("<html><script>1</script>")); w.Code != 415 {
		t.Fatalf("html as png: %d", w.Code)
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	w := upload(e, c, "logo.png", png)
	if w.Code != 200 {
		t.Fatalf("png: %d %s", w.Code, w.Body)
	}
	icon := decodeBody[map[string]string](t, w)["icon"]
	name := strings.TrimPrefix(icon, "upload:")
	if name == icon || strings.Contains(name, "logo") || !strings.HasSuffix(name, ".png") {
		t.Fatalf("bad icon %q", icon)
	}
	g := e.do("GET", "/uploads/"+name, "", nil)
	if g.Code != 200 || g.Header().Get("Content-Security-Policy") != "sandbox" || g.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("serve: %d %v", g.Code, g.Header())
	}
	if g := e.do("GET", "/uploads/..%2f..%2fflame.json", "", nil); g.Code != 404 {
		t.Fatalf("traversal: %d", g.Code)
	}
}

func TestStaticAndIndex(t *testing.T) {
	e := newEnv(t, "pw")
	w := e.do("GET", "/", "", nil)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "<title>Flame</title>") || !strings.Contains(body, "/static/app.css?v=") {
		t.Fatalf("index: %d %s", w.Code, body)
	}
	url := e.srv.assetURL("app.css")
	w = e.do("GET", url, "", map[string]string{"Accept-Encoding": "gzip"})
	if w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("static headers: %v", w.Header())
	}
	if w := e.do("GET", "/healthz", "", nil); w.Body.String() != "ok" {
		t.Fatal("healthz")
	}
}

func TestExportImport(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	e.call(c, "POST", "/api/apps", `{"name":"a","url":"https://a.io"}`)
	exp := e.call(c, "GET", "/api/export", "")
	if !strings.Contains(exp.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal("export is not an attachment")
	}
	e.call(c, "DELETE", "/api/apps/"+e.srv.store.Get().Apps[0].ID, "")
	if w := e.call(c, "POST", "/api/import", exp.Body.String()); w.Code != 200 || len(e.srv.store.Get().Apps) != 1 {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if w := e.call(c, "POST", "/api/import", `{"version":1,"settings":{}}`); w.Code != 400 {
		t.Fatalf("invalid import accepted: %d", w.Code)
	}
}

func TestRateLimitConcurrent(t *testing.T) {
	e := newEnv(t, "pw")
	const n = 20
	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := e.do("POST", "/api/login", `{"password":"x"}`, nil).Code
			mu.Lock()
			codes[c]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[401] != maxFailures || codes[429] != n-maxFailures {
		t.Fatalf("codes: %v", codes)
	}
}

func TestSuccessfulLoginNotCounted(t *testing.T) {
	e := newEnv(t, "pw")
	for i := 0; i < 2*maxFailures; i++ {
		e.login()
	}
	if len(e.srv.auth.fails) != 0 {
		t.Fatalf("fails: %v", e.srv.auth.fails)
	}
}

func TestClientIPTrustedProxies(t *testing.T) {
	a := newAuth("pw", nil, 0, []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.5/32")})
	ip := func(remote, xff string) string {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return a.clientIP(r)
	}
	for _, c := range []struct{ remote, xff, want string }{
		{"8.8.8.8:1", "1.2.3.4", "8.8.8.8"},
		{"10.1.1.1:1", "", "10.1.1.1"},
		{"10.1.1.1:1", "1.2.3.4", "1.2.3.4"},
		{"10.1.1.1:1", "6.6.6.6, 1.2.3.4", "1.2.3.4"},
		{"10.1.1.1:1", "1.2.3.4, 192.168.1.5, 10.2.2.2", "1.2.3.4"},
		{"10.1.1.1:1", "10.3.3.3, 10.2.2.2", "10.3.3.3"},
	} {
		if got := ip(c.remote, c.xff); got != c.want {
			t.Errorf("%s %q: got %s want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestCrossSiteFetchMetadata(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	put := func(sf string) int {
		// Origin does not match Host, as behind a proxy that rewrites Host.
		return e.do("PUT", "/api/layout", "[]", map[string]string{"Sec-Fetch-Site": sf, "Origin": "https://flame.example"}, c).Code
	}
	if code := put("same-origin"); code != 200 {
		t.Fatalf("same-origin: %d", code)
	}
	if code := put("none"); code != 200 {
		t.Fatalf("none: %d", code)
	}
	for _, sf := range []string{"cross-site", "same-site"} {
		if code := put(sf); code != 403 {
			t.Fatalf("%s: %d", sf, code)
		}
	}
}

func TestDockerHostHiddenFromAnonymous(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	e.srv.store.Update(func(d *store.Data) error { d.Settings.DockerHost = "tcp://internal:2375"; return nil })
	if got := decodeBody[store.Data](t, e.do("GET", "/api/data", "", nil)).Settings.DockerHost; got != "" {
		t.Fatalf("anonymous sees %q", got)
	}
	if got := decodeBody[store.Data](t, e.call(c, "GET", "/api/data", "")).Settings.DockerHost; got != "tcp://internal:2375" {
		t.Fatalf("authenticated sees %q", got)
	}
}

func TestQuerySettingsFollowRenameAndDelete(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	e.call(c, "POST", "/api/queries", `{"name":"g","prefix":"g","template":"https://g.io/?q=%s"}`)
	e.srv.store.Update(func(d *store.Data) error { d.Settings.DefaultSearch, d.Settings.SecondarySearch = "g", "g"; return nil })
	if w := e.call(c, "PUT", "/api/queries/g", `{"name":"g","prefix":"h","template":"https://g.io/?q=%s"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if s := e.srv.store.Get().Settings; s.DefaultSearch != "h" || s.SecondarySearch != "h" {
		t.Fatalf("rename: %+v", s)
	}
	if w := e.call(c, "DELETE", "/api/queries/h", ""); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if s := e.srv.store.Get().Settings; s.DefaultSearch != "l" || s.SecondarySearch != "q" {
		t.Fatalf("delete: %+v", s)
	}
}

func TestThemeBuiltinNameRejected(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	body := `{"name":"blackboard","background":"#000","primary":"#111","accent":"#222"}`
	if w := e.call(c, "POST", "/api/themes", body); w.Code != 400 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	e.call(c, "POST", "/api/themes", `{"name":"mine","background":"#000","primary":"#111","accent":"#222"}`)
	if w := e.call(c, "PUT", "/api/themes/mine", body); w.Code != 400 {
		t.Fatalf("put: %d %s", w.Code, w.Body)
	}
}

func TestPutAppKeepsCategoryWhenOmitted(t *testing.T) {
	e := newEnv(t, "pw")
	c := e.login()
	cat := decodeBody[store.AppCategory](t, e.call(c, "POST", "/api/app-categories", `{"name":"Dev"}`)).ID
	app := decodeBody[store.App](t, e.call(c, "POST", "/api/apps", `{"name":"A","url":"https://a.io","categoryId":"`+cat+`"}`)).ID
	if w := e.call(c, "PUT", "/api/apps/"+app, `{"name":"A2","url":"https://a.io"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if got := e.srv.store.Get().Apps[0]; got.Name != "A2" || got.CategoryID != cat {
		t.Fatalf("omitted categoryId must keep the stored one: %+v", got)
	}
	e.call(c, "PUT", "/api/apps/"+app, `{"name":"A2","url":"https://a.io","categoryId":""}`)
	if got := e.srv.store.Get().Apps[0]; got.CategoryID != "" {
		t.Fatalf("explicit empty categoryId must clear it: %+v", got)
	}
}
