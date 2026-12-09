// Command flame-migrate converts a Flame 2.x data directory into Flame 3's flame.json.
// It lives in its own module so the main binary never links SQLite.
package main

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/pawelmalak/flame/store"
	_ "modernc.org/sqlite"
)

var (
	imageExt = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|ico|svg)$`)
	// Left unprefixed so validation rejects them by name instead of by a parse accident.
	scriptURL = regexp.MustCompile(`(?i)^(javascript|data|vbscript):`)
)

// Flame 2 config key -> Flame 3 settings key. Keys that are not listed either keep their
// name or are dropped (WEATHER_API_KEY, pin*ByDefault, useOrdering, defaultTheme, which are not settings keys).
var renames = map[string]string{
	"customTitle": "title", "long": "lon", "isCelsius": "celsius", "isKilometer": "kilometer",
	"unpinStoppedApps": "hideStoppedApps", "useAmericanDate": "americanDate",
	"greetingsSchema": "greetings", "daySchema": "days", "monthSchema": "months",
	"defaultSearchProvider": "defaultSearch", "secondarySearchProvider": "secondarySearch",
}

type v2Theme struct {
	Name     string
	Colors   struct{ Background, Primary, Accent string }
	IsCustom bool
}

// tally counts migrated and skipped items per kind; it also prints each warning.
type tally struct {
	out        io.Writer
	ok, skippd map[string]int
}

func (t *tally) skip(kind, name string, err error) {
	t.skippd[kind]++
	fmt.Fprintf(t.out, "warning: skipped %s %q: %v\n", kind, name, err)
}

func fixURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" || strings.Contains(u, "://") || scriptURL.MatchString(u) {
		return u
	}
	return "http://" + u
}

func fixIcon(i string) string {
	i = strings.TrimSpace(i)
	if !strings.Contains(i, "://") && imageExt.MatchString(i) {
		return "upload:" + i
	}
	return i
}

func readOpt(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func orderBy(useOrdering string) string {
	switch useOrdering {
	case "name":
		return "lower(name), id"
	case "orderId":
		return "orderId IS NULL, orderId, createdAt, id"
	}
	return "createdAt, id"
}

func run(dir string, force bool, out io.Writer) error {
	flame := filepath.Join(dir, "flame.json")
	if _, err := os.Stat(flame); err == nil && !force {
		return fmt.Errorf("%s already exists; use -force to overwrite it", flame)
	}
	dbPath, err := filepath.Abs(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		return err
	}
	if _, err := os.Stat(dbPath); err != nil {
		return err
	}

	var cfg map[string]any
	var themes struct{ Themes []v2Theme }
	var queries struct{ Queries []store.Query }
	for f, v := range map[string]any{"config.json": &cfg, "themes.json": &themes, "customQueries.json": &queries} {
		if err := readOpt(filepath.Join(dir, f), v); err != nil {
			return err
		}
	}

	// Read-only: the old files must stay usable for a rollback.
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro"}).String())
	if err != nil {
		return err
	}
	defer db.Close()
	order := orderBy(fmt.Sprint(cfg["useOrdering"]))
	t := &tally{out: out, ok: map[string]int{}, skippd: map[string]int{}}

	var apps []store.App
	rows, err := db.Query(`SELECT name, url, COALESCE(icon,''), COALESCE(isPinned,0), COALESCE(isPublic,0), COALESCE(description,'') FROM apps ORDER BY ` + order)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a store.App
		var pinned, public bool
		if err := rows.Scan(&a.Name, &a.URL, &a.Icon, &pinned, &public, &a.Description); err != nil {
			return err
		}
		a.ID, a.URL, a.Icon, a.Hidden, a.Public = store.NewID(), fixURL(a.URL), fixIcon(a.Icon), !pinned, public
		if err := store.ValidateApp(&a); err != nil {
			t.skip("app", a.Name, err)
			continue
		}
		t.ok["app"]++
		apps = append(apps, a)
	}
	if err := rows.Close(); err != nil {
		return err
	}

	bookmarks := map[int][]store.Bookmark{}
	rows, err = db.Query(`SELECT categoryId, name, url, COALESCE(icon,''), COALESCE(isPublic,0) FROM bookmarks ORDER BY ` + order)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid int
		var b store.Bookmark
		if err := rows.Scan(&cid, &b.Name, &b.URL, &b.Icon, &b.Public); err != nil {
			return err
		}
		b.ID, b.URL, b.Icon = store.NewID(), fixURL(b.URL), fixIcon(b.Icon)
		if err := store.ValidateBookmark(&b); err != nil {
			t.skip("bookmark", b.Name, err)
			continue
		}
		bookmarks[cid] = append(bookmarks[cid], b)
	}
	if err := rows.Close(); err != nil {
		return err
	}

	var cats []store.Category
	rows, err = db.Query(`SELECT id, name, COALESCE(isPinned,0), COALESCE(isPublic,0) FROM categories ORDER BY ` + order)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int
		var c store.Category
		var pinned bool
		if err := rows.Scan(&id, &c.Name, &pinned, &c.Public); err != nil {
			return err
		}
		if strings.TrimSpace(c.Name) == "" || len([]rune(c.Name)) > 100 {
			t.skip("category", c.Name, errors.New("name is empty or too long"))
			t.skippd["bookmark"] += len(bookmarks[id])
			continue
		}
		c.ID, c.Hidden, c.Bookmarks = store.NewID(), !pinned, bookmarks[id]
		t.ok["category"]++
		t.ok["bookmark"] += len(c.Bookmarks)
		cats = append(cats, c)
		delete(bookmarks, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, orphans := range bookmarks { // categories that no longer exist
		for _, b := range orphans {
			t.skip("bookmark", b.Name, errors.New("category not found"))
		}
	}

	var custom []store.Theme
	names := map[string]bool{}
	for _, th := range themes.Themes {
		if !th.IsCustom {
			continue
		}
		n := store.Theme{Name: th.Name, Background: th.Colors.Background, Primary: th.Colors.Primary, Accent: th.Colors.Accent}
		if err := store.ValidateTheme(&n); err != nil || names[n.Name] {
			t.skip("theme", n.Name, cmp.Or(err, errors.New("duplicate name")))
			continue
		}
		names[n.Name] = true
		t.ok["theme"]++
		custom = append(custom, n)
	}

	var qs []store.Query
	prefixes := map[string]bool{}
	for _, q := range queries.Queries {
		if err := store.ValidateQuery(&q); err != nil || prefixes[q.Prefix] {
			t.skip("query", q.Name, cmp.Or(err, errors.New("duplicate prefix")))
			continue
		}
		prefixes[q.Prefix] = true
		t.ok["query"]++
		qs = append(qs, q)
	}

	if force {
		err := os.Rename(flame, flame+".bak")
		if err == nil {
			fmt.Fprintf(out, "moved the existing flame.json to flame.json.bak\n")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	s, err := store.Open(dir)
	if err != nil {
		return err
	}
	err = s.Update(func(d *store.Data) error {
		// Rename the keys, then let encoding/json overlay them on the defaults.
		def := d.Settings
		m := map[string]any{}
		for k, v := range cfg {
			m[cmp.Or(renames[k], k)] = v
		}
		for _, k := range []string{"lat", "lon"} { // old versions stored these as strings too
			if str, ok := m[k].(string); ok {
				if f, err := strconv.ParseFloat(strings.TrimSpace(str), 64); err == nil {
					m[k] = f
				} else {
					delete(m, k)
				}
			}
		}
		b, _ := json.Marshal(m)
		if err := json.Unmarshal(b, &d.Settings); err != nil {
			fmt.Fprintf(out, "warning: config.json: %v; using default settings\n", err)
			d.Settings = def
		}

		// defaultTheme is "primary;accent;background", or a plain name in old configs.
		dt, _ := cfg["defaultTheme"].(string)
		p := strings.Split(dt, ";")
		matched := false
		for _, th := range themes.Themes {
			c := th.Colors
			if th.Name == dt || len(p) == 3 && strings.EqualFold(c.Primary, p[0]) && strings.EqualFold(c.Accent, p[1]) && strings.EqualFold(c.Background, p[2]) {
				d.Settings.Theme, matched = th.Name, true
				break
			}
		}
		if !matched && len(p) == 3 {
			m := store.Theme{Name: "migrated", Primary: p[0], Accent: p[1], Background: p[2]}
			if err := store.ValidateTheme(&m); err != nil {
				t.skip("theme", "migrated", err)
			} else {
				custom = append(custom, m)
				d.Settings.Theme = m.Name
			}
		}

		// Settings never abort the migration: fall back to the defaults, keeping title and theme if they are valid.
		check := func(s store.Settings) error { return store.Validate(&store.Data{Settings: s, Layout: d.Layout}) }
		if err := check(d.Settings); err != nil {
			fmt.Fprintf(out, "warning: invalid settings (%v); using defaults\n", err)
			keep := def
			keep.Title, keep.Theme = d.Settings.Title, d.Settings.Theme
			if check(keep) != nil {
				keep = def
			}
			d.Settings = keep
		}

		d.Apps, d.Categories, d.Queries, d.Themes = apps, cats, qs, custom
		return nil
	})
	if err != nil {
		return err
	}

	for _, k := range [][2]string{{"app", "apps"}, {"category", "categories"}, {"bookmark", "bookmarks"}, {"query", "queries"}, {"theme", "themes"}} {
		fmt.Fprintf(out, "%-11s %d migrated, %d skipped\n", k[1]+":", t.ok[k[0]], t.skippd[k[0]])
	}
	fmt.Fprintf(out, "wrote %s\n", flame)
	return nil
}

func main() {
	dir := flag.String("data", cmp.Or(os.Getenv("DATA_DIR"), "data"), "Flame data directory")
	force := flag.Bool("force", false, "overwrite an existing flame.json")
	flag.Parse()
	if err := run(*dir, *force, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "flame-migrate:", err)
		os.Exit(1)
	}
	// Flame 2 volumes are root-owned; the Flame 3 image runs as 65532.
	if os.Geteuid() == 0 {
		err := filepath.WalkDir(*dir, func(p string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Lchown(p, 65532, 65532)
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "flame-migrate: chown:", err)
			os.Exit(1)
		}
		fmt.Printf("chowned %s to 65532:65532\n", *dir)
	}
}
