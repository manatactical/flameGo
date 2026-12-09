package web

import (
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pawelmalak/flame/store"
)

const maxJSON = 1 << 20

func find[T any](items []T, key func(T) string, k string) int {
	return slices.IndexFunc(items, func(x T) bool { return key(x) == k })
}

func replace[T any](items []T, key func(T) string, k string, v T) error {
	i := find(items, key, k)
	if i < 0 {
		return errNotFound
	}
	items[i] = v
	return nil
}

func remove[T any](items *[]T, key func(T) string, k string) error {
	i := find(*items, key, k)
	if i < 0 {
		return errNotFound
	}
	*items = slices.Delete(*items, i, i+1)
	return nil
}

// reorder returns items in the order of ids; unknown ids are ignored and unlisted items keep their order at the end.
func reorder[T any](items []T, key func(T) string, ids []string) []T {
	rest := slices.Clone(items)
	out := make([]T, 0, len(items))
	for _, id := range ids {
		if i := find(rest, key, id); i >= 0 {
			out = append(out, rest[i])
			rest = slices.Delete(rest, i, i+1)
		}
	}
	return append(out, rest...)
}

func appID(a store.App) string        { return a.ID }
func acID(c store.AppCategory) string { return c.ID }
func catID(c store.Category) string   { return c.ID }
func qPrefix(q store.Query) string    { return q.Prefix }
func themeName(t store.Theme) string  { return t.Name }
func bmID(b store.Bookmark) string    { return b.ID }

type idList struct {
	IDs []string `json:"ids"`
}

func (s *Server) getData(w http.ResponseWriter, r *http.Request) (any, error) {
	d := s.dataFor(r)
	if !s.auth.authenticated(r) {
		d.Settings.DockerHost = "" // may hold internal hosts or credentials; dataFor keeps it for discovery
	}
	return d, nil
}

// dataFor returns the store contents, without private and hidden items for anonymous requests.
func (s *Server) dataFor(r *http.Request) store.Data {
	d := s.store.Get()
	if s.auth.authenticated(r) {
		return d
	}
	apps, used := []store.App{}, map[string]bool{}
	for _, a := range d.Apps {
		if a.Public && !a.Hidden {
			apps = append(apps, a)
			used[a.CategoryID] = true
		}
	}
	acs := []store.AppCategory{}
	for _, c := range d.AppCategories {
		if used[c.ID] { // an empty group would only leak its name
			acs = append(acs, c)
		}
	}
	cats := []store.Category{}
	for _, c := range d.Categories {
		if !c.Public || c.Hidden {
			continue
		}
		bms := []store.Bookmark{}
		for _, b := range c.Bookmarks {
			if b.Public {
				bms = append(bms, b)
			}
		}
		c.Bookmarks = bms
		cats = append(cats, c)
	}
	d.Apps, d.AppCategories, d.Categories = apps, acs, cats
	return d
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	var v store.Settings
	if err := decode(w, r, &v, maxJSON); err != nil {
		return nil, err
	}
	err := s.store.Update(func(d *store.Data) error { d.Settings = v; return nil })
	return v, err
}

func (s *Server) putLayout(w http.ResponseWriter, r *http.Request) (any, error) {
	var v []store.Section
	if err := decode(w, r, &v, maxJSON); err != nil {
		return nil, err
	}
	return v, s.store.Update(func(d *store.Data) error { d.Layout = v; return nil })
}

// Apps

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) (any, error) {
	var a store.App
	if err := decode(w, r, &a, maxJSON); err != nil {
		return nil, err
	}
	a.ID = store.NewID()
	return created{a}, s.store.Update(func(d *store.Data) error { d.Apps = append(d.Apps, a); return nil })
}

func (s *Server) putApp(w http.ResponseWriter, r *http.Request) (any, error) {
	// A pointer tells "no categoryId sent" (keep the stored one, as old clients omit it) from "".
	var in struct {
		store.App
		CategoryID *string `json:"categoryId"`
	}
	if err := decode(w, r, &in, maxJSON); err != nil {
		return nil, err
	}
	a := in.App
	a.ID = r.PathValue("id")
	err := s.store.Update(func(d *store.Data) error {
		switch i := find(d.Apps, appID, a.ID); {
		case in.CategoryID != nil:
			a.CategoryID = *in.CategoryID
		case i >= 0:
			a.CategoryID = d.Apps[i].CategoryID
		}
		return replace(d.Apps, appID, a.ID, a)
	})
	return a, err
}

func (s *Server) deleteApp(w http.ResponseWriter, r *http.Request) (any, error) {
	return struct{}{}, s.store.Update(func(d *store.Data) error { return remove(&d.Apps, appID, r.PathValue("id")) })
}

// appOrder is either a plain id list (reorder only) or Groups: app category id ("" = none) -> ordered app ids.
type appOrder struct {
	idList
	Groups map[string][]string `json:"groups"`
}

// orderApps also moves apps: an app listed under a group takes that group as its category. Unknown group ids fail validation.
func (s *Server) orderApps(w http.ResponseWriter, r *http.Request) (any, error) {
	var in appOrder
	if err := decode(w, r, &in, maxJSON); err != nil {
		return nil, err
	}
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		ids := in.IDs
		for _, cid := range slices.Sorted(maps.Keys(in.Groups)) {
			for _, id := range in.Groups[cid] {
				if i := find(d.Apps, appID, id); i >= 0 {
					d.Apps[i].CategoryID = cid
					ids = append(ids, id)
				}
			}
		}
		d.Apps = reorder(d.Apps, appID, ids)
		return nil
	})
}

// App categories

func (s *Server) createAppCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	var c store.AppCategory
	if err := decode(w, r, &c, maxJSON); err != nil {
		return nil, err
	}
	c.ID = store.NewID()
	c.Name = strings.TrimSpace(c.Name)
	if c.Span == "" {
		c.Span = "full"
	}
	return created{c}, s.store.Update(func(d *store.Data) error { d.AppCategories = append(d.AppCategories, c); return nil })
}

func (s *Server) putAppCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	var c store.AppCategory
	if err := decode(w, r, &c, maxJSON); err != nil {
		return nil, err
	}
	c.ID = r.PathValue("id")
	c.Name = strings.TrimSpace(c.Name)
	err := s.store.Update(func(d *store.Data) error {
		i := find(d.AppCategories, acID, c.ID)
		if i < 0 {
			return errNotFound
		}
		if c.Span == "" {
			c.Span = d.AppCategories[i].Span
		}
		d.AppCategories[i] = c
		return nil
	})
	return c, err
}

// deleteAppCategory keeps its apps; they become uncategorised.
func (s *Server) deleteAppCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		if err := remove(&d.AppCategories, acID, id); err != nil {
			return err
		}
		for i := range d.Apps {
			if d.Apps[i].CategoryID == id {
				d.Apps[i].CategoryID = ""
			}
		}
		return nil
	})
}

func (s *Server) orderAppCategories(w http.ResponseWriter, r *http.Request) (any, error) {
	var in idList
	if err := decode(w, r, &in, maxJSON); err != nil {
		return nil, err
	}
	return struct{}{}, s.store.Update(func(d *store.Data) error { d.AppCategories = reorder(d.AppCategories, acID, in.IDs); return nil })
}

// Categories and bookmarks

func (s *Server) createCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	var c store.Category
	if err := decode(w, r, &c, maxJSON); err != nil {
		return nil, err
	}
	c.ID, c.Bookmarks = store.NewID(), []store.Bookmark{}
	return created{c}, s.store.Update(func(d *store.Data) error { d.Categories = append(d.Categories, c); return nil })
}

func (s *Server) putCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	var c store.Category
	if err := decode(w, r, &c, maxJSON); err != nil {
		return nil, err
	}
	c.ID = r.PathValue("id")
	err := s.store.Update(func(d *store.Data) error {
		i := find(d.Categories, catID, c.ID)
		if i < 0 {
			return errNotFound
		}
		c.Bookmarks = d.Categories[i].Bookmarks // bookmarks are managed through their own endpoints
		d.Categories[i] = c
		return nil
	})
	return c, err
}

func (s *Server) deleteCategory(w http.ResponseWriter, r *http.Request) (any, error) {
	return struct{}{}, s.store.Update(func(d *store.Data) error { return remove(&d.Categories, catID, r.PathValue("id")) })
}

func (s *Server) orderCategories(w http.ResponseWriter, r *http.Request) (any, error) {
	var in idList
	if err := decode(w, r, &in, maxJSON); err != nil {
		return nil, err
	}
	return struct{}{}, s.store.Update(func(d *store.Data) error { d.Categories = reorder(d.Categories, catID, in.IDs); return nil })
}

func (s *Server) createBookmark(w http.ResponseWriter, r *http.Request) (any, error) {
	var b store.Bookmark
	if err := decode(w, r, &b, maxJSON); err != nil {
		return nil, err
	}
	b.ID = store.NewID()
	err := s.store.Update(func(d *store.Data) error {
		i := find(d.Categories, catID, r.PathValue("id"))
		if i < 0 {
			return errNotFound
		}
		d.Categories[i].Bookmarks = append(d.Categories[i].Bookmarks, b)
		return nil
	})
	return created{b}, err
}

func (s *Server) putBookmark(w http.ResponseWriter, r *http.Request) (any, error) {
	var b store.Bookmark
	if err := decode(w, r, &b, maxJSON); err != nil {
		return nil, err
	}
	b.ID = r.PathValue("id")
	err := s.store.Update(func(d *store.Data) error {
		for i := range d.Categories {
			if replace(d.Categories[i].Bookmarks, bmID, b.ID, b) == nil {
				return nil
			}
		}
		return errNotFound
	})
	return b, err
}

func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request) (any, error) {
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		for i := range d.Categories {
			if remove(&d.Categories[i].Bookmarks, bmID, r.PathValue("id")) == nil {
				return nil
			}
		}
		return errNotFound
	})
}

// orderBookmarks places ids, in order, at the front of the category; bookmarks from other categories move in.
func (s *Server) orderBookmarks(w http.ResponseWriter, r *http.Request) (any, error) {
	var in idList
	if err := decode(w, r, &in, maxJSON); err != nil {
		return nil, err
	}
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		t := find(d.Categories, catID, r.PathValue("id"))
		if t < 0 {
			return errNotFound
		}
		all := map[string]store.Bookmark{}
		for i, c := range d.Categories {
			var keep []store.Bookmark
			for _, b := range c.Bookmarks {
				if slices.Contains(in.IDs, b.ID) {
					all[b.ID] = b
				} else {
					keep = append(keep, b)
				}
			}
			d.Categories[i].Bookmarks = keep
		}
		var front []store.Bookmark
		for _, id := range in.IDs {
			if b, ok := all[id]; ok {
				front = append(front, b)
				delete(all, id) // ignore duplicate ids
			}
		}
		d.Categories[t].Bookmarks = append(front, d.Categories[t].Bookmarks...)
		return nil
	})
}

// Queries and themes

func (s *Server) createQuery(w http.ResponseWriter, r *http.Request) (any, error) {
	var q store.Query
	if err := decode(w, r, &q, maxJSON); err != nil {
		return nil, err
	}
	return created{q}, s.store.Update(func(d *store.Data) error { d.Queries = append(d.Queries, q); return nil })
}

func (s *Server) putQuery(w http.ResponseWriter, r *http.Request) (any, error) {
	var q store.Query
	if err := decode(w, r, &q, maxJSON); err != nil {
		return nil, err
	}
	old := r.PathValue("prefix")
	return q, s.store.Update(func(d *store.Data) error {
		if err := replace(d.Queries, qPrefix, old, q); err != nil {
			return err
		}
		if old != q.Prefix { // keep the search settings pointing at an existing prefix
			if d.Settings.DefaultSearch == old {
				d.Settings.DefaultSearch = q.Prefix
			}
			if d.Settings.SecondarySearch == old {
				d.Settings.SecondarySearch = q.Prefix
			}
		}
		return nil
	})
}

func (s *Server) deleteQuery(w http.ResponseWriter, r *http.Request) (any, error) {
	prefix := r.PathValue("prefix")
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		if err := remove(&d.Queries, qPrefix, prefix); err != nil {
			return err
		}
		if d.Settings.DefaultSearch == prefix {
			d.Settings.DefaultSearch = "l"
		}
		if d.Settings.SecondarySearch == prefix {
			d.Settings.SecondarySearch = "q"
		}
		return nil
	})
}

// checkThemeName rejects built-in names: resolveTheme would prefer the custom theme, which the UI cannot select or delete.
func checkThemeName(name string) error {
	if _, ok := builtinThemes[name]; ok {
		return &apiErr{http.StatusBadRequest, "\"" + name + "\" is a built-in theme name"}
	}
	return nil
}

func (s *Server) createTheme(w http.ResponseWriter, r *http.Request) (any, error) {
	var t store.Theme
	if err := decode(w, r, &t, maxJSON); err != nil {
		return nil, err
	}
	if err := checkThemeName(t.Name); err != nil {
		return nil, err
	}
	return created{t}, s.store.Update(func(d *store.Data) error { d.Themes = append(d.Themes, t); return nil })
}

func (s *Server) putTheme(w http.ResponseWriter, r *http.Request) (any, error) {
	var t store.Theme
	if err := decode(w, r, &t, maxJSON); err != nil {
		return nil, err
	}
	if err := checkThemeName(t.Name); err != nil {
		return nil, err
	}
	return t, s.store.Update(func(d *store.Data) error { return replace(d.Themes, themeName, r.PathValue("name"), t) })
}

func (s *Server) deleteTheme(w http.ResponseWriter, r *http.Request) (any, error) {
	return struct{}{}, s.store.Update(func(d *store.Data) error { return remove(&d.Themes, themeName, r.PathValue("name")) })
}

// Custom CSS, export, import

func (s *Server) getCSS(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(filepath.Join(s.dir, "flame.css"))
	if err != nil && !os.IsNotExist(err) {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Write(b)
}

func (s *Server) putCSS(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSON))
	if err != nil {
		writeErr(w, err)
		return
	}
	p := filepath.Join(s.dir, "flame.css")
	if err = os.WriteFile(p+".tmp", b, 0o644); err == nil {
		err = os.Rename(p+".tmp", p)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Disposition", `attachment; filename="flame.json"`)
	writeJSON(w, http.StatusOK, s.store.Get())
}

func (s *Server) importData(w http.ResponseWriter, r *http.Request) (any, error) {
	var in store.Data
	if err := decode(w, r, &in, 5<<20); err != nil {
		return nil, err
	}
	return struct{}{}, s.store.Update(func(d *store.Data) error {
		if in.Version != d.Version {
			return &apiErr{http.StatusBadRequest, "unsupported data version"}
		}
		*d = in
		return nil
	})
}
