package console

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

// GitHubSignIn configures the GitHub sign-in. ClientID and ClientSecret are the
// App's OAuth client; AppToken returns an installation token used to read org
// and team membership. WebBase and APIBase default to github.com.
type GitHubSignIn struct {
	ClientID     string
	ClientSecret string
	AppToken     func(context.Context) (string, error)
	WebBase      string
	APIBase      string
	HTTP         *http.Client
}

const (
	oauthStateTTL     = 10 * time.Minute
	githubCallTimeout = 10 * time.Second
	githubResponseMax = 1 << 20
	secureStateCookie = "__Host-miucr_console_oauth"
	plainStateCookie  = "miucr_console_oauth"
	callbackPath      = "/console/auth/github/callback"
	defaultGitHubWeb  = "https://github.com"
	defaultGitHubAPI  = "https://api.github.com"
)

// Why a GitHub sign-in did not start a session; the sign-in page reads it from
// its error query parameter.
const (
	githubRefusedReason = "github_refused"
	githubFailedReason  = "github_failed"
	githubLockedReason  = "locked"
)

func (c *Console) stateCookieName() string {
	if c.secure {
		return secureStateCookie
	}
	return plainStateCookie
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// githubStart sends the browser to GitHub with a fresh state and PKCE
// verifier, both kept in a signed, short-lived cookie.
func (c *Console) githubStart(w http.ResponseWriter, r *http.Request) {
	if c.gh == nil {
		http.NotFound(w, r)
		return
	}
	state, verifier := randomToken(), randomToken()
	http.SetCookie(w, &http.Cookie{
		Name: c.stateCookieName(), Value: c.sign(state + "~" + verifier), Path: "/",
		MaxAge: int(oauthStateTTL.Seconds()), HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	})
	q := url.Values{
		"client_id":             {c.gh.ClientID},
		"redirect_uri":          {c.origin + callbackPath},
		"state":                 {state},
		"code_challenge":        {pkceChallenge(verifier)},
		"code_challenge_method": {"S256"},
		"allow_signup":          {"false"},
	}
	http.Redirect(w, r, c.gh.WebBase+"/login/oauth/authorize?"+q.Encode(), http.StatusSeeOther)
}

// githubCallback finishes the sign-in: it checks the state, exchanges the code
// for a user token, reads the user's numeric id, drops the token, and maps the
// id to a role.
func (c *Console) githubCallback(w http.ResponseWriter, r *http.Request) {
	if c.gh == nil {
		http.NotFound(w, r)
		return
	}
	source := c.source(r)
	if !c.ghLimiter.admit(c.now(), source) {
		c.toSignIn(w, r, githubLockedReason)
		return
	}
	signedIn := false
	defer func() { c.ghLimiter.done(c.now(), source, !signedIn) }()
	verifier, ok := c.takeState(w, r)
	if !ok {
		c.githubRefused(w, r, "", "", "bad_state")
		return
	}
	if r.URL.Query().Get("error") != "" {
		c.githubRefused(w, r, "", "", "denied")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*githubCallTimeout)
	defer cancel()
	token, err := c.exchange(ctx, r.URL.Query().Get("code"), verifier)
	if err != nil {
		c.log.Warn("console: github code exchange failed", "error", config.RedactString(err.Error()))
		c.githubRefused(w, r, "", "", "failed")
		return
	}
	id, login, err := c.githubUser(ctx, token)
	if err != nil {
		c.log.Warn("console: github user read failed", "error", config.RedactString(err.Error()))
		c.githubRefused(w, r, "", "", "failed")
		return
	}
	subject := "gh:" + strconv.FormatInt(id, 10)
	role, err := c.roleFor(ctx, id, login)
	if err != nil {
		c.log.Warn("console: github role lookup failed", "user_id", id, "error", config.RedactString(err.Error()))
		c.githubRefused(w, r, subject, login, "failed")
		return
	}
	if role == "" {
		c.githubRefused(w, r, subject, login, "refused")
		return
	}
	if err := c.store.RecordConsoleSignIn(r.Context(), id, login, c.now().UTC()); err != nil {
		c.log.Error("console: sign-in record failed", "error", config.RedactString(err.Error()))
		c.toSignIn(w, r, githubFailedReason)
		return
	}
	if err := c.startSession(r.Context(), w, subject, login, role, "github"); err != nil {
		c.log.Error("console: session start failed", "error", config.RedactString(err.Error()))
		c.toSignIn(w, r, githubFailedReason)
		return
	}
	signedIn = true
	http.Redirect(w, r, "/console/", http.StatusSeeOther)
}

// toSignIn sends the browser back to the sign-in page with why it stopped.
func (c *Console) toSignIn(w http.ResponseWriter, r *http.Request, reason string) {
	http.Redirect(w, r, "/console/sign-in?error="+reason, http.StatusSeeOther)
}

func (c *Console) takeState(w http.ResponseWriter, r *http.Request) (string, bool) {
	http.SetCookie(w, &http.Cookie{Name: c.stateCookieName(), Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode})
	cookie, err := r.Cookie(c.stateCookieName())
	if err != nil {
		return "", false
	}
	value, ok := c.verify(cookie.Value)
	if !ok {
		return "", false
	}
	state, verifier, ok := strings.Cut(value, "~")
	got := r.URL.Query().Get("state")
	if !ok || subtle.ConstantTimeCompare([]byte(state), []byte(got)) != 1 {
		return "", false
	}
	return verifier, true
}

// githubRefused records a GitHub sign-in that started no session and sends
// the browser back to sign in: refused when the account has no access, failed
// for every other reason.
func (c *Console) githubRefused(w http.ResponseWriter, r *http.Request, subject, login, result string) {
	if subject == "" {
		subject = "anonymous"
	}
	_ = c.audit(r.Context(), store.ConsoleAuditEntry{Actor: subject, Login: login, Action: "console.sign_in", Method: "github", Result: result})
	reason := githubFailedReason
	if result == "refused" {
		reason = githubRefusedReason
	}
	c.toSignIn(w, r, reason)
}

func (c *Console) exchange(ctx context.Context, code, verifier string) (string, error) {
	if code == "" {
		return "", errors.New("no code")
	}
	form := url.Values{
		"client_id":     {c.gh.ClientID},
		"client_secret": {c.gh.ClientSecret},
		"code":          {code},
		"redirect_uri":  {c.origin + callbackPath},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.gh.WebBase+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := c.githubJSON(req, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("token exchange refused: %s", out.Error)
	}
	return out.AccessToken, nil
}

func (c *Console) githubUser(ctx context.Context, token string) (int64, string, error) {
	req, err := c.apiRequest(ctx, "/user", token)
	if err != nil {
		return 0, "", err
	}
	var out struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := c.githubJSON(req, &out); err != nil {
		return 0, "", err
	}
	if out.ID <= 0 || out.Login == "" || len(out.Login) > 39 {
		return 0, "", errors.New("user response has no id or login")
	}
	return out.ID, out.Login, nil
}

// roleFor maps a GitHub user to a console role: a console_users row first,
// then organization owners and team members per host.console. An empty role
// means no access.
func (c *Console) roleFor(ctx context.Context, id int64, login string) (string, error) {
	u, ok, err := c.store.ConsoleUser(ctx, id)
	if err != nil {
		return "", err
	}
	if ok {
		return u.Role, nil
	}
	if c.cfg.Org == "" || c.gh.AppToken == nil {
		return "", nil
	}
	token, err := c.gh.AppToken(ctx)
	if err != nil {
		return "", err
	}
	org := url.PathEscape(c.cfg.Org)
	var membership struct {
		State string `json:"state"`
		Role  string `json:"role"`
	}
	found, err := c.apiGet(ctx, "/orgs/"+org+"/memberships/"+url.PathEscape(login), token, &membership)
	if err != nil || !found || membership.State != "active" {
		return "", err
	}
	if membership.Role == "admin" {
		if role := config.RoleFor(c.cfg.OwnersRole, config.ConsoleRoleOperator); role != config.ConsoleRoleNone {
			return role, nil
		}
	}
	if c.cfg.Team == "" {
		return "", nil
	}
	var team struct {
		State string `json:"state"`
	}
	found, err = c.apiGet(ctx, "/orgs/"+org+"/teams/"+url.PathEscape(c.cfg.Team)+"/memberships/"+url.PathEscape(login), token, &team)
	if err != nil || !found || team.State != "active" {
		return "", err
	}
	if role := config.RoleFor(c.cfg.TeamRole, config.ConsoleRoleMember); role != config.ConsoleRoleNone {
		return role, nil
	}
	return "", nil
}

func (c *Console) apiRequest(ctx context.Context, path, token string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.gh.APIBase+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	return req, nil
}

// apiGet reads one GitHub API object; a 404 is "not found", not an error.
func (c *Console) apiGet(ctx context.Context, path, token string, out any) (bool, error) {
	req, err := c.apiRequest(ctx, path, token)
	if err != nil {
		return false, err
	}
	err = c.githubJSON(req, out)
	var status statusError
	if errors.As(err, &status) && status == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

type statusError int

func (s statusError) Error() string { return "github returned HTTP " + strconv.Itoa(int(s)) }

func (c *Console) githubJSON(req *http.Request, out any) error {
	ctx, cancel := context.WithTimeout(req.Context(), githubCallTimeout)
	defer cancel()
	resp, err := c.gh.HTTP.Do(req.WithContext(ctx))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, githubResponseMax)
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, body)
		return statusError(resp.StatusCode)
	}
	return json.NewDecoder(body).Decode(out)
}
