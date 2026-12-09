package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// dockerEndpoint resolves a host string to an HTTP base URL and, for unix
// sockets, the socket path. "" or any host containing "localhost" means the
// local daemon (DOCKER_HOST, else the default socket), as in Flame 2.
func dockerEndpoint(host string) (base, socket string) {
	if host == "" || strings.Contains(host, "localhost") {
		if host = os.Getenv("DOCKER_HOST"); host == "" {
			host = "unix:///var/run/docker.sock"
		}
	}
	switch {
	case strings.HasPrefix(host, "unix://"):
		return "http://docker", strings.TrimPrefix(host, "unix://")
	case strings.HasPrefix(host, "tcp://"):
		return "http://" + strings.TrimPrefix(host, "tcp://"), ""
	case strings.HasPrefix(host, "http://"), strings.HasPrefix(host, "https://"):
		return host, ""
	}
	return "http://" + host, ""
}

// Docker lists containers labelled flame.type and turns them into apps.
func Docker(ctx context.Context, host string) ([]App, error) {
	base, socket := dockerEndpoint(host)
	client := &http.Client{Timeout: 2 * time.Second}
	if socket != "" {
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}, DisableKeepAlives: true}
	}
	return dockerApps(ctx, client, base)
}

func dockerApps(ctx context.Context, client *http.Client, base string) ([]App, error) {
	q := url.Values{"all": {"true"}, "filters": {`{"label":["flame.type"]}`}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/containers/json?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker API: %s", resp.Status)
	}
	var containers []struct {
		State  string
		Labels map[string]string
	}
	if err := json.NewDecoder(resp.Body).Decode(&containers); err != nil {
		return nil, err
	}
	var apps []App
	for _, c := range containers {
		apps = append(apps, appsFromLabels(c.Labels, c.State == "running")...)
	}
	return apps, nil
}
