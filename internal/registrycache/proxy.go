package registrycache

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"time"
)

var pullPath = regexp.MustCompile(`^/v2/(?:[a-z0-9][a-z0-9_.-]*/)+(?:blobs|manifests)/[A-Za-z0-9_][A-Za-z0-9_.:+-]*$`)

// Serve exposes only pulls, not the shared registry's catalog.
func Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	registry := exec.CommandContext(ctx, "registry", "serve", "/etc/docker/registry/config.yml")
	registry.Stdout, registry.Stderr = os.Stdout, os.Stderr
	if err := registry.Start(); err != nil {
		return err
	}
	failed := make(chan error, 2)
	go func() { failed <- fmt.Errorf("registry exited: %v", registry.Wait()) }()

	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: Registry})
	srv := &http.Server{
		Addr:              ":" + ProxyPort,
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
				(r.URL.Path != "/v2/" && !pullPath.MatchString(r.URL.Path)) {
				http.NotFound(w, r)
				return
			}
			r.URL.RawPath = ""
			r.Header.Del("Authorization")
			proxy.ServeHTTP(w, r)
		}),
	}
	go func() { failed <- srv.ListenAndServe() }()
	defer func() { _ = srv.Close() }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve cache: %w", err)
	case <-ctx.Done():
		return nil
	}
}
