package console

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/store"
)

type memStore struct {
	mu       sync.Mutex
	users    map[int64]store.ConsoleUser
	sessions map[string]store.ConsoleSession
	revoked  map[string]bool
	audit    []store.ConsoleAuditEntry

	auditErr     error
	prunedBefore time.Time
}

func newMemStore() *memStore {
	return &memStore{users: map[int64]store.ConsoleUser{424242: {GithubID: 424242, Role: "admin", Source: "seed"}}, sessions: map[string]store.ConsoleSession{}, revoked: map[string]bool{}}
}

func (m *memStore) ConsoleUser(_ context.Context, id int64) (store.ConsoleUser, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	return u, ok, nil
}

func (m *memStore) RecordConsoleSignIn(_ context.Context, id int64, login string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[id]; ok {
		u.Login, u.LastSignInAt = login, at
		m.users[id] = u
	}
	return nil
}

func (m *memStore) CreateConsoleSession(_ context.Context, s store.ConsoleSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[string(s.TokenHash)] = s
	return nil
}

func (m *memStore) ConsoleSessionByHash(_ context.Context, h []byte, now time.Time) (store.ConsoleSession, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[string(h)]
	if !ok || m.revoked[string(h)] || !now.Before(s.ExpiresAt) {
		return store.ConsoleSession{}, false, nil
	}
	return s, true, nil
}

func (m *memStore) RevokeConsoleSession(_ context.Context, h []byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[string(h)] = true
	return nil
}

func (m *memStore) AppendConsoleAudit(_ context.Context, e store.ConsoleAuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.auditErr != nil {
		return m.auditErr
	}
	m.audit = append(m.audit, e)
	return nil
}

func (m *memStore) ListConsoleAudit(_ context.Context, limit int) ([]store.ConsoleAuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.ConsoleAuditEntry
	for i := len(m.audit) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, m.audit[i])
	}
	return out, nil
}

func (m *memStore) PruneConsole(_ context.Context, auditBefore, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunedBefore = auditBefore
	return nil
}

func (m *memStore) actions() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, e := range m.audit {
		out = append(out, e.Action+":"+e.Result)
	}
	return out
}

const (
	testOrigin   = "https://console.example.test"
	testPassword = "correct-horse-battery-staple"
)

func on() *bool { t := true; return &t }

func testConsole(t *testing.T, mutate func(*Options)) (*Console, *memStore, *time.Time) {
	t.Helper()
	st := newMemStore()
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	o := Options{
		Config:   config.HostConsole{Enabled: on(), Environment: "staging", PublicURL: testOrigin, Password: on()},
		Store:    st,
		Key:      bytes.Repeat([]byte{7}, 32),
		Password: []byte(testPassword),
		Now:      func() time.Time { return now },
	}
	if mutate != nil {
		mutate(&o)
	}
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return c, st, &now
}

type client struct {
	t       *testing.T
	h       http.Handler
	cookies map[string]*http.Cookie
}

func newClient(t *testing.T, c *Console) *client {
	return &client{t: t, h: c.Handler(), cookies: map[string]*http.Cookie{}}
}

func (cl *client) get(path string) *httptest.ResponseRecorder { return cl.api("GET", path, "", nil) }

func (cl *client) password(user, password string) *httptest.ResponseRecorder {
	return cl.api("POST", "/console/api/sign-in/password", `{"username":"`+user+`","password":"`+password+`"}`, nil)
}

func (cl *client) signIn() {
	cl.t.Helper()
	if w := cl.password("agent-check", testPassword); w.Code != http.StatusNoContent {
		cl.t.Fatalf("sign-in = %d %s", w.Code, w.Body)
	}
}

func (cl *client) csrf() string {
	cl.t.Helper()
	var s sessionView
	if err := json.Unmarshal(cl.get("/console/api/session").Body.Bytes(), &s); err != nil {
		cl.t.Fatal(err)
	}
	return s.CSRF
}

func TestConsolePasswordSignInSetsAHardenedSessionCookie(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	cl := newClient(t, c)
	cl.signIn()
	ck := cl.cookies[secureCookieName]
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.MaxAge != 8*3600 {
		t.Fatalf("cookie = %+v", ck)
	}
	if strings.Contains(ck.Value, testPassword) {
		t.Fatal("the cookie carries the password")
	}
	if got := st.actions(); len(got) != 1 || got[0] != "console.sign_in:done" {
		t.Fatalf("audit = %v", got)
	}
	for s := range st.sessions {
		if strings.Contains(s, strings.Split(ck.Value, ".")[0]) {
			t.Fatal("the store holds the raw token")
		}
	}
}

func TestConsoleRefusesAWrongPasswordAndLimitsAttempts(t *testing.T) {
	c, st, now := testConsole(t, nil)
	cl := newClient(t, c)
	for i := 0; i < 10; i++ {
		if w := cl.password("agent-check", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	if len(cl.cookies) != 0 {
		t.Fatal("a refused sign-in set a cookie")
	}
	if w := cl.password("agent-check", testPassword); w.Code != http.StatusTooManyRequests || errorCode(t, w) != "locked" {
		t.Fatalf("the right password inside a locked window = %d", w.Code)
	}
	*now = now.Add(10 * time.Minute)
	cl.signIn()
	got := st.actions()
	if len(got) != 11 || got[0] != "console.sign_in:refused" || got[10] != "console.sign_in:done" {
		t.Fatalf("audit = %v", got)
	}
}

func TestConsoleRefusesThePasswordWhereItIsOff(t *testing.T) {
	for name, mutate := range map[string]func(*Options){
		"off":  func(o *Options) { o.Config.Password = nil; o.Password = nil },
		"prod": func(o *Options) { o.Config.Environment = "prod" },
	} {
		t.Run(name, func(t *testing.T) {
			c, _, _ := testConsole(t, mutate)
			cl := newClient(t, c)
			if w := cl.password("agent-check", testPassword); w.Code != http.StatusNotFound || len(cl.cookies) != 0 {
				t.Fatalf("password sign-in = %d", w.Code)
			}
			if w := cl.get("/console/api/sign-in-options"); !strings.Contains(w.Body.String(), `"password":false`) {
				t.Fatalf("sign-in options offer the password: %s", w.Body)
			}
		})
	}
}

func TestConsoleRefusesForgedOrExpiredSessions(t *testing.T) {
	c, _, now := testConsole(t, nil)
	cl := newClient(t, c)
	cl.signIn()
	good := *cl.cookies[secureCookieName]
	token, _, _ := strings.Cut(good.Value, ".")
	for name, value := range map[string]string{
		"no mac":    token,
		"other mac": token + ".AAAA",
		"other key": func() string {
			o, _, _ := testConsole(t, func(o *Options) { o.Key = bytes.Repeat([]byte{8}, 32) })
			return o.sign(token)
		}(),
		"made up": c.sign(randomToken()),
	} {
		forged := good
		forged.Value = value
		cl.cookies[secureCookieName] = &forged
		if w := cl.get("/console/api/session"); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	cl.cookies[secureCookieName] = &good
	*now = now.Add(SessionTTL)
	if w := cl.get("/console/api/session"); w.Code != http.StatusUnauthorized {
		t.Fatalf("an 8h-old session = %d", w.Code)
	}
}

func TestConsoleSignOutRevokesTheSession(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	cl := newClient(t, c)
	cl.signIn()
	kept := *cl.cookies[secureCookieName]
	if w := cl.api("POST", "/console/api/sign-out", "", map[string]string{csrfHeader: cl.csrf()}); w.Code != http.StatusNoContent {
		t.Fatalf("sign-out = %d", w.Code)
	}
	cl.cookies[secureCookieName] = &kept
	if w := cl.get("/console/api/session"); w.Code != http.StatusUnauthorized {
		t.Fatalf("a replayed cookie after sign-out = %d", w.Code)
	}
	if got := st.actions(); got[len(got)-1] != "console.sign_out:done" {
		t.Fatalf("audit = %v", got)
	}
}

func TestConsoleAuditListsNewestFirst(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	st.audit = append(st.audit, store.ConsoleAuditEntry{Actor: "gh:5", Login: "octo", Action: "console.sign_in", Method: "github", Result: "done", CreatedAt: time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)})
	cl := newClient(t, c)
	cl.signIn()
	var got struct{ Entries []auditView }
	if err := json.Unmarshal(cl.get("/console/api/audit").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Entries) != 2 || got.Entries[0].Method != "password" || got.Entries[1].Login != "octo" {
		t.Fatalf("audit = %+v", got.Entries)
	}
}

func TestConsoleSetsSecurityHeaders(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	w := newClient(t, c).get("/console/api/sign-in-options")
	for k, want := range map[string]string{
		"Content-Security-Policy":   "default-src 'none'; script-src 'self'; style-src 'self';",
		"X-Frame-Options":           "DENY",
		"Cache-Control":             "no-store",
		"Strict-Transport-Security": "max-age=",
		"X-Content-Type-Options":    "nosniff",
	} {
		if !strings.Contains(w.Header().Get(k), want) {
			t.Errorf("%s = %q", k, w.Header().Get(k))
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "unsafe") {
		t.Errorf("CSP allows unsafe sources: %q", csp)
	}
}

func TestNewRefusesWeakSecrets(t *testing.T) {
	for name, mutate := range map[string]func(*Options){
		"short key":      func(o *Options) { o.Key = []byte("short") },
		"short password": func(o *Options) { o.Password = []byte("short") },
		"no store":       func(o *Options) { o.Store = nil },
		"off":            func(o *Options) { o.Config.Enabled = nil },
	} {
		st := newMemStore()
		o := Options{Config: config.HostConsole{Enabled: on(), Environment: "staging", PublicURL: testOrigin, Password: on()}, Store: st, Key: bytes.Repeat([]byte{7}, 32), Password: []byte(testPassword)}
		mutate(&o)
		if _, err := New(o); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// blockingStore holds every audit write until released, so many password
// attempts are admitted and in flight at once.
type blockingStore struct {
	*memStore
	gate chan struct{}
}

func (b *blockingStore) AppendConsoleAudit(ctx context.Context, e store.ConsoleAuditEntry) error {
	<-b.gate
	return b.memStore.AppendConsoleAudit(ctx, e)
}

func TestConsoleLimitHoldsForConcurrentAttempts(t *testing.T) {
	gate := make(chan struct{})
	bs := &blockingStore{memStore: newMemStore(), gate: gate}
	c, _, _ := testConsole(t, func(o *Options) { o.Store = bs })
	h := c.Handler()
	const attempts = 40
	codes := make(chan int, attempts)
	var started sync.WaitGroup
	for i := 0; i < attempts; i++ {
		started.Add(1)
		go func() {
			r := httptest.NewRequest("POST", testOrigin+"/console/api/sign-in/password", strings.NewReader(`{"username":"agent-check","password":"wrong"}`))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Origin", testOrigin)
			w := httptest.NewRecorder()
			started.Done()
			h.ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	started.Wait()
	refused := 0
	deadline := time.After(5 * time.Second)
	for refused < attempts-10 {
		select {
		case code := <-codes:
			if code != http.StatusTooManyRequests {
				t.Fatalf("an attempt past the limit got %d while ten were in flight", code)
			}
			refused++
		case <-deadline:
			t.Fatalf("only %d attempts were refused while ten were in flight", refused)
		}
	}
	close(gate)
	for i := 0; i < 10; i++ {
		if code := <-codes; code != http.StatusUnauthorized {
			t.Fatalf("an admitted attempt got %d", code)
		}
	}
}
