package console

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/vanducng/miu-cr/internal/store"
)

func TestAnEmptyAuditLogIsAnEmptyList(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	cl := newClient(t, c)
	cl.api("POST", "/console/api/sign-in/password", goodLogin, nil)
	st.audit = nil
	if body := strings.TrimSpace(cl.api("GET", "/console/api/audit", "", nil).Body.String()); body != `{"entries":[]}` {
		t.Fatalf("empty audit = %s", body)
	}
}

func TestTheAuditPageHoldsTheLatest200(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	cl := newClient(t, c)
	cl.api("POST", "/console/api/sign-in/password", goodLogin, nil)
	for range 250 {
		st.audit = append(st.audit, store.ConsoleAuditEntry{Action: "console.sign_out", Result: "done"})
	}
	var page struct{ Entries []auditView }
	if err := json.Unmarshal(cl.api("GET", "/console/api/audit", "", nil).Body.Bytes(), &page); err != nil || len(page.Entries) != 200 {
		t.Fatalf("audit page = %d entries, %v", len(page.Entries), err)
	}
}

func TestBodiesUpTo4KiBAreRead(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	pad := func(n int) string { return goodLogin + strings.Repeat(" ", n-len(goodLogin)) }
	if w := newClient(t, c).api("POST", "/console/api/sign-in/password", pad(4096), nil); w.Code != http.StatusNoContent {
		t.Fatalf("a 4096-byte body = %d", w.Code)
	}
	if w := newClient(t, c).api("POST", "/console/api/sign-in/password", pad(4097), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("a 4097-byte body = %d", w.Code)
	}
}

func TestTheAPISendsTimesInUTC(t *testing.T) {
	local := time.FixedZone("ICT", 7*3600)
	c, st, _ := testConsole(t, func(o *Options) { o.Now = func() time.Time { return time.Date(2026, 12, 12, 16, 0, 0, 0, local) } })
	cl := newClient(t, c)
	cl.api("POST", "/console/api/sign-in/password", goodLogin, nil)
	st.audit[0].CreatedAt = st.audit[0].CreatedAt.In(local)
	for k, sess := range st.sessions {
		sess.ExpiresAt = sess.ExpiresAt.In(local)
		st.sessions[k] = sess
	}
	for path, field := range map[string]string{"/console/api/session": `"expires_at":"2026-12-12T17:00:00Z"`, "/console/api/overview": `"running_since":"2026-12-12T09:00:00Z"`, "/console/api/audit": `"created_at":"2026-12-12T09:00:00Z"`} {
		if body := cl.api("GET", path, "", nil).Body.String(); !strings.Contains(body, field) {
			t.Errorf("%s = %s, want %s", path, body, field)
		}
	}
}

func TestARefusedSignInIsRecordedAsAnonymous(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	newClient(t, c).api("POST", "/console/api/sign-in/password", `{"username":"agent-check","password":"wrong"}`, nil)
	if len(st.audit) != 1 || st.audit[0].Actor != "anonymous" || st.audit[0].Login != "" || st.audit[0].Result != "refused" {
		t.Fatalf("refused attempt recorded as %+v", st.audit)
	}
}

func TestEveryXForwardedForLineCounts(t *testing.T) {
	c, _, _ := testConsole(t, func(o *Options) { o.Config.TrustedProxyHops = 1 })
	r, _ := http.NewRequest("POST", testOrigin, nil)
	r.RemoteAddr = "10.1.1.1:80"
	r.Header.Add("X-Forwarded-For", "10.9.9.9")
	r.Header.Add("X-Forwarded-For", "198.51.100.7")
	if got := c.source(r); got != "198.51.100.7" {
		t.Fatalf("source = %q, want the last line's address", got)
	}
}

func TestTheLimiterCountsInFlightAgainstTheTotalAndForgetsFinishedSources(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	l := newFailLimiter(10, 2, time.Minute)
	if !l.admit(now, "a") || !l.admit(now, "b") {
		t.Fatal("two sources under the total were refused")
	}
	if l.admit(now, "c") {
		t.Fatal("a third attempt passed a total of two while two were in flight")
	}
	l.done(now, "a", false)
	l.done(now, "b", false)
	if len(l.inFlight) != 0 {
		t.Fatalf("finished sources are still held: %v", l.inFlight)
	}
	if !l.admit(now, "c") {
		t.Fatal("a slot freed by a success was not reused")
	}
}
