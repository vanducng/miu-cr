package console

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
)

func passwordFrom(t *testing.T, h http.Handler, remote, xff, password string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", testOrigin+"/console/api/sign-in/password", strings.NewReader(`{"username":"agent-check","password":"`+password+`"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", testOrigin)
	r.RemoteAddr = remote
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestASignInTheAuditLogCannotRecordIsRefused(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	st.auditErr = errors.New("disk full")
	cl := newClient(t, c)
	w := cl.password("agent-check", testPassword)
	if w.Code != http.StatusInternalServerError || len(cl.cookies) != 0 {
		t.Fatalf("sign-in with a failed audit write = %d, cookies %v", w.Code, cl.cookies)
	}
	if len(st.sessions) != 1 || len(st.revoked) != 1 {
		t.Fatalf("the unrecorded session was not revoked: %d sessions, %d revoked", len(st.sessions), len(st.revoked))
	}
}

func TestOneSourceCannotLockOthersOutOfThePassword(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	h := c.Handler()
	for i := range 10 {
		if w := passwordFrom(t, h, "198.51.100.7:1000", "", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	if w := passwordFrom(t, h, "198.51.100.7:1001", "", testPassword); w.Code != http.StatusTooManyRequests {
		t.Fatalf("the locked source = %d", w.Code)
	}
	if w := passwordFrom(t, h, "203.0.113.9:2000", "", testPassword); w.Code != http.StatusNoContent {
		t.Fatalf("another source while one is locked = %d", w.Code)
	}
}

func TestManySourcesTogetherHitTheTotalCap(t *testing.T) {
	c, _, now := testConsole(t, nil)
	h := c.Handler()
	for i := range failsTotal {
		remote := "198.51.100." + string(rune('a'+i/10)) + ":1"
		if w := passwordFrom(t, h, remote, "", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d from %s = %d", i, remote, w.Code)
		}
	}
	if w := passwordFrom(t, h, "203.0.113.9:2000", "", testPassword); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a fresh source past the total cap = %d", w.Code)
	}
	*now = now.Add(failWindow)
	if w := passwordFrom(t, h, "203.0.113.9:2000", "", testPassword); w.Code != http.StatusNoContent {
		t.Fatalf("after the window = %d", w.Code)
	}
}

func TestTheLimiterCountsTheAddressTheTrustedProxySaw(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) { o.Config.TrustedProxyHops = 1 })
	h := c.Handler()
	for i := range 10 {
		spoof := "10.0.0." + string(rune('0'+i))
		if w := passwordFrom(t, h, "10.1.1.1:80", spoof+", 198.51.100.7", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	if w := passwordFrom(t, h, "10.1.1.1:80", "10.9.9.9, 198.51.100.7", testPassword); w.Code != http.StatusTooManyRequests {
		t.Fatalf("a spoofed left entry escaped the lock: %d", w.Code)
	}
	if w := passwordFrom(t, h, "10.1.1.1:80", "203.0.113.9", testPassword); w.Code != http.StatusNoContent {
		t.Fatalf("another client behind the same proxy = %d", w.Code)
	}
}

func TestOriginsAreComparedWhole(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	cl := newClient(t, c)
	for _, origin := range []string{testOrigin + ".evil.example", testOrigin + ":8443", testOrigin + "/", "null", "http://console.example.test"} {
		if w := cl.api("POST", "/console/api/sign-in/password", goodLogin, map[string]string{"Origin": origin}); w.Code != http.StatusForbidden {
			t.Errorf("origin %s = %d", origin, w.Code)
		}
	}
	for _, ref := range []string{"", testOrigin + ".evil.example/console", "https://evil.example/" + testOrigin} {
		r := httptest.NewRequest("POST", testOrigin+"/console/api/sign-in/password", strings.NewReader(goodLogin))
		r.Header.Set("Content-Type", "application/json")
		if ref != "" {
			r.Header.Set("Referer", ref)
		}
		w := httptest.NewRecorder()
		c.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("referer %s = %d", ref, w.Code)
		}
	}
	if len(cl.cookies) != 0 {
		t.Fatal("a look-alike origin signed in")
	}
}

func TestThePasswordRoleNoneSignsNoOneIn(t *testing.T) {
	c, st, _ := testConsole(t, func(o *Options) { o.Config.PasswordRole = config.ConsoleRoleNone })
	cl := newClient(t, c)
	if w := cl.password("agent-check", testPassword); w.Code != http.StatusUnauthorized || len(cl.cookies) != 0 {
		t.Fatalf("role none = %d", w.Code)
	}
	if len(st.sessions) != 0 {
		t.Fatal("role none created a session")
	}
}

func TestALocalHTTPConsoleSendsNoHSTS(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) {
		o.Config.Environment, o.Config.PublicURL = "local", "http://127.0.0.1:8080"
	})
	if v := newClient(t, c).get("/console/api/sign-in-options").Header().Get("Strict-Transport-Security"); v != "" {
		t.Fatalf("HSTS over http = %q", v)
	}
}

func TestASignedOutAPIPostIsRefused(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	if w := newClient(t, c).api("POST", "/console/api/sign-out", "", map[string]string{csrfHeader: "x"}); w.Code != http.StatusUnauthorized || errorCode(t, w) != "signed_out" {
		t.Fatalf("a signed-out POST = %d", w.Code)
	}
}

func TestPruneKeepsTheConfiguredAuditRetention(t *testing.T) {
	for name, tc := range map[string]struct {
		set, want time.Duration
	}{"default": {0, DefaultAuditRetention}, "configured": {30 * 24 * time.Hour, 30 * 24 * time.Hour}} {
		c, st, now := testConsole(t, func(o *Options) { o.AuditRetention = tc.set })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c.PruneEvery(ctx, time.Hour)
		if want := now.Add(-tc.want); !st.prunedBefore.Equal(want) {
			t.Errorf("%s: pruned before %v, want %v", name, st.prunedBefore, want)
		}
	}
}
