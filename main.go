package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // zone data for TZ in a scratch image

	"github.com/pawelmalak/flame/store"
	"github.com/pawelmalak/flame/web"
)

var version = "dev"

func main() {
	port := getenv("PORT", "5005")
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(port))
	}
	if err := run(port); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func getenv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// healthcheck lets HEALTHCHECK work in an image that has no curl.
func healthcheck(port string) int {
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// envOrFile reads X_FILE if set (it wins), else X.
func envOrFile(name string) (string, error) {
	if p := os.Getenv(name + "_FILE"); p != "" {
		b, err := os.ReadFile(p)
		return strings.TrimRight(string(b), "\r\n"), err
	}
	return os.Getenv(name), nil
}

// loadSecret returns the cookie signing key from SECRET(_FILE) or a generated dir/.secret.
func loadSecret(dir string) ([]byte, error) {
	if s, err := envOrFile("SECRET"); err != nil || s != "" {
		return []byte(s), err
	}
	p := filepath.Join(dir, ".secret")
	if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
		return b, nil
	}
	k := make([]byte, 32)
	rand.Read(k)
	hexKey := []byte(hex.EncodeToString(k))
	return hexKey, os.WriteFile(p, hexKey, 0o600)
}

// parseProxies reads comma-separated CIDRs or bare IPs.
func parseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, e := range strings.Split(s, ",") {
		if e = strings.TrimSpace(e); e == "" {
			continue
		}
		p, err := netip.ParsePrefix(e)
		if err != nil {
			a, aerr := netip.ParseAddr(e)
			if aerr != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: invalid entry %q", e)
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p)
	}
	return out, nil
}

func run(port string) error {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	dir := getenv("DATA_DIR", "./data")

	_, jsonErr := os.Stat(filepath.Join(dir, "flame.json"))
	if _, err := os.Stat(filepath.Join(dir, "db.sqlite")); errors.Is(jsonErr, os.ErrNotExist) && err == nil {
		slog.Warn("Flame 2 data found (db.sqlite) but no flame.json; starting empty. Convert it once with: docker run --rm -v <your-data-volume>:/app/data pawelmalak/flame:migrate -force")
	}

	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	password, err := envOrFile("PASSWORD")
	if err != nil {
		return err
	}
	if password == "" {
		slog.Warn("PASSWORD is not set: the page is read-only and login is disabled")
	}
	secret, err := loadSecret(dir)
	if err != nil {
		return err
	}
	proxies, err := parseProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return err
	}
	app, err := web.New(st, web.Config{Dir: dir, Password: password, Secret: secret, LoginDelay: 300 * time.Millisecond, Version: version, TrustedProxies: proxies})
	if err != nil {
		return err
	}
	defer app.Close()

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(sctx)
	}()
	slog.Info("flame listening", "version", version, "addr", srv.Addr, "data", dir)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
