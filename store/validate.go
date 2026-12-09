package store

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	colorRe = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	// Prefixes are typed into the search box, so no whitespace.
	prefixRe = regexp.MustCompile(`^[A-Za-z0-9_/!.-]{1,16}$`)
)

func checkLen(field, v string, max int) error {
	if len([]rune(v)) > max {
		return fmt.Errorf("%s is too long (max %d)", field, max)
	}
	return nil
}

func checkName(field, v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("%s is required", field)
	}
	return checkLen(field, v, 100)
}

// CheckURL accepts http(s) URLs and any other scheme typed explicitly with "://",
// except the script-capable ones.
func CheckURL(v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("url is required")
	}
	if err := checkLen("url", v, 2048); err != nil {
		return err
	}
	u, err := url.Parse(v)
	if err != nil {
		return errors.New("url is invalid")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return errors.New("url has no host")
		}
	case "javascript", "data", "vbscript":
		return errors.New("url scheme is not allowed")
	case "":
		return errors.New("url needs a scheme such as https://")
	default:
		if !strings.Contains(v, "://") {
			return errors.New("url scheme is not allowed")
		}
	}
	return nil
}

func ValidateApp(a *App) error {
	if err := checkName("name", a.Name); err != nil {
		return err
	}
	if err := CheckURL(a.URL); err != nil {
		return err
	}
	if err := checkLen("icon", a.Icon, 2048); err != nil {
		return err
	}
	return checkLen("description", a.Description, 500)
}

func ValidateBookmark(b *Bookmark) error {
	if err := checkName("name", b.Name); err != nil {
		return err
	}
	if err := CheckURL(b.URL); err != nil {
		return err
	}
	return checkLen("icon", b.Icon, 2048)
}

func ValidateQuery(q *Query) error {
	if err := checkName("name", q.Name); err != nil {
		return err
	}
	if !prefixRe.MatchString(q.Prefix) {
		return errors.New("prefix must be 1-16 characters without spaces")
	}
	// Flame 2 templates append the query to the URL; %s marks an inner position. Both are valid.
	if err := CheckURL(q.Template); err != nil {
		return errors.New("template must be a valid URL")
	}
	return checkLen("template", q.Template, 2048)
}

func ValidateTheme(t *Theme) error {
	if err := checkName("name", t.Name); err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(t.Name), "auto") {
		return errors.New(`the theme name "auto" is reserved for Automatic`)
	}
	for _, c := range []string{t.Background, t.Primary, t.Accent} {
		if !colorRe.MatchString(c) {
			return fmt.Errorf("invalid color %q, use #rgb or #rrggbb", c)
		}
	}
	return nil
}

func validateSettings(s *Settings) error {
	if err := checkName("title", s.Title); err != nil {
		return err
	}
	for f, v := range map[string]string{"theme": s.Theme, "defaultSearch": s.DefaultSearch,
		"secondarySearch": s.SecondarySearch, "dockerHost": s.DockerHost} {
		if err := checkLen(f, v, 200); err != nil {
			return err
		}
	}
	for f, v := range map[string]string{"greetings": s.Greetings, "days": s.Days, "months": s.Months} {
		if err := checkLen(f, v, 1000); err != nil {
			return err
		}
	}
	return nil
}

func validSpan(s string) bool {
	return s == "full" || s == "half" || s == "third" || s == "fill"
}

func validateLayout(l []Section) error {
	seen := map[string]bool{}
	for i := range l {
		s := &l[i]
		if s.ID == "" || seen[s.ID] {
			return errors.New("section ids must be non-empty and unique")
		}
		seen[s.ID] = true
		switch s.Kind {
		case "header", "search", "apps", "bookmarks":
		default:
			return fmt.Errorf("unknown section kind %q", s.Kind)
		}
		if !validSpan(s.Span) {
			return fmt.Errorf("unknown section span %q", s.Span)
		}
		if s.Columns < 0 || s.Columns > 12 {
			return errors.New("columns must be 0-12")
		}
		s.Title = strings.TrimSpace(s.Title)
		if err := checkLen("section title", s.Title, 40); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks the whole document; Update runs it before every save.
func Validate(d *Data) error {
	if err := validateSettings(&d.Settings); err != nil {
		return err
	}
	if err := validateLayout(d.Layout); err != nil {
		return err
	}
	ids := map[string]bool{}
	unique := func(id string) error {
		if id == "" || ids[id] {
			return fmt.Errorf("id %q is empty or duplicated", id)
		}
		ids[id] = true
		return nil
	}
	catIDs, catNames := map[string]bool{}, map[string]bool{}
	for i := range d.AppCategories {
		c := &d.AppCategories[i]
		if err := unique(c.ID); err != nil {
			return err
		}
		c.Name = strings.TrimSpace(c.Name)
		if err := checkName("category name", c.Name); err != nil {
			return err
		}
		k := strings.ToLower(c.Name)
		if catNames[k] {
			return fmt.Errorf("duplicate app category %q", c.Name)
		}
		catNames[k] = true
		if !validSpan(c.Span) {
			return fmt.Errorf("unknown category span %q", c.Span)
		}
		catIDs[c.ID] = true
	}
	for i := range d.Apps {
		if err := unique(d.Apps[i].ID); err != nil {
			return err
		}
		if id := d.Apps[i].CategoryID; id != "" && !catIDs[id] {
			return fmt.Errorf("app %q: unknown category %q", d.Apps[i].Name, id)
		}
		if err := ValidateApp(&d.Apps[i]); err != nil {
			return fmt.Errorf("app %q: %w", d.Apps[i].Name, err)
		}
	}
	for _, c := range d.Categories {
		if err := unique(c.ID); err != nil {
			return err
		}
		if err := checkName("category name", c.Name); err != nil {
			return err
		}
		for i := range c.Bookmarks {
			if err := unique(c.Bookmarks[i].ID); err != nil {
				return err
			}
			if err := ValidateBookmark(&c.Bookmarks[i]); err != nil {
				return fmt.Errorf("bookmark %q: %w", c.Bookmarks[i].Name, err)
			}
		}
	}
	prefixes := map[string]bool{}
	for i := range d.Queries {
		if err := ValidateQuery(&d.Queries[i]); err != nil {
			return err
		}
		if prefixes[d.Queries[i].Prefix] {
			return fmt.Errorf("duplicate query prefix %q", d.Queries[i].Prefix)
		}
		prefixes[d.Queries[i].Prefix] = true
	}
	names := map[string]bool{}
	for i := range d.Themes {
		if err := ValidateTheme(&d.Themes[i]); err != nil {
			return err
		}
		if names[d.Themes[i].Name] {
			return fmt.Errorf("duplicate theme name %q", d.Themes[i].Name)
		}
		names[d.Themes[i].Name] = true
	}
	return nil
}
