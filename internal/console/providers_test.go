package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

type memProviders struct {
	list   []store.ProviderAccount
	keys   map[int64]string
	limits map[string]store.ProviderLimit
	next   int64
}

func (m *memProviders) ListProviderAccounts(context.Context) ([]store.ProviderAccount, error) {
	return slices.Clone(m.list), nil
}

func (m *memProviders) taken(a store.ProviderAccount) bool {
	return slices.ContainsFunc(m.list, func(b store.ProviderAccount) bool { return b.ID != a.ID && strings.EqualFold(a.Name, b.Name) })
}

func (m *memProviders) CreateProviderAccount(_ context.Context, a store.ProviderAccount, key string) (store.ProviderAccount, error) {
	if m.taken(a) {
		return a, store.ErrProviderAccountName
	}
	m.next++
	a.ID, a.KeyHint = m.next, key[len(key)-4:]
	m.list, m.keys[a.ID] = append(m.list, a), key
	return a, nil
}

func (m *memProviders) UpdateProviderAccount(_ context.Context, a store.ProviderAccount, key string) (bool, error) {
	if m.taken(a) {
		return false, store.ErrProviderAccountName
	}
	for i := range m.list {
		if m.list[i].ID == a.ID {
			a.KeyHint = m.list[i].KeyHint
			if key != "" {
				a.KeyHint, m.keys[a.ID] = key[len(key)-4:], key
			}
			m.list[i] = a
			return true, nil
		}
	}
	return false, nil
}

func (m *memProviders) DeleteProviderAccount(_ context.Context, id int64) (bool, error) {
	n := len(m.list)
	m.list = slices.DeleteFunc(m.list, func(a store.ProviderAccount) bool { return a.ID == id })
	return len(m.list) < n, nil
}

func (m *memProviders) ProviderAccountKey(_ context.Context, id int64) (string, error) {
	return m.keys[id], nil
}

func (m *memProviders) ProviderLimits(context.Context) (map[string]store.ProviderLimit, error) {
	return m.limits, nil
}

func (m *memProviders) SetProviderLimit(_ context.Context, p string, l store.ProviderLimit) error {
	m.limits[p] = l
	return nil
}

func (m *memProviders) ClearProviderLimit(_ context.Context, p string) error {
	delete(m.limits, p)
	return nil
}

func providersConsole(t *testing.T, role string, test func(context.Context, store.ProviderAccount, string) error) (*client, *memProviders, *memStore, map[string]string) {
	t.Helper()
	m := &memProviders{keys: map[int64]string{}, limits: map[string]store.ProviderLimit{}}
	c, st, _ := testConsole(t, func(o *Options) {
		o.Config.PasswordRole = role
		o.Providers = Providers{Accounts: m, Limits: m, Test: test, Config: func() ([]ConfigProvider, error) {
			return []ConfigProvider{{Name: "zai", Kind: "anthropic", BaseURL: "https://zai.example", Model: "glm", Repos: 3}}, nil
		}}
	})
	cl := newClient(t, c)
	cl.signIn()
	return cl, m, st, map[string]string{csrfHeader: cl.csrf()}
}

const (
	testKey      = "test-provider-key-abcd"
	addBackup    = `{"name":"Backup","kind":"anthropic","base_url":"https://gate.example/v1/messages","model":"m1","auth":"bearer","api_key":"` + testKey + `","enabled":true,"preferred":false}`
	providersURL = "/console/api/providers"
)

func TestProviderAccountsAreManagedByAdminsAndNeverSendTheKeyBack(t *testing.T) {
	cl, m, st, csrf := providersConsole(t, config.ConsoleRoleAdmin, nil)
	w := cl.api("POST", providersURL, addBackup, csrf)
	if w.Code != 200 || strings.Contains(w.Body.String(), testKey) {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	if m.list[0].BaseURL != "https://gate.example" || m.keys[1] != testKey {
		t.Fatalf("stored %+v", m.list[0])
	}
	if w := cl.api("POST", providersURL, strings.Replace(addBackup, "Backup", "backup", 1), csrf); w.Code != 409 || errorCode(t, w) != "name_taken" {
		t.Fatalf("a taken name = %d %s", w.Code, w.Body)
	}

	m.limits["account:1"] = store.ProviderLimit{Until: time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC), Reason: "used_up"}
	m.limits["config:zai"] = store.ProviderLimit{Until: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Reason: "used_up"}
	w = cl.get(providersURL)
	var page providersPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || strings.Contains(w.Body.String(), testKey) {
		t.Fatalf("list = %s", w.Body)
	}
	if page.Accounts[0].Status != "used_up" || page.Accounts[0].LimitedUntil == nil || page.Accounts[0].KeyHint != "abcd" || page.Config[0].Status != "ready" {
		t.Fatalf("page = %+v", page)
	}

	keep := strings.Replace(addBackup, testKey, "", 1)
	if w := cl.api("POST", providersURL+"/1", strings.Replace(keep, "gate.example", "other.example", 1), csrf); w.Code != 400 || errorCode(t, w) != "key_required" {
		t.Fatalf("the stored key followed a new host: %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", providersURL+"/1", strings.Replace(keep, `"m1"`, `"m2"`, 1), csrf); w.Code != 204 || m.keys[1] != testKey || len(m.limits) != 1 {
		t.Fatalf("update = %d %s, limits %v", w.Code, w.Body, m.limits)
	}
	if w := cl.api("POST", providersURL+"/9/remove", "", csrf); w.Code != 404 {
		t.Fatalf("remove a missing account = %d", w.Code)
	}
	if w := cl.api("POST", providersURL+"/1/remove", "", csrf); w.Code != 204 || len(m.list) != 0 {
		t.Fatalf("remove = %d", w.Code)
	}
	if got := st.actions()[1:]; !slices.Equal(got, []string{"provider.add:done", "provider.update:done", "provider.remove:done"}) || st.audit[1].Detail != "Backup" {
		t.Fatalf("audit = %v", got)
	}
}

func TestProviderAccountsRefuseBadInputAndLowerRoles(t *testing.T) {
	cl, m, _, csrf := providersConsole(t, config.ConsoleRoleAdmin, nil)
	for name, edit := range map[string][2]string{
		"plain http":      {"https://gate", "http://gate"},
		"login in url":    {"https://gate", "https://u:p@gate"},
		"query":           {"/v1/messages", "?key=1"},
		"unknown kind":    {`"anthropic"`, `"gemini"`},
		"openai bearer":   {`"anthropic"`, `"openai"`},
		"no model":        {`"m1"`, `" "`},
		"no name":         {`"Backup"`, `""`},
		"no key":          {testKey, ""},
		"newline in key":  {testKey, `a\nb`},
		"unknown field":   {`"enabled"`, `"role":"x","enabled"`},
		"control in name": {`"Backup"`, `"a\u0007"`},
	} {
		if w := cl.api("POST", providersURL, strings.Replace(addBackup, edit[0], edit[1], 1), csrf); w.Code != 400 {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
	if w := cl.api("POST", providersURL, addBackup, nil); w.Code != 403 || errorCode(t, w) != "csrf" {
		t.Errorf("no form token = %d", w.Code)
	}
	if len(m.list) != 0 {
		t.Fatalf("stored %+v", m.list)
	}

	for _, role := range []string{config.ConsoleRoleMember, config.ConsoleRoleOperator} {
		cl, m, _, csrf := providersConsole(t, role, nil)
		if w := cl.api("POST", providersURL, addBackup, csrf); w.Code != http.StatusForbidden || len(m.list) != 0 {
			t.Errorf("%s added an account: %d", role, w.Code)
		}
		if w := cl.get(providersURL); w.Code != 200 {
			t.Errorf("%s cannot read: %d", role, w.Code)
		}
	}

	c, _, _ := testConsole(t, func(o *Options) { o.Config.PasswordRole = config.ConsoleRoleAdmin })
	bare := newClient(t, c)
	bare.signIn()
	if w := bare.api("POST", providersURL, addBackup, map[string]string{csrfHeader: bare.csrf()}); w.Code != 503 || errorCode(t, w) != "no_key_store" {
		t.Errorf("without a sealing key = %d %s", w.Code, w.Body)
	}
}

func TestProviderTestSaysWhyAndHidesTheKey(t *testing.T) {
	var answer error
	cl, m, _, csrf := providersConsole(t, config.ConsoleRoleAdmin, func(_ context.Context, _ store.ProviderAccount, key string) error {
		if key != testKey {
			return errors.New("wrong key passed")
		}
		return answer
	})
	cl.api("POST", providersURL, addBackup, csrf)
	run := func() providerTestView {
		t.Helper()
		var v providerTestView
		w := cl.api("POST", providersURL+"/1/test", "", csrf)
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("test = %d %s", w.Code, w.Body)
		}
		return v
	}
	answer = &clierr.CLIError{Code: "agent.auth_failed", Message: "401 bad key " + testKey}
	if v := run(); v.OK || !strings.HasPrefix(v.Message, "The provider refused this key.") || strings.Contains(v.Message, testKey) {
		t.Fatalf("refused = %+v", v)
	}
	m.limits["account:1"] = store.ProviderLimit{Until: time.Now().AddDate(1, 0, 0)}
	answer = nil
	if v := run(); !v.OK || len(m.limits) != 0 {
		t.Fatalf("passed = %+v, limits %v", v, m.limits)
	}
}
