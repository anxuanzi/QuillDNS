package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/anxuanzi/QuillDNS/internal/auth"
	"github.com/anxuanzi/QuillDNS/internal/buildinfo"
	"github.com/anxuanzi/QuillDNS/internal/config"
	"github.com/anxuanzi/QuillDNS/internal/dnsserver"
	"github.com/anxuanzi/QuillDNS/internal/httpapi"
	"github.com/anxuanzi/QuillDNS/internal/observability"
	"github.com/anxuanzi/QuillDNS/internal/records"
	"github.com/anxuanzi/QuillDNS/internal/settings"
	"github.com/anxuanzi/QuillDNS/webassets"
	"github.com/miekg/dns"
)

func main() {
	cfg, err := config.Parse(os.Args[1:], os.LookupEnv)
	if err != nil {
		slog.Error("invalid QuillDNS configuration", "error", err)
		os.Exit(2)
	}
	if cfg.ShowVersion {
		fmt.Println("quilldns " + buildinfo.Version)
		return
	}
	if cfg.HealthcheckURL != "" {
		os.Exit(healthcheck(cfg.HealthcheckURL))
	}
	data, listen, dnsListen, upstream, allowed := cfg.DataPath, cfg.HTTPListen, cfg.DNSListen, cfg.Upstreams, cfg.AllowNetworks

	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		slog.Error("invalid management listener", "error", err)
		os.Exit(1)
	}
	password := os.Getenv("QUILLDNS_PASSWORD")
	oidcSettings := auth.Config{
		Issuer:        os.Getenv("QUILLDNS_OIDC_ISSUER"),
		ClientID:      os.Getenv("QUILLDNS_OIDC_CLIENT_ID"),
		ClientSecret:  os.Getenv("QUILLDNS_OIDC_CLIENT_SECRET"),
		PublicURL:     os.Getenv("QUILLDNS_PUBLIC_URL"),
		AllowedEmails: strings.Split(os.Getenv("QUILLDNS_OIDC_ALLOWED_EMAILS"), ","),
	}
	oidcEnabled := oidcSettings.Issuer != "" || oidcSettings.ClientID != "" || oidcSettings.ClientSecret != "" || oidcSettings.PublicURL != ""
	if oidcEnabled && password != "" {
		slog.Error("set either QUILLDNS_PASSWORD or the OIDC settings, not both")
		os.Exit(1)
	}
	authMode := "none"
	switch {
	case oidcEnabled:
		authMode = "oidc"
	case password != "":
		authMode = "password"
	}
	if authMode == "none" && host != "localhost" && host != "127.0.0.1" && host != "::1" {
		slog.Warn("management UI is reachable without sign-in; set QUILLDNS_PASSWORD to require one", "http", listen)
	}
	store, err := records.Open(data)
	if err != nil {
		slog.Error("open records", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	resolverSettings, err := settings.Open(data)
	if err != nil {
		slog.Error("open settings", "error", err)
		os.Exit(1)
	}
	defer resolverSettings.Close()
	// A query-log retention saved from the console outlives restarts and takes
	// precedence over the flags and environment the process was started with.
	startupRetention := settings.LogRetention{Days: cfg.LogRetentionDays, MaxRows: cfg.LogMaxRows}
	retention := startupRetention
	if saved, found, err := resolverSettings.LogRetention(); err != nil {
		slog.Error("read saved log retention", "error", err)
		os.Exit(1)
	} else if found {
		retention = saved
	}
	logsPath := filepath.Join(filepath.Dir(data), "queries.sqlite")
	telemetry, err := observability.Open(logsPath, 2000, retention.Days, retention.MaxRows)
	if err != nil {
		slog.Error("open telemetry", "error", err)
		os.Exit(1)
	}
	addresses, err := resolverSettings.Upstreams(strings.Split(upstream, ","))
	if err != nil {
		slog.Error("invalid persisted upstream configuration", "error", err)
		os.Exit(1)
	}
	server := dnsserver.New(store, telemetry, addresses)
	if err = server.SetUpstreams(addresses); err != nil {
		slog.Error("invalid resolver upstreams", "error", err)
		os.Exit(1)
	}
	if err := server.SetAllowedNetworks(allowed); err != nil {
		slog.Error("invalid client access policy", "error", err)
		os.Exit(1)
	}
	muxDNS := dns.NewServeMux()
	muxDNS.Handle(".", server)
	udp := &dns.Server{Addr: dnsListen, Net: "udp", Handler: muxDNS}
	tcp := &dns.Server{Addr: dnsListen, Net: "tcp", Handler: muxDNS}
	errch := make(chan error, 3)
	go func() { errch <- udp.ListenAndServe() }()
	go func() { errch <- tcp.ListenAndServe() }()

	networks := strings.Split(allowed, ",")
	for i := range networks {
		networks[i] = strings.TrimSpace(networks[i])
	}
	api := (&httpapi.API{Records: store, DNS: server, Telemetry: telemetry, Settings: resolverSettings, Runtime: httpapi.Runtime{
		DNSListen: dnsListen, HTTPListen: listen, AllowNetworks: networks, DataPath: data, AuthMode: authMode,
		LogRetention: startupRetention,
	}}).Handler()
	// authenticator guards the whole management plane when sign-in is on.
	var authenticator interface {
		Routes(*http.ServeMux)
		Guard(http.Handler) http.Handler
	}
	switch authMode {
	case "oidc":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		authenticator, err = auth.New(ctx, oidcSettings)
		cancel()
		if err != nil {
			slog.Error("initialize OIDC", "error", err)
			os.Exit(1)
		}
	case "password":
		if authenticator, err = auth.NewPassword(password); err != nil {
			slog.Error("initialize password sign-in", "error", err)
			os.Exit(1)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("GET /metrics", api)
	mux.Handle("/", webassets.Handler())
	if authMode != "password" {
		// /login is the password form; with no password there is nothing to
		// sign in to there, so it leads into the console (OIDC signs in first).
		mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
		})
	}
	var handler http.Handler = mux
	if authenticator != nil {
		authenticator.Routes(mux)
		handler = authenticator.Guard(mux)
	} else {
		mux.HandleFunc("GET /api/v1/session", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(`{"mode":"disabled","authenticated":false}`))
		})
	}
	httpServer := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 1 << 20}
	go func() { errch <- httpServer.ListenAndServe() }()
	slog.Info("QuillDNS started", "dns", dnsListen, "http", listen, "allowed_networks", allowed, "auth", authMode)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	select {
	case <-ctx.Done():
	case err := <-errch:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server stopped", "error", err)
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdown)
	_ = udp.Shutdown()
	_ = tcp.Shutdown()
	if err := telemetry.Close(shutdown); err != nil {
		slog.Warn("log flush incomplete", "error", err)
	}
}

// healthcheck probes the management health endpoint once and reports success
// through the exit code, so container runtimes without a shell can still run
// Docker-style health checks against the static binary.
func healthcheck(url string) int {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		slog.Error("healthcheck failed", "url", url, "error", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		slog.Error("healthcheck failed", "url", url, "status", resp.StatusCode)
		return 1
	}
	return 0
}
