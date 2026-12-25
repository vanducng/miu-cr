package cli

import (
	stdctx "context"
	"errors"
	"log/slog"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine/agent"
	"github.com/vanducng/miu-cr/internal/quota"
	"github.com/vanducng/miu-cr/internal/serve"
	"github.com/vanducng/miu-cr/internal/store"
)

const (
	burstCooldown   = 2 * time.Minute
	spentCooldown   = time.Hour
	quotaCooldown   = 15 * time.Minute
	maxCooldown     = 31 * 24 * time.Hour
	limitWriteLimit = 5 * time.Second
)

// Limit reasons the console shows in words.
const (
	limitUsedUp     = "used_up"
	limitBurst      = "rate_limited"
	limitQuota      = "quota"
	limitKeyRefused = "key_refused"
	limitKeyLost    = "key_unreadable"
)

// providerRouter picks the provider for each job: preferred console accounts,
// then the config file's provider, then the other accounts, skipping limited ones.
type providerRouter struct {
	accounts store.ProviderAccountStore // nil without MIUCR_OAUTH_KEY
	limits   store.ProviderLimitStore
	usage    store.ProviderUsageStore
	log      *slog.Logger
	now      func() time.Time
}

// newProviderRouter returns nil when the host store cannot track limits.
func newProviderRouter(st any, log *slog.Logger) (*providerRouter, error) {
	limits, ok := st.(store.ProviderLimitStore)
	if !ok {
		return nil, nil
	}
	r := &providerRouter{limits: limits, log: log, now: time.Now}
	r.usage, _ = st.(store.ProviderUsageStore)
	opener, ok := st.(interface {
		ProviderAccountStore(key []byte) (store.ProviderAccountStore, error)
	})
	if !ok {
		return r, nil
	}
	key, err := config.OAuthKeyFromEnv()
	if err != nil {
		var ce *CLIError
		if errors.As(err, &ce) && ce.Code == "oauth.key_missing" {
			return r, nil
		}
		return nil, err
	}
	r.accounts, err = opener.ProviderAccountStore(key)
	return r, err
}

// route returns base pointed at the first usable provider with the rest as
// fallbacks. When every provider is limited it leaves base first: a refused
// call costs nothing and shows whether the limit has lifted.
func (r *providerRouter) route(ctx stdctx.Context, base serve.JobReviewOptions) serve.JobReviewOptions {
	if r == nil {
		return base
	}
	own := config.ProviderRoute{Name: "config:" + base.QuotaProvider, Kind: config.Kind(base.Provider), BaseURL: base.BaseURL,
		Model: base.Model, Auth: base.Auth, APIKey: base.APIKey, AuthToken: base.AuthToken}
	base.Route, base.OnProvider = own.Name, r.report
	limits, err := r.limits.ProviderLimits(ctx)
	if err != nil {
		r.log.Warn("provider limits unavailable, using the config provider", "reason_code", "provider_limits_unavailable", "error", config.RedactString(err.Error()))
		return base
	}
	limited := func(name string) bool { return r.now().Before(limits[name].Until) }

	first, backup := r.accountRoutes(ctx, limited)
	usable := first
	ownUsable := !limited(own.Name) && !r.overQuota(ctx, base)
	if ownUsable {
		usable = append(usable, own)
	}
	usable = append(usable, backup...)
	if len(usable) == 0 {
		return base
	}
	out := base
	if use := usable[0]; use.Name != own.Name {
		out.Provider, out.BaseURL, out.Model, out.Auth = string(use.Kind), use.BaseURL, use.Model, use.Auth
		out.APIKey, out.AuthToken = use.APIKey, use.AuthToken
		// The config quota meters the config provider only.
		out.Quota, out.QuotaProvider, out.Route = nil, use.Name, use.Name
	}
	out.Next = usable[1:]
	r.log.Info("provider selected", "reason_code", "provider_selected", "provider", out.Route, "fallbacks", len(out.Next), "config_provider_usable", ownUsable)
	return out
}

func (r *providerRouter) accountRoutes(ctx stdctx.Context, limited func(string) bool) (first, backup []config.ProviderRoute) {
	if r.accounts == nil {
		return nil, nil
	}
	list, err := r.accounts.ListProviderAccounts(ctx)
	if err != nil {
		r.log.Warn("provider accounts unavailable, using the config provider", "reason_code", "provider_accounts_unavailable", "error", config.RedactString(err.Error()))
		return nil, nil
	}
	for _, a := range list {
		if !a.Enabled || limited(a.LimitKey()) {
			continue
		}
		key, err := r.accounts.ProviderAccountKey(ctx, a.ID)
		if err != nil {
			r.log.Warn("provider account key unreadable, skipping it", "reason_code", "provider_key_unreadable", "provider", a.LimitKey(), "error", config.RedactString(err.Error()))
			r.limit(a.LimitKey(), store.ProviderLimit{Until: r.now().Add(spentCooldown), Reason: limitKeyLost})
			continue
		}
		if route := accountRoute(a, key); a.Preferred {
			first = append(first, route)
		} else {
			backup = append(backup, route)
		}
	}
	return first, backup
}

func accountRoute(a store.ProviderAccount, key string) config.ProviderRoute {
	r := config.ProviderRoute{Name: a.LimitKey(), Kind: config.Kind(a.Kind), BaseURL: a.BaseURL, Model: a.Model, Auth: a.Auth}
	if a.Auth == "bearer" {
		r.AuthToken = key
	} else {
		r.APIKey = key
	}
	return r
}

func (r *providerRouter) overQuota(ctx stdctx.Context, base serve.JobReviewOptions) bool {
	if r.usage == nil || base.Quota == nil {
		return false
	}
	var ce *CLIError
	err := quota.New(r.usage, base.QuotaProvider, base.Quota, r.now, nil).Check(ctx)
	if !errors.As(err, &ce) || ce.Code != "quota.exceeded" {
		return false
	}
	r.limit("config:"+base.QuotaProvider, store.ProviderLimit{Until: r.now().Add(quotaCooldown), Reason: limitQuota})
	return true
}

func (r *providerRouter) report(route string, err error) {
	if err == nil {
		ctx, cancel := stdctx.WithTimeout(stdctx.Background(), limitWriteLimit)
		defer cancel()
		if cerr := r.limits.ClearProviderLimit(ctx, route); cerr != nil {
			r.log.Warn("provider limit not cleared", "provider", route, "error", config.RedactString(cerr.Error()))
		}
		return
	}
	l := limitFrom(err, r.now())
	r.log.Warn("provider refused the review", "reason_code", "provider_refused", "provider", route, "reason", l.Reason, "until", l.Until.UTC().Format(time.RFC3339))
	r.limit(route, l)
}

func (r *providerRouter) limit(route string, l store.ProviderLimit) {
	ctx, cancel := stdctx.WithTimeout(stdctx.Background(), limitWriteLimit)
	defer cancel()
	if err := r.limits.SetProviderLimit(ctx, route, l); err != nil {
		r.log.Warn("provider limit not saved", "provider", route, "error", config.RedactString(err.Error()))
	}
}

func limitFrom(err error, now time.Time) store.ProviderLimit {
	var ce *CLIError
	if !errors.As(err, &ce) || ce.Code != "provider.rate_limited" {
		return store.ProviderLimit{Until: now.Add(spentCooldown), Reason: limitKeyRefused}
	}
	l := store.ProviderLimit{Until: now.Add(burstCooldown), Reason: limitBurst}
	if ce.Details["used_up"] == true || ce.Details["resets_in_seconds"] != nil {
		l = store.ProviderLimit{Until: now.Add(spentCooldown), Reason: limitUsedUp}
	}
	if sec := quotaResetSeconds(ce.Details); sec > 0 {
		l.Until = now.Add(min(time.Duration(sec)*time.Second, maxCooldown))
	}
	return l
}

// testProviderAccount sends one tiny completion with the account, down the same path a review takes.
func testProviderAccount(ctx stdctx.Context, a store.ProviderAccount, key string) error {
	r := accountRoute(a, key)
	creds, err := agent.Resolve(agent.ResolveInput{Ctx: ctx, Provider: string(r.Kind), APIKey: r.APIKey, AuthToken: r.AuthToken, BaseURL: r.BaseURL, Auth: r.Auth, Model: r.Model})
	if err != nil {
		return err
	}
	llm, err := agent.New(creds, 0)
	if err != nil {
		return err
	}
	none := 0
	_, _, err = llm.RelocateQuote(ctx, agent.RelocateRequest{File: "check.txt", Excerpt: "ok", QuotedCode: "ok", ProviderRetry: config.ProviderRetry{MaxRetries: &none}})
	return err
}
