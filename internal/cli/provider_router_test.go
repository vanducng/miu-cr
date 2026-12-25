package cli

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/serve"
	"github.com/vanducng/miu-cr/internal/store"
)

type fakeProviders struct {
	list   []store.ProviderAccount
	limits map[string]store.ProviderLimit
	used   int64
}

func (f *fakeProviders) ListProviderAccounts(context.Context) ([]store.ProviderAccount, error) {
	return f.list, nil
}
func (f *fakeProviders) CreateProviderAccount(_ context.Context, a store.ProviderAccount, _ string) (store.ProviderAccount, error) {
	return a, nil
}
func (f *fakeProviders) UpdateProviderAccount(context.Context, store.ProviderAccount, string) (bool, error) {
	return true, nil
}
func (f *fakeProviders) DeleteProviderAccount(context.Context, int64) (bool, error) { return true, nil }
func (f *fakeProviders) ProviderAccountKey(_ context.Context, id int64) (string, error) {
	if id == 99 {
		return "", &CLIError{Code: "provider.decrypt_failed"}
	}
	return "key", nil
}
func (f *fakeProviders) ProviderLimits(context.Context) (map[string]store.ProviderLimit, error) {
	return f.limits, nil
}
func (f *fakeProviders) SetProviderLimit(_ context.Context, p string, l store.ProviderLimit) error {
	f.limits[p] = l
	return nil
}
func (f *fakeProviders) ClearProviderLimit(_ context.Context, p string) error {
	delete(f.limits, p)
	return nil
}
func (f *fakeProviders) ProviderUsage(context.Context, string, string) (store.ProviderUsageCount, error) {
	return store.ProviderUsageCount{InputTokens: f.used}, nil
}
func (f *fakeProviders) AddProviderUsage(context.Context, string, string, int64, int64, int64, int64, int64) error {
	return nil
}

func chain(o serve.JobReviewOptions) []string {
	out := []string{o.Route}
	for _, r := range o.Next {
		out = append(out, r.Name)
	}
	return out
}

func TestProviderRouterOrdersAndSkipsLimitedProviders(t *testing.T) {
	now := time.Now()
	base := serve.JobReviewOptions{Provider: "anthropic", AuthToken: "own", BaseURL: "https://own.example", QuotaProvider: "zai", Quota: &config.QuotaConfig{Limit: 100, Window: "5h"}}
	f := &fakeProviders{limits: map[string]store.ProviderLimit{}, list: []store.ProviderAccount{
		{ID: 1, Kind: "openai", BaseURL: "https://one.example/v1", Model: "m1", Auth: "api_key", Enabled: true},
		{ID: 2, Kind: "anthropic", BaseURL: "https://two.example", Model: "m2", Auth: "bearer", Enabled: true, Preferred: true},
		{ID: 3, Kind: "anthropic", Enabled: false, Preferred: true},
		{ID: 99, Kind: "anthropic", Enabled: true},
	}}
	r := &providerRouter{accounts: f, limits: f, usage: f, log: slog.New(slog.DiscardHandler), now: func() time.Time { return now }}
	ctx := context.Background()

	got := r.route(ctx, base)
	if !slices.Equal(chain(got), []string{"account:2", "config:zai", "account:1"}) {
		t.Fatalf("chain = %v", chain(got))
	}
	if got.BaseURL != "https://two.example" || got.AuthToken != "key" || got.APIKey != "" || got.Model != "m2" || got.Quota != nil {
		t.Fatalf("preferred account not applied: %+v", got.Quota)
	}
	if f.limits["account:99"].Reason != limitKeyLost {
		t.Fatal("an unreadable key is not shown")
	}

	got.OnProvider("account:2", &CLIError{Code: "provider.rate_limited", Details: map[string]any{"used_up": true, "resets_in_seconds": 7200}})
	if l := f.limits["account:2"]; l.Reason != limitUsedUp || !l.Until.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("limit = %+v", l)
	}
	if got := chain(r.route(ctx, base)); !slices.Equal(got, []string{"config:zai", "account:1"}) {
		t.Fatalf("chain after a limit = %v", got)
	}
	f.used = 100
	if got := chain(r.route(ctx, base)); !slices.Equal(got, []string{"account:1"}) {
		t.Fatalf("chain over the config quota = %v", got)
	}
	f.limits["account:1"] = store.ProviderLimit{Until: now.Add(time.Hour)}
	all := r.route(ctx, base)
	if !slices.Equal(chain(all), []string{"config:zai"}) || all.AuthToken != "own" || all.Quota == nil {
		t.Fatalf("with every provider limited: %v", chain(all))
	}
	all.OnProvider("config:zai", nil)
	if _, ok := f.limits["config:zai"]; ok {
		t.Fatal("a success did not clear the limit")
	}
	var off *providerRouter
	if got := off.route(ctx, base); got.OnProvider != nil {
		t.Fatal("a nil router changed the job")
	}
}
