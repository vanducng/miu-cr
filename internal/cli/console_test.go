package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/console"
	"github.com/vanducng/miu-cr/internal/serve"
	"github.com/vanducng/miu-cr/internal/store"
)

func TestHostConsoleGitHubNeedsItsClient(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	t.Setenv(config.ConsoleSessionKeyEnv, key)
	cfg := consoleHostConfig(false)
	on := true
	cfg.Host.Console.GitHub = &on
	for _, tc := range []struct{ id, secret string }{{"", ""}, {"cid", ""}, {"", "csecret"}} {
		t.Setenv(config.ConsoleGithubClientIDEnv, tc.id)
		t.Setenv(config.ConsoleGithubClientSecretEnv, tc.secret)
		if _, err := hostConsoleSecrets(cfg); err == nil || strings.Contains(err.Error(), "csecret") {
			t.Fatalf("id %q secret %q: err = %v", tc.id, tc.secret, err)
		}
	}
	t.Setenv(config.ConsoleGithubClientIDEnv, "cid")
	t.Setenv(config.ConsoleGithubClientSecretEnv, "csecret")
	got, err := hostConsoleSecrets(cfg)
	if err != nil || got.clientID != "cid" || got.clientSecret != "csecret" {
		t.Fatalf("got %v err %v", got != nil, err)
	}
}

func consoleHostConfig(password bool) config.HostConfig {
	on := true
	c := config.HostConsole{Enabled: &on, Environment: "staging", PublicURL: "https://code-review.example.com"}
	if password {
		c.Password = &on
	}
	return config.HostConfig{Host: config.HostRuntime{Console: c}}
}

func TestHostConsoleSecretsAreCheckedBeforeTheStoreOpens(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	for name, tc := range map[string]struct {
		key, password string
		withPassword  bool
		off           bool
		wantErr       string
		wantNil       bool
	}{
		"ok":                    {key: key},
		"ok with the password":  {key: key, password: strings.Repeat("p", 16), withPassword: true},
		"off":                   {off: true, wantNil: true},
		"no key":                {wantErr: config.ConsoleSessionKeyEnv},
		"key not base64":        {key: "not base64!", wantErr: config.ConsoleSessionKeyEnv},
		"short key":             {key: base64.StdEncoding.EncodeToString([]byte("short")), wantErr: config.ConsoleSessionKeyEnv},
		"short password":        {key: key, password: "short", withPassword: true, wantErr: config.ConsolePasswordEnv},
		"password not required": {key: key},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(config.ConsoleSessionKeyEnv, tc.key)
			t.Setenv(config.ConsolePasswordEnv, tc.password)
			cfg := consoleHostConfig(tc.withPassword)
			if tc.off {
				off := false
				cfg.Host.Console.Enabled = &off
			}
			got, err := hostConsoleSecrets(cfg)
			if tc.wantErr != "" {
				var ce *CLIError
				if err == nil || !asCLIError(err, &ce) || ce.Code != "serve.console_secret_required" || ce.Exit != 2 || ce.Code == "serve.secret_required" || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want serve.console_secret_required exit 2 naming %s", err, tc.wantErr)
				}
				if strings.Contains(err.Error(), tc.key) && tc.key != "" || tc.password != "" && strings.Contains(err.Error(), tc.password) {
					t.Fatal("the error carries a secret value")
				}
				return
			}
			if err != nil || (got == nil) != tc.wantNil {
				t.Fatalf("got %v err %v", got, err)
			}
			if got != nil && tc.withPassword != (got.password != nil) {
				t.Fatalf("password read = %v", got.password != nil)
			}
		})
	}
}

func TestHostConsoleNeedsAConsoleStore(t *testing.T) {
	_, err := newHostConsole(consoleHostConfig(false), struct{}{}, &consoleSecrets{key: []byte(strings.Repeat("k", 32))}, nil, console.Providers{}, nil)
	if err == nil || !strings.Contains(err.Error(), "Postgres") {
		t.Fatalf("err = %v", err)
	}
}

// pruneOnlyStore records the audit cutoff the console prunes at.
type pruneOnlyStore struct {
	store.ConsoleStore
	auditBefore time.Time
}

func (p *pruneOnlyStore) PruneConsole(_ context.Context, auditBefore, _ time.Time) error {
	p.auditBefore = auditBefore
	return nil
}

func TestConsoleRuntimeErrorIsNotInvalidHostConfig(t *testing.T) {
	bind := errors.New("listen tcp 127.0.0.1:8080: bind: address already in use")
	got := consoleRuntimeError(bind)
	var ce *CLIError
	if !asCLIError(got, &ce) || ce.Code != "serve.console_failed" || ce.Exit != 1 {
		t.Fatalf("%v: %+v", bind, got)
	}
	if ce.Code == "serve.host_invalid" || ce.Code == "serve.host_failed" || ce.Code == "serve.secret_required" || ce.Code == "serve.console_secret_required" {
		t.Fatalf("listener failure collapsed: %+v", ce)
	}
	if !strings.Contains(ce.Message, bind.Error()) {
		t.Fatalf("message = %q, want %q", ce.Message, bind.Error())
	}
	if consoleRuntimeError(nil) != nil {
		t.Fatal("nil error")
	}
}

func TestHostRunnerErrorIsNotConsoleFailed(t *testing.T) {
	storeErr := errors.New("store: poller query failed")
	for _, err := range []error{serve.ErrHostRunnerStopTimeout, storeErr} {
		got := hostRunnerRuntimeError(err)
		var ce *CLIError
		if !asCLIError(got, &ce) || ce.Exit != 1 {
			t.Fatalf("%v: %+v", err, got)
		}
		switch ce.Code {
		case "serve.host_failed":
		case "serve.console_failed", "serve.host_invalid", "serve.secret_required", "serve.console_secret_required":
			t.Fatalf("host-runner error pinned as %s", ce.Code)
		default:
			t.Fatalf("host-runner error code = %s, want serve.host_failed", ce.Code)
		}
		if !strings.Contains(ce.Message, err.Error()) {
			t.Fatalf("message = %q, want %q", ce.Message, err.Error())
		}
	}
	if hostRunnerRuntimeError(nil) != nil {
		t.Fatal("nil error")
	}
}

func TestListenConsoleRedirectsRootAndServesTheAPI(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if consoleAddr(config.HostConfig{}) != ":8080" {
		t.Fatalf("default addr = %q", consoleAddr(config.HostConfig{}))
	}
	cfg := config.HostConfig{Host: config.HostRuntime{Addr: " " + addr + " "}}
	if got := consoleAddr(cfg); got != addr {
		t.Fatalf("consoleAddr = %q, want %q", got, addr)
	}
	on := true
	con, err := console.New(console.Options{
		Config: config.HostConsole{Enabled: &on, Environment: "local", PublicURL: "http://127.0.0.1"},
		Store:  &pruneOnlyStore{},
		Key:    []byte(strings.Repeat("k", 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- listenConsole(ctx, consoleAddr(cfg), con.Handler(), slog.New(slog.DiscardHandler))
	}()

	client := &http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	base := "http://" + addr
	var root *http.Response
	deadline := time.Now().Add(2 * time.Second)
	for {
		root, err = client.Get(base + "/")
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer root.Body.Close()
	if root.StatusCode != http.StatusFound || root.Header.Get("Location") != "/console/" {
		t.Fatalf("GET / = %d location %q", root.StatusCode, root.Header.Get("Location"))
	}
	api, err := client.Get(base + "/console/api/sign-in-options")
	if err != nil {
		t.Fatal(err)
	}
	defer api.Body.Close()
	body, err := io.ReadAll(api.Body)
	if err != nil {
		t.Fatal(err)
	}
	if api.StatusCode != http.StatusOK || !strings.Contains(string(body), `"environment":"local"`) {
		t.Fatalf("sign-in options = %d %s", api.StatusCode, body)
	}

	cancel()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("listenConsole did not return after cancel")
	}
}

func TestHostConsoleKeepsAuditRowsForTheConfiguredTTL(t *testing.T) {
	for name, tc := range map[string]struct {
		ttl  string
		want time.Duration
	}{"set": {"720h", 720 * time.Hour}, "unset": {"", console.DefaultAuditRetention}} {
		cfg := consoleHostConfig(false)
		cfg.Host.Retention.ConsoleAuditTTL = tc.ttl
		st := &pruneOnlyStore{}
		con, err := newHostConsole(cfg, st, &consoleSecrets{key: []byte(strings.Repeat("k", 32))}, nil, console.Providers{}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		before := time.Now()
		con.PruneEvery(ctx, time.Hour)
		after := time.Now()
		if st.auditBefore.Before(before.Add(-tc.want)) || st.auditBefore.After(after.Add(-tc.want)) {
			t.Errorf("%s: pruned before %v, want %v ago", name, st.auditBefore, tc.want)
		}
	}
}
