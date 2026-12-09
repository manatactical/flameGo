package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(func(d *Data) error {
		d.Apps = append(d.Apps, App{ID: NewID(), Name: "Gitea", URL: "https://git.local", Public: true})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Get().Apps; len(got) != 1 || got[0].Name != "Gitea" {
		t.Fatalf("not persisted: %+v", got)
	}
}

func TestUpdateErrorLeavesDataUnchanged(t *testing.T) {
	s, _ := Open(t.TempDir())
	boom := errors.New("boom")
	err := s.Update(func(d *Data) error {
		d.Settings.Title = "changed"
		d.Apps = append(d.Apps, App{ID: "x"})
		return boom
	})
	if err != boom || s.Get().Settings.Title != "Flame" || len(s.Get().Apps) != 0 {
		t.Fatalf("data changed after failed update: %v %+v", err, s.Get().Settings.Title)
	}
	// A validation failure must not change anything either.
	err = s.Update(func(d *Data) error { d.Settings.Title = ""; return nil })
	if err == nil || s.Get().Settings.Title != "Flame" {
		t.Fatalf("invalid update accepted: %v", err)
	}
}

func TestGetIsDeepCopy(t *testing.T) {
	s, _ := Open(t.TempDir())
	s.Update(func(d *Data) error {
		d.Categories = append(d.Categories, Category{ID: "c", Name: "c", Bookmarks: []Bookmark{{ID: "b", Name: "b", URL: "https://b.io"}}})
		return nil
	})
	g := s.Get()
	g.Categories[0].Bookmarks[0].Name = "mutated"
	if s.Get().Categories[0].Bookmarks[0].Name != "b" {
		t.Fatal("Get leaked internal state")
	}
}

func TestLeftoverTmpIgnored(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	s.Update(func(d *Data) error { d.Settings.Title = "Good"; return nil })
	// Simulate a crash mid-save: a half-written tmp file next to the real one.
	os.WriteFile(filepath.Join(dir, "flame.json.tmp"), []byte(`{"version":1,"sett`), 0o644)
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Get().Settings.Title != "Good" {
		t.Fatal("tmp file affected loaded data")
	}
}

func TestValidation(t *testing.T) {
	for _, u := range []string{"javascript:alert(1)", "JavaScript:alert(1)", "data:text/html,x", "vbscript:x", "example.com", "https://", "mailto:a@b.c"} {
		if CheckURL(u) == nil {
			t.Errorf("url %q accepted", u)
		}
	}
	for _, u := range []string{"https://a.io/x?y=1", "http://192.168.1.2:8080", "ssh://host", "steam://run/1"} {
		if err := CheckURL(u); err != nil {
			t.Errorf("url %q rejected: %v", u, err)
		}
	}
	s, _ := Open(t.TempDir())
	err := s.Update(func(d *Data) error {
		d.Queries = []Query{{Name: "a", Prefix: "/x", Template: "https://a/?q=%s"}, {Name: "b", Prefix: "/x", Template: "https://b/?q=%s"}}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate prefix accepted: %v", err)
	}
	if ValidateTheme(&Theme{Name: "t", Background: "#fff", Primary: "#000000", Accent: "red"}) == nil {
		t.Error("bad color accepted")
	}
}

func TestMigrations(t *testing.T) {
	old := migrations
	defer func() { migrations = old }()
	migrations = []func(*Data){func(d *Data) { d.Settings.Title = "migrated" }}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "flame.json"), []byte(`{"version":1,"settings":{"title":"old","weatherData":"cloud"}}`), 0o644)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Get(); d.Version != 2 || d.Settings.Title != "migrated" {
		t.Fatalf("migration not applied: %+v", d.Version)
	}
	if _, err := os.Stat(filepath.Join(dir, "flame.json.bak")); err != nil {
		t.Fatal("no backup before migration")
	}
	os.WriteFile(filepath.Join(dir, "flame.json"), []byte(`{"version":9}`), 0o644)
	if _, err := Open(dir); err == nil {
		t.Fatal("future version accepted")
	}
}

func TestQueryTemplateForms(t *testing.T) {
	for tpl, ok := range map[string]bool{"https://a/?q=": true, "https://a/?q=%s&x=1": true, "nope": false, "javascript:alert(1)": false} {
		if err := ValidateQuery(&Query{Name: "a", Prefix: "a", Template: tpl}); (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", tpl, err, ok)
		}
	}
}
