package weather

import (
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFetchAndRun(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		w.Write([]byte(`{"current":{"temperature_2m":12.5,"relative_humidity_2m":70,"is_day":1,"weather_code":3,"cloud_cover":90,"wind_speed_10m":11.2}}`))
	}))
	defer srv.Close()

	s := New()
	s.baseURL = srv.URL
	if _, ok := s.Current(); ok {
		t.Fatal("expected no value before fetch")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx, func() (float64, float64, bool) { return 52.5, 13.4, true }); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if c, ok := s.Current(); ok {
			if c.TempC != 12.5 || c.Humidity != 70 || c.Cloud != 90 || c.WindKmh != 11.2 || c.Code != 3 || !c.IsDay || c.Updated.IsZero() {
				t.Fatalf("bad current: %+v", c)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout waiting for fetch")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(query, "latitude=52.5") || !strings.Contains(query, "longitude=13.4") {
		t.Fatalf("bad query %q", query)
	}
	s.Refresh()
	s.Refresh() // must not block
	cancel()
	<-done
}

func TestFetchErrorKeepsLastValue(t *testing.T) {
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			http.Error(w, "boom", 500)
			return
		}
		w.Write([]byte(`{"current":{"temperature_2m":1,"is_day":0}}`))
	}))
	defer srv.Close()
	s := New()
	s.baseURL = srv.URL
	if err := s.fetch(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := s.fetch(context.Background(), 0, 0); err == nil {
		t.Fatal("expected error")
	}
	if c, ok := s.Current(); !ok || c.TempC != 1 || c.IsDay {
		t.Fatalf("last value lost: %+v %v", c, ok)
	}
}

func TestGeocode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != "São Paulo" || r.URL.Query().Get("count") != "5" {
			t.Errorf("bad query %q", r.URL.RawQuery)
		}
		w.Write([]byte(`{"results":[{"name":"São Paulo","country":"Brazil","admin1":"São Paulo","latitude":-23.5,"longitude":-46.6}]}`))
	}))
	defer srv.Close()
	old := geocodeBase
	geocodeBase = srv.URL
	defer func() { geocodeBase = old }()
	got, err := Geocode(context.Background(), "São Paulo")
	if err != nil || len(got) != 1 || got[0] != (Place{"São Paulo", "Brazil", "São Paulo", -23.5, -46.6}) {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestGeocodeNoResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{}`)) }))
	defer srv.Close()
	old := geocodeBase
	geocodeBase = srv.URL
	defer func() { geocodeBase = old }()
	if got, err := Geocode(context.Background(), "zzz"); err != nil || len(got) != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
}

// Every icon Describe returns must exist in the embedded MDI set (../icons/mdi.txt.gz).
func TestDescribeAllCodes(t *testing.T) {
	f, err := os.Open("../icons/mdi.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	buf := make([]byte, 1<<16)
	for {
		n, err := zr.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	mdi := "\n" + sb.String()

	codes := []int{0, 1, 2, 3, 45, 48, 51, 53, 55, 56, 57, 61, 63, 65, 66, 67, 71, 73, 75, 77, 80, 81, 82, 85, 86, 95, 96, 99}
	for _, code := range codes {
		for _, day := range []bool{true, false} {
			label, icon := Describe(code, day)
			if label == "" || label == "Unknown" {
				t.Errorf("code %d: no label", code)
			}
			if !strings.Contains(mdi, "\n"+icon+" ") {
				t.Errorf("code %d day=%v: icon %q not in MDI", code, day, icon)
			}
		}
	}
	if l, _ := Describe(1234, true); l != "Unknown" {
		t.Errorf("unknown code label = %q", l)
	}
}
