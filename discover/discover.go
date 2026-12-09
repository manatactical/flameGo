// Package discover finds apps from Docker container labels and Kubernetes
// ingress annotations, with the same label semantics as Flame 2.
package discover

import (
	"context"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type App struct {
	Name, URL, Icon string
	Running         bool
}

type Options struct {
	Docker      bool
	DockerHost  string
	Kubernetes  bool
	HideStopped bool
}

var (
	traefikV1 = regexp.MustCompile(`^traefik.*.frontend.rule`)
	traefikV2 = regexp.MustCompile(`^traefik.*?\.rule`)
	v2Host    = regexp.MustCompile("`([a-zA-Z0-9.\\-]+)`")
)

// appsFromLabels mirrors useDocker.js: flame.name, flame.url (or a Traefik
// rule) and a flame.type starting with "app" are required; each of
// name/url/icon may hold several ';'-separated values.
func appsFromLabels(labels map[string]string, running bool) []App {
	if len(labels) == 0 {
		return nil
	}
	url, hasURL := labels["flame.url"]
	if !hasURL {
		// Sorted because the JS relied on label insertion order and the last match wins.
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := labels[k]
			if !strings.Contains(v, "Host") {
				continue
			}
			if traefikV1.MatchString(k) {
				if parts := strings.Split(v, "Host:"); len(parts) > 1 {
					url, hasURL = "https://"+strings.ReplaceAll(parts[1], ",", ";https://"), true
				}
			} else if traefikV2.MatchString(k) {
				var domains []string
				for _, m := range v2Host.FindAllStringSubmatch(v, -1) {
					domains = append(domains, "http://"+m[1])
				}
				if len(domains) > 0 {
					url, hasURL = strings.Join(domains, ";"), true
				}
			}
		}
	}
	name, hasName := labels["flame.name"]
	if !hasName || !hasURL || !strings.HasPrefix(labels["flame.type"], "app") {
		return nil
	}
	return buildApps(name, url, labels["flame.icon"], "docker", running)
}

func buildApps(name, url, icon, defIcon string, running bool) []App {
	names, urls, icons := strings.Split(name, ";"), strings.Split(url, ";"), strings.Split(icon, ";")
	pick := func(s []string, i int, def string) string {
		if i < len(s) && s[i] != "" {
			return s[i]
		}
		return def
	}
	apps := make([]App, len(names))
	for i := range names {
		ic := pick(icons, i, defIcon)
		if ic == "custom" {
			ic = "docker"
		}
		apps[i] = App{Name: pick(names, i, names[0]), URL: pick(urls, i, urls[0]), Icon: ic, Running: running}
	}
	return apps
}

// Cache memoizes discovery results per Options for 30 seconds.
type Cache struct {
	mu      sync.Mutex // guards entries only, never held across I/O
	fmu     sync.Mutex // serializes fetches
	entries map[Options]cacheEntry
	// Overridable in tests.
	now    func() time.Time
	docker func(context.Context, string) ([]App, error)
	k8s    func(context.Context) ([]App, error)
}

// Each source keeps its own last good apps so one failing source does not hide the other.
type cacheEntry struct {
	docker, k8s []App
	at          time.Time
}

const cacheTTL = 30 * time.Second

func (c *Cache) Get(ctx context.Context, o Options) []App {
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	e, has := c.peek(o)
	if !has || now().Sub(e.at) >= cacheTTL {
		// Only one fetch runs at a time; callers with a stale entry get it instead of queueing behind the I/O.
		if c.fmu.TryLock() {
			e = c.refresh(ctx, o, now)
		} else if !has {
			c.fmu.Lock()
			e = c.refresh(ctx, o, now)
		}
	}
	var out []App
	for _, a := range append(append([]App{}, e.docker...), e.k8s...) {
		if a.Running || !o.HideStopped {
			out = append(out, a)
		}
	}
	return out
}

func (c *Cache) peek(o Options) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[o]
	return e, ok
}

// refresh holds fmu (released here), re-checks freshness, fetches and stores the entry.
func (c *Cache) refresh(ctx context.Context, o Options, now func() time.Time) cacheEntry {
	defer c.fmu.Unlock()
	docker, k8s := Docker, Kubernetes
	if c.docker != nil {
		docker = c.docker
	}
	if c.k8s != nil {
		k8s = c.k8s
	}
	e, ok := c.peek(o)
	if ok && now().Sub(e.at) < cacheTTL {
		return e
	}
	// A client disconnect must not fail the fetch and cache the failure for everyone.
	ctx = context.WithoutCancel(ctx)
	// Failures also refresh `at`, so a down daemon is retried once per TTL, not per call.
	if o.Docker {
		if a, err := docker(ctx, o.DockerHost); err != nil {
			slog.Error("docker discovery failed", "err", err)
		} else {
			e.docker = a
		}
	}
	if o.Kubernetes {
		if a, err := k8s(ctx); err != nil {
			slog.Error("kubernetes discovery failed", "err", err)
		} else {
			e.k8s = a
		}
	}
	e.at = now()
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[Options]cacheEntry{}
	}
	c.entries[o] = e
	c.mu.Unlock()
	return e
}
