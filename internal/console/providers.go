package console

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

// providerTestTimeout stays under the app's 15s request timeout.
const providerTestTimeout = 12 * time.Second

// ConfigProvider is a provider the host config file defines and repos use.
type ConfigProvider struct {
	Name    string
	Kind    string
	BaseURL string
	Model   string
	Repos   int
}

// Providers is what the provider accounts page needs from the host.
type Providers struct {
	// Accounts is nil when the host has no key to seal provider keys with.
	Accounts store.ProviderAccountStore
	Limits   store.ProviderLimitStore
	// Config lists the config file's providers in use.
	Config func() ([]ConfigProvider, error)
	// Test sends one small request with the account.
	Test func(ctx context.Context, a store.ProviderAccount, key string) error
}

type providerView struct {
	ID           int64      `json:"id"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	BaseURL      string     `json:"base_url"`
	Model        string     `json:"model"`
	Auth         string     `json:"auth"`
	KeyHint      string     `json:"key_hint"`
	Enabled      bool       `json:"enabled"`
	Preferred    bool       `json:"preferred"`
	Status       string     `json:"status"`
	LimitedUntil *time.Time `json:"limited_until"`
}

type configProviderView struct {
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	BaseURL      string     `json:"base_url"`
	Model        string     `json:"model"`
	Repos        int        `json:"repos"`
	Status       string     `json:"status"`
	LimitedUntil *time.Time `json:"limited_until"`
}

type providersPage struct {
	Accounts     []providerView       `json:"accounts"`
	Config       []configProviderView `json:"config"`
	CanStoreKeys bool                 `json:"can_store_keys"`
}

type providerForm struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	Auth      string `json:"auth"`
	APIKey    string `json:"api_key"`
	Enabled   bool   `json:"enabled"`
	Preferred bool   `json:"preferred"`
}

type providerTestView struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func (c *Console) providerStatus(limits map[string]store.ProviderLimit, key string) (string, *time.Time) {
	l, ok := limits[key]
	if !ok || !c.now().Before(l.Until) {
		return "ready", nil
	}
	until := l.Until.UTC()
	return l.Reason, &until
}

func (c *Console) providerFailed(w http.ResponseWriter, what string, err error) {
	c.log.Error("console: "+what+" failed", "error", config.RedactString(err.Error()))
	writeError(w, http.StatusInternalServerError, "failed", "Something went wrong; try again.")
}

func (c *Console) apiProviders(w http.ResponseWriter, r *http.Request, _ viewer) {
	page := providersPage{Accounts: []providerView{}, Config: []configProviderView{}, CanStoreKeys: c.providers.Accounts != nil}
	limits := map[string]store.ProviderLimit{}
	if c.providers.Limits != nil {
		var err error
		if limits, err = c.providers.Limits.ProviderLimits(r.Context()); err != nil {
			c.providerFailed(w, "provider limits read", err)
			return
		}
	}
	if c.providers.Accounts != nil {
		list, err := c.providers.Accounts.ListProviderAccounts(r.Context())
		if err != nil {
			c.providerFailed(w, "provider accounts read", err)
			return
		}
		for _, a := range list {
			v := providerView{ID: a.ID, Name: a.Name, Kind: a.Kind, BaseURL: a.BaseURL, Model: a.Model, Auth: a.Auth, KeyHint: a.KeyHint, Enabled: a.Enabled, Preferred: a.Preferred}
			v.Status, v.LimitedUntil = c.providerStatus(limits, a.LimitKey())
			page.Accounts = append(page.Accounts, v)
		}
	}
	if c.providers.Config != nil {
		list, err := c.providers.Config()
		if err != nil {
			c.providerFailed(w, "host config read", err)
			return
		}
		for _, p := range list {
			v := configProviderView{Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Model: p.Model, Repos: p.Repos}
			v.Status, v.LimitedUntil = c.providerStatus(limits, "config:"+p.Name)
			page.Config = append(page.Config, v)
		}
	}
	writeJSON(w, http.StatusOK, page)
}

// providerInput checks a form and returns the account and its key, or a sentence saying what to fix.
func (c *Console) providerInput(f providerForm) (store.ProviderAccount, string, string) {
	a := store.ProviderAccount{Name: strings.TrimSpace(f.Name), Kind: f.Kind, Model: strings.TrimSpace(f.Model), Auth: f.Auth, Enabled: f.Enabled, Preferred: f.Preferred}
	key := strings.TrimSpace(f.APIKey)
	switch {
	case a.Name == "" || len(a.Name) > 60 || strings.ContainsFunc(a.Name, unicode.IsControl):
		return a, "", "Enter a name of 1 to 60 characters."
	case a.Kind != string(config.KindAnthropic) && a.Kind != string(config.KindOpenAI):
		return a, "", "Choose the Anthropic or OpenAI API format."
	case a.Model == "" || len(a.Model) > 200 || strings.ContainsFunc(a.Model, unicode.IsSpace):
		return a, "", "Enter the model id, without spaces."
	case a.Auth != "api_key" && (a.Auth != "bearer" || a.Kind != string(config.KindAnthropic)):
		return a, "", "Choose how the key is sent."
	case len(key) > 2000 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }):
		return a, "", "The API key has characters a key cannot hold. Paste it again."
	}
	u, err := url.Parse(strings.TrimSpace(f.BaseURL))
	https := err == nil && (u.Scheme == "https" || u.Scheme == "http" && c.cfg.Environment == "local")
	if !https || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(f.BaseURL) > 500 {
		return a, "", "Enter the endpoint as an https address, such as https://api.example.com."
	}
	a.BaseURL = normalizeEndpoint(a.Kind, u)
	return a, key, ""
}

// normalizeEndpoint drops the request path people often paste with an endpoint; the SDKs add it back.
func normalizeEndpoint(kind string, u *url.URL) string {
	s := strings.TrimRight(u.String(), "/")
	if kind == string(config.KindAnthropic) {
		return strings.TrimRight(strings.TrimSuffix(strings.TrimSuffix(s, "/messages"), "/v1"), "/")
	}
	return strings.TrimRight(strings.TrimSuffix(s, "/chat/completions"), "/")
}

func sameEndpointHost(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

func (c *Console) providerWrite(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request, v viewer) {
		if c.providers.Accounts == nil {
			writeError(w, http.StatusServiceUnavailable, "no_key_store", "This server cannot store keys. Set "+config.OAuthKeyEnv+" on it first.")
			return
		}
		h(w, r, v)
	}
}

func (c *Console) auditProvider(ctx context.Context, v viewer, action, result, name string) {
	_ = c.audit(ctx, store.ConsoleAuditEntry{Actor: v.session.Subject, Login: v.session.Login, Action: "provider." + action, Method: v.session.Method, Result: result, Detail: name})
}

func (c *Console) clearProviderLimit(ctx context.Context, a store.ProviderAccount) {
	if c.providers.Limits == nil {
		return
	}
	if err := c.providers.Limits.ClearProviderLimit(ctx, a.LimitKey()); err != nil {
		c.log.Warn("console: provider limit not cleared", "error", config.RedactString(err.Error()))
	}
}

func (c *Console) apiProviderAdd(w http.ResponseWriter, r *http.Request, v viewer) {
	var form providerForm
	if err := decodeJSON(r, &form); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send a JSON body with the account's fields.")
		return
	}
	a, key, problem := c.providerInput(form)
	if problem == "" && key == "" {
		problem = "Enter the API key."
	}
	if problem != "" {
		writeError(w, http.StatusBadRequest, "bad_request", problem)
		return
	}
	a, err := c.providers.Accounts.CreateProviderAccount(r.Context(), a, key)
	if errors.Is(err, store.ErrProviderAccountName) {
		writeError(w, http.StatusConflict, "name_taken", "Another account has that name.")
		return
	}
	if err != nil {
		c.providerFailed(w, "provider account add", err)
		return
	}
	c.auditProvider(r.Context(), v, "add", "done", a.Name)
	writeJSON(w, http.StatusOK, providerView{ID: a.ID, Name: a.Name, Kind: a.Kind, BaseURL: a.BaseURL, Model: a.Model, Auth: a.Auth, KeyHint: a.KeyHint, Enabled: a.Enabled, Preferred: a.Preferred, Status: "ready"})
}

// providerByPath finds the account the path names, answering 404 or 500 itself when it cannot.
func (c *Console) providerByPath(w http.ResponseWriter, r *http.Request) (store.ProviderAccount, bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	list, err := c.providers.Accounts.ListProviderAccounts(r.Context())
	if err != nil {
		c.providerFailed(w, "provider accounts read", err)
		return store.ProviderAccount{}, false
	}
	for _, a := range list {
		if a.ID == id {
			return a, true
		}
	}
	writeError(w, http.StatusNotFound, "not_found", "That account no longer exists.")
	return store.ProviderAccount{}, false
}

func (c *Console) apiProviderUpdate(w http.ResponseWriter, r *http.Request, v viewer) {
	var form providerForm
	if err := decodeJSON(r, &form); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Send a JSON body with the account's fields.")
		return
	}
	next, key, problem := c.providerInput(form)
	if problem != "" {
		writeError(w, http.StatusBadRequest, "bad_request", problem)
		return
	}
	prior, ok := c.providerByPath(w, r)
	if !ok {
		return
	}
	// The stored key must never follow an edited endpoint to a host its owner did not enter it for.
	if key == "" && !sameEndpointHost(prior.BaseURL, next.BaseURL) {
		writeError(w, http.StatusBadRequest, "key_required", "Enter the API key again to send it to a new endpoint.")
		return
	}
	next.ID = prior.ID
	ok, err := c.providers.Accounts.UpdateProviderAccount(r.Context(), next, key)
	if errors.Is(err, store.ErrProviderAccountName) {
		writeError(w, http.StatusConflict, "name_taken", "Another account has that name.")
		return
	}
	if err != nil {
		c.providerFailed(w, "provider account update", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "That account no longer exists.")
		return
	}
	if key != "" || prior.BaseURL != next.BaseURL || prior.Model != next.Model || prior.Auth != next.Auth {
		c.clearProviderLimit(r.Context(), next)
	}
	c.auditProvider(r.Context(), v, "update", "done", next.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (c *Console) apiProviderRemove(w http.ResponseWriter, r *http.Request, v viewer) {
	a, ok := c.providerByPath(w, r)
	if !ok {
		return
	}
	if _, err := c.providers.Accounts.DeleteProviderAccount(r.Context(), a.ID); err != nil {
		c.providerFailed(w, "provider account remove", err)
		return
	}
	c.clearProviderLimit(r.Context(), a)
	c.auditProvider(r.Context(), v, "remove", "done", a.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (c *Console) apiProviderTest(w http.ResponseWriter, r *http.Request, v viewer) {
	a, ok := c.providerByPath(w, r)
	if !ok {
		return
	}
	key, err := c.providers.Accounts.ProviderAccountKey(r.Context(), a.ID)
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), providerTestTimeout)
		defer cancel()
		err = c.providers.Test(ctx, a, key)
	}
	if err != nil {
		c.log.Warn("console: provider test failed", "provider", a.LimitKey(), "error", config.RedactString(err.Error()))
		c.auditProvider(r.Context(), v, "test", "failed", a.Name)
		writeJSON(w, http.StatusOK, providerTestView{Message: providerTestMessage(err, key)})
		return
	}
	c.clearProviderLimit(r.Context(), a)
	c.auditProvider(r.Context(), v, "test", "done", a.Name)
	writeJSON(w, http.StatusOK, providerTestView{OK: true, Message: "The account answered."})
}

// providerTestMessage says why a test failed, with the provider's own words after it.
func providerTestMessage(err error, key string) string {
	said := err.Error()
	if key != "" {
		said = strings.ReplaceAll(said, key, "[redacted]")
	}
	said = strings.Join(strings.Fields(config.RedactString(said)), " ")
	if r := []rune(said); len(r) > 300 {
		said = string(r[:300]) + "..."
	}
	var ce *clierr.CLIError
	if errors.As(err, &ce) {
		switch ce.Code {
		case "agent.auth_failed", "agent.auth_expired":
			return "The provider refused this key. It said: " + said
		case "provider.rate_limited":
			return "The key works, but the account is at its limit. It said: " + said
		case "provider.decrypt_failed":
			return "The stored key can no longer be read. Edit the account and enter the key again."
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "The endpoint did not answer in time. Check its address."
	}
	return "The test did not finish. Check the endpoint and model. It said: " + said
}
