// Package weather fetches current conditions from Open-Meteo (no API key, CC BY 4.0).
package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	forecastURL = "https://api.open-meteo.com/v1/forecast"
	geocodeURL  = "https://geocoding-api.open-meteo.com/v1/search"
	interval    = 15 * time.Minute
)

var httpClient = &http.Client{Timeout: 10 * time.Second}

type Current struct {
	TempC    float64
	Humidity int
	Cloud    int
	WindKmh  float64
	Code     int
	IsDay    bool
	Updated  time.Time
}

type Place struct {
	Name, Country, Admin1 string
	Lat, Lon              float64
}

type Service struct {
	mu      sync.Mutex
	cur     Current
	ok      bool
	refresh chan struct{}
	baseURL string // overridable in tests
}

func New() *Service {
	return &Service{refresh: make(chan struct{}, 1), baseURL: forecastURL}
}

// Run fetches now, then every 15 minutes and on Refresh, until ctx is done.
func (s *Service) Run(ctx context.Context, loc func() (lat, lon float64, ok bool)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if lat, lon, ok := loc(); ok {
			if err := s.fetch(ctx, lat, lon); err != nil {
				slog.Error("weather fetch failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.refresh:
		}
	}
}

// Refresh triggers an immediate fetch without blocking.
func (s *Service) Refresh() {
	select {
	case s.refresh <- struct{}{}:
	default:
	}
}

func (s *Service) Current() (Current, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur, s.ok
}

func (s *Service) fetch(ctx context.Context, lat, lon float64) error {
	q := url.Values{
		"latitude":  {fmt.Sprint(lat)},
		"longitude": {fmt.Sprint(lon)},
		"current":   {"temperature_2m,relative_humidity_2m,is_day,weather_code,cloud_cover,wind_speed_10m"},
	}
	var body struct {
		Current struct {
			Temp     float64 `json:"temperature_2m"`
			Humidity int     `json:"relative_humidity_2m"`
			IsDay    int     `json:"is_day"`
			Code     int     `json:"weather_code"`
			Cloud    int     `json:"cloud_cover"`
			Wind     float64 `json:"wind_speed_10m"`
		} `json:"current"`
	}
	if err := getJSON(ctx, s.baseURL+"?"+q.Encode(), &body); err != nil {
		return err
	}
	c := body.Current
	s.mu.Lock()
	s.cur = Current{c.Temp, c.Humidity, c.Cloud, c.Wind, c.Code, c.IsDay == 1, time.Now()}
	s.ok = true
	s.mu.Unlock()
	return nil
}

func getJSON(ctx context.Context, u string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("open-meteo: %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// geocodeBase is overridden in tests.
var geocodeBase = geocodeURL

// Geocode returns up to 5 places matching name.
func Geocode(ctx context.Context, name string) ([]Place, error) {
	q := url.Values{"name": {name}, "count": {"5"}}
	var body struct {
		Results []struct {
			Name    string  `json:"name"`
			Country string  `json:"country"`
			Admin1  string  `json:"admin1"`
			Lat     float64 `json:"latitude"`
			Lon     float64 `json:"longitude"`
		} `json:"results"`
	}
	if err := getJSON(ctx, geocodeBase+"?"+q.Encode(), &body); err != nil {
		return nil, err
	}
	places := make([]Place, len(body.Results))
	for i, r := range body.Results {
		places[i] = Place{r.Name, r.Country, r.Admin1, r.Lat, r.Lon}
	}
	return places, nil
}

// Describe maps a WMO weather code to a label and an MDI icon name.
func Describe(code int, isDay bool) (label, icon string) {
	pick := func(label, day, night string) (string, string) {
		if isDay {
			return label, day
		}
		return label, night
	}
	switch code {
	case 0:
		return pick("Clear sky", "weather-sunny", "weather-night")
	case 1:
		return pick("Mainly clear", "weather-sunny", "weather-night")
	case 2:
		return pick("Partly cloudy", "weather-partly-cloudy", "weather-night-partly-cloudy")
	case 3:
		return "Overcast", "weather-cloudy"
	case 45:
		return "Fog", "weather-fog"
	case 48:
		return "Rime fog", "weather-fog"
	case 51:
		return "Light drizzle", "weather-rainy"
	case 53:
		return "Drizzle", "weather-rainy"
	case 55:
		return "Dense drizzle", "weather-rainy"
	case 56:
		return "Light freezing drizzle", "weather-snowy-rainy"
	case 57:
		return "Freezing drizzle", "weather-snowy-rainy"
	case 61:
		return "Light rain", "weather-rainy"
	case 63:
		return "Rain", "weather-rainy"
	case 65:
		return "Heavy rain", "weather-pouring"
	case 66:
		return "Light freezing rain", "weather-snowy-rainy"
	case 67:
		return "Freezing rain", "weather-snowy-rainy"
	case 71:
		return "Light snow", "weather-snowy"
	case 73:
		return "Snow", "weather-snowy"
	case 75:
		return "Heavy snow", "weather-snowy-heavy"
	case 77:
		return "Snow grains", "weather-snowy"
	case 80:
		return "Light rain showers", "weather-rainy"
	case 81:
		return "Rain showers", "weather-rainy"
	case 82:
		return "Violent rain showers", "weather-pouring"
	case 85:
		return "Light snow showers", "weather-snowy"
	case 86:
		return "Heavy snow showers", "weather-snowy-heavy"
	case 95:
		return "Thunderstorm", "weather-lightning-rainy"
	case 96:
		return "Thunderstorm with hail", "weather-hail"
	case 99:
		return "Thunderstorm with heavy hail", "weather-hail"
	}
	return "Unknown", "weather-cloudy"
}
