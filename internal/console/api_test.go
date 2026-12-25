package console

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/vanducng/miu-cr/internal/config"
)

// api sends one JSON API request with the client's cookies, from the
// console's origin unless origin says otherwise.
func (cl *client) api(method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	cl.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, testOrigin+path, rd)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodPost {
		r.Header.Set("Origin", testOrigin)
	}
	for k, v := range header {
		r.Header.Set(k, v)
	}
	for _, ck := range cl.cookies {
		r.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	cl.h.ServeHTTP(w, r)
	for _, ck := range w.Result().Cookies() {
		if ck.MaxAge < 0 {
			delete(cl.cookies, ck.Name)
			continue
		}
		cl.cookies[ck.Name] = ck
	}
	return w
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var e apiError
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Message == "" {
		t.Fatalf("not a JSON error: %d %q", w.Code, w.Body)
	}
	return e.Error
}

const goodLogin = `{"username":"agent-check","password":"` + testPassword + `"}`

func TestConsoleAPISignsInReadsAndSignsOut(t *testing.T) {
	c, st, _ := testConsole(t, nil)
	cl := newClient(t, c)
	if w := cl.api("GET", "/console/api/session", "", nil); w.Code != http.StatusUnauthorized || errorCode(t, w) != "signed_out" {
		t.Fatalf("session while signed out = %d %s", w.Code, w.Body)
	}
	if w := cl.api("GET", "/console/api/sign-in-options", "", nil); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"environment":"staging","password":true,"github":false}` {
		t.Fatalf("sign-in options = %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", "/console/api/sign-in/password", `{"username":"agent-check","password":"nope"}`, nil); w.Code != http.StatusUnauthorized || errorCode(t, w) != "refused" {
		t.Fatalf("wrong password = %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", "/console/api/sign-in/password", goodLogin, nil); w.Code != http.StatusNoContent || cl.cookies[secureCookieName] == nil {
		t.Fatalf("sign-in = %d %s", w.Code, w.Body)
	}
	w := cl.api("GET", "/console/api/session", "", nil)
	var s sessionView
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != 200 || s.Login != "agent-check" || s.Role != "member" || s.Method != "password" || len(s.CSRF) < 20 {
		t.Fatalf("session = %d %s", w.Code, w.Body)
	}
	if w := cl.api("GET", "/console/api/overview", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"running_since":"2026-12-12T09:00:00Z"`) {
		t.Fatalf("overview = %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", "/console/api/sign-out", "", nil); w.Code != http.StatusForbidden || errorCode(t, w) != "csrf" {
		t.Fatalf("sign-out without the form token = %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", "/console/api/sign-out", "", map[string]string{csrfHeader: s.CSRF}); w.Code != http.StatusNoContent || cl.cookies[secureCookieName] != nil {
		t.Fatalf("sign-out = %d %s", w.Code, w.Body)
	}
	if w := cl.api("GET", "/console/api/audit", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("audit after sign-out = %d", w.Code)
	}
	if got := st.actions(); !slices.Equal(got, []string{"console.sign_in:refused", "console.sign_in:done", "console.sign_out:done"}) {
		t.Fatalf("audit = %v", got)
	}
}

func TestConsoleAPIRefusesWhatAFormOrAnotherSiteCouldSend(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	cl := newClient(t, c)
	if w := cl.api("POST", "/console/api/sign-in/password", goodLogin, map[string]string{"Origin": "https://evil.example"}); w.Code != http.StatusForbidden || errorCode(t, w) != "cross_origin" {
		t.Fatalf("cross-origin sign-in = %d %s", w.Code, w.Body)
	}
	if w := cl.api("POST", "/console/api/sign-in/password", goodLogin, map[string]string{"Content-Type": "text/plain"}); w.Code != http.StatusBadRequest {
		t.Fatalf("text/plain sign-in = %d", w.Code)
	}
	if w := cl.api("POST", "/console/api/sign-in/password", `{"username":"agent-check","password":"x","role":"admin"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d", w.Code)
	}
	if w := cl.api("POST", "/console/api/sign-in/password", `{"username":"a","password":"`+strings.Repeat("x", maxAPIBodyBytes)+`"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("oversized body = %d", w.Code)
	}
	for name, body := range map[string]string{
		"a second object":   goodLogin + `{}`,
		"a stray bracket":   goodLogin + `]`,
		"a stray brace":     goodLogin + `}`,
		"padding past 4KiB": goodLogin + strings.Repeat(" ", maxAPIBodyBytes),
	} {
		if w := cl.api("POST", "/console/api/sign-in/password", body, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", name, w.Code)
		}
	}

	if cl.cookies[secureCookieName] != nil {
		t.Fatal("a refused request signed in")
	}
	if w := cl.api("GET", "/console/api/nothing", "", nil); w.Code != http.StatusNotFound || errorCode(t, w) != "not_found" {
		t.Fatalf("unknown API = %d %s", w.Code, w.Body)
	}
	if w := newClient(t, c).api("POST", "/console/api/sign-in/password", goodLogin+"\n", nil); w.Code != http.StatusNoContent {
		t.Fatalf("a body ending in a newline = %d", w.Code)
	}
}

type openAPIDoc struct {
	Paths map[string]map[string]struct {
		Responses map[string]any `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]struct {
			Required   []string       `yaml:"required"`
			Properties map[string]any `yaml:"properties"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

// openapi.yaml describes every API route and every field the API sends or
// reads, and nothing else, so the console app's generated types match.
func TestOpenAPIMatchesTheAPI(t *testing.T) {
	b, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc openAPIDoc
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	var described []string
	for path, ops := range doc.Paths {
		for method, op := range ops {
			var codes []string
			for code := range op.Responses {
				codes = append(codes, code)
			}
			slices.Sort(codes)
			described = append(described, strings.ToUpper(method)+" "+path+" "+strings.Join(codes, ","))
		}
	}
	c, _, _ := testConsole(t, nil)
	var served []string
	for _, rt := range c.apiRoutes() {
		var codes []string
		for _, code := range rt.codes {
			codes = append(codes, strconv.Itoa(code))
		}
		slices.Sort(codes)
		served = append(served, rt.method+" "+rt.path+" "+strings.Join(codes, ","))
	}
	slices.Sort(described)
	slices.Sort(served)
	if !slices.Equal(described, served) {
		t.Fatalf("openapi.yaml paths %v, served %v", described, served)
	}
	for name, v := range map[string]any{
		"SignInOptions": signInOptions{}, "PasswordForm": passwordForm{}, "Session": sessionView{},
		"Overview": overviewView{}, "AuditEntry": auditView{}, "Error": apiError{},
		"ProviderForm": providerForm{}, "ProviderAccount": providerView{}, "ConfigProvider": configProviderView{}, "ProvidersPage": providersPage{}, "ProviderTest": providerTestView{},
	} {
		schema, ok := doc.Components.Schemas[name]
		if !ok {
			t.Fatalf("openapi.yaml has no schema %s", name)
		}
		var props []string
		for p := range schema.Properties {
			props = append(props, p)
		}
		var fields []string
		rt := reflect.TypeOf(v)
		for i := range rt.NumField() {
			tag, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			fields = append(fields, tag)
		}
		slices.Sort(props)
		slices.Sort(fields)
		req := slices.Clone(schema.Required)
		slices.Sort(req)
		if !slices.Equal(props, fields) || !slices.Equal(req, fields) {
			t.Errorf("schema %s properties %v required %v, struct fields %v", name, props, req, fields)
		}
	}
}

func TestConsoleAPIRoleGateRefusesALowerRole(t *testing.T) {
	c, _, _ := testConsole(t, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /console/api/admin-only", c.apiSignedIn(config.ConsoleRoleAdmin, func(w http.ResponseWriter, _ *http.Request, _ viewer) { _, _ = w.Write([]byte("secret")) }))
	cl := newClient(t, c)
	cl.api("POST", "/console/api/sign-in/password", goodLogin, nil)
	cl.h = c.headers(mux)
	if w := cl.api("GET", "/console/api/admin-only", "", nil); w.Code != http.StatusForbidden || errorCode(t, w) != "forbidden" {
		t.Fatalf("a member reached an admin API: %d %s", w.Code, w.Body)
	}
}
