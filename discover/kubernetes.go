package discover

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const saDir = "/var/run/secrets/kubernetes.io/serviceaccount/"

// Kubernetes lists ingresses cluster-wide using the in-cluster service account.
func Kubernetes(ctx context.Context) ([]App, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, fmt.Errorf("not running in a Kubernetes cluster")
	}
	ca, err := os.ReadFile(saDir + "ca.crt")
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("invalid CA certificate")
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, DisableKeepAlives: true}}
	return k8sApps(ctx, "https://"+net.JoinHostPort(host, port), client, saDir+"token")
}

func k8sApps(ctx context.Context, base string, client *http.Client, tokenPath string) ([]App, error) {
	token, err := os.ReadFile(tokenPath) // re-read each call: tokens rotate
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/apis/networking.k8s.io/v1/ingresses", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kubernetes API: %s", resp.Status)
	}
	var list struct {
		Items []struct {
			Metadata struct{ Annotations map[string]string }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	var apps []App
	for _, it := range list.Items {
		a := it.Metadata.Annotations
		name, hasName := a["flame.pawelmalak/name"]
		url, hasURL := a["flame.pawelmalak/url"]
		if hasName && hasURL && strings.HasPrefix(a["flame.pawelmalak/type"], "app") {
			icon := a["flame.pawelmalak/icon"]
			if icon == "" {
				icon = "kubernetes"
			}
			apps = append(apps, App{Name: name, URL: url, Icon: icon, Running: true})
		}
	}
	return apps, nil
}
