package web

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pawelmalak/flame/discover"
	"github.com/pawelmalak/flame/store"
)

//go:embed themes.json
var themesJSON []byte

//go:embed queries.json
var queriesJSON []byte

var builtinThemes = func() map[string]store.Theme {
	var f struct {
		Themes []struct {
			Name   string
			Colors struct{ Background, Primary, Accent string }
		}
	}
	if err := json.Unmarshal(themesJSON, &f); err != nil {
		panic(err) // embedded data is corrupt: a build bug
	}
	m := map[string]store.Theme{}
	for _, t := range f.Themes {
		m[t.Name] = store.Theme{Name: t.Name, Background: t.Colors.Background, Primary: t.Colors.Primary, Accent: t.Colors.Accent}
	}
	// Automatic follows the OS and is styled by app.css; these colors only feed the settings gallery.
	m["auto"] = store.Theme{Name: "auto", Background: "#000000", Primary: "#ffffff", Accent: "#0091ff"}
	return m
}()

var builtinQueries = func() []store.Query {
	var f struct{ Queries []store.Query }
	if err := json.Unmarshal(queriesJSON, &f); err != nil {
		panic(err)
	}
	return f.Queries
}()

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)

// resolveTheme returns bg, fg, accent and the color-scheme. Custom themes win over built-ins;
// an unknown theme falls back to Automatic, a malformed color to tron's. Automatic returns empty
// colors: the page then sets no --bg/--fg/--accent and app.css picks them with light-dark().
func resolveTheme(name string, custom []store.Theme) (bg, fg, accent, scheme string) {
	t, ok := builtinThemes[name]
	for _, c := range custom {
		if c.Name == name {
			t, ok = c, true
			name = "" // a custom theme can reuse the name "auto"
		}
	}
	if name == "auto" || !ok {
		return "", "", "", "light dark"
	}
	pick := func(v, def string) string {
		if hexColor.MatchString(v) {
			return v
		}
		return def
	}
	d := builtinThemes["tron"]
	bg, fg, accent = pick(t.Background, d.Background), pick(t.Primary, d.Primary), pick(t.Accent, d.Accent)
	scheme = "dark"
	if h := strings.TrimPrefix(bg, "#"); len(h) == 3 || len(h) >= 6 {
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if n, err := strconv.ParseUint(h[:6], 16, 32); err == nil {
			r, g, b := float64(n>>16&255), float64(n>>8&255), float64(n&255)
			if 0.299*r+0.587*g+0.114*b > 140 {
				scheme = "light"
			}
		}
	}
	return
}

type item struct {
	ID, Name, Desc, Q, CategoryID string
	URL                           template.URL
	Icon                          template.HTML
	Hidden, Private, Discovered   bool
}

type cat struct {
	ID, Name        string
	Hidden, Private bool
	Items           []item
}

// appGroup is one grid of apps; the first group of a section is the uncategorised one: no id, no name, always full width.
type appGroup struct {
	ID, Name, Span string
	Apps           []item
}

type sec struct {
	store.Section
	Cols   int
	Groups []appGroup
	Cats   []cat
	Open   bool // categories start expanded (up to 3 of them; more collapse on phones)
}

type pageView struct {
	Title, BG, FG, Accent, Scheme string
	Auth                          bool
	S                             store.Settings
	Sections                      []sec
	Greeting, DateTime            string
	Cfg                           template.JS
	CSSVer                        string
	Edit, Gear, Search            template.HTML
	Empty                         bool
}

// groupApps puts uncategorised apps first, then one group per category in stored order. Anonymous visitors get no empty groups.
func groupApps(apps []item, cats []store.AppCategory, auth bool) []appGroup {
	groups := []appGroup{{Span: "full"}}
	for _, c := range cats {
		groups = append(groups, appGroup{ID: c.ID, Name: c.Name, Span: c.Span})
	}
	for _, a := range apps {
		i := slices.IndexFunc(groups, func(g appGroup) bool { return g.ID == a.CategoryID })
		groups[max(i, 0)].Apps = append(groups[max(i, 0)].Apps, a)
	}
	if !auth {
		groups = slices.DeleteFunc(groups, func(g appGroup) bool { return len(g.Apps) == 0 })
	}
	return groups
}

func split(s string) []string { return strings.Split(s, ";") }

func at(l []string, i int) string {
	if i < len(l) {
		return l[i]
	}
	return ""
}

// headerText mirrors the Flame 2 greeter/getDateTime; clock.js repeats it in the browser's time zone.
func headerText(s store.Settings, now time.Time) (greeting, dateTime string) {
	h, g := now.Hour(), split(s.Greetings)
	i := 3
	switch {
	case h >= 18:
		i = 0
	case h >= 12:
		i = 1
	case h >= 6:
		i = 2
	}
	if greeting = at(g, i); greeting == "" {
		greeting = "Hello!"
	}
	var parts []string
	if !s.HideDate {
		day, mon := at(split(s.Days), int(now.Weekday())), at(split(s.Months), int(now.Month())-1)
		if s.AmericanDate {
			parts = append(parts, fmt.Sprintf("%s, %s %d %d", day, mon, now.Day(), now.Year()))
		} else {
			parts = append(parts, fmt.Sprintf("%s, %d %s %d", day, now.Day(), mon, now.Year()))
		}
	}
	if s.ShowTime {
		parts = append(parts, now.Format("15:04"))
	}
	return greeting, strings.Join(parts, " - ")
}

func (s *Server) searchCfg(d store.Data) template.JS {
	p := map[string]string{}
	for _, q := range append(append([]store.Query{}, d.Queries...), builtinQueries...) {
		if _, dup := p[q.Prefix]; !dup { // custom first, so a prefix you already use keeps working when a built-in later takes it
			p[q.Prefix] = q.Template
		}
	}
	b, _ := json.Marshal(map[string]any{"p": p, "d": d.Settings.DefaultSearch, "s": d.Settings.SecondarySearch,
		"t": d.Settings.SearchSameTab, "nf": d.Settings.DisableAutofocus})
	return template.JS(b) // json.Marshal escapes <, > and &
}

func (s *Server) build(r *http.Request) pageView {
	d, auth := s.dataFor(r), s.auth.authenticated(r)
	st := d.Settings
	v := pageView{Title: st.Title, Auth: auth, S: st, CSSVer: s.cssVersion(),
		Edit: s.icons.Render("square-edit-outline"), Gear: s.icons.Render("cog-outline"), Search: s.icons.Render("magnify")}
	v.BG, v.FG, v.Accent, v.Scheme = resolveTheme(st.Theme, d.Themes)

	apps := make([]item, 0, len(d.Apps))
	for _, a := range d.Apps {
		icon := a.Icon
		if icon == "" {
			icon = "application-outline"
		}
		apps = append(apps, item{ID: a.ID, Name: a.Name, Desc: a.Description, URL: template.URL(a.URL),
			Icon: s.icons.Render(icon), Q: strings.ToLower(a.Name + " " + a.Description), CategoryID: a.CategoryID, Hidden: a.Hidden, Private: !a.Public})
	}
	if !st.HideApps && (st.DockerApps || st.KubernetesApps) {
		for _, a := range s.discover(r.Context(), discover.Options{Docker: st.DockerApps, DockerHost: st.DockerHost,
			Kubernetes: st.KubernetesApps, HideStopped: st.HideStoppedApps}) {
			if store.CheckURL(a.URL) != nil { // labels are not validated by the API
				continue
			}
			icon := a.Icon
			if icon == "" {
				icon = "docker"
			}
			apps = append(apps, item{Name: a.Name, URL: template.URL(a.URL), Icon: s.icons.Render(icon),
				Q: strings.ToLower(a.Name), Discovered: true})
		}
	}
	var cats []cat
	for _, c := range d.Categories {
		if len(c.Bookmarks) == 0 && !auth { // an empty card would only leak the name of an all-private category
			continue
		}
		cv := cat{ID: c.ID, Name: c.Name, Hidden: c.Hidden, Private: !c.Public}
		for _, b := range c.Bookmarks {
			icon := b.Icon
			if icon == "" {
				icon = "link-variant"
			}
			cv.Items = append(cv.Items, item{ID: b.ID, Name: b.Name, URL: template.URL(b.URL), Icon: s.icons.Render(icon),
				Q: strings.ToLower(b.Name), Private: !b.Public})
		}
		cats = append(cats, cv)
	}

	for _, l := range d.Layout {
		sc := sec{Section: l, Cols: l.Columns}
		if sc.Cols < 1 {
			sc.Cols = 4
		}
		switch l.Kind {
		case "header":
			if st.HideHeader {
				continue
			}
			v.Greeting, v.DateTime = headerText(st, time.Now())
		case "search":
			if st.HideSearch {
				continue
			}
		case "apps":
			if st.HideApps || (!auth && len(apps) == 0) {
				continue
			}
			sc.Groups = groupApps(apps, d.AppCategories, auth)
		case "bookmarks":
			if st.HideCategories || (!auth && len(cats) == 0) {
				continue
			}
			sc.Cats, sc.Open = cats, len(cats) <= 3
		}
		v.Sections = append(v.Sections, sc)
	}
	v.Empty = len(apps) == 0 && len(cats) == 0
	v.Cfg = s.searchCfg(d)
	return v
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	var b bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&b, "index.html", s.build(r)); err != nil {
		writeErr(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "private, no-cache")
	h.Add("Vary", "Cookie")
	h.Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		zw.Write(b.Bytes())
		zw.Close()
		return
	}
	w.Write(b.Bytes())
}
