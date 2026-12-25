// Package console serves the admin console under /console on the api role:
// sign-in, sessions, roles and the audit log as a JSON API, and the console
// app that reads it.
package console

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

// DefaultAuditRetention is how long admin actions are kept when
// host.retention.console_audit_ttl is unset.
const DefaultAuditRetention = 400 * 24 * time.Hour

const (
	minKeyBytes      = 32
	minPasswordBytes = 16
	auditPageSize    = 200
	failsPerSource   = 10
	failsTotal       = 50
	failWindow       = 10 * time.Minute
)

// Options builds a Console. Key and Password are secrets read by the caller
// from the environment; Password is nil when the password sign-in is off.
type Options struct {
	Config   config.HostConsole
	Store    store.ConsoleStore
	Key      []byte
	Password []byte
	// App holds the built console app (index.html and assets/); nil serves a
	// page saying this build has none.
	App fs.FS
	// AuditRetention is how long audit rows are kept; zero means the default.
	AuditRetention time.Duration
	// GitHub is the GitHub sign-in; nil unless host.console.github is on.
	GitHub *GitHubSignIn
	// Providers backs the provider accounts page.
	Providers Providers
	Log       *slog.Logger
	Now       func() time.Time
}

// Console is the /console handler.
type Console struct {
	cfg      config.HostConsole
	store    store.ConsoleStore
	key      []byte
	password [32]byte
	pwOn     bool
	pwUser   string
	pwRole   string
	origin   string
	secure   bool
	started  time.Time
	log      *slog.Logger
	now      func() time.Time
	app      fs.FS
	limiter  *failLimiter
	auditTTL time.Duration
	gh       *GitHubSignIn

	providers Providers
	// ghLimiter bounds GitHub callbacks that do not sign anyone in, so a
	// stranger cannot fill the audit log or spend GitHub calls.
	ghLimiter *failLimiter
}

// New checks the options and returns the console.
func New(o Options) (*Console, error) {
	if !o.Config.On() {
		return nil, errors.New("console: host.console is off")
	}
	if o.Store == nil {
		return nil, errors.New("console: a console store is required")
	}
	if len(o.Key) < minKeyBytes {
		return nil, errors.New("console: " + config.ConsoleSessionKeyEnv + " must hold at least 32 bytes")
	}
	u, err := url.Parse(o.Config.PublicURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("console: host.console.public_url is not an origin")
	}
	c := &Console{
		cfg: o.Config, store: o.Store, key: o.Key, log: o.Log, now: o.Now, app: o.App, providers: o.Providers,
		origin: u.Scheme + "://" + u.Host, secure: u.Scheme == "https",
		limiter: newFailLimiter(failsPerSource, failsTotal, failWindow), auditTTL: o.AuditRetention,
		ghLimiter: newFailLimiter(failsPerSource, failsTotal, failWindow),
	}
	if c.auditTTL <= 0 {
		c.auditTTL = DefaultAuditRetention
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.now == nil {
		c.now = time.Now
	}
	c.started = c.now()
	if o.Config.PasswordOn() {
		if len(o.Password) < minPasswordBytes {
			return nil, errors.New("console: " + config.ConsolePasswordEnv + " must hold at least 16 characters when host.console.password is on")
		}
		c.pwOn = true
		c.password = sha256.Sum256(o.Password)
		c.pwUser = config.RoleFor(o.Config.PasswordUser, "agent-check")
		c.pwRole = config.RoleFor(o.Config.PasswordRole, config.ConsoleRoleMember)
	}
	if o.Config.GitHubOn() {
		if o.GitHub == nil || o.GitHub.ClientID == "" || o.GitHub.ClientSecret == "" {
			return nil, errors.New("console: " + config.ConsoleGithubClientIDEnv + " and " + config.ConsoleGithubClientSecretEnv + " are required when host.console.github is on")
		}
		gh := *o.GitHub
		if gh.WebBase == "" {
			gh.WebBase = defaultGitHubWeb
		}
		if gh.APIBase == "" {
			gh.APIBase = defaultGitHubAPI
		}
		if gh.HTTP == nil {
			gh.HTTP = &http.Client{Timeout: githubCallTimeout}
		}
		c.gh = &gh
	}
	return c, nil
}

// PruneEvery deletes audit rows past the audit retention and sessions a day past
// their expiry, at start and then every interval, until ctx ends.
func (c *Console) PruneEvery(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		now := c.now().UTC()
		if err := c.store.PruneConsole(ctx, now.Add(-c.auditTTL), now.Add(-24*time.Hour)); err != nil && ctx.Err() == nil {
			c.log.Warn("console: prune failed", "error", config.RedactString(err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// viewer is who is signed in on a request.
type viewer struct {
	session store.ConsoleSession
	token   string
}

func (v viewer) can(role string) bool { return rank(v.session.Role) >= rank(role) }

func rank(role string) int {
	switch role {
	case config.ConsoleRoleAdmin:
		return 3
	case config.ConsoleRoleOperator:
		return 2
	case config.ConsoleRoleMember:
		return 1
	}
	return 0
}

// Handler serves /console and everything below it.
func (c *Console) Handler() http.Handler {
	mux := http.NewServeMux()
	c.routeAPI(mux)
	mux.HandleFunc("GET /console/sign-in/github", c.githubStart)
	mux.HandleFunc("GET "+callbackPath, c.githubCallback)
	mux.HandleFunc("GET /console/assets/", c.asset)
	mux.HandleFunc("GET /console", c.index)
	mux.HandleFunc("GET /console/", c.index)
	mux.HandleFunc("/console/", c.other)
	return c.headers(mux)
}

// csp is the console's Content-Security-Policy. A nonce lets the app's own
// runtime style tags (the scroll lock of its menus and drawer) through.
func csp(nonce string) string {
	style := "style-src 'self'"
	if nonce != "" {
		style += " 'nonce-" + nonce + "'"
	}
	return "default-src 'none'; script-src 'self'; " + style + "; img-src 'self' data:; font-src 'self'; connect-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'"
}

func (c *Console) headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp(""))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-store")
		if c.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if r.Method == http.MethodPost && !c.sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross_origin", "Cross-origin request refused.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses a POST whose Origin (or, without one, Referer) is not the
// console's own origin. Browsers send Origin on every POST.
func (c *Console) sameOrigin(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return o == c.origin
	}
	ref, err := url.Parse(r.Header.Get("Referer"))
	return err == nil && ref.Scheme+"://"+ref.Host == c.origin
}

// source is the client address the sign-in limiter counts: the entry
// host.console.trusted_proxy_hops from the right of X-Forwarded-For, or the
// connection's address when there are no trusted proxies or too few entries.
func (c *Console) source(r *http.Request) string {
	if hops := c.cfg.TrustedProxyHops; hops > 0 {
		var chain []string
		for _, v := range r.Header.Values("X-Forwarded-For") {
			for _, e := range strings.Split(v, ",") {
				chain = append(chain, strings.TrimSpace(e))
			}
		}
		if len(chain) >= hops && chain[len(chain)-hops] != "" {
			return chain[len(chain)-hops]
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

type handler func(http.ResponseWriter, *http.Request, viewer)

func (c *Console) viewer(r *http.Request) (viewer, bool) {
	cookie, err := r.Cookie(c.cookieName())
	if err != nil {
		return viewer{}, false
	}
	token, ok := c.verify(cookie.Value)
	if !ok {
		return viewer{}, false
	}
	s, ok, err := c.store.ConsoleSessionByHash(r.Context(), tokenHash(token), c.now().UTC())
	if err != nil {
		c.log.Warn("console: session lookup failed", "error", config.RedactString(err.Error()))
		return viewer{}, false
	}
	return viewer{session: s, token: token}, ok
}

// startSession creates the session row, records the sign-in and only then
// sets the cookie: a sign-in the audit log cannot record is revoked and
// refused.
func (c *Console) startSession(ctx context.Context, w http.ResponseWriter, subject, login, role, method string) error {
	now := c.now().UTC()
	token := randomToken()
	s := store.ConsoleSession{TokenHash: tokenHash(token), Subject: subject, Login: login, Role: role, Method: method, CSRF: randomToken(), CreatedAt: now, ExpiresAt: now.Add(SessionTTL)}
	if err := c.store.CreateConsoleSession(ctx, s); err != nil {
		return err
	}
	if err := c.audit(ctx, store.ConsoleAuditEntry{Actor: subject, Login: login, Action: "console.sign_in", Method: method, Result: "done"}); err != nil {
		if rerr := c.store.RevokeConsoleSession(ctx, s.TokenHash, c.now().UTC()); rerr != nil {
			c.log.Error("console: revoke after a failed audit write failed", "error", config.RedactString(rerr.Error()))
		}
		return err
	}
	c.setSessionCookie(w, token, s.ExpiresAt)
	return nil
}

func (c *Console) audit(ctx context.Context, e store.ConsoleAuditEntry) error {
	e.CreatedAt = c.now().UTC()
	err := c.store.AppendConsoleAudit(ctx, e)
	if err != nil {
		c.log.Error("console: audit write failed", "action", e.Action, "error", config.RedactString(err.Error()))
	}
	return err
}

// passwordOutcome is how one password sign-in attempt ended.
type passwordOutcome int

const (
	passwordSignedIn passwordOutcome = iota
	passwordRefused
	passwordLimited
	passwordFailed
)

// tryPassword checks one password attempt under the limiter, records a
// refusal, and on a match starts the session.
func (c *Console) tryPassword(ctx context.Context, w http.ResponseWriter, source, user, password string) passwordOutcome {
	now := c.now()
	if !c.limiter.admit(now, source) {
		return passwordLimited
	}
	got := sha256.Sum256([]byte(password))
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(c.pwUser)) == 1
	passOK := subtle.ConstantTimeCompare(got[:], c.password[:]) == 1
	ok := userOK && passOK && c.pwRole != config.ConsoleRoleNone
	defer func() { c.limiter.done(c.now(), source, !ok) }()
	if !ok {
		_ = c.audit(ctx, store.ConsoleAuditEntry{Actor: "anonymous", Action: "console.sign_in", Method: "password", Result: "refused"})
		return passwordRefused
	}
	if err := c.startSession(ctx, w, "pw:"+c.pwUser, c.pwUser, c.pwRole, "password"); err != nil {
		c.log.Error("console: session start failed", "error", config.RedactString(err.Error()))
		return passwordFailed
	}
	return passwordSignedIn
}

// endSession revokes the session, clears the cookie and records the sign-out.
func (c *Console) endSession(ctx context.Context, w http.ResponseWriter, v viewer) error {
	if err := c.store.RevokeConsoleSession(ctx, tokenHash(v.token), c.now().UTC()); err != nil {
		return err
	}
	c.clearSessionCookie(w)
	_ = c.audit(ctx, store.ConsoleAuditEntry{Actor: v.session.Subject, Login: v.session.Login, Action: "console.sign_out", Method: v.session.Method, Result: "done"})
	return nil
}
