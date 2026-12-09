package discover

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestAppsFromLabels(t *testing.T) {
	tests := []struct {
		name   string
		labels map[string]string
		want   []App
	}{
		{"single", map[string]string{"flame.name": "A", "flame.url": "http://a", "flame.icon": "x", "flame.type": "application"},
			[]App{{"A", "http://a", "x", true}}},
		{"multiple", map[string]string{"flame.name": "A;B", "flame.url": "http://a;http://b", "flame.icon": "x;y", "flame.type": "app"},
			[]App{{"A", "http://a", "x", true}, {"B", "http://b", "y", true}}},
		{"missing icon defaults", map[string]string{"flame.name": "A;B", "flame.url": "http://a", "flame.icon": "x", "flame.type": "app"},
			[]App{{"A", "http://a", "x", true}, {"B", "http://a", "docker", true}}},
		{"no icon label", map[string]string{"flame.name": "A", "flame.url": "http://a", "flame.type": "app"},
			[]App{{"A", "http://a", "docker", true}}},
		{"custom icon", map[string]string{"flame.name": "A", "flame.url": "http://a", "flame.icon": "custom", "flame.type": "app"},
			[]App{{"A", "http://a", "docker", true}}},
		{"traefik v1", map[string]string{"flame.name": "A", "flame.type": "app", "traefik.frontend.rule": "Host:a.com,b.com"},
			[]App{{"A", "https://a.com", "docker", true}}},
		{"traefik v1 multi", map[string]string{"flame.name": "A;B", "flame.type": "app", "traefik.web.frontend.rule": "Host:a.com,b.com"},
			[]App{{"A", "https://a.com", "docker", true}, {"B", "https://b.com", "docker", true}}},
		{"traefik v2", map[string]string{"flame.name": "A;B", "flame.type": "app", "traefik.http.routers.r.rule": "Host(`a.com`) || Host(`b.com`)"},
			[]App{{"A", "http://a.com", "docker", true}, {"B", "http://b.com", "docker", true}}},
		{"flame.url beats traefik", map[string]string{"flame.name": "A", "flame.url": "http://x", "flame.type": "app", "traefik.http.routers.r.rule": "Host(`a.com`)"},
			[]App{{"A", "http://x", "docker", true}}},
		{"non-app type", map[string]string{"flame.name": "A", "flame.url": "http://a", "flame.type": "bookmark"}, nil},
		{"no type", map[string]string{"flame.name": "A", "flame.url": "http://a"}, nil},
		{"no url", map[string]string{"flame.name": "A", "flame.type": "app"}, nil},
		{"no labels", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := appsFromLabels(tt.labels, true); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDockerEndpoint(t *testing.T) {
	tests := []struct{ host, env, base, socket string }{
		{"", "", "http://docker", "/var/run/docker.sock"},
		{"localhost", "", "http://docker", "/var/run/docker.sock"},
		{"localhost:2375", "tcp://h:1", "http://h:1", ""},
		{"", "unix:///x.sock", "http://docker", "/x.sock"},
		{"unix:///y.sock", "", "http://docker", "/y.sock"},
		{"tcp://h:2375", "", "http://h:2375", ""},
		{"http://h:2375", "", "http://h:2375", ""},
		{"https://h:2376", "", "https://h:2376", ""},
		{"h:2375", "", "http://h:2375", ""},
	}
	for _, tt := range tests {
		t.Run(tt.host+"|"+tt.env, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", tt.env)
			base, socket := dockerEndpoint(tt.host)
			if base != tt.base || socket != tt.socket {
				t.Errorf("got %q %q, want %q %q", base, socket, tt.base, tt.socket)
			}
		})
	}
}

const containersJSON = `[
 {"State":"running","Labels":{"flame.name":"Up","flame.url":"http://up","flame.type":"app"}},
 {"State":"exited","Labels":{"flame.name":"Down","flame.url":"http://down","flame.type":"app"}},
 {"State":"running","Labels":{}}]`

func dockerHandler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/json" || r.URL.Query().Get("all") != "true" ||
			r.URL.Query().Get("filters") != `{"label":["flame.type"]}` {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.Write([]byte(containersJSON))
	})
}

func wantDocker() []App {
	return []App{{"Up", "http://up", "docker", true}, {"Down", "http://down", "docker", false}}
}

func TestDockerUnixSocket(t *testing.T) {
	sock := filepath.Join(os.TempDir(), "flame-discover-test.sock")
	os.Remove(sock)
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: dockerHandler(t)}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close(); os.Remove(sock) })

	got, err := Docker(context.Background(), "unix://"+sock)
	if err != nil || !reflect.DeepEqual(got, wantDocker()) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestDockerTCP(t *testing.T) {
	srv := httptest.NewServer(dockerHandler(t))
	defer srv.Close()
	got, err := Docker(context.Background(), "tcp://"+srv.Listener.Addr().String())
	if err != nil || !reflect.DeepEqual(got, wantDocker()) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestDockerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 500) }))
	defer srv.Close()
	if _, err := Docker(context.Background(), srv.URL); err == nil {
		t.Error("want error on 500")
	}
}

func TestKubernetes(t *testing.T) {
	var auth string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Path != "/apis/networking.k8s.io/v1/ingresses" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write([]byte(`{"items":[
		 {"metadata":{"annotations":{"flame.pawelmalak/name":"K","flame.pawelmalak/url":"http://k","flame.pawelmalak/type":"application"}}},
		 {"metadata":{"annotations":{"flame.pawelmalak/name":"I","flame.pawelmalak/url":"http://i","flame.pawelmalak/type":"app","flame.pawelmalak/icon":"ic"}}},
		 {"metadata":{"annotations":{"flame.pawelmalak/name":"Skip","flame.pawelmalak/url":"http://s","flame.pawelmalak/type":"bookmark"}}},
		 {"metadata":{}}]}`))
	}))
	defer srv.Close()
	tok := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tok, []byte("secret\n"), 0o600)

	got, err := k8sApps(context.Background(), srv.URL, srv.Client(), tok)
	want := []App{{"K", "http://k", "kubernetes", true}, {"I", "http://i", "ic", true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if auth != "Bearer secret" {
		t.Errorf("auth = %q", auth)
	}
	if _, err := k8sApps(context.Background(), srv.URL, srv.Client(), tok+"missing"); err == nil {
		t.Error("want error for missing token")
	}
}

func TestCache(t *testing.T) {
	now := time.Unix(1000, 0)
	calls, fail := 0, false
	c := &Cache{
		now: func() time.Time { return now },
		docker: func(context.Context, string) ([]App, error) {
			calls++
			if fail {
				return nil, errors.New("boom")
			}
			return wantDocker(), nil
		},
	}
	o := Options{Docker: true}
	ctx := context.Background()

	if got := c.Get(ctx, o); len(got) != 2 || calls != 1 {
		t.Fatalf("first: %+v calls=%d", got, calls)
	}
	now = now.Add(29 * time.Second)
	c.Get(ctx, o)
	if calls != 1 {
		t.Errorf("within TTL refetched, calls=%d", calls)
	}
	if got := c.Get(ctx, Options{Docker: true, HideStopped: true}); len(got) != 1 || calls != 2 {
		t.Errorf("per-options: %+v calls=%d", got, calls)
	}
	now = now.Add(2 * time.Second)
	fail = true
	if got := c.Get(ctx, o); calls != 3 || !reflect.DeepEqual(got, wantDocker()) {
		t.Errorf("last-good fallback: %+v calls=%d", got, calls)
	}
	c.Get(ctx, o)
	if calls != 3 {
		t.Errorf("failure not cached for TTL, calls=%d", calls)
	}
	if got := c.Get(ctx, Options{Docker: true, DockerHost: "other"}); got != nil {
		t.Errorf("no last good should be nil, got %+v", got)
	}
}

func TestCacheSourcesIndependent(t *testing.T) {
	dockerFails := true
	c := &Cache{
		docker: func(context.Context, string) ([]App, error) {
			if dockerFails {
				return nil, errors.New("boom")
			}
			return []App{{"D", "http://d", "docker", true}}, nil
		},
		k8s: func(context.Context) ([]App, error) { return []App{{"K", "http://k", "kubernetes", true}}, nil },
	}
	got := c.Get(context.Background(), Options{Docker: true, Kubernetes: true})
	if len(got) != 1 || got[0].Name != "K" {
		t.Errorf("docker failing should keep k8s: %+v", got)
	}
}

func TestCacheServesStaleDuringFetch(t *testing.T) {
	now := time.Unix(1000, 0)
	block, started := make(chan struct{}), make(chan struct{})
	calls := 0
	c := &Cache{
		now: func() time.Time { return now },
		docker: func(context.Context, string) ([]App, error) {
			calls++
			if calls == 2 {
				close(started)
				<-block
			}
			return wantDocker(), nil
		},
	}
	o, ctx := Options{Docker: true}, context.Background()
	c.Get(ctx, o)
	now = now.Add(time.Minute)
	done := make(chan struct{})
	go func() { c.Get(ctx, o); close(done) }()
	<-started
	if got := c.Get(ctx, o); !reflect.DeepEqual(got, wantDocker()) {
		t.Errorf("stale entry not served during fetch: %+v", got)
	}
	close(block)
	<-done
	if calls != 2 {
		t.Errorf("calls=%d", calls)
	}
}
