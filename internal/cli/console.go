package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/console"
	"github.com/vanducng/miu-cr/internal/console/ui"
	"github.com/vanducng/miu-cr/internal/engine/agent"
	"github.com/vanducng/miu-cr/internal/serve"
	"github.com/vanducng/miu-cr/internal/store"
)

type consoleSecrets struct {
	key          []byte
	password     []byte
	clientID     string
	clientSecret string
}

// hostConsoleSecrets reads the console's secrets from the environment when
// host.console is on, or returns nil. A missing secret stops the process
// before it opens the store. Values are never logged.
func hostConsoleSecrets(cfg config.HostConfig) (*consoleSecrets, error) {
	c := cfg.Host.Console
	if !c.On() {
		return nil, nil
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv(config.ConsoleSessionKeyEnv)))
	if err != nil || len(key) < 32 {
		return nil, &CLIError{Code: "serve.console_secret_required", Message: config.ConsoleSessionKeyEnv + " must be the base64 of at least 32 random bytes when host.console is on", Exit: 2}
	}
	s := &consoleSecrets{key: key}
	if c.PasswordOn() {
		pw := strings.TrimSpace(os.Getenv(config.ConsolePasswordEnv))
		if len(pw) < 16 {
			return nil, &CLIError{Code: "serve.console_secret_required", Message: config.ConsolePasswordEnv + " must hold at least 16 characters when host.console.password is on", Exit: 2}
		}
		s.password = []byte(pw)
	}
	if c.GitHubOn() {
		s.clientID = strings.TrimSpace(os.Getenv(config.ConsoleGithubClientIDEnv))
		s.clientSecret = strings.TrimSpace(os.Getenv(config.ConsoleGithubClientSecretEnv))
		if s.clientID == "" || s.clientSecret == "" {
			return nil, &CLIError{Code: "serve.console_secret_required", Message: config.ConsoleGithubClientIDEnv + " and " + config.ConsoleGithubClientSecretEnv + " are required when host.console.github is on", Exit: 2}
		}
	}
	return s, nil
}

// newHostConsole builds the console. appToken reads org and team membership
// with the default GitHub account; nil leaves only the console_users rows.
func newHostConsole(cfg config.HostConfig, st any, secrets *consoleSecrets, appToken serve.HostTokenSource, providers console.Providers, log *slog.Logger) (*console.Console, error) {
	cs, ok := st.(store.ConsoleStore)
	if !ok {
		return nil, &CLIError{Code: "serve.host_store_invalid", Message: "host store does not implement the console tables; host.console needs Postgres", Exit: 1}
	}
	var auditTTL time.Duration
	if v := cfg.Host.Retention.ConsoleAuditTTL; v != "" {
		auditTTL, _ = time.ParseDuration(v)
	}
	app, ok := ui.Files()
	if !ok && log != nil {
		log.Warn("console: this build carries no console app; /console serves only the API (build with -tags embedui)")
	}
	var gh *console.GitHubSignIn
	if cfg.Host.Console.GitHubOn() {
		gh = &console.GitHubSignIn{ClientID: secrets.clientID, ClientSecret: secrets.clientSecret}
		if appToken != nil {
			gh.AppToken = appToken.Token
		}
	}
	con, err := console.New(console.Options{Config: cfg.Host.Console, Store: cs, Key: secrets.key, Password: secrets.password, App: app, AuditRetention: auditTTL, GitHub: gh, Providers: providers, Log: log})
	if err != nil {
		return nil, &CLIError{Code: "serve.host_invalid", Message: err.Error(), Exit: 2}
	}
	return con, nil
}

// consoleProviders connects the provider accounts page to the router's stores
// and reads the host config fresh, so an edited file shows without a restart.
func consoleProviders(router *providerRouter, hostPath string) console.Providers {
	p := console.Providers{Config: func() ([]console.ConfigProvider, error) {
		cfg, err := config.LoadHost(hostPath)
		if err != nil {
			return nil, err
		}
		return configProvidersInUse(cfg)
	}}
	if router == nil {
		return p
	}
	p.Accounts, p.Limits = router.accounts, router.limits
	p.Test = func(ctx context.Context, a store.ProviderAccount, key string) error {
		err := testProviderAccount(ctx, a, key)
		if agent.ProviderRefused(err) {
			router.report(a.LimitKey(), err)
		}
		return err
	}
	return p
}

func configProvidersInUse(cfg config.HostConfig) ([]console.ConfigProvider, error) {
	repos := map[string]int{}
	for _, repo := range cfg.Repos {
		if repo.Enabled == nil || *repo.Enabled {
			repos[hostProviderName(cfg, repo)]++
		}
	}
	out := make([]console.ConfigProvider, 0, len(repos))
	for _, name := range slices.Sorted(maps.Keys(repos)) {
		p, err := hostProvider(cfg, name)
		if err != nil {
			return nil, err
		}
		kind := p.Kind
		if kind == "" {
			kind = config.KindAnthropic
		}
		out = append(out, console.ConfigProvider{Name: name, Kind: string(kind), BaseURL: p.BaseURL, Model: p.Model, Repos: repos[name]})
	}
	return out, nil
}

// consoleRuntimeError is a console listener failure (bind, listenConsole).
// It is not invalid host config, a missing console secret, or a host-runner failure.
func consoleRuntimeError(err error) error {
	if err == nil {
		return nil
	}
	return &CLIError{Code: "serve.console_failed", Message: config.RedactString(err.Error()), Exit: 1}
}

// hostRunnerRuntimeError is a serve.RunHost failure: stop timeout, store, or
// poller. It is not a console listener failure and not invalid host config.
func hostRunnerRuntimeError(err error) error {
	if err == nil {
		return nil
	}
	return &CLIError{Code: "serve.host_failed", Message: config.RedactString(err.Error()), Exit: 1}
}

func consoleAddr(cfg config.HostConfig) string {
	if a := strings.TrimSpace(cfg.Host.Addr); a != "" {
		return a
	}
	return ":8080"
}

// listenConsole serves the admin console on addr until ctx ends. GET / redirects
// to /console/.
func listenConsole(ctx context.Context, addr string, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           consoleRoot(h),
		ReadHeaderTimeout: 10 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	if log != nil {
		log.Info("console listening", "addr", addr)
	}
	select {
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
		err := <-errc
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func consoleRoot(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/console/", http.StatusFound)
			return
		}
		h.ServeHTTP(w, r)
	})
}
