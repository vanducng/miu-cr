package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/vanducng/miu-cr/internal/config"
)

// fakeGitHub is the OAuth and API surface the GitHub sign-in uses.
type fakeGitHub struct {
	mu          sync.Mutex
	challenge   string
	user        map[string]any
	userStatus  int
	orgRole     map[string]string
	team        map[string]bool
	tokens      int
	appCalls    int
	teamCalls   int
	pending     bool
	teamPending bool
}

func (f *fakeGitHub) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		if r.Form.Get("client_id") != "cid" || r.Form.Get("client_secret") != "csecret" || r.Form.Get("code") != "good-code" ||
			pkceChallenge(r.Form.Get("code_verifier")) != f.challenge || r.Form.Get("redirect_uri") != testOrigin+callbackPath {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		f.tokens++
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "user-token"})
	})
	mux.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer user-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if f.userStatus != 0 {
			w.WriteHeader(f.userStatus)
			return
		}
		_ = json.NewEncoder(w).Encode(f.user)
	})
	mux.HandleFunc("GET /orgs/example-org/memberships/{login}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer app-token" {
			t.Errorf("org membership read with %q", r.Header.Get("Authorization"))
		}
		role, ok := f.orgRole[r.PathValue("login")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		state := "active"
		if f.pending {
			state = "pending"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": state, "role": role})
	})
	mux.HandleFunc("GET /orgs/example-org/teams/reviewers/memberships/{login}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.teamCalls++
		if !f.team[r.PathValue("login")] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		state := "active"
		if f.teamPending {
			state = "pending"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": state})
	})
	mux.HandleFunc("/orgs/example-org/teams/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.teamCalls++
		w.WriteHeader(http.StatusNotFound)
	})
	return mux
}

func githubConsole(t *testing.T, gh *fakeGitHub, mutate func(*Options)) (*Console, *memStore) {
	t.Helper()
	srv := httptest.NewServer(gh.handler(t))
	t.Cleanup(srv.Close)
	c, st, _ := testConsole(t, func(o *Options) {
		o.Config.GitHub = on()
		o.Config.Org, o.Config.Team = "example-org", "reviewers"
		o.GitHub = &GitHubSignIn{ClientID: "cid", ClientSecret: "csecret", WebBase: srv.URL, APIBase: srv.URL, HTTP: srv.Client(),
			AppToken: func(context.Context) (string, error) {
				gh.mu.Lock()
				gh.appCalls++
				gh.mu.Unlock()
				return "app-token", nil
			}}
		if mutate != nil {
			mutate(o)
		}
	})
	return c, st
}

// startGitHub follows the sign-in link and returns the state GitHub would echo.
func startGitHub(t *testing.T, cl *client, gh *fakeGitHub) string {
	t.Helper()
	w := cl.get("/console/sign-in/github")
	if w.Code != http.StatusSeeOther {
		t.Fatalf("start = %d", w.Code)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := loc.Query()
	if loc.Path != "/login/oauth/authorize" || q.Get("client_id") != "cid" || q.Get("redirect_uri") != testOrigin+callbackPath || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
		t.Fatalf("authorize URL = %s", loc)
	}
	if strings.Contains(loc.RawQuery, "csecret") {
		t.Fatal("the authorize URL carries the client secret")
	}
	ck := cl.cookies[secureStateCookie]
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.MaxAge != 600 {
		t.Fatalf("state cookie = %+v", ck)
	}
	gh.mu.Lock()
	gh.challenge = q.Get("code_challenge")
	gh.mu.Unlock()
	return q.Get("state")
}

// sentBack reports a redirect to the sign-in page naming why.
func sentBack(w *httptest.ResponseRecorder, reason string) bool {
	return w.Code == http.StatusSeeOther && w.Header().Get("Location") == "/console/sign-in?error="+reason
}

func callback(cl *client, state, code string) *httptest.ResponseRecorder {
	return cl.get(callbackPath + "?" + url.Values{"state": {state}, "code": {code}}.Encode())
}

func TestGitHubSignInGivesTheSeededAdminAnAdminSession(t *testing.T) {
	gh := &fakeGitHub{user: map[string]any{"id": 424242, "login": "octo-admin"}}
	c, st := githubConsole(t, gh, nil)
	cl := newClient(t, c)
	if w := cl.api("GET", "/console/api/sign-in-options", "", nil); !strings.Contains(w.Body.String(), `"github":true`) {
		t.Fatalf("sign-in options do not offer GitHub: %s", w.Body)
	}
	state := startGitHub(t, cl, gh)
	w := callback(cl, state, "good-code")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/console/" {
		t.Fatalf("callback = %d %s", w.Code, w.Body)
	}
	if _, ok := cl.cookies[secureStateCookie]; ok {
		t.Fatal("the state cookie outlived the callback")
	}
	if w := cl.api("GET", "/console/api/session", "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"login":"octo-admin","role":"admin","method":"github"`) {
		t.Fatalf("session after the GitHub sign-in = %d %s", w.Code, w.Body)
	}
	if u, _, _ := st.ConsoleUser(context.Background(), 424242); u.Login != "octo-admin" {
		t.Fatalf("the sign-in was not recorded: %+v", u)
	}
	for _, s := range st.sessions {
		if s.Subject != "gh:424242" || s.Role != config.ConsoleRoleAdmin || s.Method != "github" {
			t.Fatalf("session = %+v", s)
		}
	}
	if gh.appCalls != 0 {
		t.Fatal("a console user's role was looked up in the org")
	}
	if got := st.actions(); len(got) != 1 || got[0] != "console.sign_in:done" {
		t.Fatalf("audit = %v", got)
	}
}

func TestGitHubSignInRefusesABadState(t *testing.T) {
	gh := &fakeGitHub{user: map[string]any{"id": 424242, "login": "octo-admin"}}
	c, st := githubConsole(t, gh, nil)
	for name, run := range map[string]func(*client) *httptest.ResponseRecorder{
		"no cookie": func(cl *client) *httptest.ResponseRecorder { return callback(cl, "x", "good-code") },
		"other state": func(cl *client) *httptest.ResponseRecorder {
			startGitHub(t, cl, gh)
			return callback(cl, "other", "good-code")
		},
		"empty state": func(cl *client) *httptest.ResponseRecorder {
			startGitHub(t, cl, gh)
			return callback(cl, "", "good-code")
		},
		"forged cookie": func(cl *client) *httptest.ResponseRecorder {
			startGitHub(t, cl, gh)
			ck := *cl.cookies[secureStateCookie]
			ck.Value = "s~v.AAAA"
			cl.cookies[secureStateCookie] = &ck
			gh.mu.Lock()
			gh.challenge = pkceChallenge("v")
			gh.mu.Unlock()
			return callback(cl, "s", "good-code")
		},
		"replayed code": func(cl *client) *httptest.ResponseRecorder {
			state := startGitHub(t, cl, gh)
			kept := *cl.cookies[secureStateCookie]
			callback(cl, state, "good-code")
			delete(cl.cookies, secureCookieName)
			cl.cookies[secureStateCookie] = &kept
			gh.mu.Lock()
			gh.challenge = ""
			gh.mu.Unlock()
			return callback(cl, state, "good-code")
		},
		"denied on github": func(cl *client) *httptest.ResponseRecorder {
			state := startGitHub(t, cl, gh)
			return cl.get(callbackPath + "?" + url.Values{"state": {state}, "error": {"access_denied"}}.Encode())
		},
		"bad code": func(cl *client) *httptest.ResponseRecorder {
			return callback(cl, startGitHub(t, cl, gh), "stolen-code")
		},
	} {
		t.Run(name, func(t *testing.T) {
			cl := newClient(t, c)
			before := len(st.audit)
			if w := run(cl); !sentBack(w, githubFailedReason) {
				t.Fatalf("callback = %d %s", w.Code, w.Header().Get("Location"))
			}
			want := map[string]string{"denied on github": "denied", "bad code": "failed", "replayed code": "failed"}[name]
			if want == "" {
				want = "bad_state"
			}
			if got := st.audit[len(st.audit)-1].Result; len(st.audit) == before || got != want {
				t.Fatalf("audit result = %q, want %q", got, want)
			}
			if _, ok := cl.cookies[secureCookieName]; ok {
				t.Fatal("a session cookie was set")
			}
		})
	}
	for _, e := range st.audit {
		if e.Method != "github" {
			t.Fatalf("audit entry without its method: %+v", e)
		}
	}
}

func TestGitHubSignInMapsOrgOwnersAndTeamMembers(t *testing.T) {
	for _, tc := range []struct {
		name, login, orgRole string
		team, pending        bool
		mutate               func(*Options)
		wantRole             string
	}{
		{"owner", "owner1", "admin", false, false, nil, config.ConsoleRoleOperator},
		{"invited owner", "owner1", "admin", false, true, nil, ""},
		{"owner with an admin rule", "owner1", "admin", false, false, func(o *Options) { o.Config.OwnersRole = "admin" }, config.ConsoleRoleAdmin},
		{"team member", "dev1", "member", true, false, nil, config.ConsoleRoleMember},
		{"team member as operator", "dev1", "member", true, false, func(o *Options) { o.Config.TeamRole = "operator" }, config.ConsoleRoleOperator},
		{"owner left out falls to the team", "owner1", "admin", true, false, func(o *Options) { o.Config.OwnersRole = "none" }, config.ConsoleRoleMember},
		{"org member outside the team", "dev2", "member", false, false, nil, ""},
		{"invited team member", "dev1", "member", true, false, nil, ""},
		{"outsider", "stranger", "", false, false, nil, ""},
		{"no team configured", "dev1", "member", true, false, func(o *Options) { o.Config.Team = "" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gh := &fakeGitHub{user: map[string]any{"id": 77, "login": tc.login}, orgRole: map[string]string{}, team: map[string]bool{tc.login: tc.team}, pending: tc.pending}
			gh.teamPending = tc.name == "invited team member"
			if tc.orgRole != "" {
				gh.orgRole[tc.login] = tc.orgRole
			}
			c, st := githubConsole(t, gh, tc.mutate)
			cl := newClient(t, c)
			w := callback(cl, startGitHub(t, cl, gh), "good-code")
			if tc.wantRole == "" {
				if !sentBack(w, githubRefusedReason) {
					t.Fatalf("callback = %d %s", w.Code, w.Header().Get("Location"))
				}
				if got := st.audit; len(got) != 1 || got[0].Result != "refused" || got[0].Actor != "gh:77" || got[0].Login != tc.login {
					t.Fatalf("audit = %+v", got)
				}
				if tc.name == "no team configured" && gh.teamCalls != 0 {
					t.Fatal("a team was read with no team configured")
				}
				return
			}
			if w.Code != http.StatusSeeOther {
				t.Fatalf("callback = %d %s", w.Code, w.Body)
			}
			for _, s := range st.sessions {
				if s.Role != tc.wantRole || s.Subject != "gh:77" {
					t.Fatalf("session = %+v, want role %s", s, tc.wantRole)
				}
			}
		})
	}
}

func TestGitHubSignInFailsClosedWhenGitHubFails(t *testing.T) {
	gh := &fakeGitHub{userStatus: http.StatusBadGateway}
	c, st := githubConsole(t, gh, nil)
	cl := newClient(t, c)
	if w := callback(cl, startGitHub(t, cl, gh), "good-code"); !sentBack(w, githubFailedReason) {
		t.Fatalf("callback = %d %s", w.Code, w.Header().Get("Location"))
	}
	if len(st.sessions) != 0 || st.audit[0].Result != "failed" {
		t.Fatalf("sessions %d, audit %+v", len(st.sessions), st.audit)
	}
	gh2 := &fakeGitHub{user: map[string]any{"id": 0, "login": "x"}}
	c2, st2 := githubConsole(t, gh2, nil)
	cl2 := newClient(t, c2)
	if w := callback(cl2, startGitHub(t, cl2, gh2), "good-code"); !sentBack(w, githubFailedReason) || len(st2.sessions) != 0 {
		t.Fatalf("a user without an id = %d", w.Code)
	}
}

func TestGitHubSignInIsOffUnlessConfigured(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	cl := newClient(t, c)
	for _, path := range []string{"/console/sign-in/github", callbackPath + "?state=a&code=b"} {
		if w := cl.get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, w.Code)
		}
	}
	if strings.Contains(cl.get("/console/sign-in").Body.String(), "/console/sign-in/github") {
		t.Fatal("the sign-in page offers GitHub")
	}
	for _, gh := range []*GitHubSignIn{nil, {ClientID: "cid"}, {ClientSecret: "csecret"}} {
		_, err := New(Options{Config: config.HostConsole{Enabled: on(), Environment: "staging", PublicURL: testOrigin, GitHub: on()}, Store: newMemStore(), Key: make([]byte, 32), GitHub: gh})
		if err == nil || !strings.Contains(err.Error(), config.ConsoleGithubClientSecretEnv) {
			t.Fatalf("New with client %+v = %v", gh, err)
		}
	}
}

// A stranger can send callbacks with a self-made state cookie. Each one used
// to write an audit row and could reach GitHub; after failsPerSource failures
// from one address the callback answers "locked" and writes nothing more.
func TestGitHubCallbacksThatSignNoOneInAreLimitedPerSource(t *testing.T) {
	gh := &fakeGitHub{user: map[string]any{"id": 424242, "login": "octo-admin"}}
	c, st := githubConsole(t, gh, nil)
	cl := newClient(t, c)
	for range failsPerSource {
		if w := callback(cl, "x", "good-code"); !sentBack(w, githubFailedReason) {
			t.Fatalf("callback = %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	rows := len(st.actions())
	if w := callback(cl, startGitHub(t, cl, gh), "good-code"); !sentBack(w, githubLockedReason) {
		t.Fatalf("callback past the limit = %d %s", w.Code, w.Header().Get("Location"))
	}
	if got := len(st.actions()); got != rows || len(st.sessions) != 0 {
		t.Fatalf("a locked callback wrote %d audit rows or a session", got-rows)
	}
}

// Only callbacks that sign no one in count: people signing in from one office
// address are never locked out by their own successes.
func TestGitHubSignInsThatSucceedDoNotCountAgainstTheLimit(t *testing.T) {
	gh := &fakeGitHub{user: map[string]any{"id": 424242, "login": "octo-admin"}}
	c, _ := githubConsole(t, gh, nil)
	for i := range failsPerSource + 1 {
		cl := newClient(t, c)
		if w := callback(cl, startGitHub(t, cl, gh), "good-code"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/console/" {
			t.Fatalf("sign-in %d = %d %s", i+1, w.Code, w.Header().Get("Location"))
		}
	}
}
