package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pawelmalak/flame/store"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE apps (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(255) NOT NULL, url VARCHAR(255) NOT NULL,
  icon VARCHAR(255) NOT NULL DEFAULT 'cancel', isPinned TINYINT DEFAULT 0, orderId INTEGER DEFAULT NULL,
  isPublic INTEGER DEFAULT 1, description VARCHAR(255) NOT NULL DEFAULT '',
  createdAt DATETIME NOT NULL, updatedAt DATETIME NOT NULL);
CREATE TABLE categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(255) NOT NULL, isPinned TINYINT DEFAULT 0,
  orderId INTEGER DEFAULT NULL, isPublic INTEGER DEFAULT 1, createdAt DATETIME NOT NULL, updatedAt DATETIME NOT NULL);
CREATE TABLE bookmarks (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(255) NOT NULL, url VARCHAR(255) NOT NULL,
  categoryId INTEGER NOT NULL, icon VARCHAR(255) DEFAULT '', isPublic INTEGER DEFAULT 1, orderId INTEGER DEFAULT NULL,
  createdAt DATETIME NOT NULL, updatedAt DATETIME NOT NULL);
INSERT INTO apps (name,url,icon,isPinned,orderId,isPublic,description,createdAt,updatedAt) VALUES
  ('Zed','http://zed.example','mdi:docker',1,2,1,'the zed','2021-01-01','2021-01-01'),
  ('Alpha','example.com','1634--logo.png',0,NULL,0,'','2021-01-02','2021-01-02'),
  ('Mid','https://mid.example','docker',1,1,1,'','2021-01-03','2021-01-03'),
  ('Evil','javascript:alert(1)','x',1,3,1,'','2021-01-04','2021-01-04');
INSERT INTO categories (name,isPinned,orderId,isPublic,createdAt,updatedAt) VALUES
  ('Misc',0,NULL,0,'2021-01-01','2021-01-01'),
  ('Dev',1,1,1,'2021-01-02','2021-01-02');
INSERT INTO bookmarks (name,url,categoryId,icon,isPublic,orderId,createdAt,updatedAt) VALUES
  ('B2','https://b2.example',2,'',1,2,'2021-01-01','2021-01-01'),
  ('B1','https://b1.example',2,'',0,1,'2021-01-02','2021-01-02'),
  ('X','x.example',1,'https://x.example/i.png',1,NULL,'2021-01-03','2021-01-03'),
  ('Bad','data:text/html,x',2,'',1,3,'2021-01-04','2021-01-04'),
  ('Orphan','https://o.example',99,'',1,NULL,'2021-01-05','2021-01-05');`

func fixture(t *testing.T, theme string) string {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	db.Close()
	files := map[string]string{
		"config.json": `{"WEATHER_API_KEY":"k","lat":51.5,"long":-0.1,"isCelsius":false,"customTitle":"My Flame",
			"useOrdering":"orderId","unpinStoppedApps":true,"useAmericanDate":true,"appsSameTab":true,
			"defaultSearchProvider":"g","greetingsSchema":"a;b;c;d","defaultTheme":"` + theme + `"}`,
		"themes.json": `{"themes":[
			{"name":"tron","colors":{"background":"#242B33","primary":"#EFFBFF","accent":"#6EE2FF"},"isCustom":false},
			{"name":"mine","colors":{"background":"#000","primary":"#fff","accent":"#f00"},"isCustom":true}]}`,
		"customQueries.json": `{"queries":[{"name":"Wiki","prefix":"w","template":"https://w.example/?q=%s"},{"name":"Bad","prefix":"b","template":"nope"}]}`,
	}
	for n, c := range files {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func load(t *testing.T, dir string) store.Data {
	t.Helper()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s.Get()
}

func TestMigrate(t *testing.T) {
	dir := fixture(t, "#EFFBFF;#6EE2FF;#242B33")
	var out bytes.Buffer
	if err := run(dir, false, &out); err != nil {
		t.Fatal(err)
	}
	d := load(t, dir)

	var names []string
	for _, a := range d.Apps {
		names = append(names, a.Name)
	}
	if got := strings.Join(names, ","); got != "Mid,Zed,Alpha" {
		t.Fatalf("app order = %s", got)
	}
	if a := d.Apps[2]; a.URL != "http://example.com" || a.Icon != "upload:1634--logo.png" || !a.Hidden || a.Public {
		t.Errorf("Alpha = %+v", a)
	}
	if a := d.Apps[1]; a.Icon != "mdi:docker" || a.Hidden || !a.Public || a.Description != "the zed" {
		t.Errorf("Zed = %+v", a)
	}
	if d.Apps[0].Icon != "docker" {
		t.Errorf("bare icon changed: %q", d.Apps[0].Icon)
	}

	if len(d.Categories) != 2 || d.Categories[0].Name != "Dev" || d.Categories[1].Name != "Misc" {
		t.Fatalf("categories = %+v", d.Categories)
	}
	if dev := d.Categories[0]; dev.Hidden || !dev.Public || len(dev.Bookmarks) != 2 ||
		dev.Bookmarks[0].Name != "B1" || dev.Bookmarks[0].Public || dev.Bookmarks[1].Name != "B2" {
		t.Errorf("Dev = %+v", dev)
	}
	if misc := d.Categories[1]; !misc.Hidden || misc.Public || misc.Bookmarks[0].URL != "http://x.example" || misc.Bookmarks[0].Icon != "https://x.example/i.png" {
		t.Errorf("Misc = %+v", misc)
	}

	s := d.Settings
	if s.Title != "My Flame" || s.Lat != 51.5 || s.Lon != -0.1 || s.Celsius || !s.HideStoppedApps ||
		!s.AmericanDate || !s.AppsSameTab || s.DefaultSearch != "g" || s.Greetings != "a;b;c;d" || s.Kilometer != true {
		t.Errorf("settings = %+v", s)
	}
	if s.Theme != "tron" || len(d.Themes) != 1 || d.Themes[0].Name != "mine" {
		t.Errorf("theme = %q, themes = %+v", s.Theme, d.Themes)
	}
	if len(d.Queries) != 1 || d.Queries[0].Prefix != "w" {
		t.Errorf("queries = %+v", d.Queries)
	}

	for _, want := range []string{"apps:       3 migrated, 1 skipped", "categories: 2 migrated, 0 skipped",
		"bookmarks:  3 migrated, 2 skipped", "queries:    1 migrated, 1 skipped", "themes:     1 migrated, 0 skipped"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("summary missing %q in:\n%s", want, out.String())
		}
	}
}

func TestUnmatchedThemeBecomesMigrated(t *testing.T) {
	dir := fixture(t, "#111111;#222222;#333333")
	if err := run(dir, false, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	d := load(t, dir)
	if d.Settings.Theme != "migrated" || len(d.Themes) != 2 || d.Themes[1] != (store.Theme{Name: "migrated", Primary: "#111111", Accent: "#222222", Background: "#333333"}) {
		t.Errorf("theme = %q, themes = %+v", d.Settings.Theme, d.Themes)
	}
}

func TestForce(t *testing.T) {
	dir := fixture(t, "tron")
	if err := run(dir, false, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if err := run(dir, false, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "-force") {
		t.Fatalf("expected refusal, got %v", err)
	}
	if err := run(dir, true, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if d := load(t, dir); len(d.Apps) != 3 {
		t.Errorf("apps after -force = %d", len(d.Apps))
	}
}

func TestLenientSettings(t *testing.T) {
	dir := fixture(t, "tron")
	cfg := `{"lat":"51.5","long":"-0.1","customTitle":"","isCelsius":false}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(dir, false, &out); err != nil {
		t.Fatal(err)
	}
	s := load(t, dir).Settings
	// The empty title invalidates the settings, so everything but title and theme falls back to defaults.
	if s.Title != "Flame" || s.Theme != "tron" || !strings.Contains(out.String(), "invalid settings") {
		t.Errorf("settings = %+v\n%s", s, out.String())
	}
	cfg = `{"lat":"51.5","long":"-0.1","customTitle":"T"}`
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o644)
	if err := run(dir, true, &out); err != nil {
		t.Fatal(err)
	}
	if s := load(t, dir).Settings; s.Lat != 51.5 || s.Lon != -0.1 || s.Title != "T" {
		t.Errorf("string coordinates not parsed: %+v", s)
	}
}

func TestForceKeepsBackup(t *testing.T) {
	dir := fixture(t, "tron")
	old := []byte(`{"version":1,"old":true}`)
	if err := os.WriteFile(filepath.Join(dir, "flame.json"), old, 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(dir, true, &out); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "flame.json.bak")); !bytes.Equal(got, old) {
		t.Errorf("flame.json.bak = %q", got)
	}
	if !strings.Contains(out.String(), "flame.json.bak") {
		t.Errorf("backup not announced:\n%s", out.String())
	}
}
