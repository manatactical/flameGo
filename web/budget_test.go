package web

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func gzSize(t *testing.T, files ...string) int {
	t.Helper()
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		zw.Write(raw)
	}
	zw.Close()
	return b.Len()
}

// Budgets from docs/REWRITE_PLAN.md section 1: view-mode JS <= 5 KB gz, CSS <= 8 KB gz.
func TestByteBudget(t *testing.T) {
	js, _ := filepath.Glob("static/*.js")
	var view []string
	for _, f := range js {
		if n := filepath.Base(f); n != "edit.js" && n != "settings.js" && n != "sw.js" {
			view = append(view, f)
		}
	}
	if n := gzSize(t, view...); n > 5*1024 {
		t.Errorf("view JS is %d B gz, budget 5120", n)
	} else {
		t.Logf("view JS %v: %d B gz", view, n)
	}
	if n := gzSize(t, "static/app.css"); n > 8*1024 {
		t.Errorf("CSS is %d B gz, budget 8192", n)
	} else {
		t.Logf("CSS: %d B gz", n)
	}
}

// Edit mode and the settings page load on demand, so they get their own budgets.
func TestEditBudget(t *testing.T) {
	for f, max := range map[string]int{"static/edit.js": 15 * 1024, "static/settings.js": 10 * 1024, "static/edit.css": 6 * 1024, "static/settings.css": 6 * 1024} {
		if n := gzSize(t, f); n > max {
			t.Errorf("%s is %d B gz, budget %d", f, n, max)
		} else {
			t.Logf("%s: %d B gz", f, n)
		}
	}
}
