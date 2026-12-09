// Package store keeps all Flame data in memory and persists it as one JSON file.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type Data struct {
	Version       int           `json:"version"`
	Settings      Settings      `json:"settings"`
	Layout        []Section     `json:"layout"`
	Apps          []App         `json:"apps"`
	AppCategories []AppCategory `json:"appCategories"` // display order of the groups on the home page
	Categories    []Category    `json:"categories"`    // bookmark categories
	Queries       []Query       `json:"queries"`
	Themes        []Theme       `json:"themes"` // custom themes only; the 16 built-ins are embedded in web
}

type App struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	CategoryID  string `json:"categoryId"` // an AppCategory id; empty means no category
	Hidden      bool   `json:"hidden"`
	Public      bool   `json:"public"`
}

// AppCategory is a titled group of apps on the home page. Span: full|half|third|fill.
type AppCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Span string `json:"span"`
}

type Category struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Hidden    bool       `json:"hidden"`
	Public    bool       `json:"public"`
	Bookmarks []Bookmark `json:"bookmarks"`
}

type Bookmark struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"`
	Icon   string `json:"icon"`
	Public bool   `json:"public"`
}

type Query struct {
	Name     string `json:"name"`
	Prefix   string `json:"prefix"`
	Template string `json:"template"`
}

type Theme struct {
	Name       string `json:"name"`
	Background string `json:"background"`
	Primary    string `json:"primary"`
	Accent     string `json:"accent"`
}

// Section is one block of the home page. Kind: header|search|apps|bookmarks; Span: full|half|third|fill (fill takes what its row has left).
type Section struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Span    string `json:"span"`
	Columns int    `json:"columns,omitempty"`
	Title   string `json:"title,omitempty"` // custom heading for apps and bookmarks; empty means the default
}

type Settings struct {
	Title            string `json:"title"`
	Theme            string `json:"theme"`
	HideHeader       bool   `json:"hideHeader"`
	HideDate         bool   `json:"hideDate"`
	ShowTime         bool   `json:"showTime"`
	AmericanDate     bool   `json:"americanDate"`
	Greetings        string `json:"greetings"` // ';'-separated lists
	Days             string `json:"days"`
	Months           string `json:"months"`
	HideSearch       bool   `json:"hideSearch"`
	HideApps         bool   `json:"hideApps"`
	HideCategories   bool   `json:"hideCategories"`
	DisableAutofocus bool   `json:"disableAutofocus"`
	AppsSameTab      bool   `json:"appsSameTab"`
	BookmarksSameTab bool   `json:"bookmarksSameTab"`
	SearchSameTab    bool   `json:"searchSameTab"`
	DefaultSearch    string `json:"defaultSearch"`
	SecondarySearch  string `json:"secondarySearch"`
	DockerApps       bool   `json:"dockerApps"`
	DockerHost       string `json:"dockerHost"`
	KubernetesApps   bool   `json:"kubernetesApps"`
	HideStoppedApps  bool   `json:"hideStoppedApps"`
}

const fileName = "flame.json"

// migrations[i] upgrades schema version i+1 to i+2. Version 1 is the first schema.
var migrations = []func(*Data){}

func defaults() Data {
	return Data{
		Version: 1,
		Settings: Settings{
			Title:           "Flame",
			Theme:           "auto",
			Greetings:       "Good evening!;Good afternoon!;Good morning!;Good night!",
			Days:            "Sunday;Monday;Tuesday;Wednesday;Thursday;Friday;Saturday",
			Months:          "January;February;March;April;May;June;July;August;September;October;November;December",
			DefaultSearch:   "l",
			SecondarySearch: "q",
			DockerHost:      "localhost",
		},
		Layout: []Section{
			{ID: "header", Kind: "header", Span: "full"},
			{ID: "search", Kind: "search", Span: "full"},
			{ID: "apps", Kind: "apps", Span: "full", Columns: 5},
			{ID: "bookmarks", Kind: "bookmarks", Span: "full", Columns: 4},
		},
		Apps: []App{}, AppCategories: []AppCategory{}, Categories: []Category{}, Queries: []Query{}, Themes: []Theme{},
	}
}

type Store struct {
	mu   sync.RWMutex
	path string
	data Data
}

// Open loads dir/flame.json or creates it with defaults, then runs schema migrations.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, fileName)}
	raw, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.data = defaults()
		return s, save(s.path, &s.data)
	case err != nil:
		return nil, err
	}
	var d Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path, err)
	}
	if d.Version < len(migrations)+1 {
		// Plan §8: keep a backup before every schema migration.
		if err := os.WriteFile(s.path+".bak", raw, 0o644); err != nil {
			return nil, err
		}
	}
	if err := migrate(&d); err != nil {
		return nil, err
	}
	normalize(&d)
	dropDanglingCategories(&d)
	s.data = d
	return s, save(s.path, &s.data)
}

func migrate(d *Data) error {
	if d.Version < 1 || d.Version > len(migrations)+1 {
		return fmt.Errorf("unsupported data version %d", d.Version)
	}
	for ; d.Version <= len(migrations); d.Version++ {
		migrations[d.Version-1](d)
	}
	return nil
}

// normalize turns nil slices into empty ones so they serialize as [] not null.
func normalize(d *Data) {
	if d.Layout == nil {
		d.Layout = defaults().Layout
	}
	if d.Apps == nil {
		d.Apps = []App{}
	}
	if d.AppCategories == nil {
		d.AppCategories = []AppCategory{}
	}
	if d.Categories == nil {
		d.Categories = []Category{}
	}
	if d.Queries == nil {
		d.Queries = []Query{}
	}
	if d.Themes == nil {
		d.Themes = []Theme{}
	}
	for i := range d.AppCategories {
		if d.AppCategories[i].Span == "" {
			d.AppCategories[i].Span = "full"
		}
	}
	for i := range d.Categories {
		if d.Categories[i].Bookmarks == nil {
			d.Categories[i].Bookmarks = []Bookmark{}
		}
	}
}

// A hand-edited file may point an app at a category that is gone; Validate would then reject every later write.
func dropDanglingCategories(d *Data) {
	ids := map[string]bool{}
	for _, c := range d.AppCategories {
		ids[c.ID] = true
	}
	for i := range d.Apps {
		if !ids[d.Apps[i].CategoryID] {
			d.Apps[i].CategoryID = ""
		}
	}
}

func (d Data) clone() Data {
	d.Layout = append([]Section{}, d.Layout...)
	d.Apps = append([]App{}, d.Apps...)
	d.AppCategories = append([]AppCategory{}, d.AppCategories...)
	d.Queries = append([]Query{}, d.Queries...)
	d.Themes = append([]Theme{}, d.Themes...)
	cats := make([]Category, len(d.Categories))
	for i, c := range d.Categories {
		c.Bookmarks = append([]Bookmark{}, c.Bookmarks...)
		cats[i] = c
	}
	d.Categories = cats
	return d
}

// Get returns a deep copy snapshot.
func (s *Store) Get() Data {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.clone()
}

// Update applies fn to a copy, validates, saves atomically, then swaps it in. On error nothing changes.
func (s *Store) Update(fn func(*Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.data.clone()
	if err := fn(&d); err != nil {
		return err
	}
	normalize(&d)
	if err := Validate(&d); err != nil {
		return &InvalidError{err}
	}
	if err := save(s.path, &d); err != nil {
		return err
	}
	s.data = d
	return nil
}

func save(path string, d *Data) error {
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// InvalidError marks a validation failure (the caller's fault) as opposed to an I/O failure.
type InvalidError struct{ Err error }

func (e *InvalidError) Error() string { return e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// NewID returns a short random id.
func NewID() string {
	b := make([]byte, 6)
	rand.Read(b) // never fails on supported platforms
	return hex.EncodeToString(b)
}
